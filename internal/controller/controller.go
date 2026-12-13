// Package controller runs pipelines for pushed refs: reuse or build each job, deploy,
// mirror the ref to the configured forges, report commit statuses and publish
// Homebrew formulas for green tags.
package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/recipe"
	"github.com/selfstream-hub/esteira/internal/report"
	"github.com/selfstream-hub/esteira/internal/runner"
	"github.com/selfstream-hub/esteira/internal/store"
)

// Pipeline triggers.
const (
	TriggerPush     = "push"
	TriggerRerun    = "rerun"
	TriggerDispatch = "dispatch"
	TriggerLocal    = "local"
)

// Config configures the controller.
type Config struct {
	DataDir     string
	MaxParallel int
	Limits      runner.Limits
	// PublicURL is the tailnet URL of this server, used for status and download links.
	PublicURL string
	// RunnerName identifies this executor in runs (e.g. "homelab").
	RunnerName  string
	MaxLogBytes int64
	GC          GCConfig
}

// RefUpdate is one ref change to process, from a push or a manual trigger.
type RefUpdate struct {
	Ref     string `json:"ref"`
	Old     string `json:"old"`
	New     string `json:"new"`
	Trigger string `json:"trigger,omitempty"`
	Actor   string `json:"actor,omitempty"`
	// Force rebuilds and redeploys even when the tree is already attested.
	Force bool `json:"force,omitempty"`
	// PipelineID is the queued pipeline created when a manual trigger was accepted;
	// empty for pushes, whose pipeline is created when the worker picks them up.
	PipelineID string `json:"pipelineId,omitempty"`
}

// Controller owns the pipeline state machine.
type Controller struct {
	cfg   Config
	st    *store.Store
	forge *forge.Client
	tap   *Tap
	log   *slog.Logger
	sem   chan struct{}

	mu      sync.Mutex
	queues  map[string]chan []RefUpdate
	keys    map[string]*sync.Mutex
	cancels map[string]context.CancelFunc
	waiting atomic.Int64
	wg      sync.WaitGroup
	ctx     context.Context

	gcMu   sync.Mutex
	lastGC *GCResult
}

// New creates the controller and its data directories.
func New(ctx context.Context, cfg Config, st *store.Store, fc *forge.Client, log *slog.Logger) (*Controller, error) {
	if cfg.MaxParallel <= 0 {
		cfg.MaxParallel = 2
	}
	if cfg.MaxLogBytes <= 0 {
		cfg.MaxLogBytes = 50 << 20
	}
	if cfg.RunnerName == "" {
		cfg.RunnerName = "server"
	}
	if cfg.GC.KeepArtifacts <= 0 {
		cfg.GC.KeepArtifacts = 3
	}
	if cfg.GC.KeepDays <= 0 {
		cfg.GC.KeepDays = 7
	}
	if cfg.GC.KeepLogDays <= 0 {
		cfg.GC.KeepLogDays = 30
	}
	for _, d := range []string{"repos", "runs", "blobs", "work", "releases", "secrets/_global", "ssh"} {
		if err := os.MkdirAll(filepath.Join(cfg.DataDir, d), 0o700); err != nil {
			return nil, err
		}
	}
	c := &Controller{
		cfg: cfg, st: st, forge: fc, log: log, ctx: ctx,
		sem:     make(chan struct{}, cfg.MaxParallel),
		queues:  map[string]chan []RefUpdate{},
		keys:    map[string]*sync.Mutex{},
		cancels: map[string]context.CancelFunc{},
	}
	c.tap = &Tap{ctl: c}
	return c, nil
}

// Store exposes the store to the API layer.
func (c *Controller) Store() *store.Store { return c.st }

// Config returns the controller configuration.
func (c *Controller) Config() Config { return c.cfg }

// RepoDir is the bare repository path.
func (c *Controller) RepoDir(repo string) string {
	return filepath.Join(c.cfg.DataDir, "repos", repo+".git")
}

// WorkDir holds per-run scratch space and spooled uploads.
func (c *Controller) WorkDir() string { return filepath.Join(c.cfg.DataDir, "work") }

// LogPath is where a run's output lives.
func (c *Controller) LogPath(id string) string {
	return filepath.Join(c.cfg.DataDir, "runs", id+".log")
}

// BlobPath is where an artifact archive lives.
func (c *Controller) BlobPath(sha string) string {
	return filepath.Join(c.cfg.DataDir, "blobs", sha+".tar.gz")
}

// ReleasePath is where a published release file lives (Homebrew downloads).
func (c *Controller) ReleasePath(sha, name string) string {
	return filepath.Join(c.cfg.DataDir, "releases", sha, name)
}

// SecretScopeDir is the directory holding one scope's secrets (a repo or "_global").
func (c *Controller) SecretScopeDir(scope string) string {
	return filepath.Join(c.cfg.DataDir, "secrets", scope)
}

// SecretsDirs returns the lookup order for a repo's secrets.
func (c *Controller) SecretsDirs(repo string) []string {
	return []string{c.SecretScopeDir(repo), c.SecretScopeDir("_global")}
}

