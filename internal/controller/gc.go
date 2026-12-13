package controller

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/runner"
	"github.com/selfstream-hub/esteira/internal/store"
)

// GCConfig sets what the garbage collector keeps.
type GCConfig struct {
	// KeepArtifacts is how many newest successful original runs per (repo, kind, name)
	// keep their artifact archive (ESTEIRA_KEEP_ARTIFACTS).
	KeepArtifacts int
	// KeepDays keeps every archive referenced by a run created in that many days (ESTEIRA_KEEP_DAYS).
	KeepDays int
	// KeepLogDays keeps the logs of runs created in that many days (ESTEIRA_KEEP_LOG_DAYS).
	KeepLogDays int
	// Docker prunes dangling images and cache volumes of removed repos in the
	// server's Docker daemon (DOCKER_HOST from the environment).
	Docker bool
	// CleanupImage removes subuid-owned files of stale work dirs from a container.
	CleanupImage string
}

// GCResult is what one collection freed.
type GCResult struct {
	At         string   `json:"at"`
	DurationMs int64    `json:"durationMs"`
	BytesFreed int64    `json:"bytesFreed"`
	Blobs      int      `json:"blobs"`
	Releases   int      `json:"releases"`
	Logs       int      `json:"logs"`
	WorkDirs   int      `json:"workDirs"`
	Volumes    int      `json:"volumes"`
	Images     string   `json:"images,omitempty"` // docker's "Total reclaimed space"
	Errors     []string `json:"errors,omitempty"`
}

const (
	// Files younger than this are never collected: an archive is written before the
	// run that references it is recorded (server builds and device uploads), and a
	// release file before the formula that points at it.
	gcGrace     = time.Hour
	workMaxAge  = 24 * time.Hour
	spoolMaxAge = time.Hour
)

var (
	dlRe          = regexp.MustCompile(`/dl/([0-9a-f]{64})/`)
	sha256Re      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	cacheVolumeRe = regexp.MustCompile(`^esteira-cache-(.+)-[0-9a-f]{12}$`)
)

// GCLoop collects now and then every interval until ctx ends.
func (c *Controller) GCLoop(ctx context.Context, every time.Duration) {
	c.GC(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.GC(ctx)
		}
	}
}

// LastGC returns the result of the latest collection, if any ran.
func (c *Controller) LastGC() *GCResult {
	c.gcMu.Lock()
	defer c.gcMu.Unlock()
	if c.lastGC == nil {
		return nil
	}
	r := *c.lastGC
	return &r
}

// GC deletes artifact archives, release files, logs and work dirs nothing needs
// anymore, then prunes Docker. Run rows are never deleted.
func (c *Controller) GC(ctx context.Context) GCResult {
	c.gcMu.Lock()
	defer c.gcMu.Unlock()
	start := time.Now()
	res := GCResult{At: start.UTC().Format(time.RFC3339)}
	fail := func(what string, err error) { res.Errors = append(res.Errors, what+": "+err.Error()) }
	g := c.cfg.GC

	if runs, err := c.st.AllRuns(ctx); err != nil {
		fail("runs", err)
	} else {
		keep := BlobsToKeep(runs, g.KeepArtifacts, start.AddDate(0, 0, -g.KeepDays))
		n, freed, err := c.removeFiles(filepath.Join(c.cfg.DataDir, "blobs"), start, func(name string) bool {
			sha, ok := strings.CutSuffix(name, ".tar.gz")
			return ok && sha256Re.MatchString(sha) && !keep[sha]
		})
		res.Blobs, res.BytesFreed = n, res.BytesFreed+freed
		if err != nil {
			fail("blobs", err)
		}
		drop := LogsToDelete(runs, start.AddDate(0, 0, -g.KeepLogDays))
		n, freed, err = c.removeFiles(filepath.Join(c.cfg.DataDir, "runs"), start, func(name string) bool {
			id, ok := strings.CutSuffix(name, ".log")
			if !ok {
				return false
			}
			del, known := drop[id]
			// A log without a run row is collected once it is older than the log window.
			return del || !known && c.olderThan(filepath.Join(c.cfg.DataDir, "runs", name), start.AddDate(0, 0, -g.KeepLogDays))
		})
		res.Logs, res.BytesFreed = n, res.BytesFreed+freed
		if err != nil {
			fail("logs", err)
		}
	}

	if keep, err := c.releasesInTap(ctx); err != nil {
		fail("releases", err)
	} else {
		n, freed, err := c.removeDirs(filepath.Join(c.cfg.DataDir, "releases"), start.Add(-gcGrace), func(name string) bool {
			return sha256Re.MatchString(name) && !keep[name]
		})
		res.Releases, res.BytesFreed = n, res.BytesFreed+freed
		if err != nil {
			fail("releases", err)
		}
	}

	n, freed, err := c.removeStaleWork(start)
	res.WorkDirs, res.BytesFreed = n, res.BytesFreed+freed
	if err != nil {
		fail("work", err)
	}

	if g.Docker {
		res.Images, err = dockerPruneImages(ctx)
		if err != nil {
			fail("docker images", err)
		}
		res.Volumes, err = c.pruneCacheVolumes(ctx)
		if err != nil {
			fail("docker volumes", err)
		}
	}
	res.DurationMs = time.Since(start).Milliseconds()
	c.lastGC = &res
	c.log.Info("gc", "bytesFreed", res.BytesFreed, "blobs", res.Blobs, "releases", res.Releases, "logs", res.Logs,
		"workDirs", res.WorkDirs, "volumes", res.Volumes, "images", res.Images, "errors", len(res.Errors))
	return res
}

