// Package api serves the tailnet-facing HTTP surface: suite manifest, health and
// pairing (kit-go), git smart HTTP for push ingress, the runs/pipelines API used by
// the web, desktop and mobile clients, Homebrew downloads and the embedded web UI.
//
// Every API route requires an owner device token. Pairing administration is never
// reachable over TCP: behind `tailscale serve` every request arrives from loopback,
// so loopback is not trust.
package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/selfstream-hub/kit-go/discovery"
	"github.com/selfstream-hub/kit-go/pairing"
	kitserver "github.com/selfstream-hub/kit-go/server"

	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/webui"
)

// Version is reported in the manifest.
var Version = "0.2.0"

// MaxPushBytes bounds one git push; MaxBlobBytes one artifact upload.
const (
	MaxPushBytes = 4 << 30
	MaxBlobBytes = 4 << 30
	maxLogUpload = 8 << 20
	maxLogChunk  = 1 << 20
)

var (
	gitPathRe = regexp.MustCompile(`^/git/([a-z0-9][a-z0-9._-]{0,63})\.git/(info/refs|git-upload-pack|git-receive-pack)$`)
	sha256Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	platRe    = regexp.MustCompile(`^(linux|darwin)/(amd64|arm64)$`)
	runIDRe   = regexp.MustCompile(`^[0-9a-f]{20}$`)
)

// Options configures the handler.
type Options struct {
	GitRoot    string
	PublicURL  string
	ServerName string
	// TapTailnetUsers may read the Homebrew tap and downloads without a device token,
	// identified by the Tailscale-User-Login header that `tailscale serve` sets.
	TapTailnetUsers []string
}

// Server wires the HTTP handlers.
type Server struct {
	ctl     *controller.Controller
	pairing *pairing.Server
	log     *slog.Logger
	opts    Options
	gitBin  string
	repoMu  sync.Map   // repo -> *sync.Mutex, serializes receive-pack per repo
	logMu   sync.Mutex // serializes device log appends
}

// New builds the public handler.
func New(ctl *controller.Controller, ps *pairing.Server, opts Options, log *slog.Logger) (http.Handler, error) {
	manifest, err := discovery.BuildServiceManifest(discovery.BuildManifestInput{
		App: "esteira", DisplayName: "Esteira", Version: Version,
		Capabilities: []string{"git-push", "builds", "attestations", "deploys", "mirrors", "pipelines", "homebrew-tap"},
	})
	if err != nil {
		return nil, err
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git not found: %w", err)
	}
	s := &Server{ctl: ctl, pairing: ps, log: log, opts: opts, gitBin: gitBin}
	mux := http.NewServeMux()
	s.routes(mux)
	mux.HandleFunc("/git/", s.git)
	mux.HandleFunc("GET /dl/{sha}/{name}", s.download)
	ui, err := webui.Handler()
	if err != nil {
		return nil, err
	}
	mux.Handle("/", ui)

	var qr *kitserver.QRConfig
	if opts.PublicURL != "" {
		qr = &kitserver.QRConfig{Scheme: manifest.Pairing.Scheme, Name: opts.ServerName, URLs: func() []string { return []string{opts.PublicURL} }}
	}
	kit, err := kitserver.NewHandler(kitserver.Options{
		Manifest: manifest, Pairing: ps, ServerName: opts.ServerName, QR: qr, Next: mux,
		// Admin over TCP is disabled below; never treat any TCP caller as admin.
		IsExtraAdmin: func(*http.Request) bool { return false },
	})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if strings.HasPrefix(r.URL.Path, "/v1/admin") {
			http.NotFound(w, r)
			return
		}
		kit.ServeHTTP(w, r)
	}), nil
}

// token extracts a device token from Bearer or Basic (git sends the token as password).
func token(r *http.Request) string {
	if t := kitserver.ExtractBearer(r); t != "" {
		return t
	}
	if _, pass, ok := r.BasicAuth(); ok {
		return pass
	}
	return ""
}

func (s *Server) device(r *http.Request) *pairing.PairedDevice {
	t := token(r)
	if t == "" {
		return nil
	}
	d := s.pairing.AuthenticateToken(t)
	if d == nil || d.Role != pairing.RoleOwner {
		return nil
	}
	return d
}

// tailnetReader reports whether the request comes through `tailscale serve` from a
// user allowed to read the tap. Only used for public-by-design release files.
func (s *Server) tailnetReader(r *http.Request) bool {
	login := strings.TrimSpace(r.Header.Get("Tailscale-User-Login"))
	return login != "" && slices.Contains(s.opts.TapTailnetUsers, login)
}

type ownerHandler func(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice)

func (s *Server) owner(h ownerHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dev := s.device(r)
		if dev == nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "owner device token required")
			return
		}
		h(w, r, dev)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}

func decode(r *http.Request, max int64, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, max)).Decode(v)
}

