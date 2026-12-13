package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/recipe"
	"github.com/selfstream-hub/esteira/internal/report"
	"github.com/selfstream-hub/esteira/internal/store"
)

func (s *Server) routes(mux *http.ServeMux) {
	o := s.owner
	mux.HandleFunc("GET /v1/me", o(s.me))
	mux.HandleFunc("GET /v1/repos", o(s.listRepos))
	mux.HandleFunc("POST /v1/repos", o(s.createRepo))
	mux.HandleFunc("GET /v1/repos/{repo}/refs", o(s.listRefs))
	mux.HandleFunc("GET /v1/repos/{repo}/recipe", o(s.getRecipe))
	mux.HandleFunc("POST /v1/repos/{repo}/dispatch", o(s.dispatch))
	mux.HandleFunc("PUT /v1/repos/{repo}/mirrors/{name}", o(s.putMirror))
	mux.HandleFunc("DELETE /v1/repos/{repo}/mirrors/{name}", o(s.deleteMirror))
	mux.HandleFunc("GET /v1/repos/{repo}/attestations/{kind}/{name}/{tree}", o(s.getAttestation))
	mux.HandleFunc("POST /v1/repos/{repo}/pipelines", o(s.startLocalPipeline))
	mux.HandleFunc("POST /v1/repos/{repo}/runs", o(s.postRun))
	mux.HandleFunc("GET /v1/pipelines", o(s.listPipelines))
	mux.HandleFunc("GET /v1/pipelines/{id}", o(s.getPipeline))
	mux.HandleFunc("GET /v1/pipelines/{id}/github-actions", o(s.githubActions))
	mux.HandleFunc("GET /v1/pipelines/{id}/github-actions/{mirror}/{run}/{attempt}/jobs", o(s.githubActionJobs))
	mux.HandleFunc("POST /v1/pipelines/{id}/rerun", o(s.rerunPipeline))
	mux.HandleFunc("POST /v1/pipelines/{id}/cancel", o(s.cancelPipeline))
	mux.HandleFunc("POST /v1/pipelines/{id}/finish", o(s.finishLocalPipeline))
	mux.HandleFunc("GET /v1/runs", o(s.listRuns))
	mux.HandleFunc("GET /v1/runs/{id}", o(s.getRun))
	mux.HandleFunc("GET /v1/runs/{id}/log", o(s.getLog))
	mux.HandleFunc("POST /v1/runs/{id}/cancel", o(s.cancelRun))
	mux.HandleFunc("POST /v1/runs/{id}/log", o(s.appendLog))
	mux.HandleFunc("PUT /v1/blobs/{sha}", o(s.putBlob))
	mux.HandleFunc("GET /v1/blobs/{sha}", o(s.getBlob))
	mux.HandleFunc("GET /v1/runners", o(s.runners))
	mux.HandleFunc("GET /v1/stats", o(s.stats))
	mux.HandleFunc("GET /v1/config", o(s.config))
	mux.HandleFunc("DELETE /v1/devices/{id}", o(s.revokeDevice))
	mux.HandleFunc("POST /v1/gc", o(s.runGC))
}

// Me describes the server to a paired client.
type Me struct {
	Server    string   `json:"server"`
	Version   string   `json:"version"`
	PublicURL string   `json:"publicUrl"`
	DeviceID  string   `json:"deviceId"`
	Device    string   `json:"device"`
	Platforms []string `json:"platforms"`
}

func (s *Server) me(w http.ResponseWriter, _ *http.Request, dev *pairing.PairedDevice) {
	writeJSON(w, http.StatusOK, Me{Server: s.opts.ServerName, Version: Version, PublicURL: s.opts.PublicURL,
		DeviceID: dev.ID, Device: dev.Name, Platforms: s.ctl.Platforms()})
}

// RepoView is a repo row with its latest pipeline.
type RepoView struct {
	Name     string          `json:"name"`
	Remote   string          `json:"remote"`
	Mirrors  []store.Mirror  `json:"mirrors"`
	Latest   *store.Pipeline `json:"latest,omitempty"`
	ReadOnly bool            `json:"readOnly,omitempty"`
}