// BlobsToKeep picks the artifact archives to keep: those of the newest keepN
// successful original runs per (repo, kind, name), and any archive referenced by a
// run created at or after since. runs come oldest first.
func BlobsToKeep(runs []store.Run, keepN int, since time.Time) map[string]bool {
	keep := map[string]bool{}
	count := map[string]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		if r.ArtifactSHA == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, r.CreatedAt); err != nil || !t.Before(since) {
			keep[r.ArtifactSHA] = true
		}
		if r.Status == store.StatusSuccess && r.ReusedFrom == "" {
			k := r.Repo + "\x00" + r.Kind + "\x00" + r.Name
			if count[k] < keepN {
				count[k]++
				keep[r.ArtifactSHA] = true
			}
		}
	}
	return keep
}

// LogsToDelete maps every run id to whether its log goes: runs created before
// cutoff lose their log, unless they are still active or a run inside the window
// reuses them (reused runs show the steps of the original log).
func LogsToDelete(runs []store.Run, cutoff time.Time) map[string]bool {
	recent := func(r store.Run) bool {
		t, err := time.Parse(time.RFC3339, r.CreatedAt)
		return err != nil || !t.Before(cutoff)
	}
	needed := map[string]bool{}
	for _, r := range runs {
		if r.ReusedFrom != "" && recent(r) {
			needed[r.ReusedFrom] = true
		}
	}
	out := make(map[string]bool, len(runs))
	for _, r := range runs {
		out[r.ID] = !recent(r) && store.Done(r.Status) && !needed[r.ID]
	}
	return out
}

// ReleasesInFormulas returns the release ids (/dl/<sha>/) the formulas point at.
func ReleasesInFormulas(formulas ...[]byte) map[string]bool {
	keep := map[string]bool{}
	for _, f := range formulas {
		for _, m := range dlRe.FindAllSubmatch(f, -1) {
			keep[string(m[1])] = true
		}
	}
	return keep
}

// releasesInTap reads the formulas at the tap's main branch. A tap without any
// commit keeps nothing.
func (c *Controller) releasesInTap(ctx context.Context) (map[string]bool, error) {
	dir := c.RepoDir(TapRepo)
	if _, err := os.Stat(dir); err != nil {
		return map[string]bool{}, nil
	}
	g := gitx.Git{Dir: dir}
	head, err := g.Commit(ctx, "refs/heads/main")
	if err != nil {
		if out, ferr := g.Output(ctx, "for-each-ref", "--count=1"); ferr == nil && out == "" {
			return map[string]bool{}, nil // no formula published yet
		}
		return nil, fmt.Errorf("tap head: %w", err)
	}
	out, err := g.Output(ctx, "ls-tree", "--name-only", head, "Formula/")
	if err != nil {
		return nil, err
	}
	var files [][]byte
	for _, p := range strings.Split(out, "\n") {
		if !strings.HasSuffix(p, ".rb") {
			continue
		}
		data, err := g.ReadFile(ctx, head, p)
		if err != nil {
			return nil, err
		}
		files = append(files, data)
	}
	return ReleasesInFormulas(files...), nil
}