func (s *Server) repoOK(w http.ResponseWriter, r *http.Request, repo string) bool {
	ok, err := s.ctl.Store().RepoExists(r.Context(), repo)
	if err != nil || !ok || !gitx.ValidRepoName(repo) {
		writeErr(w, http.StatusNotFound, "not_found", "unknown repo")
		return false
	}
	return true
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	if s.device(r) == nil && !s.tailnetReader(r) {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "device token or allowed tailnet user required")
		return
	}
	f, err := s.ctl.OpenRelease(r.PathValue("sha"), r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("name")+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = io.Copy(w, f)
}

// git serves smart HTTP through `git http-backend`, authenticated per device.
func (s *Server) git(w http.ResponseWriter, r *http.Request) {
	m := gitPathRe.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	repo, op := m[1], m[2]
	push := op == "git-receive-pack" || r.URL.Query().Get("service") == "git-receive-pack"
	switch {
	case op == "info/refs" && r.Method == http.MethodGet:
		svc := r.URL.Query().Get("service")
		if svc != "git-upload-pack" && svc != "git-receive-pack" {
			http.Error(w, "smart HTTP only", http.StatusForbidden)
			return
		}
	case (op == "git-upload-pack" || op == "git-receive-pack") && r.Method == http.MethodPost:
	default:
		http.NotFound(w, r)
		return
	}
	if repo == controller.TapRepo && push {
		http.Error(w, "the Homebrew tap is written by Esteira only", http.StatusForbidden)
		return
	}
	dev := s.device(r)
	remoteUser := ""
	switch {
	case dev != nil:
		remoteUser = dev.ID
	case repo == controller.TapRepo && s.tailnetReader(r):
		remoteUser = "tailnet:" + r.Header.Get("Tailscale-User-Login")
	default:
		w.Header().Set("WWW-Authenticate", `Basic realm="esteira", charset="UTF-8"`)
		http.Error(w, "device token required", http.StatusUnauthorized)
		return
	}
	if ok, err := s.ctl.Store().RepoExists(r.Context(), repo); err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxPushBytes)
	if r.Method == http.MethodPost && r.ContentLength < 0 {
		// Large pushes arrive chunked and net/http/cgi refuses chunked bodies:
		// spool to a private temp file so http-backend gets a CONTENT_LENGTH.
		cleanup, err := s.spool(r)
		if err != nil {
			http.Error(w, "push body: "+err.Error(), http.StatusBadRequest)
			return
		}
		defer cleanup()
	}
	h := &cgi.Handler{
		Path: s.gitBin,
		Args: []string{"http-backend"},
		Root: "/git",
		Env: []string{
			"GIT_PROJECT_ROOT=" + s.opts.GitRoot,
			"GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1",
			"REMOTE_USER=" + remoteUser,
		},
		InheritEnv: []string{"PATH", "HOME"},
	}
	if op != "git-receive-pack" {
		h.ServeHTTP(w, r)
		return
	}
	mu, _ := s.repoMu.LoadOrStore(repo, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	g := gitx.Git{Dir: s.ctl.RepoDir(repo)}
	before, err := g.Refs(r.Context())
	if err != nil {
		http.Error(w, "repo unavailable", http.StatusInternalServerError)
		return
	}
	h.ServeHTTP(w, r)
	after, err := g.Refs(r.Context())
	if err != nil {
		s.log.Error("refs after push", "repo", repo, "err", err)
		return
	}
	updates := Diff(before, after)
	for i := range updates {
		updates[i].Trigger, updates[i].Actor = controller.TriggerPush, dev.Name
	}
	if len(updates) > 0 {
		s.log.Info("push received", "repo", repo, "device", dev.ID, "updates", len(updates))
		s.ctl.Enqueue(repo, updates)
	}
}

func (s *Server) spool(r *http.Request) (func(), error) {
	f, err := os.CreateTemp(s.ctl.WorkDir(), "push-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() { f.Close(); os.Remove(f.Name()) }
	n, err := io.Copy(f, r.Body)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	r.Body, r.ContentLength, r.TransferEncoding = f, n, nil
	r.Header.Set("Content-Length", strconv.FormatInt(n, 10))
	return cleanup, nil
}

// Diff returns the ref updates between two snapshots (branches and tags only),
// branches first so a tag pushed with its branch reuses the branch build.
func Diff(before, after map[string]string) []controller.RefUpdate {
	var out []controller.RefUpdate
	for ref, n := range after {
		if o := before[ref]; o != n && gitx.ValidRef(ref) {
			if o == "" {
				o = gitx.ZeroSHA
			}
			out = append(out, controller.RefUpdate{Ref: ref, Old: o, New: n})
		}
	}
	for ref, o := range before {
		if _, ok := after[ref]; !ok && gitx.ValidRef(ref) {
			out = append(out, controller.RefUpdate{Ref: ref, Old: o, New: gitx.ZeroSHA})
		}
	}
	rank := func(ref string) string {
		if strings.HasPrefix(ref, "refs/heads/") {
			return "0" + ref
		}
		return "1" + ref
	}
	slices.SortFunc(out, func(a, b controller.RefUpdate) int { return strings.Compare(rank(a.Ref), rank(b.Ref)) })
	return out
}

// BasicAuthHeader is used by tests and the CLI.
func BasicAuthHeader(tok string) string {
	return "Basic " + base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "esteira:%s", tok))
}