func (s *Server) listRepos(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	st := s.ctl.Store()
	names, err := st.Repos(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "list failed")
		return
	}
	out := []RepoView{}
	for _, n := range names {
		v := RepoView{Name: n, Remote: strings.TrimRight(s.opts.PublicURL, "/") + "/git/" + n + ".git", ReadOnly: n == controller.TapRepo}
		v.Mirrors, _ = st.Mirrors(r.Context(), n)
		if ps, err := st.ListPipelines(r.Context(), n, "", 1); err == nil && len(ps) == 1 {
			v.Latest = &ps[0]
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": out})
}

func (s *Server) createRepo(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	var in struct{ Name string }
	if decode(r, 4096, &in) != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if err := s.ctl.CreateRepo(r.Context(), in.Name); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": in.Name, "remote": strings.TrimRight(s.opts.PublicURL, "/") + "/git/" + in.Name + ".git"})
}

// RefView is a branch or tag with the pipeline of its tip, if any.
type RefView struct {
	Ref      string          `json:"ref"`
	Commit   string          `json:"commit"`
	Pipeline *store.Pipeline `json:"pipeline,omitempty"`
}

func (s *Server) listRefs(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	repo := r.PathValue("repo")
	if !s.repoOK(w, r, repo) {
		return
	}
	refs, err := (gitx.Git{Dir: s.ctl.RepoDir(repo)}).Refs(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "refs failed")
		return
	}
	pipes, _ := s.ctl.Store().ListPipelines(r.Context(), repo, "", 200)
	out := []RefView{}
	for ref, sha := range refs {
		v := RefView{Ref: ref, Commit: sha}
		for i := range pipes {
			if pipes[i].Ref == ref && pipes[i].Commit == sha {
				v.Pipeline = &pipes[i]
				break
			}
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	writeJSON(w, http.StatusOK, map[string]any{"refs": out})
}

// JobView describes a recipe job and where it can run.
type JobView struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Platform   string     `json:"platform"`
	Image      string     `json:"image,omitempty"`
	Steps      []string   `json:"steps"`
	Needs      []string   `json:"needs,omitempty"`
	Artifacts  []string   `json:"artifacts,omitempty"`
	Reports    []string   `json:"reports,omitempty"`
	Secrets    []string   `json:"secrets,omitempty"`
	Triggers   string     `json:"triggers"`
	RunnableBy []string   `json:"runnableBy"`
	Attested   *store.Run `json:"attested,omitempty"`
}

func triggerText(t *recipe.Trigger) string {
	if t == nil {
		return "todo branch e tag"
	}
	var parts []string
	if len(t.Branches) > 0 {
		parts = append(parts, "branches: "+strings.Join(t.Branches, ", "))
	}
	if len(t.Tags) > 0 {
		parts = append(parts, "tags: "+strings.Join(t.Tags, ", "))
	}
	return strings.Join(parts, " · ")
}

func (s *Server) getRecipe(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	repo := r.PathValue("repo")
	if !s.repoOK(w, r, repo) {
		return
	}
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = "refs/heads/main"
	}
	if !gitx.ValidRef(ref) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid ref")
		return
	}
	commit, tree, rc, err := s.ctl.RecipeAt(r.Context(), repo, ref)
	out := map[string]any{"ref": ref, "commit": commit, "tree": tree, "jobs": []JobView{}}
	if err != nil {
		out["error"] = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	runners := s.runnerList(r)
	can := func(plat string) []string {
		res := []string{}
		for _, rn := range runners {
			if contains(rn.Platforms, plat) {
				res = append(res, rn.Name)
			}
		}
		return res
	}
	jobs := []JobView{}
	for _, n := range rc.JobNames() {
		j := rc.Jobs[n]
		v := JobView{Name: n, Kind: store.KindBuild, Platform: recipe.PlatformOf(j.Platform), Image: j.Image,
			Steps: recipe.StepNames(j.Run, j.Steps), Artifacts: j.Artifacts, Reports: j.Reports, Triggers: triggerText(j.On)}
		v.RunnableBy = can(v.Platform)
		if att, err := s.ctl.Attestation(r.Context(), repo, store.KindBuild, n, tree); err == nil {
			v.Attested = &att
		}
		jobs = append(jobs, v)
	}
	for _, n := range rc.DeployNames() {
		d := rc.Deploy[n]
		v := JobView{Name: n, Kind: store.KindDeploy, Platform: recipe.PlatformOf(d.Platform), Image: d.Image,
			Steps: recipe.StepNames(d.Run, d.Steps), Needs: d.Needs, Secrets: d.Secrets, Triggers: triggerText(d.On)}
		v.RunnableBy = can(v.Platform)
		if att, err := s.ctl.Attestation(r.Context(), repo, store.KindDeploy, n, tree); err == nil {
			v.Attested = &att
		}
		jobs = append(jobs, v)
	}
	out["jobs"] = jobs
	formulas := []map[string]any{}
	for _, f := range rc.Homebrew {
		plats := []string{}
		for p := range f.Assets {
			plats = append(plats, p)
		}
		sort.Strings(plats)
		formulas = append(formulas, map[string]any{"name": f.Name, "platforms": plats, "triggers": triggerText(f.On)})
	}
	out["homebrew"] = formulas
	writeJSON(w, http.StatusOK, out)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	repo := r.PathValue("repo")
	if !s.repoOK(w, r, repo) {
		return
	}
	var in struct {
		Ref   string
		Force bool
	}
	if decode(r, 4096, &in) != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	sha, id, err := s.ctl.Dispatch(r.Context(), repo, in.Ref, dev.Name, in.Force)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"ref": in.Ref, "commit": sha, "pipelineId": id})
}