func (c *Controller) olderThan(path string, t time.Time) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.ModTime().Before(t)
}

// removeFiles deletes the regular files of dir that match and are past the grace period.
func (c *Controller) removeFiles(dir string, now time.Time, match func(name string) bool) (int, int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	n, freed := 0, int64(0)
	var firstErr error
	for _, e := range entries {
		if !e.Type().IsRegular() || !match(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().After(now.Add(-gcGrace)) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		n++
		freed += fi.Size()
	}
	return n, freed, firstErr
}

// removeDirs deletes the subdirectories of dir that match and were last modified before.
func (c *Controller) removeDirs(dir string, before time.Time, match func(name string) bool) (int, int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	n, freed := 0, int64(0)
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() || !match(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if fi, err := e.Info(); err != nil || fi.ModTime().After(before) {
			continue
		}
		size := dirSize(p)
		if err := os.RemoveAll(p); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		n++
		freed += size
	}
	return n, freed, firstErr
}

// removeStaleWork deletes run work dirs left by a crash (older than a day, not
// active) and spooled pushes older than an hour.
func (c *Controller) removeStaleWork(now time.Time) (int, int64, error) {
	entries, err := os.ReadDir(c.WorkDir())
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	c.mu.Lock()
	active := make(map[string]bool, len(c.cancels))
	for id := range c.cancels {
		active[id] = true
	}
	c.mu.Unlock()
	n, freed := 0, int64(0)
	var firstErr error
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || active[e.Name()] {
			continue
		}
		maxAge := workMaxAge
		if strings.HasPrefix(e.Name(), "push-") {
			maxAge = spoolMaxAge
		}
		if fi.ModTime().After(now.Add(-maxAge)) {
			continue
		}
		p := filepath.Join(c.WorkDir(), e.Name())
		size := dirSize(p)
		err = os.RemoveAll(p)
		if err != nil && e.IsDir() && c.cfg.GC.Docker && c.cfg.GC.CleanupImage != "" {
			// Files a container user created belong to a subordinate uid.
			_ = runner.Cleanup(p, c.cfg.GC.CleanupImage)
			err = os.RemoveAll(p)
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		n++
		freed += size
	}
	return n, freed, firstErr
}

func dirSize(p string) int64 {
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// dockerPruneImages removes dangling images only: tagged images and the cache
// volumes stay.
func dockerPruneImages(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", "image", "prune", "-f").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Total reclaimed space:"); ok {
			return strings.TrimSpace(v), nil
		}
	}
	return "", nil
}

// pruneCacheVolumes removes the cache volumes of repos that are no longer registered.
func (c *Controller) pruneCacheVolumes(ctx context.Context) (int, error) {
	out, err := exec.CommandContext(ctx, "docker", "volume", "ls", "-q", "--filter", "name=esteira-cache-").Output()
	if err != nil {
		return 0, err
	}
	repos, err := c.st.Repos(ctx)
	if err != nil {
		return 0, err
	}
	known := map[string]bool{}
	for _, r := range repos {
		known[r] = true
	}
	n := 0
	var firstErr error
	for _, v := range OrphanCacheVolumes(strings.Fields(string(out)), known) {
		if err := exec.CommandContext(ctx, "docker", "volume", "rm", v).Run(); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("volume rm %s: %w", v, err)
			}
			continue
		}
		n++
	}
	return n, firstErr
}

// OrphanCacheVolumes picks the esteira cache volumes whose repo is not known.
func OrphanCacheVolumes(volumes []string, known map[string]bool) []string {
	var out []string
	for _, v := range volumes {
		if m := cacheVolumeRe.FindStringSubmatch(v); m != nil && !known[m[1]] {
			out = append(out, v)
		}
	}
	return out
}