// SecretNames lists the names (never values) of a scope's secrets.
func (c *Controller) SecretNames(scope string) []string {
	entries, _ := os.ReadDir(c.SecretScopeDir(scope))
	out := []string{}
	for _, e := range entries {
		if e.Type().IsRegular() && !strings.HasSuffix(e.Name(), ".tmp") {
			out = append(out, e.Name())
		}
	}
	return out
}

// KnownHosts is the pinned SSH known_hosts used for mirror pushes.
func (c *Controller) KnownHosts() string { return filepath.Join(c.cfg.DataDir, "ssh", "known_hosts") }

// CreateRepo registers a repo and creates its bare repository.
func (c *Controller) CreateRepo(ctx context.Context, name string) error {
	if !gitx.ValidRepoName(name) || name == TapRepo {
		return errors.New("invalid repo name")
	}
	if err := gitx.InitBare(ctx, c.RepoDir(name)); err != nil {
		return err
	}
	return c.st.AddRepo(ctx, name)
}

// Enqueue schedules ref updates. Updates of the same repo run in order. It reports
// false when the repo queue is full and the updates were dropped.
func (c *Controller) Enqueue(repo string, updates []RefUpdate) bool {
	if len(updates) == 0 {
		return true
	}
	c.mu.Lock()
	q, ok := c.queues[repo]
	if !ok {
		q = make(chan []RefUpdate, 64)
		c.queues[repo] = q
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			for {
				select {
				case <-c.ctx.Done():
					return
				case u := <-q:
					for _, up := range u {
						c.pipeline(repo, up)
					}
				}
			}
		}()
	}
	c.mu.Unlock()
	select {
	case q <- updates:
		return true
	default:
		c.log.Error("queue full, dropping push", "repo", repo)
		return false
	}
}

// newPipeline creates the pipeline row of a ref update with the given status.
func (c *Controller) newPipeline(ctx context.Context, repo string, up RefUpdate, status string) (store.Pipeline, error) {
	git := gitx.Git{Dir: c.RepoDir(repo)}
	commit, err := git.Commit(ctx, up.New)
	if err != nil {
		return store.Pipeline{}, fmt.Errorf("resolve commit: %w", err)
	}
	tree, err := git.Tree(ctx, commit)
	if err != nil {
		return store.Pipeline{}, fmt.Errorf("resolve tree: %w", err)
	}
	msg, author := "", ""
	if out, err := git.Output(ctx, "log", "-1", "--format=%s%x00%an", commit); err == nil {
		msg, author, _ = strings.Cut(out, "\x00")
	}
	trigger := up.Trigger
	if trigger == "" {
		trigger = TriggerPush
	}
	p := store.Pipeline{Repo: repo, Ref: up.Ref, Commit: commit, Tree: tree, Before: up.Old, Trigger: trigger,
		Actor: up.Actor, Message: msg, Author: author, Status: status}
	return p, c.st.InsertPipeline(ctx, &p)
}

// enqueueManual creates the pipeline of a manual trigger as queued, so the caller
// gets its id right away, and hands it to the repo worker.
func (c *Controller) enqueueManual(ctx context.Context, repo string, up RefUpdate) (string, error) {
	p, err := c.newPipeline(ctx, repo, up, store.StatusQueued)
	if err != nil {
		return "", err
	}
	up.PipelineID = p.ID
	if !c.Enqueue(repo, []RefUpdate{up}) {
		_ = c.st.FinishPipeline(context.Background(), p.ID, store.StatusFailed, nil)
		return "", errors.New("fila do repositório cheia: tente de novo em instantes")
	}
	return p.ID, nil
}

// Dispatch runs the pipeline of a ref's current commit (GitHub's workflow_dispatch).
// It returns the commit and the id of the queued pipeline.
func (c *Controller) Dispatch(ctx context.Context, repo, ref, actor string, force bool) (commit, pipelineID string, err error) {
	if !gitx.ValidRef(ref) {
		return "", "", errors.New("ref must be refs/heads/... or refs/tags/...")
	}
	sha, err := (gitx.Git{Dir: c.RepoDir(repo)}).Commit(ctx, ref)
	if err != nil {
		return "", "", fmt.Errorf("unknown ref %s", ref)
	}
	id, err := c.enqueueManual(ctx, repo, RefUpdate{Ref: ref, Old: gitx.ZeroSHA, New: sha, Trigger: TriggerDispatch, Actor: actor, Force: force})
	return sha, id, err
}

// Rerun re-runs a pipeline's commit and returns the id of the new, queued pipeline.
// With force, attested jobs are rebuilt too.
func (c *Controller) Rerun(ctx context.Context, id, actor string, force bool) (string, error) {
	p, err := c.st.GetPipeline(ctx, id)
	if err != nil {
		return "", err
	}
	if p.Trigger == TriggerLocal {
		return "", errors.New("local pipelines run on the device: use `esteira run --force` there")
	}
	return c.enqueueManual(ctx, p.Repo, RefUpdate{Ref: p.Ref, Old: gitx.ZeroSHA, New: p.Commit, Trigger: TriggerRerun, Actor: actor, Force: force})
}

