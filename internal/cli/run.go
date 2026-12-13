package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/selfstream-hub/esteira/internal/api"
	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/recipe"
	"github.com/selfstream-hub/esteira/internal/report"
	"github.com/selfstream-hub/esteira/internal/runner"
	"github.com/selfstream-hub/esteira/internal/store"
)

func ctx() context.Context { return context.Background() }

func gitIn(dir string) gitx.Git { return gitx.Git{Dir: dir} }

type localRepo struct {
	root, commit, tree, ref, name, message, author string
	rc                                             *recipe.Recipe
}

func openLocal(allowDirty bool) (*localRepo, error) {
	g := gitIn(".")
	root, err := g.Output(ctx(), "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("not inside a git repository")
	}
	g = gitIn(root)
	if clean, err := g.IsClean(ctx()); err != nil {
		return nil, err
	} else if !clean && !allowDirty {
		return nil, errors.New("working tree has uncommitted changes: commit first (builds are keyed by the committed tree)")
	}
	lr := &localRepo{root: root}
	if lr.commit, err = g.Commit(ctx(), "HEAD"); err != nil {
		return nil, err
	}
	if lr.tree, err = g.Tree(ctx(), lr.commit); err != nil {
		return nil, err
	}
	if ref, err := g.Output(ctx(), "symbolic-ref", "-q", "HEAD"); err == nil {
		lr.ref = ref
	}
	if out, err := g.Output(ctx(), "log", "-1", "--format=%s%x00%an", lr.commit); err == nil {
		lr.message, lr.author, _ = strings.Cut(out, "\x00")
	}
	data, err := g.ReadFile(ctx(), lr.commit, recipe.FileName)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("no %s in HEAD", recipe.FileName)
	}
	if lr.rc, err = recipe.Parse(data); err != nil {
		return nil, err
	}
	if u, err := g.Output(ctx(), "remote", "get-url", "esteira"); err == nil {
		if m := remoteRe.FindStringSubmatch(u); m != nil {
			lr.name = m[1]
		}
	}
	return lr, nil
}

func dockerAvailable() bool { return exec.Command("docker", "info").Run() == nil }

// localJob is one job or deploy to execute on this machine.
type localJob struct {
	name, kind, platform, image, run string
	steps                            []recipe.Step
	caches, artifacts, reports       []string
	secrets                          []string
	network                          bool
	cpus                             float64
	memory                           string
	timeout                          time.Duration
	artifactsIn                      []string
}

// cancelPollInterval is how often `esteira run` asks the server whether someone
// canceled its pipeline while a job runs.
var cancelPollInterval = 3 * time.Second

// errCanceled ends `esteira run` when the pipeline was canceled from a client.
var errCanceled = errors.New("execução cancelada pelo servidor")

// Run executes the recipe's jobs (and optionally deploys) on this machine, skipping
// whatever the server already attested for this tree, and reports the results as a
// "local" pipeline.
func Run(args []string) error { return run(args, newClient) }

