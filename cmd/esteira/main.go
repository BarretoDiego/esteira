// Command esteira is the SelfStream Hub personal CI/CD: `esteira serve` on the
// homelab, `esteira run` / `login` / `remote add` on any workstation.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/admin"
	"github.com/selfstream-hub/esteira/internal/api"
	"github.com/selfstream-hub/esteira/internal/cli"
	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/runner"
	"github.com/selfstream-hub/esteira/internal/store"
)

const usage = `esteira — CI/CD pessoal da SelfStream Hub

Servidor (homelab):
  esteira serve
  esteira admin <command>         (como o usuário do serviço; veja esteira admin help)

Estação (Mac):
  esteira login '<esteira://pair?...>'
  esteira remote add <repo>       configura o remote "esteira" e o credential helper
  esteira run [--job a,b] [--deploy] [--force] [--offline]
  esteira runs [--repo r] [-n 20]
  esteira logs [-f] <run-id>
  esteira discover --root <dir> [--months 12] [--author <regex>]
  esteira key                     tree SHA que identifica o build do HEAD
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "esteira:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	switch args[0] {
	case "serve":
		return serve()
	case "admin":
		return cli.Admin(dataDir(), args[1:])
	case "login":
		return cli.Login(args[1:])
	case "remote":
		if len(args) < 2 || args[1] != "add" {
			return errors.New("usage: esteira remote add <repo>")
		}
		return cli.RemoteAdd(args[2:])
	case "credential":
		return cli.Credential(args[1:])
	case "run":
		return cli.Run(args[1:])
	case "runs":
		return cli.Runs(args[1:])
	case "logs":
		return cli.Logs(args[1:])
	case "discover":
		return cli.Discover(args[1:])
	case "key":
		return cli.Key()
	case "version":
		fmt.Println(api.Version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
}

func dataDir() string {
	if d := os.Getenv("ESTEIRA_DATA_DIR"); d != "" {
		return d
	}
	if r := os.Getenv("SUITE_DATA_ROOT"); r != "" {
		return filepath.Join(r, "esteira")
	}
	// `sudo -u esteira esteira admin ...` finds the socket through the service env.
	if data, err := os.ReadFile("/etc/esteira/server.env"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ESTEIRA_DATA_DIR="); ok && v != "" {
				return v
			}
		}
	}
	return "./data"
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}

func envFloat(k string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(k), 64); err == nil && v > 0 {
		return v
	}
	return def
}

func envStr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func serve() error {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	dir, err := filepath.Abs(dataDir())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	listen := envStr("ESTEIRA_LISTEN_ADDR", "127.0.0.1:4580")
	if host, _, err := net.SplitHostPort(listen); err != nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("ESTEIRA_LISTEN_ADDR must be loopback; publish it with `tailscale serve`")
	}
	publicURL := os.Getenv("ESTEIRA_PUBLIC_URL")
	if publicURL == "" {
		return errors.New("ESTEIRA_PUBLIC_URL is required (e.g. https://<host>.<tailnet>.ts.net:8580)")
	}
	serverName := envStr("ESTEIRA_SERVER_NAME", hostname())

	st, err := store.Open(filepath.Join(dir, "esteira.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	if n, err := st.FailInterrupted(context.Background()); err == nil && n > 0 {
		log.Warn("marked interrupted runs as failed", "count", n)
	}
	ps, err := pairing.NewServer(pairing.ServerOptions{DevicesFile: filepath.Join(dir, "devices.json")})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctl, err := controller.New(ctx, controller.Config{
		DataDir:     dir,
		MaxParallel: envInt("ESTEIRA_MAX_PARALLEL", 2),
		Limits: runner.Limits{
			CPUs:   envFloat("ESTEIRA_JOB_CPUS", float64(runtime.NumCPU())),
			Memory: envStr("ESTEIRA_JOB_MEMORY", "8g"),
			Pids:   envInt("ESTEIRA_JOB_PIDS", 4096),
		},
		PublicURL:  publicURL,
		RunnerName: envStr("ESTEIRA_RUNNER_NAME", serverName),
		GC: controller.GCConfig{
			KeepArtifacts: envInt("ESTEIRA_KEEP_ARTIFACTS", 3),
			KeepDays:      envInt("ESTEIRA_KEEP_DAYS", 7),
			KeepLogDays:   envInt("ESTEIRA_KEEP_LOG_DAYS", 30),
			// Containers (and so dangling images and cache volumes) exist only on Linux servers.
			Docker:       runtime.GOOS == "linux",
			CleanupImage: envStr("ESTEIRA_GC_CLEANUP_IMAGE", "alpine:3.20"),
		},
	}, st, forge.New(), log)
	if err != nil {
		return err
	}
	go ctl.GCLoop(ctx, time.Hour)
	var tapUsers []string
	for _, u := range strings.Split(os.Getenv("ESTEIRA_TAP_TAILNET_USERS"), ",") {
		if u = strings.TrimSpace(u); u != "" {
			tapUsers = append(tapUsers, u)
		}
	}
	handler, err := api.New(ctl, ps, api.Options{GitRoot: filepath.Join(dir, "repos"), PublicURL: publicURL,
		ServerName: serverName, TapTailnetUsers: tapUsers}, log)
	if err != nil {
		return err
	}
	pub := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	adm := &http.Server{Handler: admin.Handler(ctl, ps, publicURL, serverName), ReadHeaderTimeout: 10 * time.Second}
	al, err := admin.Listen(admin.SocketPath(dir))
	if err != nil {
		return err
	}
	errc := make(chan error, 2)
	go func() { errc <- pub.ListenAndServe() }()
	go func() { errc <- adm.Serve(al) }()
	log.Info("esteira serving", "listen", listen, "public", publicURL, "data", dir)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			stop()
			return err
		}
	}
	shut, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = pub.Shutdown(shut)
	_ = adm.Shutdown(shut)
	ctl.Wait()
	return nil
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}
