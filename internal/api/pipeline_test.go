package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/api"
	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/recipe"
	"github.com/selfstream-hub/esteira/internal/store"
)

type lab struct {
	t      *testing.T
	srv    *httptest.Server
	st     *store.Store
	tok    string
	work   string
	remote string
	auth   string
	data   string
}

func newLab(t *testing.T, tapUsers []string) *lab {
	t.Helper()
	return newLabForge(t, tapUsers, forge.New())
}

func newLabForge(t *testing.T, tapUsers []string, fc *forge.Client) *lab {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("native runner path is exercised on darwin")
	}
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ps, _ := pairing.NewServer(pairing.ServerOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	data := filepath.Join(tmp, "data")
	ctl, err := controller.New(ctx, controller.Config{DataDir: data, RunnerName: "lab", PublicURL: "https://lab.example:8580"}, st, fc, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.CreateRepo(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	h, err := api.New(ctl, ps, api.Options{GitRoot: filepath.Join(data, "repos"), PublicURL: "https://lab.example:8580",
		ServerName: "lab", TapTailnetUsers: tapUsers}, log)
	if err != nil {
		t.Fatal(err)
	}
	l := &lab{t: t, srv: httptest.NewServer(h), st: st, tok: ownerToken(t, ps), work: filepath.Join(tmp, "work"), data: data}
	t.Cleanup(l.srv.Close)
	l.remote = l.srv.URL + "/git/demo.git"
	l.auth = "http.extraHeader=Authorization: " + api.BasicAuthHeader(l.tok)
	_ = os.MkdirAll(l.work, 0o755)
	git(t, l.work, "init", "-q", "-b", "main")
	return l
}

func (l *lab) get(path string, out any) int {
	l.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, l.srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+l.tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func (l *lab) post(path, body string) int {
	l.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, l.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+l.tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// postJSON posts body and decodes the JSON answer into out.
func (l *lab) postJSON(path, body string, out any) int {
	l.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, l.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+l.tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func (l *lab) commit(files map[string]string, msg string) {
	for p, c := range files {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(l.work, p)), 0o755)
		_ = os.WriteFile(filepath.Join(l.work, p), []byte(c), 0o644)
	}
	git(l.t, l.work, "add", ".")
	git(l.t, l.work, "commit", "-q", "--allow-empty", "-m", msg)
}

func (l *lab) push(refs ...string) {
	git(l.t, l.work, append([]string{"-c", l.auth, "push", "-q", l.remote}, refs...)...)
}

type pipeDetail struct {
	Pipeline api.PipelineSummary `json:"pipeline"`
	Runs     []api.RunView       `json:"runs"`
}

func (l *lab) waitPipelines(n int) []api.PipelineSummary {
	l.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var out struct{ Pipelines []api.PipelineSummary }
		l.get("/v1/pipelines?repo=demo", &out)
		doneN := 0
		for _, p := range out.Pipelines {
			if store.Done(p.Status) {
				doneN++
			}
		}
		if doneN >= n {
			return out.Pipelines
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.t.Fatalf("timed out waiting for %d pipelines", n)
	return nil
}

// waitPipeline polls one pipeline until it is finished.
func (l *lab) waitPipeline(id string) pipeDetail {
	l.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var d pipeDetail
		if l.get("/v1/pipelines/"+id, &d) == http.StatusOK && store.Done(d.Pipeline.Status) {
			return d
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.t.Fatalf("timed out waiting for pipeline %s", id)
	return pipeDetail{}
}

// waitRunning polls a pipeline until one of its runs is running.
func (l *lab) waitRunning(id string) api.RunView {
	l.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var d pipeDetail
		l.get("/v1/pipelines/"+id, &d)
		for _, r := range d.Runs {
			if r.Status == store.StatusRunning {
				return r
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.t.Fatalf("no run of pipeline %s started", id)
	return api.RunView{}
}

func TestPipelineStepsReportsAndTap(t *testing.T) {
	l := newLab(t, []string{"dono@example.com"})
	plat := recipe.HostPlatform()
	rc := fmt.Sprintf(`version: 1
jobs:
  ci:
    platform: %[1]s
    steps:
      - name: Testes
        run: |
          mkdir -p out
          printf '<testsuite name="pkg"><testcase name="a" time="0.2"/><testcase name="b"><failure message="nope"/></testcase></testsuite>' > out/junit.xml
          echo testes-ok
      - name: Build
        run: |
          mkdir -p dist && printf '#!/bin/sh\necho hi\n' > dist/tool && chmod +x dist/tool
    reports: [out/*.xml]
    artifacts: [dist]
homebrew:
  - name: demo-tool
    bin: demo-tool
    desc: Ferramenta de teste
    license: MIT
    on: {tags: ["v*"]}
    assets:
      %[1]s: {job: ci, path: dist/tool}
`, plat)
	l.commit(map[string]string{recipe.FileName: rc, "a.txt": "1"}, "primeiro")
	l.push("main")
	ps := l.waitPipelines(1)
	if ps[0].Status != store.StatusSuccess || ps[0].Message != "primeiro" || ps[0].Trigger != "push" || ps[0].Jobs != 1 {
		t.Fatalf("pipeline: %+v", ps[0])
	}
	var d pipeDetail
	l.get("/v1/pipelines/"+ps[0].ID, &d)
	run := d.Runs[0]
	if len(run.Steps) != 2 || run.Steps[0].Name != "Testes" || run.Steps[0].Status != "success" || run.Steps[1].Status != "success" {
		t.Fatalf("steps: %+v", run.Steps)
	}
	var sum struct{ Tests, Failures int }
	_ = json.Unmarshal(run.Report, &sum)
	if sum.Tests != 2 || sum.Failures != 1 {
		t.Fatalf("report: %s", run.Report)
	}
	// Step log slice holds that step's output only.
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/v1/runs/%s/log?offset=%d&limit=%d", l.srv.URL, run.ID, run.Steps[0].Offset, run.Steps[0].Length), nil)
	req.Header.Set("Authorization", "Bearer "+l.tok)
	resp, _ := http.DefaultClient.Do(req)
	slice, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(slice), "testes-ok") || strings.Contains(string(slice), "esteira-step") {
		t.Fatalf("step slice %q", slice)
	}

	// Tag on the same tree: build reused, formula published to the tap.
	git(t, l.work, "tag", "v1.2.0")
	l.push("v1.2.0")
	ps = l.waitPipelines(2)
	if ps[0].Reused != 1 || ps[0].Status != store.StatusSuccess {
		t.Fatalf("tag pipeline: %+v", ps[0])
	}
	clone := filepath.Join(t.TempDir(), "tap")
	git(t, filepath.Dir(clone), "-c", l.auth, "clone", "-q", l.srv.URL+"/git/homebrew-tap.git", clone)
	formula, err := os.ReadFile(filepath.Join(clone, "Formula", "demo-tool.rb"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"class DemoTool < Formula", `version "1.2.0"`, `license "MIT"`, "https://lab.example:8580/dl/", `=> "demo-tool"`} {
		if !strings.Contains(string(formula), want) {
			t.Fatalf("formula missing %q:\n%s", want, formula)
		}
	}
	dl := strings.TrimPrefix(strings.Split(strings.Split(string(formula), `url "`)[1], `"`)[0], "https://lab.example:8580")
	// Downloads: anonymous refused, allowed tailnet user accepted, wrong user refused.
	for login, want := range map[string]int{"": 401, "dono@example.com": 200, "outro@example.com": 401} {
		req, _ := http.NewRequest(http.MethodGet, l.srv.URL+dl, nil)
		if login != "" {
			req.Header.Set("Tailscale-User-Login", login)
		}
		resp, _ := http.DefaultClient.Do(req)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want || (want == 200 && !strings.Contains(string(body), "echo hi")) {
			t.Fatalf("download as %q: %d %q", login, resp.StatusCode, body)
		}
	}
	// The tap is read-only for pushes, even for owners.
	if code := l.post("/git/homebrew-tap.git/git-receive-pack", ""); code != http.StatusForbidden {
		t.Fatalf("tap push: %d", code)
	}

	// Insights see one real build and one reuse.
	var stats controller.Stats
	l.get("/v1/stats?repo=demo", &stats)
	if stats.Reused != 1 || len(stats.Jobs) != 1 || stats.Jobs[0].Success != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	// Recipe view says who can run each job.
	var rv struct {
		Jobs []api.JobView
	}
	l.get("/v1/repos/demo/recipe?ref=refs/heads/main", &rv)
	if len(rv.Jobs) != 1 || len(rv.Jobs[0].RunnableBy) == 0 || rv.Jobs[0].Attested == nil {
		t.Fatalf("recipe: %+v", rv)
	}
}

func TestCancelAndForcedRerun(t *testing.T) {
	l := newLab(t, nil)
	rc := fmt.Sprintf("version: 1\njobs:\n  slow:\n    platform: %s\n    steps:\n      - {name: Espera, run: 'sleep 30'}\n", recipe.HostPlatform())
	l.commit(map[string]string{recipe.FileName: rc}, "lento")
	l.push("main")
	var runID, pipeID string
	deadline := time.Now().Add(10 * time.Second)
	for runID == "" && time.Now().Before(deadline) {
		var out struct{ Pipelines []api.PipelineSummary }
		l.get("/v1/pipelines?repo=demo", &out)
		if len(out.Pipelines) > 0 {
			pipeID = out.Pipelines[0].ID
			var d pipeDetail
			l.get("/v1/pipelines/"+pipeID, &d)
			if len(d.Runs) > 0 && d.Runs[0].Status == store.StatusRunning {
				runID = d.Runs[0].ID
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if runID == "" {
		t.Fatal("run never started")
	}
	if code := l.post("/v1/pipelines/"+pipeID+"/cancel", ""); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	ps := l.waitPipelines(1)
	if ps[0].Status != store.StatusCanceled {
		t.Fatalf("expected canceled, got %+v", ps[0])
	}
	// A plain rerun on a canceled (never attested) tree runs again; cancel it too.
	var rr struct{ PipelineID string }
	if code := l.postJSON("/v1/pipelines/"+pipeID+"/rerun", `{"force":true}`, &rr); code != http.StatusAccepted || rr.PipelineID == "" {
		t.Fatalf("rerun: %d %+v", code, rr)
	}
	l.waitRunning(rr.PipelineID)
	var out struct{ Pipelines []api.PipelineSummary }
	l.get("/v1/pipelines?repo=demo", &out)
	if len(out.Pipelines) != 2 || out.Pipelines[0].ID != rr.PipelineID || out.Pipelines[0].Trigger != "rerun" {
		t.Fatalf("rerun pipeline: %+v", out.Pipelines)
	}
	var cr controller.CancelResult
	if l.postJSON("/v1/pipelines/"+rr.PipelineID+"/cancel", "", &cr); cr.Canceled != 1 {
		t.Fatalf("cancel rerun: %+v", cr)
	}
	l.waitPipelines(2)
}

// Rerun and dispatch create the pipeline when they accept the request, so clients
// can open it right away; the worker reuses that row instead of inserting another.
func TestRerunAndDispatchReturnPipelineID(t *testing.T) {
	l := newLab(t, nil)
	rc := fmt.Sprintf("version: 1\njobs:\n  ci:\n    platform: %s\n    run: echo ok\n", recipe.HostPlatform())
	l.commit(map[string]string{recipe.FileName: rc}, "rápido")
	l.push("main")
	first := l.waitPipelines(1)[0]

	var rr struct {
		Queued     bool
		PipelineID string
	}
	if code := l.postJSON("/v1/pipelines/"+first.ID+"/rerun", `{}`, &rr); code != http.StatusAccepted || !rr.Queued || rr.PipelineID == "" || rr.PipelineID == first.ID {
		t.Fatalf("rerun: %d %+v", code, rr)
	}
	// The pipeline exists as soon as the request returns.
	var d pipeDetail
	if code := l.get("/v1/pipelines/"+rr.PipelineID, &d); code != http.StatusOK || d.Pipeline.Trigger != "rerun" || d.Pipeline.Commit != first.Commit || d.Pipeline.Actor != "test" {
		t.Fatalf("rerun pipeline right after the request: %d %+v", code, d.Pipeline)
	}
	if d = l.waitPipeline(rr.PipelineID); d.Pipeline.Status != store.StatusSuccess || d.Pipeline.Reused != 1 || len(d.Runs) != 1 {
		t.Fatalf("rerun result: %+v", d.Pipeline)
	}

	var dr struct{ Ref, Commit, PipelineID string }
	if code := l.postJSON("/v1/repos/demo/dispatch", `{"ref":"refs/heads/main","force":true}`, &dr); code != http.StatusAccepted || dr.PipelineID == "" || dr.Commit != first.Commit {
		t.Fatalf("dispatch: %d %+v", code, dr)
	}
	if d = l.waitPipeline(dr.PipelineID); d.Pipeline.Trigger != "dispatch" || d.Pipeline.Status != store.StatusSuccess || d.Pipeline.Reused != 0 {
		t.Fatalf("dispatch result: %+v", d.Pipeline)
	}
	// Exactly one row per trigger: the worker did not insert duplicates.
	var out struct{ Pipelines []api.PipelineSummary }
	l.get("/v1/pipelines?repo=demo", &out)
	if len(out.Pipelines) != 3 || out.Pipelines[0].ID != dr.PipelineID || out.Pipelines[1].ID != rr.PipelineID {
		t.Fatalf("pipelines: %+v", out.Pipelines)
	}
	if code := l.post("/v1/pipelines/nope/rerun", `{}`); code != http.StatusNotFound {
		t.Fatalf("rerun of unknown pipeline: %d", code)
	}
}

// A manual pipeline waiting behind another one of the same repo can be canceled
// before it starts; the worker then skips it.
func TestCancelQueuedPipeline(t *testing.T) {
	l := newLab(t, nil)
	rc := fmt.Sprintf("version: 1\njobs:\n  slow:\n    platform: %s\n    run: sleep 30\n", recipe.HostPlatform())
	l.commit(map[string]string{recipe.FileName: rc}, "lento")
	l.push("main")
	var list struct{ Pipelines []api.PipelineSummary }
	deadline := time.Now().Add(10 * time.Second)
	for len(list.Pipelines) == 0 && time.Now().Before(deadline) {
		l.get("/v1/pipelines?repo=demo", &list)
		time.Sleep(50 * time.Millisecond)
	}
	if len(list.Pipelines) == 0 {
		t.Fatal("push pipeline never appeared")
	}
	busy := list.Pipelines[0].ID
	l.waitRunning(busy)

	var dr struct{ PipelineID string }
	l.postJSON("/v1/repos/demo/dispatch", `{"ref":"refs/heads/main"}`, &dr)
	var d pipeDetail
	if l.get("/v1/pipelines/"+dr.PipelineID, &d); d.Pipeline.Status != store.StatusQueued {
		t.Fatalf("dispatch behind a running pipeline should be queued: %+v", d.Pipeline)
	}
	var cr controller.CancelResult
	if l.postJSON("/v1/pipelines/"+dr.PipelineID+"/cancel", "", &cr); cr.Canceled != 0 || cr.Status != store.StatusCanceled {
		t.Fatalf("cancel queued: %+v", cr)
	}
	if l.postJSON("/v1/pipelines/"+busy+"/cancel", "", &cr); cr.Canceled != 1 || cr.Status != store.StatusRunning {
		t.Fatalf("cancel running: %+v", cr)
	}
	if d := l.waitPipeline(busy); d.Pipeline.Status != store.StatusCanceled {
		t.Fatalf("busy pipeline: %+v", d.Pipeline)
	}
	// Give the worker time to pick the canceled one up: it must stay canceled with no runs.
	time.Sleep(300 * time.Millisecond)
	if l.get("/v1/pipelines/"+dr.PipelineID, &d); d.Pipeline.Status != store.StatusCanceled || len(d.Runs) != 0 {
		t.Fatalf("queued pipeline ran after cancel: %+v %+v", d.Pipeline, d.Runs)
	}
	// Canceling a finished pipeline is a no-op with an accurate count.
	if l.postJSON("/v1/pipelines/"+busy+"/cancel", "", &cr); cr.Canceled != 0 || cr.Status != store.StatusCanceled {
		t.Fatalf("cancel finished: %+v", cr)
	}
}

func TestFailInterruptedQueuedPipeline(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	sha := strings.Repeat("a", 40)
	queued := store.Pipeline{Repo: "demo", Ref: "refs/heads/main", Commit: sha, Tree: sha, Trigger: "dispatch", Status: store.StatusQueued}
	running := store.Pipeline{Repo: "demo", Ref: "refs/heads/main", Commit: sha, Tree: sha, Trigger: "push", Status: store.StatusRunning}
	for _, p := range []*store.Pipeline{&queued, &running} {
		if err := st.InsertPipeline(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.FailInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{queued.ID, running.ID} {
		if p, _ := st.GetPipeline(ctx, id); p.Status != store.StatusFailed || p.FinishedAt == "" {
			t.Fatalf("pipeline %s after restart: %+v", id, p)
		}
	}
	if ok, _ := st.StartPipeline(ctx, queued.ID); ok {
		t.Fatal("a failed pipeline must not start")
	}
}

// The device protocol of `esteira run`: a job is reported as running, a cancel on
// the pipeline (or on the run) flags it, and the device completes it as canceled.
func TestDeviceRunCancel(t *testing.T) {
	l := newLab(t, nil)
	sha := strings.Repeat("b", 40)
	var p store.Pipeline
	if code := l.postJSON("/v1/repos/demo/pipelines", fmt.Sprintf(`{"ref":"refs/heads/main","commit":%q,"tree":%q,"message":"local"}`, sha, sha), &p); code != http.StatusCreated {
		t.Fatalf("open local pipeline: %d", code)
	}
	report := func(extra string) (int, store.Run) {
		var r store.Run
		body := fmt.Sprintf(`{"pipelineId":%q,"kind":"build","name":"mac","tree":%q,"commit":%q,"ref":"refs/heads/main","platform":"darwin/arm64","startedAt":"2026-01-01T00:00:00Z","stepNames":["Build"],%s}`, p.ID, sha, sha, extra)
		return l.postJSON("/v1/repos/demo/runs", body, &r), r
	}
	if code, _ := report(`"status":"running","artifactSha256":"` + strings.Repeat("c", 64) + `"`); code != http.StatusBadRequest {
		t.Fatalf("running report with artifact: %d", code)
	}
	code, run := report(`"status":"running"`)
	if code != http.StatusCreated || run.Status != store.StatusRunning || run.ID == "" || run.FinishedAt != "" {
		t.Fatalf("running report: %d %+v", code, run)
	}
	var d pipeDetail
	if l.get("/v1/pipelines/"+p.ID, &d); d.Pipeline.Active != 1 || d.Pipeline.CancelRequested {
		t.Fatalf("pipeline with a device run: %+v", d.Pipeline)
	}

	// Live log: chunks append at the current size; steps and groups show while it runs.
	chunk := "[esteira] build\n\n##[esteira-step 0 start 0 1700000000]\n##[esteira-group 1700000001 Preparar]\nem andamento\n"
	var sz struct{ Size int64 }
	if code := l.postJSON("/v1/runs/"+run.ID+"/log?offset=0", chunk, &sz); code != http.StatusOK || sz.Size != int64(len(chunk)) {
		t.Fatalf("append log: %d %+v", code, sz)
	}
	if code := l.postJSON("/v1/runs/"+run.ID+"/log?offset=0", chunk, &sz); code != http.StatusConflict || sz.Size != int64(len(chunk)) {
		t.Fatalf("append at a stale offset: %d %+v", code, sz)
	}
	var rv api.RunView
	if l.get("/v1/runs/"+run.ID, &rv); len(rv.Steps) != 1 || rv.Steps[0].Status != "running" || rv.CurrentGroup != "Preparar" {
		t.Fatalf("live device run: %+v", rv)
	}

	// Canceling the run goes through its pipeline.
	var ok struct{ Canceled bool }
	if l.postJSON("/v1/runs/"+run.ID+"/cancel", "", &ok); !ok.Canceled {
		t.Fatal("cancel device run: not canceled")
	}
	if l.get("/v1/pipelines/"+p.ID, &d); !d.Pipeline.CancelRequested || d.Pipeline.Status != store.StatusRunning {
		t.Fatalf("cancel flag: %+v", d.Pipeline)
	}
	var cr controller.CancelResult
	if l.postJSON("/v1/pipelines/"+p.ID+"/cancel", "", &cr); cr.Canceled != 1 || !cr.CancelRequested || cr.Status != store.StatusRunning {
		t.Fatalf("cancel local pipeline: %+v", cr)
	}

	// The device stops the job and completes the same run.
	code, done := report(fmt.Sprintf(`"id":%q,"status":"canceled","detail":"cancelado","finishedAt":"2026-01-01T00:00:05Z","log":"[esteira] cancelado\n"`, run.ID))
	if code != http.StatusCreated || done.ID != run.ID || done.Status != store.StatusCanceled {
		t.Fatalf("final report: %d %+v", code, done)
	}
	if code, _ := report(fmt.Sprintf(`"id":%q,"status":"success"`, run.ID)); code != http.StatusBadRequest {
		t.Fatalf("second final report: %d", code)
	}
	if l.postJSON("/v1/runs/"+run.ID+"/cancel", "", &ok); ok.Canceled {
		t.Fatal("cancel of a finished device run reported success")
	}
	if code := l.postJSON(fmt.Sprintf("/v1/runs/%s/log?offset=%d", run.ID, len(chunk)), "late\n", nil); code != http.StatusConflict {
		t.Fatalf("append to a finished run: %d", code)
	}
	var fin store.Pipeline
	if code := l.postJSON("/v1/pipelines/"+p.ID+"/finish", "", &fin); code != http.StatusOK || fin.Status != store.StatusCanceled {
		t.Fatalf("finish: %d %+v", code, fin)
	}
	if l.get("/v1/pipelines/"+p.ID, &d); len(d.Runs) != 1 || d.Runs[0].Status != store.StatusCanceled || d.Pipeline.Status != store.StatusCanceled {
		t.Fatalf("final pipeline: %+v %+v", d.Pipeline, d.Runs)
	}
	cr = controller.CancelResult{}
	if l.postJSON("/v1/pipelines/"+p.ID+"/cancel", "", &cr); cr.Canceled != 0 || cr.CancelRequested || cr.Status != store.StatusCanceled {
		t.Fatalf("cancel after finish: %+v", cr)
	}
	// A running report needs an active local pipeline.
	if code, _ := report(`"status":"running"`); code != http.StatusBadRequest {
		t.Fatalf("running report on a finished pipeline: %d", code)
	}
}

// Builds mirror and post their statuses before any deploy runs; a deploy with a
// list of needs gets every needed artifact, in order.
func TestDeployNeedsAndMirrorOrder(t *testing.T) {
	var mu sync.Mutex
	var events []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ev := r.URL.Path
		if strings.Contains(r.URL.Path, "/statuses/") {
			var st struct{ Context, State string }
			_ = json.NewDecoder(r.Body).Decode(&st)
			ev = st.Context + "=" + st.State
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer fake.Close()
	fc := forge.New()
	fc.GitHubAPI = fake.URL
	l := newLabForge(t, nil, fc)
	// The SSH key secret is missing on purpose: the push is recorded as failed without
	// touching the network, and statuses still go to the (fake) forge.
	if err := os.WriteFile(filepath.Join(l.data, "secrets", "_global", "gh_status"), []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.st.PutMirror(context.Background(), store.Mirror{Repo: "demo", Name: "gh", URL: "git@github.com:o/r.git", Kind: "github",
		SSHKeySecret: "gh_key", StatusTokenSecret: "gh_status"}); err != nil {
		t.Fatal(err)
	}
	plat := recipe.HostPlatform()
	rc := fmt.Sprintf(`version: 1
jobs:
  a:
    platform: %[1]s
    run: mkdir -p dist && echo a > dist/a.txt && echo a > dist/shared.txt
    artifacts: [dist]
  b:
    platform: %[1]s
    run: mkdir -p dist && echo b > dist/b.txt && echo b > dist/shared.txt
    artifacts: [dist]
deploy:
  prod:
    needs: [a, b]
    platform: %[1]s
    on: {branches: [main]}
    run: |
      test "$(cat dist/a.txt)" = a
      test "$(cat dist/b.txt)" = b
      test "$(cat dist/shared.txt)" = b
      test "$(echo $ESTEIRA_BUILD_RUN | wc -w | tr -d ' ')" = 2
      curl -fsS -X POST %[2]s/deploy-ran
`, plat, fake.URL)
	l.commit(map[string]string{recipe.FileName: rc}, "deploy com needs")
	l.push("main")
	ps := l.waitPipelines(1)
	var d pipeDetail
	l.get("/v1/pipelines/"+ps[0].ID, &d)
	if d.Pipeline.Status != store.StatusSuccess || len(d.Runs) != 3 {
		t.Fatalf("pipeline: %+v %+v", d.Pipeline, d.Runs)
	}
	if len(d.Pipeline.Mirrors) != 1 || d.Pipeline.Mirrors[0].OK {
		t.Fatalf("mirror results: %+v", d.Pipeline.Mirrors)
	}
	mu.Lock()
	got := append([]string(nil), events...)
	mu.Unlock()
	pos := map[string]int{}
	for i, e := range got {
		pos[e] = i + 1
	}
	if len(got) != 4 || pos["esteira/a=success"] == 0 || pos["esteira/b=success"] == 0 || pos["/deploy-ran"] == 0 || pos["esteira/deploy-prod=success"] == 0 ||
		pos["/deploy-ran"] < pos["esteira/a=success"] || pos["/deploy-ran"] < pos["esteira/b=success"] || pos["esteira/deploy-prod=success"] < pos["/deploy-ran"] {
		t.Fatalf("forge events out of order: %v", got)
	}
	var rv struct{ Jobs []api.JobView }
	l.get("/v1/repos/demo/recipe?ref=refs/heads/main", &rv)
	for _, j := range rv.Jobs {
		if j.Kind == "deploy" && strings.Join(j.Needs, ",") != "a,b" {
			t.Fatalf("job view needs: %+v", j)
		}
	}

	// A failed build still mirrors and reports, but no deploy runs.
	l.commit(map[string]string{recipe.FileName: strings.Replace(rc, "echo b > dist/b.txt", "exit 3", 1)}, "b quebra")
	l.push("main")
	ps = l.waitPipelines(2)
	l.get("/v1/pipelines/"+ps[0].ID, &d)
	if d.Pipeline.Status != store.StatusFailed || len(d.Runs) != 2 {
		t.Fatalf("failed pipeline: %+v %+v", d.Pipeline, d.Runs)
	}
	mu.Lock()
	got = append([]string(nil), events[4:]...)
	mu.Unlock()
	if len(got) != 2 || strings.Contains(strings.Join(got, " "), "deploy") {
		t.Fatalf("events after failed build: %v", got)
	}
}

// A job this server cannot run waits for a device, and links to the device's run
// of the same tree once `esteira run` reports it.
func TestSkippedJobLinksDeviceRun(t *testing.T) {
	l := newLab(t, nil)
	rc := "version: 1\njobs:\n  intel:\n    platform: linux/amd64\n    image: alpine:3.20\n    run: echo x\n"
	l.commit(map[string]string{recipe.FileName: rc}, "outra arquitetura")
	l.push("main")
	ps := l.waitPipelines(1)
	var d pipeDetail
	l.get("/v1/pipelines/"+ps[0].ID, &d)
	if len(d.Runs) != 1 || d.Runs[0].Status != store.StatusSkipped || !strings.Contains(d.Runs[0].Detail, "esteira run") || d.Runs[0].DeviceRun != nil {
		t.Fatalf("skipped run: %+v", d.Runs)
	}
	var p store.Pipeline
	l.postJSON("/v1/repos/demo/pipelines", fmt.Sprintf(`{"ref":"refs/heads/main","commit":%q,"tree":%q}`, ps[0].Commit, ps[0].Tree), &p)
	var run store.Run
	body := fmt.Sprintf(`{"pipelineId":%q,"kind":"build","name":"intel","tree":%q,"commit":%q,"platform":"linux/amd64","status":"running"}`, p.ID, ps[0].Tree, ps[0].Commit)
	if code := l.postJSON("/v1/repos/demo/runs", body, &run); code != http.StatusCreated {
		t.Fatalf("device run: %d", code)
	}
	l.get("/v1/pipelines/"+ps[0].ID, &d)
	if dr := d.Runs[0].DeviceRun; dr == nil || dr.RunID != run.ID || dr.PipelineID != p.ID || dr.Status != store.StatusRunning || dr.Runner != "device:test" {
		t.Fatalf("device link: %+v", d.Runs[0].DeviceRun)
	}
}