// CancelRun stops a queued or running run on this server.
func (c *Controller) CancelRun(id string) bool {
	c.mu.Lock()
	cancel, ok := c.cancels[id]
	c.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// CancelRunByID stops a run: on this server through its context, on a device by
// asking `esteira run` (through the run's local pipeline) to stop it.
func (c *Controller) CancelRunByID(ctx context.Context, id string) (bool, error) {
	if c.CancelRun(id) {
		return true, nil
	}
	r, err := c.st.GetRun(ctx, id)
	if err != nil {
		return false, err
	}
	if store.Done(r.Status) || !strings.HasPrefix(r.Runner, DeviceRunnerPrefix) || r.PipelineID == "" {
		return false, nil
	}
	return c.st.RequestCancel(ctx, r.PipelineID)
}

// CancelResult says what a pipeline cancel did.
type CancelResult struct {
	// Canceled counts the runs stopped on this server or asked to stop on a device.
	Canceled int `json:"canceled"`
	// Status is the pipeline status after the request.
	Status string `json:"status"`
	// CancelRequested is set when a device was asked to stop (local pipelines).
	CancelRequested bool `json:"cancelRequested,omitempty"`
}

// CancelPipeline stops every active run of a pipeline. A pipeline still waiting in
// the queue is finished as canceled; a pipeline running on a device is flagged and
// `esteira run` stops its job when it polls.
func (c *Controller) CancelPipeline(ctx context.Context, id string) (CancelResult, error) {
	p, err := c.st.GetPipeline(ctx, id)
	if err != nil {
		return CancelResult{}, err
	}
	res := CancelResult{Status: p.Status}
	if store.Done(p.Status) {
		return res, nil
	}
	runs, err := c.st.RunsByPipeline(ctx, id)
	if err != nil {
		return res, err
	}
	if p.Trigger == TriggerLocal {
		ok, err := c.st.RequestCancel(ctx, id)
		if err != nil {
			return res, err
		}
		res.CancelRequested = ok || p.CancelRequested
		for _, r := range runs {
			if !store.Done(r.Status) {
				res.Canceled++
			}
		}
		return res, nil
	}
	if p.Status == store.StatusQueued {
		if ok, err := c.st.CancelQueuedPipeline(ctx, id); err != nil {
			return res, err
		} else if ok {
			res.Status = store.StatusCanceled
			return res, nil
		}
	}
	for _, r := range runs {
		if !store.Done(r.Status) && c.CancelRun(r.ID) {
			res.Canceled++
		}
	}
	return res, nil
}

// Load reports the executor occupancy.
func (c *Controller) Load() (busy, waiting, capacity int) {
	return len(c.sem), int(c.waiting.Load()), cap(c.sem)
}

// Wait blocks until queue workers exit (after ctx is canceled).
func (c *Controller) Wait() { c.wg.Wait() }

func (c *Controller) keyLock(key string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.keys[key]
	if !ok {
		m = &sync.Mutex{}
		c.keys[key] = m
	}
	return m
}

// RecipeAt reads and parses the recipe of a ref.
func (c *Controller) RecipeAt(ctx context.Context, repo, ref string) (commit, tree string, rc *recipe.Recipe, err error) {
	g := gitx.Git{Dir: c.RepoDir(repo)}
	if commit, err = g.Commit(ctx, ref); err != nil {
		return "", "", nil, fmt.Errorf("unknown ref %s", ref)
	}
	if tree, err = g.Tree(ctx, commit); err != nil {
		return "", "", nil, err
	}
	data, err := g.ReadFile(ctx, commit, recipe.FileName)
	if err != nil {
		return commit, tree, nil, err
	}
	if data == nil {
		return commit, tree, nil, fmt.Errorf("no %s at %s", recipe.FileName, ref)
	}
	rc, err = recipe.Parse(data)
	return commit, tree, rc, err
}

type jobResult struct {
	job string
	run store.Run
}

func (c *Controller) pipeline(repo string, up RefUpdate) {
	ctx := c.ctx
	log := c.log.With("repo", repo, "ref", up.Ref)
	git := gitx.Git{Dir: c.RepoDir(repo)}
	mirrors, err := c.st.Mirrors(ctx, repo)
	if err != nil {
		log.Error("mirrors", "err", err)
		return
	}
	if up.New == gitx.ZeroSHA {
		c.mirrorPush(ctx, log, repo, mirrors, ":"+up.Ref)
		return
	}
	var p store.Pipeline
	if up.PipelineID != "" {
		// A manual trigger: its pipeline was created as queued when it was accepted.
		started, err := c.st.StartPipeline(ctx, up.PipelineID)
		if err != nil {
			log.Error("start pipeline", "pipeline", up.PipelineID, "err", err)
			return
		}
		if !started {
			log.Info("pipeline canceled before it started", "pipeline", up.PipelineID)
			return
		}
		if p, err = c.st.GetPipeline(ctx, up.PipelineID); err != nil {
			log.Error("load pipeline", "pipeline", up.PipelineID, "err", err)
			_ = c.st.FinishPipeline(context.Background(), up.PipelineID, store.StatusFailed, nil)
			return
		}
	} else if p, err = c.newPipeline(ctx, repo, up, store.StatusRunning); err != nil {
		log.Error("create pipeline", "err", err)
		return
	}
	commit, tree := p.Commit, p.Tree
	pc := pipeCtx{id: p.ID, repo: repo, ref: up.Ref, commit: commit, tree: tree, force: up.Force}

	var results []jobResult
	data, err := git.ReadFile(ctx, commit, recipe.FileName)
	if err != nil {
		log.Error("read recipe", "err", err)
	}
	var rc *recipe.Recipe
	if data != nil {
		if rc, err = recipe.Parse(data); err != nil {
			log.Error("invalid recipe", "err", err)
			r := pc.run(store.KindBuild, "recipe", "", c.cfg.RunnerName, store.StatusFailed)
			r.Detail = err.Error()
			r.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			_ = c.st.InsertRun(ctx, &r)
			results = append(results, jobResult{job: "recipe", run: r})
		}
	}
	byJob := map[string]store.Run{}
	if rc != nil {
		var wg sync.WaitGroup
		var rmu sync.Mutex
		for _, name := range rc.JobNames() {
			j := rc.Jobs[name]
			if !recipe.Matches(j.On, up.Ref) {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := c.ensureBuild(ctx, pc, name, j)
				rmu.Lock()
				results = append(results, jobResult{job: name, run: r})
				rmu.Unlock()
			}()
		}
		wg.Wait()
		for _, r := range results {
			byJob[r.job] = r.run
		}
	}
	builds := pipelineStatus(results)

	// The forge gets the commit (and the build statuses) before any deploy runs:
	// deploys such as `gh release create --target <sha>` need it there.
	// Never move a mirror back: a rerun of an old commit, or a push that a later
	// one superseded, must not rewind the forge's ref.
	var mres []store.MirrorResult
	tip, err := git.Commit(ctx, up.Ref)
	atTip := err == nil && tip == commit
	if atTip {
		mres = c.mirrorPush(ctx, log, repo, mirrors, "+"+up.Ref+":"+up.Ref)
		c.postStatuses(ctx, log, mirrors, commit, results)
	} else if len(mirrors) > 0 {
		for _, m := range mirrors {
			mres = append(mres, store.MirrorResult{Name: m.Name, Error: "skipped: ref moved past this commit"})
		}
	}

	if rc != nil && builds == store.StatusSuccess {
		var deploys []jobResult
		for _, name := range rc.DeployNames() {
			d := rc.Deploy[name]
			if !recipe.Matches(d.On, up.Ref) {
				continue
			}
			var needs []store.Run
			for _, n := range d.Needs {
				if r, ok := byJob[n]; ok && r.Status == store.StatusSuccess {
					needs = append(needs, r)
				}
			}
			if len(needs) != len(d.Needs) {
				log.Info("deploy skipped: a needed job did not run green", "deploy", name, "needs", d.Needs)
				continue
			}
			r := c.ensureDeploy(ctx, pc, name, d, needs)
			deploys = append(deploys, jobResult{job: "deploy-" + name, run: r})
		}
		if atTip {
			c.postStatuses(ctx, log, mirrors, commit, deploys)
		}
		results = append(results, deploys...)
	} else if rc != nil && len(rc.Deploy) > 0 {
		log.Info("deploys skipped: builds not green", "status", builds)
	}
	status := pipelineStatus(results)
	if rc != nil && status == store.StatusSuccess && strings.HasPrefix(up.Ref, "refs/tags/") {
		for _, f := range rc.Homebrew {
			if recipe.Matches(f.On, up.Ref) {
				if err := c.tap.Publish(ctx, repo, f, strings.TrimPrefix(up.Ref, "refs/tags/"), byJob); err != nil {
					log.Error("homebrew publish failed", "formula", f.Name, "err", err)
				} else {
					log.Info("homebrew formula published", "formula", f.Name, "ref", up.Ref)
				}
			}
		}
	}
	if err := c.st.FinishPipeline(context.Background(), p.ID, status, mres); err != nil {
		log.Error("finish pipeline", "err", err)
	}
}

// pipelineStatus folds run outcomes: failed wins over canceled, which wins over success.
func pipelineStatus(results []jobResult) string {
	status := store.StatusSuccess
	for _, r := range results {
		switch r.run.Status {
		case store.StatusFailed:
			status = store.StatusFailed
		case store.StatusCanceled:
			if status != store.StatusFailed {
				status = store.StatusCanceled
			}
		}
	}
	return status
}

type pipeCtx struct {
	id, repo, ref, commit, tree string
	force                       bool
}

func (pc pipeCtx) run(kind, name, platform, runner, status string) store.Run {
	return store.Run{PipelineID: pc.id, Repo: pc.repo, Kind: kind, Name: name, Tree: pc.tree, Commit: pc.commit,
		Ref: pc.ref, Platform: platform, Status: status, Runner: runner}
}

func (c *Controller) reuse(ctx context.Context, pc pipeCtx, kind, name, platform string, steps []string) (store.Run, bool) {
	if pc.force {
		return store.Run{}, false
	}
	att, err := c.Attestation(ctx, pc.repo, kind, name, pc.tree)
	if err != nil {
		return store.Run{}, false
	}
	r := pc.run(kind, name, platform, att.Runner, store.StatusSuccess)
	r.ReusedFrom, r.ArtifactSHA, r.Report, r.StepNames = att.ID, att.ArtifactSHA, att.Report, steps
	r.StartedAt, r.FinishedAt = att.StartedAt, att.FinishedAt
	r.Detail = "reaproveitado de " + att.ID + " (" + att.Runner + ")"
	_ = c.st.InsertRun(ctx, &r)
	return r, true
}

// Attestation returns the newest successful original run for the key that can still
// be reused: a build whose artifact archive was garbage-collected does not count,
// so the job is rebuilt instead of handing a deploy a missing archive.
func (c *Controller) Attestation(ctx context.Context, repo, kind, name, tree string) (store.Run, error) {
	runs, err := c.st.Attestations(ctx, repo, kind, name, tree, 20)
	if err != nil {
		return store.Run{}, err
	}
	for _, r := range runs {
		if r.ArtifactSHA == "" {
			return r, nil
		}
		if _, err := os.Stat(c.BlobPath(r.ArtifactSHA)); err == nil {
			return r, nil
		}
	}
	return store.Run{}, store.ErrNotFound
}

func (c *Controller) ensureBuild(ctx context.Context, pc pipeCtx, name string, j recipe.Job) store.Run {
	l := c.keyLock(pc.repo + "\x00build\x00" + name + "\x00" + pc.tree)
	l.Lock()
	defer l.Unlock()
	platform := recipe.PlatformOf(j.Platform)
	steps := recipe.StepNames(j.Run, j.Steps)
	if r, ok := c.reuse(ctx, pc, store.KindBuild, name, platform, steps); ok {
		return r
	}
	if !c.CanRun(platform) {
		r := pc.run(store.KindBuild, name, platform, "", store.StatusSkipped)
		r.StepNames = steps
		r.Detail = waitingDetail(platform, "esteira run")
		r.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = c.st.InsertRun(ctx, &r)
		return r
	}
	r := pc.run(store.KindBuild, name, platform, c.cfg.RunnerName, store.StatusQueued)
	r.StepNames = steps
	if err := c.st.InsertRun(ctx, &r); err != nil {
		c.log.Error("insert run", "err", err)
		return r
	}
	spec := runner.Spec{
		RunID: r.ID, Repo: pc.repo, Platform: platform, Image: j.Image, Script: recipe.Script(j.Run, j.Steps), Caches: j.Caches,
		Network: recipe.NetworkEnabled(j.Network), CPUs: j.CPUs, Memory: j.Memory,
		Timeout: recipe.Timeout(j.Timeout, time.Hour), Env: Env(pc.repo, name, pc.ref, pc.commit, pc.tree, r.ID),
	}
	r.Status, r.ArtifactSHA, r.Detail = c.execute(ctx, &r, spec, execOpts{artifacts: j.Artifacts, reports: j.Reports})
	return r
}

func (c *Controller) ensureDeploy(ctx context.Context, pc pipeCtx, name string, d recipe.Deploy, builds []store.Run) store.Run {
	l := c.keyLock(pc.repo + "\x00deploy\x00" + name + "\x00" + pc.tree)
	l.Lock()
	defer l.Unlock()
	platform := recipe.PlatformOf(d.Platform)
	steps := recipe.StepNames(d.Run, d.Steps)
	if r, ok := c.reuse(ctx, pc, store.KindDeploy, name, platform, steps); ok {
		return r
	}
	if !c.CanRun(platform) {
		r := pc.run(store.KindDeploy, name, platform, "", store.StatusSkipped)
		r.StepNames, r.Detail = steps, waitingDetail(platform, "esteira run --deploy")
		r.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = c.st.InsertRun(ctx, &r)
		return r
	}
	r := pc.run(store.KindDeploy, name, platform, c.cfg.RunnerName, store.StatusQueued)
	r.StepNames = steps
	if err := c.st.InsertRun(ctx, &r); err != nil {
		return r
	}
	env := Env(pc.repo, name, pc.ref, pc.commit, pc.tree, r.ID)
	ids, artifacts := make([]string, 0, len(builds)), make([]string, 0, len(builds))
	for _, b := range builds {
		ids = append(ids, b.ID)
		if b.ArtifactSHA != "" {
			artifacts = append(artifacts, b.ArtifactSHA)
		}
	}
	env["ESTEIRA_BUILD_RUN"] = strings.Join(ids, " ")
	spec := runner.Spec{
		RunID: r.ID, Repo: pc.repo, Platform: platform, Image: d.Image, Script: recipe.Script(d.Run, d.Steps),
		Network: recipe.NetworkEnabled(d.Network), Timeout: recipe.Timeout(d.Timeout, 30*time.Minute), Env: env,
	}
	r.Status, _, r.Detail = c.execute(ctx, &r, spec, execOpts{artifactsIn: artifacts, secrets: d.Secrets})
	return r
}

// waitingDetail explains a job this server cannot run: it waits for a device.
func waitingDetail(platform, cmd string) string {
	if strings.HasPrefix(platform, "darwin/") {
		return "aguardando o Mac: rode " + cmd
	}
	return "sem runner " + platform + " no servidor: rode `" + cmd + "` numa máquina " + platform
}

// Platforms lists what this server can execute: containers for its own Linux arch,
// or native runs when the server itself is a Mac.
func (c *Controller) Platforms() []string {
	return []string{recipe.HostPlatform()}
}

// CanRun reports whether this server executes the platform.
func (c *Controller) CanRun(platform string) bool {
	if strings.HasPrefix(platform, "darwin/") {
		return recipe.HostPlatform() == platform
	}
	return platform == "linux/"+strings.TrimPrefix(recipe.HostPlatform(), "darwin/") ||
		platform == recipe.HostPlatform()
}

// SecretsPathFor is where a deploy script finds its secrets: mounted at
// /run/secrets in containers, the staged directory for native runs.
func SecretsPathFor(platform, staged string) string {
	if strings.HasPrefix(platform, "darwin/") {
		return staged
	}
	return "/run/secrets"
}

// Env is the environment every job and deploy sees.
func Env(repo, name, ref, commit, tree, runID string) map[string]string {
	env := map[string]string{
		"CI": "true", "ESTEIRA": "1", "ESTEIRA_REPO": repo, "ESTEIRA_JOB": name, "ESTEIRA_REF": ref,
		"ESTEIRA_COMMIT": commit, "ESTEIRA_TREE": tree, "ESTEIRA_RUN_ID": runID,
	}
	if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		env["ESTEIRA_BRANCH"] = b
	}
	if t, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		env["ESTEIRA_TAG"] = t
	}
	return env
}

