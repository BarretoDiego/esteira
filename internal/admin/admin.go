// Package admin serves administration over a unix socket (0600, owned by the service
// user). Only someone who can act as that user on the host can pair devices,
// register repos, mirrors or secrets — nothing of this is reachable over the tailnet.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/store"
)

var (
	secretRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// SocketPath is the admin socket inside the data dir.
func SocketPath(dataDir string) string { return filepath.Join(dataDir, "admin.sock") }

// Handler builds the admin mux.
func Handler(ctl *controller.Controller, ps *pairing.Server, publicURL, serverName string) http.Handler {
	mux := http.NewServeMux()
	st := ctl.Store()
	mux.HandleFunc("POST /repos", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid json"))
			return
		}
		if err := ctl.CreateRepo(r.Context(), in.Name); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		ok(w, map[string]string{"repo": in.Name, "remote": strings.TrimRight(publicURL, "/") + "/git/" + in.Name + ".git"})
	})
	mux.HandleFunc("GET /repos", func(w http.ResponseWriter, r *http.Request) {
		repos, err := st.Repos(r.Context())
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		out := []map[string]any{}
		for _, name := range repos {
			ms, _ := st.Mirrors(r.Context(), name)
			out = append(out, map[string]any{"name": name, "mirrors": ms})
		}
		ok(w, out)
	})
	mux.HandleFunc("PUT /repos/{repo}/mirrors/{name}", func(w http.ResponseWriter, r *http.Request) {
		var m store.Mirror
		if json.NewDecoder(r.Body).Decode(&m) != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid json"))
			return
		}
		m.Repo, m.Name = r.PathValue("repo"), r.PathValue("name")
		if err := controller.ValidateMirror(m); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if exists, _ := st.RepoExists(r.Context(), m.Repo); !exists {
			fail(w, http.StatusNotFound, errors.New("unknown repo"))
			return
		}
		if err := st.PutMirror(r.Context(), m); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		ok(w, m)
	})
	mux.HandleFunc("DELETE /repos/{repo}/mirrors/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := st.DeleteMirror(r.Context(), r.PathValue("repo"), r.PathValue("name")); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		ok(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /repos/{repo}/rerun", func(w http.ResponseWriter, r *http.Request) {
		repo := r.PathValue("repo")
		var in struct{ Ref string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if !gitx.ValidRef(in.Ref) {
			fail(w, http.StatusBadRequest, errors.New("ref must be refs/heads/... or refs/tags/..."))
			return
		}
		sha, err := (gitx.Git{Dir: ctl.RepoDir(repo)}).Commit(r.Context(), in.Ref)
		if err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		ctl.Enqueue(repo, []controller.RefUpdate{{Ref: in.Ref, Old: gitx.ZeroSHA, New: sha}})
		ok(w, map[string]string{"queued": in.Ref, "commit": sha})
	})
	mux.HandleFunc("PUT /secrets/{scope}/{name}", func(w http.ResponseWriter, r *http.Request) {
		scope, name := r.PathValue("scope"), r.PathValue("name")
		if (scope != "_global" && !gitx.ValidRepoName(scope)) || !secretRe.MatchString(name) {
			fail(w, http.StatusBadRequest, errors.New("invalid scope or secret name"))
			return
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || len(data) == 0 {
			fail(w, http.StatusBadRequest, errors.New("empty secret"))
			return
		}
		dir := ctl.SecretScopeDir(scope)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		if err := writeSecret(filepath.Join(dir, name), data); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		ok(w, map[string]any{"scope": scope, "name": name, "bytes": len(data)})
	})
	mux.HandleFunc("POST /gc", func(w http.ResponseWriter, r *http.Request) {
		ok(w, ctl.GC(r.Context()))
	})
	mux.HandleFunc("PUT /known-hosts", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || len(data) == 0 {
			fail(w, http.StatusBadRequest, errors.New("empty known_hosts"))
			return
		}
		if err := writeSecret(ctl.KnownHosts(), data); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		ok(w, map[string]int{"bytes": len(data)})
	})
	mux.HandleFunc("POST /pair", func(w http.ResponseWriter, r *http.Request) {
		sec, err := ps.CreateSecret()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		uri, err := pairing.BuildPairingURI(pairing.QRPayload{Scheme: "esteira", Version: 2, Name: serverName, Pair: sec.Secret, URLs: []string{publicURL}})
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		sec.URI = uri
		ok(w, sec)
	})
	mux.HandleFunc("GET /pair/pending", func(w http.ResponseWriter, r *http.Request) { ok(w, ps.Pending()) })
	mux.HandleFunc("POST /pair/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		dev, err := ps.Approve(r.PathValue("id"), pairing.ApproveOptions{Role: pairing.RoleOwner})
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		ok(w, dev)
	})
	mux.HandleFunc("POST /pair/{id}/deny", func(w http.ResponseWriter, r *http.Request) {
		if err := ps.Deny(r.PathValue("id")); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		ok(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, r *http.Request) { ok(w, ps.Devices()) })
	mux.HandleFunc("DELETE /devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		removed, err := ps.Revoke(r.PathValue("id"))
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		ok(w, map[string]bool{"revoked": removed})
	})
	return mux
}

func writeSecret(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ok(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// Listen creates the admin socket with 0600 permissions.
func Listen(path string) (net.Listener, error) {
	_ = os.Remove(path)
	old := umask(0o177)
	l, err := net.Listen("unix", path)
	umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Client talks to the admin socket.
type Client struct{ http *http.Client }

// Dial returns a client for the socket at path.
func Dial(path string) *Client {
	return &Client{http: &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}},
	}}
}

// Do sends a request; body may be nil, []byte (raw) or any JSON value.
func (c *Client) Do(method, path string, body any, out any) error {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		buf, _ := json.Marshal(b)
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequest(method, "http://admin"+path, rd)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("admin socket: %w (run as the service user, e.g. sudo -u esteira)", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e)
		return fmt.Errorf("%s %s: %s", method, path, e.Error)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}