func run(args []string, connect func() (*Client, error)) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	jobsFlag := fs.String("job", "", "comma-separated jobs (default: every job this machine can run)")
	deploy := fs.Bool("deploy", false, "also run deploys whose trigger matches the current branch")
	force := fs.Bool("force", false, "rebuild even if the tree is already attested")
	offline := fs.Bool("offline", false, "do not contact the server")
	if err := fs.Parse(args); err != nil {
		return err
	}
	lr, err := openLocal(false)
	if err != nil {
		return err
	}
	var cl *Client
	if !*offline {
		if lr.name == "" {
			return errors.New("no `esteira` remote: run `esteira remote add <repo>` (or use --offline)")
		}
		if cl, err = connect(); err != nil {
			return err
		}
	}
	haveDocker := dockerAvailable()
	selected := map[string]bool{}
	for _, j := range strings.Split(*jobsFlag, ",") {
		if j = strings.TrimSpace(j); j != "" {
			if _, ok := lr.rc.Jobs[j]; !ok {
				return fmt.Errorf("unknown job %q", j)
			}
			selected[j] = true
		}
	}
	fmt.Printf("esteira: %s tree %s (%s)\n", filepath.Base(lr.root), lr.tree[:12], lr.ref)
	pipelineID := ""
	openPipeline := func() error {
		if cl == nil || pipelineID != "" {
			return nil
		}
		var p store.Pipeline
		err := cl.postJSON("/v1/repos/"+url.PathEscape(lr.name)+"/pipelines", api.LocalPipeline{
			Ref: lr.ref, Commit: lr.commit, Tree: lr.tree, Message: lr.message, Author: lr.author}, &p)
		pipelineID = p.ID
		return err
	}
	defer func() {
		if pipelineID != "" {
			var p store.Pipeline
			if err := cl.postJSON("/v1/pipelines/"+pipelineID+"/finish", struct{}{}, &p); err == nil {
				fmt.Printf("pipeline %s: %s\n", p.ID, p.Status)
			}
		}
	}()
	done := map[string]store.Run{}
	failed, canceled := false, false
	// stopped checks between jobs whether the pipeline was canceled.
	stopped := func() bool {
		if !canceled && cl != nil && pipelineID != "" && cancelRequested(cl, pipelineID) {
			canceled = true
		}
		return canceled
	}
	for _, name := range lr.rc.JobNames() {
		if stopped() {
			break
		}
		j := lr.rc.Jobs[name]
		platform := recipe.PlatformOf(j.Platform)
		if len(selected) > 0 && !selected[name] {
			continue
		}
		native := strings.HasPrefix(platform, "darwin/")
		if native && platform != recipe.HostPlatform() || !native && !haveDocker {
			if len(selected) > 0 {
				return fmt.Errorf("job %s (%s) cannot run here", name, platform)
			}
			fmt.Printf("  %-12s pulado: %s não roda aqui\n", name, platform)
			continue
		}
		if cl != nil && !*force {
			var att store.Run
			if err := cl.getJSON(attPath(lr, store.KindBuild, name), &att); err == nil {
				fmt.Printf("  %-12s já buildado (%s em %s) — reaproveitado\n", name, att.ID, att.Runner)
				done[name] = att
				continue
			} else if !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		if err := openPipeline(); err != nil {
			return err
		}
		r, err := runLocal(lr, cl, pipelineID, localJob{
			name: name, kind: store.KindBuild, platform: platform, image: j.Image, run: j.Run, steps: j.Steps,
			caches: j.Caches, artifacts: j.Artifacts, reports: j.Reports, network: recipe.NetworkEnabled(j.Network),
			cpus: j.CPUs, memory: j.Memory, timeout: recipe.Timeout(j.Timeout, time.Hour),
		})
		if err != nil {
			return err
		}
		done[name] = r
		failed = failed || r.Status != store.StatusSuccess
		canceled = canceled || r.Status == store.StatusCanceled
	}
	if *deploy && !failed && !canceled {
		for _, name := range lr.rc.DeployNames() {
			d := lr.rc.Deploy[name]
			if !recipe.Matches(d.On, lr.ref) {
				continue
			}
			var artifacts []string
			missing := ""
			for _, n := range d.Needs {
				build, ok := done[n]
				if !ok || build.Status != store.StatusSuccess {
					missing = n
					break
				}
				if build.ArtifactSHA != "" {
					artifacts = append(artifacts, build.ArtifactSHA)
				}
			}
			if missing != "" {
				fmt.Printf("  deploy %-5s pulado: job %s não rodou aqui\n", name, missing)
				continue
			}
			if stopped() {
				break
			}
			if cl != nil && !*force {
				var att store.Run
				if err := cl.getJSON(attPath(lr, store.KindDeploy, name), &att); err == nil {
					fmt.Printf("  deploy %-5s já feito (%s em %s)\n", name, att.ID, att.Runner)
					continue
				}
			}
			if err := openPipeline(); err != nil {
				return err
			}
			r, err := runLocal(lr, cl, pipelineID, localJob{
				name: name, kind: store.KindDeploy, platform: recipe.PlatformOf(d.Platform), image: d.Image, run: d.Run,
				steps: d.Steps, secrets: d.Secrets, network: recipe.NetworkEnabled(d.Network),
				timeout: recipe.Timeout(d.Timeout, 30*time.Minute), artifactsIn: artifacts,
			})
			if err != nil {
				return err
			}
			failed = failed || r.Status != store.StatusSuccess
			canceled = canceled || r.Status == store.StatusCanceled
			if canceled {
				break
			}
		}
	}
	if canceled {
		return errCanceled
	}
	if failed {
		return errors.New("one or more runs failed")
	}
	return nil
}

func attPath(lr *localRepo, kind, name string) string {
	return "/v1/repos/" + url.PathEscape(lr.name) + "/attestations/" + kind + "/" + name + "/" + lr.tree
}