type execOpts struct {
	artifacts   []string // job outputs to archive
	reports     []string // JUnit globs
	artifactsIn []string // deploy input archives, extracted in order
	secrets     []string
}

func (c *Controller) register(id string, cancel context.CancelFunc) {
	c.mu.Lock()
	c.cancels[id] = cancel
	c.mu.Unlock()
}

func (c *Controller) unregister(id string) {
	c.mu.Lock()
	delete(c.cancels, id)
	c.mu.Unlock()
}

func (c *Controller) execute(parent context.Context, r *store.Run, spec runner.Spec, o execOpts) (status, artifactSHA, detail string) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	c.register(r.ID, cancel)
	defer c.unregister(r.ID)
	interrupted := func(err error) (string, string, string) {
		if parent.Err() == nil && ctx.Err() != nil {
			return c.finish(r, store.StatusCanceled, "", "cancelado")
		}
		return c.finish(r, store.StatusFailed, "", err.Error())
	}

	c.waiting.Add(1)
	select {
	case c.sem <- struct{}{}:
		c.waiting.Add(-1)
	case <-ctx.Done():
		c.waiting.Add(-1)
		return interrupted(ctx.Err())
	}
	defer func() { <-c.sem }()
	_ = c.st.StartRun(ctx, r.ID)
	f, err := os.OpenFile(c.LogPath(r.ID), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return c.finish(r, store.StatusFailed, "", err.Error())
	}
	defer f.Close()
	w := &runner.CappedWriter{W: f, Max: c.cfg.MaxLogBytes}
	work := filepath.Join(c.WorkDir(), r.ID)
	defer c.cleanup(work, spec.Image)
	src := filepath.Join(work, "src")
	if err := (gitx.Git{Dir: c.RepoDir(r.Repo)}).Export(ctx, r.Commit, src); err != nil {
		return c.finish(r, store.StatusFailed, "", "export: "+err.Error())
	}
	for _, sha := range o.artifactsIn {
		if err := c.extractBlob(sha, src); err != nil {
			return c.finish(r, store.StatusFailed, "", "artifacts: "+err.Error())
		}
	}
	if len(o.secrets) > 0 {
		sdir := filepath.Join(work, "secrets")
		if err := runner.StageSecrets(c.SecretsDirs(r.Repo), o.secrets, sdir); err != nil {
			fmt.Fprintf(w, "[esteira] %v\n", err)
			return c.finish(r, store.StatusFailed, "", err.Error())
		}
		spec.SecretsDir = sdir
		spec.Env["ESTEIRA_SECRETS_DIR"] = SecretsPathFor(spec.Platform, sdir)
	}
	spec.Workspace = src
	fmt.Fprintf(w, "[esteira] %s %s/%s tree %s on %s (%s)\n", r.Kind, r.Repo, r.Name, r.Tree, c.cfg.RunnerName, spec.Platform)
	start := time.Now()
	runErr := runner.Exec(ctx, spec, c.cfg.Limits, w)
	if len(o.reports) > 0 {
		c.collectReports(r.ID, src, o.reports, w)
	}
	if runErr != nil {
		fmt.Fprintf(w, "\n[esteira] failed after %s: %v\n", time.Since(start).Round(time.Second), runErr)
		return interrupted(runErr)
	}
	if len(o.artifacts) > 0 {
		sha, err := c.storeArtifacts(src, o.artifacts)
		if err != nil {
			fmt.Fprintf(w, "\n[esteira] artifacts: %v\n", err)
			return c.finish(r, store.StatusFailed, "", "artifacts: "+err.Error())
		}
		artifactSHA = sha
	}
	fmt.Fprintf(w, "\n[esteira] success in %s\n", time.Since(start).Round(time.Second))
	return c.finish(r, store.StatusSuccess, artifactSHA, "")
}