func (s *Server) putMirror(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	var m store.Mirror
	if decode(r, 8192, &m) != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	m.Repo, m.Name = r.PathValue("repo"), r.PathValue("name")
	if !s.repoOK(w, r, m.Repo) || m.Repo == controller.TapRepo {
		return
	}
	if err := controller.ValidateMirror(m); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.ctl.Store().PutMirror(r.Context(), m); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "save failed")
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) deleteMirror(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	if err := s.ctl.Store().DeleteMirror(r.Context(), r.PathValue("repo"), r.PathValue("name")); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "delete failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) getAttestation(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	repo, kind, name, tree := r.PathValue("repo"), r.PathValue("kind"), r.PathValue("name"), r.PathValue("tree")
	if !s.repoOK(w, r, repo) {
		return
	}
	if (kind != store.KindBuild && kind != store.KindDeploy) || !nameRe.MatchString(name) || !gitx.ValidSHA(tree) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid key")
		return
	}
	run, err := s.ctl.Attestation(r.Context(), repo, kind, name, tree)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found", "no successful run for this tree")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "lookup failed")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// LocalPipeline opens a pipeline for runs executed on a device.
type LocalPipeline struct {
	Ref     string `json:"ref"`
	Commit  string `json:"commit"`
	Tree    string `json:"tree"`
	Message string `json:"message"`
	Author  string `json:"author"`
}