func runLocal(lr *localRepo, cl *Client, pipelineID string, j localJob) (store.Run, error) {
	work, err := os.MkdirTemp("", "esteira-")
	if err != nil {
		return store.Run{}, err
	}
	defer os.RemoveAll(work)
	src := filepath.Join(work, "src")
	if err := gitIn(lr.root).Export(ctx(), lr.commit, src); err != nil {
		return store.Run{}, err
	}
	for _, sha := range j.artifactsIn {
		if err := fetchArtifacts(cl, sha, src); err != nil {
			return store.Run{}, err
		}
	}
	runID := store.NewID()
	env := controller.Env(lr.name, j.name, lr.ref, lr.commit, lr.tree, runID)
	spec := runner.Spec{RunID: runID, Repo: safeRepo(lr), Platform: j.platform, Image: j.image,
		Script: recipe.Script(j.run, j.steps), Workspace: src, Caches: j.caches, Network: j.network,
		CPUs: j.cpus, Memory: j.memory, Timeout: j.timeout, Env: env}
	if len(j.secrets) > 0 {
		sdir := filepath.Join(work, "secrets")
		local := filepath.Join(configDir(), "secrets")
		if err := runner.StageSecrets([]string{filepath.Join(local, safeRepo(lr)), filepath.Join(local, "_global")}, j.secrets, sdir); err != nil {
			return store.Run{}, fmt.Errorf("%w (put it in %s)", err, local)
		}
		spec.SecretsDir = sdir
		spec.Env["ESTEIRA_SECRETS_DIR"] = controller.SecretsPathFor(j.platform, sdir)
	}
	logBuf := &syncBuffer{}
	capped := &runner.CappedWriter{W: logBuf, Max: 8 << 20}
	fmt.Fprintf(capped, "[esteira] %s %s/%s tree %s on this device (%s)\n", j.kind, lr.name, j.name, lr.tree, j.platform)
	fmt.Printf("  %-12s rodando (%s)…\n", j.name, j.platform)
	started := time.Now().UTC()
	stepNames := recipe.StepNames(j.run, j.steps)
	send := func(in api.RunReport) (store.Run, error) {
		in.PipelineID, in.Kind, in.Name, in.Tree, in.Commit, in.Ref, in.Platform = pipelineID, j.kind, j.name, lr.tree, lr.commit, lr.ref, j.platform
		in.StartedAt, in.StepNames = started.Format(time.RFC3339), stepNames
		var saved store.Run
		err := cl.postJSON("/v1/repos/"+url.PathEscape(lr.name)+"/runs", in, &saved)
		return saved, err
	}
	// Tell the server the job is running, so clients show it and can cancel it.
	// Best effort: an older server only takes the final report.
	serverID := ""
	if cl != nil && pipelineID != "" {
		if saved, err := send(api.RunReport{Status: store.StatusRunning}); err == nil {
			serverID = saved.ID
		}
	}
	jobCtx, stopWatch := watchCancel(cl, pipelineID, cancelPollInterval)
	var stream *logStreamer
	if serverID != "" {
		stream = startLogStream(cl, serverID, logBuf, logStreamInterval)
	}
	term := newStepWriter(os.Stdout, stepNames)
	runErr := runner.Exec(jobCtx, spec, runner.Limits{}, io.MultiWriter(term, capped))
	term.Flush()
	wasCanceled := stopWatch()
	r := store.Run{ID: runID, Kind: j.kind, Name: j.name, Tree: lr.tree, Commit: lr.commit, Ref: lr.ref, Platform: j.platform,
		Status: store.StatusSuccess, StartedAt: started.Format(time.RFC3339), Runner: "local"}
	var rep json.RawMessage
	if len(j.reports) > 0 {
		files, _ := report.Find(src, j.reports)
		if sum, _ := report.ParseJUnit(files); sum != nil {
			rep, _ = json.Marshal(sum)
			fmt.Printf("  %-12s testes: %d, falhas: %d, erros: %d, pulados: %d\n", j.name, sum.Tests, sum.Failures, sum.Errors, sum.Skipped)
		}
	}
	if runErr != nil && wasCanceled {
		r.Status, r.Detail = store.StatusCanceled, "cancelado"
		fmt.Fprintf(capped, "\n[esteira] cancelado a pedido do servidor\n")
	} else if runErr != nil {
		r.Status, r.Detail = store.StatusFailed, runErr.Error()
	} else if len(j.artifacts) > 0 {
		if r.ArtifactSHA, err = packAndUpload(cl, src, j.artifacts, work); err != nil {
			r.Status, r.Detail = store.StatusFailed, "artifacts: "+err.Error()
		}
	}
	r.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	fmt.Printf("  %-12s %s em %s %s\n", j.name, r.Status, time.Since(started).Round(time.Second), r.Detail)
	if cl != nil {
		final := api.RunReport{ID: serverID, Status: r.Status, ArtifactSHA: r.ArtifactSHA, Detail: r.Detail,
			FinishedAt: r.FinishedAt, Report: rep}
		// The server already has the log when every chunk went through; otherwise
		// the final report carries the whole log, which replaces the partial one.
		if stream == nil || !stream.finish() {
			final.Log = logBuf.String()
		}
		saved, err := send(final)
		if err != nil {
			return r, fmt.Errorf("report to server: %w", err)
		}
		r.ID, r.Runner = saved.ID, saved.Runner
	}
	return r, nil
}