func (c *Controller) collectReports(id, root string, patterns []string, w io.Writer) {
	files, _ := report.Find(root, patterns)
	sum, err := report.ParseJUnit(files)
	if err != nil {
		fmt.Fprintf(w, "\n[esteira] test reports: %v\n", err)
	}
	if sum == nil {
		return
	}
	data, _ := json.Marshal(sum)
	_ = c.st.SetRunReport(context.Background(), id, data)
	fmt.Fprintf(w, "\n[esteira] tests: %d, failures: %d, errors: %d, skipped: %d\n", sum.Tests, sum.Failures, sum.Errors, sum.Skipped)
}

func (c *Controller) finish(r *store.Run, status, sha, detail string) (string, string, string) {
	// Use a fresh context: the outcome must be recorded even during shutdown.
	if err := c.st.FinishRun(context.Background(), r.ID, status, sha, detail); err != nil {
		c.log.Error("finish run", "run", r.ID, "err", err)
	}
	return status, sha, detail
}

// cleanup removes a work dir. Files a non-root container user created are owned by a
// subordinate uid, so fall back to removing them from inside a container.
func (c *Controller) cleanup(dir, image string) {
	if err := os.RemoveAll(dir); err == nil || image == "" {
		return
	}
	_ = runner.Cleanup(dir, image)
	_ = os.RemoveAll(dir)
}

