package api_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/api"
	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/recipe"
	"github.com/selfstream-hub/esteira/internal/store"
)

func ownerToken(t *testing.T, ps *pairing.Server) string {
	t.Helper()
	sec, err := ps.CreateSecret()
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := pairing.GenerateNonce()
	claim, err := ps.Claim(pairing.ClaimInput{Secret: sec.Secret, Device: "test", Platform: "esteira-cli", Nonce: nonce})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Approve(claim.RequestID, pairing.ApproveOptions{Role: pairing.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	poll, err := ps.Poll(claim.RequestID, sec.Secret)
	if err != nil {
		t.Fatal(err)
	}
	return poll.Token
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func waitRuns(t *testing.T, st *store.Store, n int) []store.Run {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.ListRuns(context.Background(), "demo", 100)
		finished := 0
		for _, r := range runs {
			if r.Status != store.StatusQueued && r.Status != store.StatusRunning {
				finished++
			}
		}
		if finished >= n {
			return runs
		}
		time.Sleep(100 * time.Millisecond)
	}
	runs, _ := st.ListRuns(context.Background(), "demo", 100)
	t.Fatalf("timed out waiting for %d runs: %+v", n, runs)
	return nil
}

// TestPushBuildReuseDeploy drives the real path: git push over smart HTTP, native
// build, artifact archive, tree-based reuse for an empty commit and a tag, and a
// deploy that gets the artifact and a secret exactly once.
func TestPushBuildReuseDeploy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native runner path is exercised on darwin; linux uses containers")
	}
	tmp := t.TempDir()
	data := filepath.Join(tmp, "data")
	st, err := store.Open(filepath.Join(tmp, "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ps, err := pairing.NewServer(pairing.ServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctl, err := controller.New(ctx, controller.Config{DataDir: data, RunnerName: "lab"}, st, forge.New(), log)
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.CreateRepo(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ctl.SecretScopeDir("demo"), "tok"), []byte("s3cret"), 0o600); err != nil {
		if err := os.MkdirAll(ctl.SecretScopeDir("demo"), 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(ctl.SecretScopeDir("demo"), "tok"), []byte("s3cret"), 0o600)
	}
	h, err := api.New(ctl, ps, api.Options{GitRoot: filepath.Join(data, "repos"), PublicURL: "https://lab.example:8580", ServerName: "lab"}, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	tok := ownerToken(t, ps)

	// Unauthenticated push and admin over TCP are refused.
	if resp, _ := http.Get(srv.URL + "/git/demo.git/info/refs?service=git-receive-pack"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous git: %d", resp.StatusCode)
	}
	if resp, _ := http.Post(srv.URL+"/v1/admin/pair/secret", "application/json", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("admin over tcp: %d", resp.StatusCode)
	}

	counter := filepath.Join(tmp, "builds")
	deployed := filepath.Join(tmp, "deployed")
	work := filepath.Join(tmp, "work")
	_ = os.MkdirAll(work, 0o755)
	git(t, work, "init", "-q", "-b", "main")
	rc := fmt.Sprintf(`version: 1
jobs:
  ci:
    platform: %s
    run: |
      echo build >> %q
      mkdir -p dist && echo "artifact-$ESTEIRA_TREE" > dist/out.txt
    artifacts: [dist]
deploy:
  prod:
    needs: ci
    platform: %s
    secrets: [tok]
    on: {branches: [main]}
    run: |
      cat dist/out.txt >> %q
      cat "$ESTEIRA_SECRETS_DIR/tok" >> %q
`, recipe.HostPlatform(), counter, recipe.HostPlatform(), deployed, deployed)
	_ = os.WriteFile(filepath.Join(work, recipe.FileName), []byte(rc), 0o644)
	_ = os.WriteFile(filepath.Join(work, "main.txt"), []byte("hello\n"), 0o644)
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "first")
	auth := "http.extraHeader=Authorization: " + api.BasicAuthHeader(tok)
	remote := srv.URL + "/git/demo.git"
	// A tiny postBuffer forces a chunked request body, as real large pushes do.
	git(t, work, "-c", auth, "-c", "http.postBuffer=1024", "push", "-q", remote, "main")

	runs := waitRuns(t, st, 2)
	for _, r := range runs {
		if r.Status != store.StatusSuccess {
			t.Fatalf("run failed: %+v", r)
		}
	}

	// Same tree, new commit, plus a tag: nothing is rebuilt or redeployed.
	git(t, work, "commit", "-q", "--allow-empty", "-m", "message only")
	git(t, work, "tag", "v1.0.0")
	git(t, work, "-c", auth, "push", "-q", remote, "main", "v1.0.0")
	runs = waitRuns(t, st, 5)

	if b, _ := os.ReadFile(counter); strings.Count(string(b), "build") != 1 {
		t.Fatalf("expected exactly one real build, counter=%q", b)
	}
	d, _ := os.ReadFile(deployed)
	if strings.Count(string(d), "artifact-") != 1 || !strings.Contains(string(d), "s3cret") {
		t.Fatalf("deploy output %q", d)
	}
	reused := 0
	for _, r := range runs {
		if r.ReusedFrom != "" {
			reused++
		}
	}
	if reused != 3 { // build on main, build on tag, deploy on main
		t.Fatalf("expected 3 reused runs, got %d: %+v", reused, runs)
	}

	// A different tree builds again.
	_ = os.WriteFile(filepath.Join(work, "main.txt"), []byte("changed\n"), 0o644)
	git(t, work, "commit", "-q", "-am", "change")
	git(t, work, "-c", auth, "push", "-q", remote, "main")
	waitRuns(t, st, 7)
	if b, _ := os.ReadFile(counter); strings.Count(string(b), "build") != 2 {
		t.Fatalf("changed tree must rebuild, counter=%q", b)
	}
}

func TestDiffOrdersBranchesFirst(t *testing.T) {
	z := strings.Repeat("0", 40)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	u := api.Diff(map[string]string{"refs/heads/old": a}, map[string]string{"refs/tags/v1": b, "refs/heads/main": b, "refs/notes/x": b})
	if len(u) != 3 || u[0].Ref != "refs/heads/main" || u[1].Ref != "refs/heads/old" || u[1].New != z || u[2].Ref != "refs/tags/v1" {
		t.Fatalf("%+v", u)
	}
}
