// Command docs-demo starts the real Esteira API and web UI on loopback with a
// fictional, self-contained data set, for documentation screenshots
// (scripts/capture-docs.mjs). Nothing here touches real repos, mirrors or devices.
//
//	go run ./scripts/docs-demo -data "$(mktemp -d)" -port 0
//
// It prints one JSON line {"url","token"} on stdout once it is ready and serves until
// it receives SIGINT/SIGTERM.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/api"
	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/runner"
	"github.com/selfstream-hub/esteira/internal/store"
)

const (
	serverName = "demo-homelab"
	publicURL  = "https://demo-homelab.example-tailnet.ts.net:8580"
)

func main() {
	dataDir := flag.String("data", "", "empty temporary data directory (required)")
	port := flag.Int("port", 0, "loopback port (0 = any free port)")
	flag.Parse()
	if *dataDir == "" {
		fatal(fmt.Errorf("-data is required"))
	}
	dir, err := filepath.Abs(*dataDir)
	check(err)
	check(os.MkdirAll(dir, 0o700))

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(filepath.Join(dir, "esteira.db"))
	check(err)
	defer st.Close()
	ps, err := pairing.NewServer(pairing.ServerOptions{DevicesFile: filepath.Join(dir, "devices.json")})
	check(err)
	ctl, err := controller.New(ctx, controller.Config{DataDir: dir, MaxParallel: 4, Limits: runner.Limits{CPUs: 4, Memory: "6g", Pids: 4096}, RunnerName: serverName, PublicURL: publicURL}, st, forge.New(), log)
	check(err)

	seedRepos(ctx, ctl, st, dir)
	token := seedDevices(ps)
	seedHistory(ctx, ctl, st, dir)

	h, err := api.New(ctl, ps, api.Options{GitRoot: filepath.Join(dir, "repos"), PublicURL: publicURL, ServerName: serverName}, log)
	check(err)

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	check(err)
	srv := &http.Server{Handler: demoView(h), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	out, _ := json.Marshal(map[string]string{"url": "http://" + ln.Addr().String(), "token": token})
	fmt.Println(string(out))
	<-ctx.Done()
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
	ctl.Wait()
}

func check(err error) {
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "docs-demo:", err)
	os.Exit(1)
}

// demoView makes the server look like the Linux homelab it would be in production:
// the demo process runs on whatever machine captures the screenshots.
func demoView(next http.Handler) http.Handler {
	patch := map[string]bool{"/v1/runners": true, "/v1/me": true, "/v1/config": true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isRecipe := strings.HasSuffix(r.URL.Path, "/recipe")
		if !(patch[r.URL.Path] || isRecipe) || r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		body := rec.buf.Bytes()
		var doc map[string]any
		if rec.status == http.StatusOK && json.Unmarshal(body, &doc) == nil {
			linux := []any{"linux/amd64", "linux/arm64"}
			switch {
			case isRecipe:
				devices := []any{"Mac de demonstração", "Notebook de demonstração"}
				if jobs, ok := doc["jobs"].([]any); ok {
					for _, it := range jobs {
						m, _ := it.(map[string]any)
						if img, _ := m["image"].(string); strings.HasPrefix(img, "alpine") {
							m["platform"] = "linux/amd64"
						}
						if pl, _ := m["platform"].(string); strings.HasPrefix(pl, "linux/") {
							m["runnableBy"] = []any{serverName}
						} else {
							m["runnableBy"] = devices
						}
					}
				}
			case r.URL.Path == "/v1/runners":
				if rs, ok := doc["runners"].([]any); ok {
					for _, it := range rs {
						if m, ok := it.(map[string]any); ok && m["kind"] == "server" {
							m["platforms"], m["capacity"], m["busy"], m["waiting"] = linux, 4, 1, 1
						}
					}
				}
			case r.URL.Path == "/v1/me":
				doc["platforms"] = linux
			case r.URL.Path == "/v1/config":
				if s, ok := doc["server"].(map[string]any); ok {
					s["platforms"] = linux
				}
			}
			body, _ = json.Marshal(doc)
		}
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.WriteHeader(rec.status)
		_, _ = w.Write(body)
	})
}

type recorder struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(code int)        { r.status = code }
func (r *recorder) Write(b []byte) (int, error) { return r.buf.Write(b) }

// ---- devices ---------------------------------------------------------------