func (s *Server) startLocalPipeline(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	repo := r.PathValue("repo")
	if !s.repoOK(w, r, repo) {
		return
	}
	var in LocalPipeline
	if decode(r, 16<<10, &in) != nil || !gitx.ValidSHA(in.Commit) || !gitx.ValidSHA(in.Tree) || (in.Ref != "" && !gitx.ValidRef(in.Ref)) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid pipeline")
		return
	}
	p := store.Pipeline{Repo: repo, Ref: in.Ref, Commit: in.Commit, Tree: in.Tree, Actor: dev.Name,
		Message: clip(in.Message, 300), Author: clip(in.Author, 120)}
	if err := s.ctl.StartLocalPipeline(r.Context(), &p); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "create failed")
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Server) finishLocalPipeline(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	p, err := s.ctl.FinishLocalPipeline(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// RunReport is what `esteira run` sends after executing a job or deploy elsewhere.
//
// A device first reports a job as running (Status "running", no ID) and then sends
// the final report with the ID the server returned. A single final report without
// ID is accepted too (older clients, or when the start report failed).
type RunReport struct {
	ID          string          `json:"id,omitempty"`
	PipelineID  string          `json:"pipelineId"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Tree        string          `json:"tree"`
	Commit      string          `json:"commit"`
	Ref         string          `json:"ref"`
	Platform    string          `json:"platform"`
	Status      string          `json:"status"`
	ArtifactSHA string          `json:"artifactSha256"`
	Detail      string          `json:"detail"`
	StartedAt   string          `json:"startedAt"`
	FinishedAt  string          `json:"finishedAt"`
	StepNames   []string        `json:"stepNames"`
	Report      json.RawMessage `json:"report,omitempty"`
	Log         string          `json:"log"`
}

func (s *Server) postRun(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	repo := r.PathValue("repo")
	if !s.repoOK(w, r, repo) {
		return
	}
	var in RunReport
	if err := decode(r, maxLogUpload+256<<10, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	switch {
	case in.Kind != store.KindBuild && in.Kind != store.KindDeploy,
		!nameRe.MatchString(in.Name), !gitx.ValidSHA(in.Tree), !gitx.ValidSHA(in.Commit),
		in.Ref != "" && !gitx.ValidRef(in.Ref), !platRe.MatchString(in.Platform),
		in.Status != store.StatusSuccess && in.Status != store.StatusFailed && in.Status != store.StatusCanceled && in.Status != store.StatusRunning,
		in.Status == store.StatusRunning && (in.ID != "" || in.ArtifactSHA != ""),
		in.ID != "" && !runIDRe.MatchString(in.ID),
		in.ArtifactSHA != "" && !sha256Re.MatchString(in.ArtifactSHA),
		len(in.StepNames) > 100, len(in.Report) > 256<<10:
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid run report")
		return
	}
	if len(in.Report) > 0 {
		var sum report.Summary
		if json.Unmarshal(in.Report, &sum) != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", "invalid test report")
			return
		}
		in.Report, _ = json.Marshal(sum)
	}
	for i, n := range in.StepNames {
		in.StepNames[i] = clip(n, 80)
	}
	run := store.Run{
		PipelineID: in.PipelineID, Repo: repo, Kind: in.Kind, Name: in.Name, Tree: in.Tree, Commit: in.Commit, Ref: in.Ref,
		Platform: in.Platform, Status: in.Status, Runner: controller.DeviceRunnerPrefix + dev.Name, ArtifactSHA: in.ArtifactSHA,
		Detail: clip(in.Detail, 2000), StartedAt: in.StartedAt, FinishedAt: in.FinishedAt, StepNames: in.StepNames, Report: in.Report,
	}
	record := s.ctl.RecordExternal
	if in.ID != "" {
		run.ID = in.ID
		record = s.ctl.CompleteExternal
	}
	if err := record(r.Context(), &run); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if in.Log != "" {
		_ = os.WriteFile(s.ctl.LogPath(run.ID), []byte(in.Log), 0o600)
	}
	s.log.Info("external run recorded", "repo", repo, "kind", in.Kind, "name", in.Name, "tree", in.Tree, "status", in.Status, "device", dev.ID)
	writeJSON(w, http.StatusCreated, run)
}

// PipelineSummary is a pipeline row for lists.
type PipelineSummary struct {
	store.Pipeline
	Jobs       int   `json:"jobs"`
	Succeeded  int   `json:"succeeded"`
	FailedJobs int   `json:"failedJobs"`
	Reused     int   `json:"reused"`
	Active     int   `json:"active"`
	Skipped    int   `json:"skipped"`
	DurationMs int64 `json:"durationMs"`
}

func summarize(p store.Pipeline, runs []store.Run) PipelineSummary {
	sum := PipelineSummary{Pipeline: p}
	for _, r := range runs {
		sum.Jobs++
		switch {
		case r.ReusedFrom != "":
			sum.Reused++
		case r.Status == store.StatusSuccess:
			sum.Succeeded++
		case r.Status == store.StatusFailed:
			sum.FailedJobs++
		case r.Status == store.StatusSkipped:
			sum.Skipped++
		case !store.Done(r.Status):
			sum.Active++
		}
	}
	start, err1 := time.Parse(time.RFC3339, p.CreatedAt)
	end, err2 := time.Parse(time.RFC3339, p.FinishedAt)
	if err1 == nil {
		if err2 != nil {
			end = time.Now()
		}
		sum.DurationMs = end.Sub(start).Milliseconds()
	}
	return sum
}

func (s *Server) listPipelines(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	q := r.URL.Query()
	repo, status := q.Get("repo"), q.Get("status")
	if repo != "" && !gitx.ValidRepoName(repo) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid repo")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	st := s.ctl.Store()
	ps, err := st.ListPipelines(r.Context(), repo, status, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "list failed")
		return
	}
	out := []PipelineSummary{}
	for _, p := range ps {
		runs, _ := st.RunsByPipeline(r.Context(), p.ID)
		out = append(out, summarize(p, runs))
	}
	writeJSON(w, http.StatusOK, map[string]any{"pipelines": out})
}

// RunView is a run with its steps parsed from the log.
type RunView struct {
	store.Run
	DurationMs   int64         `json:"durationMs"`
	Steps        []report.Step `json:"steps"`
	LogAvailable bool          `json:"logAvailable"`
	// CurrentGroup is the innermost running group of the running step.
	CurrentGroup string `json:"currentGroup,omitempty"`
	// DeviceRun links a job this server skipped (no runner for its platform) to the
	// newest run of the same job and tree on a device (`esteira run`).
	DeviceRun *DeviceRunRef `json:"deviceRun,omitempty"`
}

// DeviceRunRef points at a run executed on a device.
type DeviceRunRef struct {
	PipelineID string `json:"pipelineId"`
	RunID      string `json:"runId"`
	Status     string `json:"status"`
	Runner     string `json:"runner"`
}

func (s *Server) runView(r store.Run) RunView {
	v := RunView{Run: r, DurationMs: controller.Duration(r).Milliseconds(), Steps: []report.Step{}}
	if r.ReusedFrom != "" {
		// Reused runs show the steps of the original execution.
		if orig, err := s.ctl.Store().GetRun(context.Background(), r.ReusedFrom); err == nil {
			r = orig
		}
	}
	if f, err := os.Open(s.ctl.LogPath(r.ID)); err == nil {
		if info, err := f.Stat(); err == nil {
			v.LogAvailable = info.Size() > 0
		}
		v.Steps = report.Steps(f, r.StepNames)
		f.Close()
	} else {
		v.Steps = report.Steps(strings.NewReader(""), r.StepNames)
	}
	if store.Done(v.Status) {
		report.MarkInterrupted(v.Steps)
	} else {
		v.CurrentGroup = report.CurrentGroup(v.Steps)
	}
	if v.Status == store.StatusSkipped && v.ReusedFrom == "" && !strings.HasPrefix(v.Runner, controller.DeviceRunnerPrefix) {
		if d, err := s.ctl.Store().LatestDeviceRun(context.Background(), v.Repo, v.Kind, v.Name, v.Tree); err == nil {
			v.DeviceRun = &DeviceRunRef{PipelineID: d.PipelineID, RunID: d.ID, Status: d.Status, Runner: d.Runner}
		}
	}
	return v
}

func (s *Server) getPipeline(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	st := s.ctl.Store()
	p, err := st.GetPipeline(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "unknown pipeline")
		return
	}
	runs, _ := st.RunsByPipeline(r.Context(), p.ID)
	views := []RunView{}
	for _, run := range runs {
		views = append(views, s.runView(run))
	}
	writeJSON(w, http.StatusOK, map[string]any{"pipeline": summarize(p, runs), "runs": views})
}

func (s *Server) rerunPipeline(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	var in struct{ Force bool }
	_ = decode(r, 1024, &in)
	id, err := s.ctl.Rerun(r.Context(), r.PathValue("id"), dev.Name, in.Force)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found", "unknown pipeline")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "pipelineId": id})
}

func (s *Server) cancelPipeline(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	res, err := s.ctl.CancelPipeline(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found", "unknown pipeline")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "cancel failed")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	ok, err := s.ctl.CancelRunByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found", "unknown run")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "cancel failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"canceled": ok})
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	repo := r.URL.Query().Get("repo")
	if repo != "" && !gitx.ValidRepoName(repo) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid repo")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.ctl.Store().ListRuns(r.Context(), repo, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	run, err := s.ctl.Store().GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "unknown run")
		return
	}
	writeJSON(w, http.StatusOK, s.runView(run))
}

// appendLog adds a chunk to the log of a device run while it runs, so steps,
// groups and the live log work as for server runs. offset must equal the current
// log size (409 with the size otherwise), which makes retries safe.
func (s *Server) appendLog(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	run, err := s.ctl.Store().GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "unknown run")
		return
	}
	if run.Runner != controller.DeviceRunnerPrefix+dev.Name || run.Status != store.StatusRunning {
		writeErr(w, http.StatusConflict, "conflict", "only a running run of this device takes log chunks")
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "offset required")
		return
	}
	chunk, err := io.ReadAll(io.LimitReader(r.Body, maxLogChunk+1))
	if err != nil || len(chunk) > maxLogChunk {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "log chunk too large")
		return
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
	path := s.ctl.LogPath(run.ID)
	var size int64
	if fi, err := os.Stat(path); err == nil {
		size = fi.Size()
	}
	if offset != size {
		writeJSON(w, http.StatusConflict, map[string]int64{"size": size})
		return
	}
	if size+int64(len(chunk)) > maxLogUpload {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "log limit reached")
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "log write failed")
		return
	}
	n, err := f.Write(chunk)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "log write failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"size": size + int64(n)})
}

// getLog returns log bytes [offset, offset+limit). Reused runs serve the original log.
func (s *Server) getLog(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	run, err := s.ctl.Store().GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "unknown run")
		return
	}
	status := run.Status
	if run.ReusedFrom != "" {
		if orig, err := s.ctl.Store().GetRun(r.Context(), run.ReusedFrom); err == nil {
			run = orig
		}
	}
	q := r.URL.Query()
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 64)
	limit, _ := strconv.ParseInt(q.Get("limit"), 10, 64)
	if limit <= 0 || limit > 4<<20 {
		limit = 1 << 20
	}
	w.Header().Set("X-Esteira-Status", status)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	f, err := os.Open(s.ctl.LogPath(run.ID))
	if err != nil {
		w.Header().Set("X-Esteira-Offset", "0")
		w.WriteHeader(http.StatusOK)
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil {
		w.Header().Set("X-Esteira-Size", strconv.FormatInt(fi.Size(), 10))
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			offset = 0
		}
	}
	data, _ := io.ReadAll(io.LimitReader(f, limit))
	w.Header().Set("X-Esteira-Offset", strconv.FormatInt(offset+int64(len(data)), 10))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) putBlob(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	sha := r.PathValue("sha")
	if !sha256Re.MatchString(sha) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid sha256")
		return
	}
	if _, err := os.Stat(s.ctl.BlobPath(sha)); err == nil {
		writeJSON(w, http.StatusOK, map[string]string{"sha256": sha})
		return
	}
	if err := s.ctl.PutBlob(sha, http.MaxBytesReader(w, r.Body, MaxBlobBytes+1), MaxBlobBytes); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"sha256": sha})
}

func (s *Server) getBlob(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	sha := r.PathValue("sha")
	if !sha256Re.MatchString(sha) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid sha256")
		return
	}
	f, err := os.Open(s.ctl.BlobPath(sha))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "unknown blob")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="artifacts-`+sha[:12]+`.tar.gz"`)
	_, _ = io.Copy(w, f)
}

// RunnerView is one place that can execute jobs.
type RunnerView struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"` // server | device
	Platforms []string `json:"platforms"`
	Capacity  int      `json:"capacity,omitempty"`
	Busy      int      `json:"busy"`
	Waiting   int      `json:"waiting"`
	LastSeen  string   `json:"lastSeen,omitempty"`
	Online    bool     `json:"online"`
	DeviceID  string   `json:"deviceId,omitempty"`
}