// logStreamInterval is how often a running device job sends its new log bytes.
var logStreamInterval = 2 * time.Second

// syncBuffer is the job log, written by the runner and read by the streamer.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// from copies up to max bytes starting at offset.
func (b *syncBuffer) from(offset, max int) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	data := b.buf.Bytes()
	if offset >= len(data) {
		return nil
	}
	end := min(len(data), offset+max)
	return append([]byte(nil), data[offset:end]...)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// logStreamer appends a running job's log to its server run, so the clients show
// steps, groups and output live.
type logStreamer struct {
	cl     *Client
	runID  string
	buf    *syncBuffer
	sent   int
	failed bool
	quit   chan struct{}
	exited chan struct{}
}

func startLogStream(cl *Client, runID string, buf *syncBuffer, every time.Duration) *logStreamer {
	ls := &logStreamer{cl: cl, runID: runID, buf: buf, quit: make(chan struct{}), exited: make(chan struct{})}
	go func() {
		defer close(ls.exited)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ls.quit:
				return
			case <-t.C:
				if !ls.flush() {
					return
				}
			}
		}
	}()
	return ls
}

// flush sends what the server does not have yet. It reports false once a chunk
// failed: streaming stops and the final report sends the whole log instead.
func (ls *logStreamer) flush() bool {
	for !ls.failed {
		chunk := ls.buf.from(ls.sent, 1<<20)
		if len(chunk) == 0 {
			return true
		}
		path := fmt.Sprintf("/v1/runs/%s/log?offset=%d", url.PathEscape(ls.runID), ls.sent)
		resp, err := ls.cl.do(http.MethodPost, path, bytes.NewReader(chunk), nil)
		if err != nil {
			ls.failed = true
			break
		}
		resp.Body.Close()
		ls.sent += len(chunk)
	}
	return false
}

// finish stops streaming after a last flush and reports whether the server has the full log.
func (ls *logStreamer) finish() bool {
	close(ls.quit)
	<-ls.exited
	return ls.flush()
}

// watchCancel returns the context a device job runs under. While the job runs it
// polls the pipeline and cancels the context when a client canceled it; the runner
// then kills the process group or the container. stop ends the watch and reports
// whether the job was canceled that way.
func watchCancel(cl *Client, pipelineID string, every time.Duration) (context.Context, func() bool) {
	jobCtx, cancel := context.WithCancel(context.Background())
	var requested atomic.Bool
	quit := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		if cl == nil || pipelineID == "" {
			return
		}
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				if cancelRequested(cl, pipelineID) {
					requested.Store(true)
					fmt.Println("  cancelamento pedido pelo servidor: interrompendo o job…")
					cancel()
					return
				}
			}
		}
	}()
	return jobCtx, func() bool {
		close(quit)
		<-exited
		cancel()
		return requested.Load()
	}
}

// cancelRequested asks the server whether the pipeline was canceled. Errors count
// as "no": a flaky connection must not kill a build.
func cancelRequested(cl *Client, pipelineID string) bool {
	var d struct {
		Pipeline struct {
			CancelRequested bool `json:"cancelRequested"`
		} `json:"pipeline"`
	}
	if err := cl.getJSON("/v1/pipelines/"+url.PathEscape(pipelineID), &d); err != nil {
		return false
	}
	return d.Pipeline.CancelRequested
}

func safeRepo(lr *localRepo) string {
	if lr.name != "" {
		return lr.name
	}
	return "local"
}

func packAndUpload(cl *Client, root string, paths []string, work string) (string, error) {
	tmp := filepath.Join(work, "artifacts.tar.gz")
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if err := gitx.PackArtifacts(io.MultiWriter(f, h), root, paths); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	if cl != nil {
		if err := cl.putFile("/v1/blobs/"+sha, tmp); err != nil {
			return "", err
		}
	}
	return sha, nil
}

func fetchArtifacts(cl *Client, sha, dir string) error {
	if cl == nil {
		return errors.New("artifacts live on the server; cannot deploy offline")
	}
	var buf bytes.Buffer
	if err := cl.download("/v1/blobs/"+sha, &buf); err != nil {
		return err
	}
	sum := sha256.Sum256(buf.Bytes())
	if hex.EncodeToString(sum[:]) != sha {
		return errors.New("artifact checksum mismatch")
	}
	return gitx.ExtractArtifacts(&buf, dir)
}

// Key prints the tree this checkout would be built as.
func Key() error {
	lr, err := openLocal(true)
	if err != nil {
		return err
	}
	fmt.Println(lr.tree)
	return nil
}