func seedDevices(ps *pairing.Server) string {
	pair := func(name, platform string, role pairing.DeviceRole) string {
		sec, err := ps.CreateSecret()
		check(err)
		nonce, _ := pairing.GenerateNonce()
		claim, err := ps.Claim(pairing.ClaimInput{Secret: sec.Secret, Device: name, Platform: platform, Nonce: nonce})
		check(err)
		_, err = ps.Approve(claim.RequestID, pairing.ApproveOptions{Role: role})
		check(err)
		poll, err := ps.Poll(claim.RequestID, sec.Secret)
		check(err)
		return poll.Token
	}
	tok := pair("Painel web (demo)", "esteira-web", pairing.RoleOwner)
	pair("Mac de demonstração", "esteira-cli", pairing.RoleOwner)
	pair("iPhone de demonstração", "esteira-mobile", pairing.RoleOwner)
	pair("Notebook de demonstração", "esteira-cli", pairing.RoleOwner)
	return tok
}

// ---- repositories ----------------------------------------------------------

type repoSpec struct {
	name    string
	recipe  string
	commits []commitSpec
}

type commitSpec struct {
	msg    string
	author string
	file   string // content appended to CHANGELOG so each commit has its own tree
}

type commitRef struct{ sha, tree string }

var repoCommits = map[string][]commitRef{}

const recipeAPI = `version: 1
jobs:
  ci:
    platform: linux/amd64
    image: golang:1.24-bookworm
    steps:
      - name: Testes
        run: go test -json ./... | go-junit-report > out/junit.xml
      - name: Lint
        run: golangci-lint run ./...
      - name: Build
        run: go build -o dist/loja-api ./cmd/loja-api
    reports: [out/*.xml]
    caches: [/go/pkg/mod, /root/.cache/go-build]
    artifacts: [dist]
    cpus: 4
    memory: 6g
    timeout: 20m
    on: {branches: [main, "feat/*"], tags: ["v*"]}
  mac:
    platform: darwin/arm64
    run: |
      go test ./...
      go build -o dist/loja-api-darwin-arm64 ./cmd/loja-api
    artifacts: [dist]
    on: {branches: [main], tags: ["v*"]}
deploy:
  prod:
    needs: [ci]
    image: alpine:3.20
    secrets: [deploy_key]
    on: {branches: [main]}
    run: ./scripts/deploy.sh
`

const recipeWeb = `version: 1
jobs:
  ci:
    platform: linux/amd64
    image: node:22-bookworm
    steps:
      - name: Instalar
        run: npm ci
      - name: Lint e tipos
        run: npm run lint && npm run typecheck
      - name: Build
        run: npm run build
    caches: [/root/.npm]
    artifacts: [dist]
    timeout: 15m
    on: {branches: [main, "feat/*"]}
deploy:
  site:
    needs: ci
    image: alpine:3.20
    secrets: [deploy_key]
    on: {branches: [main]}
    run: ./scripts/publish.sh
`

const recipeAgent = `version: 1
jobs:
  linux:
    platform: linux/arm64
    image: rust:1.88-bookworm
    run: cargo test --release && cargo build --release
    caches: [/usr/local/cargo/registry]
    artifacts: [target/release/homelab-agent]
    timeout: 30m
    on: {branches: [main], tags: ["v*"]}
  mac:
    platform: darwin/arm64
    run: cargo build --release
    artifacts: [target/release/homelab-agent]
    on: {branches: [main], tags: ["v*"]}
homebrew:
  - name: homelab-agent
    bin: homelab-agent
    desc: Agente leve para os nós do homelab
    license: AGPL-3.0-or-later
    on: {tags: ["v*"]}
    assets:
      darwin/arm64: {job: mac, path: target/release/homelab-agent}
      linux/arm64: {job: linux, path: target/release/homelab-agent}
`