func (c *Controller) storeArtifacts(root string, paths []string) (string, error) {
	tmp, err := os.CreateTemp(filepath.Join(c.cfg.DataDir, "blobs"), "upload-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	if err := gitx.PackArtifacts(io.MultiWriter(tmp, h), root, paths); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	return sha, os.Rename(tmp.Name(), c.BlobPath(sha))
}

func (c *Controller) extractBlob(sha, dir string) error {
	f, err := os.Open(c.BlobPath(sha))
	if err != nil {
		return err
	}
	defer f.Close()
	return gitx.ExtractArtifacts(f, dir)
}

// PutBlob stores an uploaded artifact archive after verifying its SHA-256.
func (c *Controller) PutBlob(sha string, r io.Reader, max int64) error {
	tmp, err := os.CreateTemp(filepath.Join(c.cfg.DataDir, "blobs"), "upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, max+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n > max {
		return errors.New("blob too large")
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		return errors.New("sha256 mismatch")
	}
	return os.Rename(tmp.Name(), c.BlobPath(sha))
}

func (c *Controller) mirrorPush(ctx context.Context, log *slog.Logger, repo string, mirrors []store.Mirror, refspec string) []store.MirrorResult {
	out := []store.MirrorResult{}
	for _, m := range mirrors {
		res := store.MirrorResult{Name: m.Name}
		keyFile := ""
		for _, d := range c.SecretsDirs(repo) {
			p := filepath.Join(d, m.SSHKeySecret)
			if _, err := os.Stat(p); err == nil && m.SSHKeySecret != "" {
				keyFile = p
				break
			}
		}
		if keyFile == "" {
			res.Error = "ssh key secret " + m.SSHKeySecret + " is missing"
			log.Error("mirror skipped", "mirror", m.Name, "err", res.Error)
			out = append(out, res)
			continue
		}
		g := gitx.Git{Dir: c.RepoDir(repo), Env: []string{"GIT_SSH_COMMAND=" + SSHCommand(keyFile, c.KnownHosts())}}
		pctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		_, err := g.Output(pctx, "push", "--porcelain", "--", m.URL, refspec)
		cancel()
		if err != nil {
			res.Error = err.Error()
			log.Error("mirror push failed", "mirror", m.Name, "err", err)
		} else {
			res.OK = true
			log.Info("mirrored", "mirror", m.Name, "refspec", refspec)
		}
		out = append(out, res)
	}
	return out
}

// SSHCommand pins host keys and the identity used for mirror pushes.
func SSHCommand(keyFile, knownHosts string) string {
	return "ssh -i " + shellQuote(keyFile) + " -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes" +
		" -o UserKnownHostsFile=" + shellQuote(knownHosts) + " -o GlobalKnownHostsFile=/dev/null"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (c *Controller) postStatuses(ctx context.Context, log *slog.Logger, mirrors []store.Mirror, commit string, results []jobResult) {
	for _, m := range mirrors {
		if m.StatusTokenSecret == "" || (m.Kind != "github" && m.Kind != "bitbucket") {
			continue
		}
		token := c.mirrorToken(m)
		for _, res := range results {
			st := forge.Status{Job: res.job, State: forge.Failure, Description: res.run.Detail}
			switch res.run.Status {
			case store.StatusSuccess:
				st.State = forge.Success
				st.Description = "built by esteira on " + res.run.Runner
				if res.run.ReusedFrom != "" {
					st.Description = "esteira: reused " + res.run.Runner + " build"
				}
			case store.StatusSkipped:
				st.State = forge.Pending
			}
			if c.cfg.PublicURL != "" {
				st.TargetURL = strings.TrimRight(c.cfg.PublicURL, "/") + "/#/pipelines/" + res.run.PipelineID
			}
			if err := c.forge.Post(ctx, m.Kind, m.URL, token, commit, st); err != nil {
				log.Error("status post failed", "mirror", m.Name, "job", res.job, "err", err)
			}
		}
	}
}

// StartLocalPipeline records a pipeline executed on a device (`esteira run`).
func (c *Controller) StartLocalPipeline(ctx context.Context, p *store.Pipeline) error {
	p.Trigger, p.Status = TriggerLocal, store.StatusRunning
	return c.st.InsertPipeline(ctx, p)
}

// FinishLocalPipeline closes a device pipeline with the status of its runs.
func (c *Controller) FinishLocalPipeline(ctx context.Context, id string) (store.Pipeline, error) {
	p, err := c.st.GetPipeline(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Trigger != TriggerLocal {
		return p, errors.New("only local pipelines are finished by devices")
	}
	runs, err := c.st.RunsByPipeline(ctx, id)
	if err != nil {
		return p, err
	}
	if store.Done(p.Status) {
		return p, nil
	}
	results := make([]jobResult, 0, len(runs))
	for _, r := range runs {
		if !store.Done(r.Status) {
			// The device is closing the pipeline: a run it never completed is over.
			_ = c.st.FinishRun(ctx, r.ID, store.StatusFailed, "", "o aparelho encerrou a execução sem reportar o resultado")
			r.Status = store.StatusFailed
		}
		results = append(results, jobResult{job: r.Name, run: r})
	}
	p.Status = pipelineStatus(results)
	if p.CancelRequested && p.Status == store.StatusSuccess {
		p.Status = store.StatusCanceled
	}
	return p, c.st.FinishPipeline(ctx, id, p.Status, nil)
}

// DeviceRunnerPrefix marks runs executed by a paired device (`esteira run`).
const DeviceRunnerPrefix = "device:"

// RecordExternal stores a run executed elsewhere (e.g. `esteira run` on the Mac).
// A run reported as running must belong to an active local pipeline; the device
// completes it later with CompleteExternal.
func (c *Controller) RecordExternal(ctx context.Context, r *store.Run) error {
	if r.ArtifactSHA != "" {
		if _, err := os.Stat(c.BlobPath(r.ArtifactSHA)); err != nil {
			return errors.New("artifact blob not uploaded")
		}
	}
	if r.PipelineID != "" {
		p, err := c.st.GetPipeline(ctx, r.PipelineID)
		if err != nil || p.Repo != r.Repo || p.Trigger != TriggerLocal {
			return errors.New("unknown local pipeline")
		}
		if r.Status == store.StatusRunning && store.Done(p.Status) {
			return errors.New("pipeline already finished")
		}
	} else if r.Status == store.StatusRunning {
		return errors.New("a running report needs a local pipeline")
	}
	if r.Status == store.StatusRunning {
		r.FinishedAt = ""
	}
	return c.st.InsertRun(ctx, r)
}

// CompleteExternal records the outcome of a device run previously reported as running.
func (c *Controller) CompleteExternal(ctx context.Context, r *store.Run) error {
	if !store.Done(r.Status) {
		return errors.New("final status required")
	}
	if r.ArtifactSHA != "" {
		if _, err := os.Stat(c.BlobPath(r.ArtifactSHA)); err != nil {
			return errors.New("artifact blob not uploaded")
		}
	}
	cur, err := c.st.GetRun(ctx, r.ID)
	if err != nil || cur.Repo != r.Repo || cur.Runner != r.Runner || cur.Kind != r.Kind || cur.Name != r.Name || cur.Tree != r.Tree {
		return errors.New("unknown device run")
	}
	ok, err := c.st.CompleteRun(ctx, *r)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("run is not running anymore")
	}
	cur.Status, cur.ArtifactSHA, cur.Detail, cur.FinishedAt, cur.StepNames, cur.Report = r.Status, r.ArtifactSHA, r.Detail, r.FinishedAt, r.StepNames, r.Report
	*r = cur
	return nil
}