func (s *Server) runnerList(r *http.Request) []RunnerView {
	busy, waiting, capacity := s.ctl.Load()
	cfg := s.ctl.Config()
	out := []RunnerView{{Name: cfg.RunnerName, Kind: "server", Platforms: s.ctl.Platforms(), Capacity: capacity,
		Busy: busy, Waiting: waiting, Online: true, LastSeen: time.Now().UTC().Format(time.RFC3339)}}
	plats, last, _ := s.ctl.Store().DevicesActivity(r.Context())
	for _, d := range s.pairing.Devices() {
		label := "device:" + d.Name
		p := plats[label]
		if p == nil {
			p = []string{}
		}
		sort.Strings(p)
		seen := d.LastSeenAt
		if last[label] > seen {
			seen = last[label]
		}
		out = append(out, RunnerView{Name: d.Name, Kind: "device", Platforms: p, LastSeen: seen, DeviceID: d.ID,
			Online: recent(seen, 10*time.Minute)})
	}
	return out
}

func recent(ts string, d time.Duration) bool {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t, err = time.Parse("2006-01-02T15:04:05.000Z", ts)
	}
	return err == nil && time.Since(t) < d
}

func (s *Server) runners(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	writeJSON(w, http.StatusOK, map[string]any{"runners": s.runnerList(r)})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	repo := r.URL.Query().Get("repo")
	if repo != "" && !gitx.ValidRepoName(repo) {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid repo")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	st, err := s.ctl.ComputeStats(r.Context(), repo, days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "stats failed")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ConfigView is the settings panel: everything except secret values.
type ConfigView struct {
	Server     Me                     `json:"server"`
	Repos      []RepoView             `json:"repos"`
	Secrets    map[string][]string    `json:"secrets"` // scope -> names
	Devices    []pairing.PairedDevice `json:"devices"`
	Tap        map[string]any         `json:"tap"`
	KnownHosts bool                   `json:"knownHosts"`
	Limits     map[string]any         `json:"limits"`
	GC         GCView                 `json:"gc"`
}

// GCView is the retention policy and the last garbage collection.
type GCView struct {
	KeepArtifacts int                  `json:"keepArtifacts"`
	KeepDays      int                  `json:"keepDays"`
	KeepLogDays   int                  `json:"keepLogDays"`
	Last          *controller.GCResult `json:"last,omitempty"`
}

func (s *Server) gcView() GCView {
	g := s.ctl.Config().GC
	return GCView{KeepArtifacts: g.KeepArtifacts, KeepDays: g.KeepDays, KeepLogDays: g.KeepLogDays, Last: s.ctl.LastGC()}
}

func (s *Server) runGC(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	res := s.ctl.GC(r.Context())
	s.log.Info("gc requested", "device", dev.ID, "bytesFreed", res.BytesFreed)
	writeJSON(w, http.StatusOK, s.gcView())
}

func (s *Server) config(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	st := s.ctl.Store()
	names, _ := st.Repos(r.Context())
	cfg := s.ctl.Config()
	out := ConfigView{
		Server:  Me{Server: s.opts.ServerName, Version: Version, PublicURL: s.opts.PublicURL, DeviceID: dev.ID, Device: dev.Name, Platforms: s.ctl.Platforms()},
		Repos:   []RepoView{},
		Secrets: map[string][]string{"_global": s.ctl.SecretNames("_global")},
		Devices: s.pairing.Devices(),
		Limits: map[string]any{"maxParallel": cfg.MaxParallel, "cpus": cfg.Limits.CPUs, "memory": cfg.Limits.Memory,
			"pids": cfg.Limits.Pids, "runner": cfg.RunnerName},
		GC: s.gcView(),
	}
	for _, n := range names {
		v := RepoView{Name: n, Remote: strings.TrimRight(s.opts.PublicURL, "/") + "/git/" + n + ".git", ReadOnly: n == controller.TapRepo}
		v.Mirrors, _ = st.Mirrors(r.Context(), n)
		out.Repos = append(out.Repos, v)
		out.Secrets[n] = s.ctl.SecretNames(n)
	}
	_, err := os.Stat(s.ctl.KnownHosts())
	out.KnownHosts = err == nil
	tapURL := strings.TrimRight(s.opts.PublicURL, "/") + "/git/" + controller.TapRepo + ".git"
	out.Tap = map[string]any{"url": tapURL, "command": "brew tap selfstream/esteira " + tapURL, "tailnetUsers": s.opts.TapTailnetUsers}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request, dev *pairing.PairedDevice) {
	id := r.PathValue("id")
	if id == dev.ID {
		writeErr(w, http.StatusBadRequest, "bad_request", "para revogar este aparelho, use outro aparelho ou o admin no servidor")
		return
	}
	ok, err := s.pairing.Revoke(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "revoke failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": ok})
}