func seedRepos(ctx context.Context, ctl *controller.Controller, st *store.Store, dir string) {
	specs := []repoSpec{
		{"loja-api", recipeAPI, []commitSpec{
			{"feat: cálculo de frete por CEP", "Ana Demo", "frete por CEP"},
			{"fix: arredonda o total do carrinho", "Bruno Demo", "arredondamento"},
			{"feat: webhook de pedido pago", "Ana Demo", "webhook"},
			{"refactor: extrai o cliente de estoque", "Carla Demo", "estoque"},
			{"feat: pagamento por Pix (rascunho)", "Bruno Demo", "pix"},
			{"chore: ajusta mensagem de log", "Ana Demo", "log"},
		}},
		{"loja-web", recipeWeb, []commitSpec{
			{"feat: página de acompanhamento do pedido", "Carla Demo", "acompanhamento"},
			{"fix: contraste dos botões no tema escuro", "Ana Demo", "contraste"},
			{"feat: busca com sugestões", "Bruno Demo", "busca"},
			{"style: espaçamento da grade de produtos", "Carla Demo", "grade"},
		}},
		{"homelab-agent", recipeAgent, []commitSpec{
			{"feat: coleta de temperatura dos discos", "Diego Demo", "temperatura"},
			{"fix: reconecta ao controlador após suspensão", "Diego Demo", "reconexão"},
			{"chore: bump 0.7.0", "Diego Demo", "0.7.0"},
		}},
	}
	for _, sp := range specs {
		check(ctl.CreateRepo(ctx, sp.name))
		work := filepath.Join(dir, "scratch", sp.name)
		check(os.MkdirAll(work, 0o755))
		g(work, "init", "-q", "-b", "main")
		check(os.WriteFile(filepath.Join(work, ".esteira.yml"), []byte(sp.recipe), 0o644))
		base := time.Now().Add(-72 * time.Hour)
		for i, c := range sp.commits {
			f, err := os.OpenFile(filepath.Join(work, "CHANGELOG.md"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			check(err)
			fmt.Fprintf(f, "- %s\n", c.file)
			f.Close()
			g(work, "add", "-A")
			when := base.Add(time.Duration(i) * 6 * time.Hour).Format(time.RFC3339)
			author := c.author + " <demo@example.invalid>"
			gc(work, []string{"GIT_AUTHOR_DATE=" + when, "GIT_COMMITTER_DATE=" + when}, "-c", "user.name="+c.author, "-c", "user.email=demo@example.invalid",
				"commit", "-q", "--author="+author, "-m", c.msg)
			repoCommits[sp.name] = append(repoCommits[sp.name], commitRef{
				sha: g(work, "rev-parse", "HEAD"), tree: g(work, "rev-parse", "HEAD^{tree}")})
		}
		// A feature branch one commit ahead of the previous main, and a release tag.
		last := len(sp.commits) - 1
		if sp.name == "loja-api" {
			g(work, "branch", "feat/pix", repoCommits[sp.name][4].sha)
			g(work, "tag", "v1.4.0", repoCommits[sp.name][2].sha)
		}
		if sp.name == "homelab-agent" {
			g(work, "tag", "v0.7.0", repoCommits[sp.name][last].sha)
		}
		g(work, "push", "-q", ctl.RepoDir(sp.name), "--all")
		g(work, "push", "-q", ctl.RepoDir(sp.name), "--tags")
	}
	check(st.PutMirror(ctx, store.Mirror{Repo: "loja-api", Name: "github", Kind: "github", URL: "git@github.com:demo-org/loja-api.git", SSHKeySecret: "github_key", StatusTokenSecret: "github_status"}))
	check(st.PutMirror(ctx, store.Mirror{Repo: "loja-api", Name: "bitbucket", Kind: "bitbucket", URL: "git@bitbucket.org:demo-org/loja-api.git", SSHKeySecret: "bitbucket_key", StatusTokenSecret: "bitbucket_status"}))
	check(st.PutMirror(ctx, store.Mirror{Repo: "loja-web", Name: "github", Kind: "github", URL: "git@github.com:demo-org/loja-web.git", SSHKeySecret: "github_key", StatusTokenSecret: "github_status"}))
	check(st.PutMirror(ctx, store.Mirror{Repo: "homelab-agent", Name: "forgejo", Kind: "git", URL: "ssh://git@forge.example.invalid/demo/homelab-agent.git", SSHKeySecret: "forgejo_key"}))
	// Secret names only: values never exist in the demo.
	for _, sc := range [][2]string{{"_global", "deploy_key"}, {"_global", "known_hosts_note"}, {"loja-api", "github_key"}, {"loja-api", "github_status"}, {"loja-api", "bitbucket_key"}, {"loja-api", "bitbucket_status"}, {"loja-web", "github_key"}, {"loja-web", "github_status"}, {"homelab-agent", "forgejo_key"}} {
		p := filepath.Join(dir, "secrets", sc[0])
		check(os.MkdirAll(p, 0o700))
		check(os.WriteFile(filepath.Join(p, sc[1]), []byte("demo"), 0o600))
	}
	check(os.WriteFile(filepath.Join(dir, "ssh", "known_hosts"), []byte("github.com ssh-ed25519 AAAA-demo\n"), 0o600))
}

func g(dir string, args ...string) string { return gc(dir, nil, args...) }

func gc(dir string, env []string, args ...string) string {
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")...)
	out, err := c.CombinedOutput()
	if err != nil {
		fatal(fmt.Errorf("git %v: %v\n%s", args, err, out))
	}
	return strings.TrimSpace(string(out))
}
