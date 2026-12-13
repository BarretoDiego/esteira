package cli

import (
	"context"
	"encoding/json"
	"errors"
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

func testGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func testToken(t *testing.T, ps *pairing.Server) string {
	t.Helper()
	sec, err := ps.CreateSecret()
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := pairing.GenerateNonce()
	claim, err := ps.Claim(pairing.ClaimInput{Secret: sec.Secret, Device: "mac", Platform: "esteira-cli", Nonce: nonce})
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

// TestRunCanceledFromServer drives `esteira run` against a real server: the job is
// reported as running, a cancel from a client kills it within a poll, and the run
// and the pipeline end as canceled.
func TestRunCanceledFromServer(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native jobs run on darwin")
	}
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ps, _ := pairing.NewServer(pairing.ServerOptions{})
	data := filepath.Join(tmp, "data")
	ctl, err := controller.New(ctx, controller.Config{DataDir: data, RunnerName: "lab"}, st, forge.New(), log)
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.CreateRepo(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	h, err := api.New(ctl, ps, api.Options{GitRoot: filepath.Join(data, "repos"), ServerName: "lab"}, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	cl := &Client{Base: srv.URL, Token: testToken(t, ps), HTTP: &http.Client{Timeout: time.Minute}}

	work := filepath.Join(tmp, "work")
	_ = os.MkdirAll(work, 0o755)
	testGit(t, work, "init", "-q", "-b", "main")
	rc := fmt.Sprintf("version: 1\njobs:\n  slow:\n    platform: %s\n    run: \"esteira_group Preparar; echo started-live; sleep 30\"\n  zz:\n    platform: %[1]s\n    run: echo nunca\n", recipe.HostPlatform())
	_ = os.WriteFile(filepath.Join(work, recipe.FileName), []byte(rc), 0o644)
	testGit(t, work, "add", ".")
	testGit(t, work, "commit", "-q", "-m", "lento")
	testGit(t, work, "remote", "add", "esteira", srv.URL+"/git/demo.git")
	t.Chdir(work)

	oldPoll, oldStream := cancelPollInterval, logStreamInterval
	cancelPollInterval, logStreamInterval = 300*time.Millisecond, 100*time.Millisecond
	defer func() { cancelPollInterval, logStreamInterval = oldPoll, oldStream }()
	errc := make(chan error, 1)
	start := time.Now()
	go func() { errc <- run(nil, func() (*Client, error) { return cl, nil }) }()

	var p api.PipelineSummary
	var runID string
	for deadline := time.Now().Add(15 * time.Second); runID == "" && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var list struct{ Pipelines []api.PipelineSummary }
		if cl.getJSON("/v1/pipelines?repo=demo", &list) != nil || len(list.Pipelines) == 0 {
			continue
		}
		p = list.Pipelines[0]
		var d struct{ Runs []api.RunView }
		_ = cl.getJSON("/v1/pipelines/"+p.ID, &d)
		if len(d.Runs) == 1 && d.Runs[0].Name == "slow" && d.Runs[0].Status == store.StatusRunning {
			runID = d.Runs[0].ID
		}
	}
	if runID == "" {
		t.Fatal("the device run never showed up as running")
	}
	// The log streams while the job runs: the step and its group are live.
	var live api.RunView
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if cl.getJSON("/v1/runs/"+runID, &live) == nil && live.CurrentGroup == "Preparar" {
			break
		}
	}
	if live.CurrentGroup != "Preparar" || len(live.Steps) != 1 || live.Steps[0].Status != "running" {
		t.Fatalf("live run: %+v", live)
	}
	logText := func() string {
		var b strings.Builder
		if err := cl.download("/v1/runs/"+runID+"/log", &b); err != nil {
			t.Fatalf("log: %v", err)
		}
		return b.String()
	}
	if text := logText(); !strings.Contains(text, "started-live") {
		t.Fatalf("live log: %q", text)
	}
	var ok struct{ Canceled bool }
	if err := cl.postJSON("/v1/runs/"+runID+"/cancel", struct{}{}, &ok); err != nil || !ok.Canceled {
		t.Fatalf("cancel run: %v %+v", err, ok)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, errCanceled) {
			t.Fatalf("run returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("esteira run did not stop after the cancel")
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("the job was not killed")
	}
	var d struct {
		Pipeline api.PipelineSummary
		Runs     []api.RunView
	}
	if err := cl.getJSON("/v1/pipelines/"+p.ID, &d); err != nil {
		t.Fatal(err)
	}
	if d.Pipeline.Status != store.StatusCanceled || len(d.Runs) != 1 || d.Runs[0].ID != runID || d.Runs[0].Status != store.StatusCanceled {
		raw, _ := json.Marshal(d)
		t.Fatalf("after cancel: %s", raw)
	}
	if strings.Contains(fmt.Sprint(d.Runs), "zz") {
		t.Fatal("the job after the canceled one ran")
	}
	// The final report did not replace the streamed log: it is there once, with the cancel note.
	if text := logText(); strings.Count(text, "started-live") != 1 || !strings.Contains(text, "cancelado a pedido do servidor") {
		t.Fatalf("final log: %q", text)
	}
}
