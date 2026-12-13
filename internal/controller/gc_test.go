package controller

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/store"
)

func sha(c string) string { return strings.Repeat(c, 64) }

func at(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }

const day = 24 * time.Hour

func TestBlobsToKeep(t *testing.T) {
	runs := []store.Run{ // oldest first
		{ID: "1", Repo: "r", Kind: "build", Name: "ci", Status: "success", ArtifactSHA: sha("1"), CreatedAt: at(40 * day)},
		{ID: "2", Repo: "r", Kind: "build", Name: "ci", Status: "success", ArtifactSHA: sha("2"), CreatedAt: at(30 * day)},
		{ID: "3", Repo: "r", Kind: "build", Name: "ci", Status: "success", ArtifactSHA: sha("3"), CreatedAt: at(20 * day)},
		{ID: "4", Repo: "r", Kind: "build", Name: "ci", Status: "failed", ArtifactSHA: sha("4"), CreatedAt: at(15 * day)},
		{ID: "5", Repo: "r", Kind: "build", Name: "ci", Status: "success", ArtifactSHA: sha("5"), CreatedAt: at(10 * day)},
		// A reuse of an old build inside the window keeps that archive.
		{ID: "6", Repo: "r", Kind: "build", Name: "ci", Status: "success", ReusedFrom: "1", ArtifactSHA: sha("1"), CreatedAt: at(day)},
		{ID: "7", Repo: "r", Kind: "build", Name: "mac", Status: "success", ArtifactSHA: sha("7"), CreatedAt: at(50 * day)},
		{ID: "8", Repo: "other", Kind: "build", Name: "ci", Status: "success", ArtifactSHA: sha("8"), CreatedAt: at(60 * day)},
		{ID: "9", Repo: "r", Kind: "build", Name: "ci", Status: "failed", ArtifactSHA: sha("9"), CreatedAt: at(2 * day)},
	}
	got := BlobsToKeep(runs, 2, time.Now().Add(-7*day))
	var keys []string
	for k := range got {
		keys = append(keys, k[:1])
	}
	sort.Strings(keys)
	// newest two successful originals of r/ci: 5, 3; inside 7 days: 1 (reuse), 9;
	// newest of r/mac: 7; newest of other/ci: 8. Dropped: 2 (third newest), 4 (old failure).
	if want := []string{"1", "3", "5", "7", "8", "9"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("kept %v, want %v", keys, want)
	}
}

func TestLogsToDelete(t *testing.T) {
	runs := []store.Run{
		{ID: "old", Status: "success", CreatedAt: at(40 * day)},
		{ID: "old-reused", Status: "success", CreatedAt: at(45 * day)},
		{ID: "old-running", Status: "running", CreatedAt: at(40 * day)},
		{ID: "recent", Status: "failed", CreatedAt: at(2 * day)},
		{ID: "reuse", Status: "success", ReusedFrom: "old-reused", CreatedAt: at(day)},
	}
	got := LogsToDelete(runs, time.Now().Add(-30*day))
	want := map[string]bool{"old": true, "old-reused": false, "old-running": false, "recent": false, "reuse": false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestReleasesInFormulasAndOrphanVolumes(t *testing.T) {
	f1 := []byte(`url "https://h:8580/dl/` + sha("a") + `/tool"` + "\n" + `url "https://h:8580/dl/` + sha("b") + `/tool"`)
	f2 := []byte(`url "https://h:8580/dl/` + sha("c") + `/other"`)
	if got := ReleasesInFormulas(f1, f2); len(got) != 3 || !got[sha("a")] || !got[sha("b")] || !got[sha("c")] {
		t.Fatalf("releases: %v", got)
	}
	vols := []string{"esteira-cache-demo-0123456789ab", "esteira-cache-my-repo-abcdefabcdef", "esteira-cache-gone-0123456789ab", "unrelated", "esteira-cache-x"}
	got := OrphanCacheVolumes(vols, map[string]bool{"demo": true, "my-repo": true})
	if !reflect.DeepEqual(got, []string{"esteira-cache-gone-0123456789ab"}) {
		t.Fatalf("orphans: %v", got)
	}
}

// TestGCFilesAndReuse runs a collection over a temp data dir: old archives and logs
// go, kept ones stay, fresh files are protected, and a build whose archive was
// collected is no longer an attestation (so it gets rebuilt, not reused).
func TestGCFilesAndReuse(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	data := filepath.Join(tmp, "data")
	c, err := New(ctx, Config{DataDir: data, GC: GCConfig{KeepArtifacts: 1, KeepDays: 7, KeepLogDays: 30}}, st, forge.New(),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.Repeat("e", 40)
	old := time.Now().Add(-60 * day)
	write := func(p string, mtime time.Time) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	runs := []store.Run{
		{ID: "aaaa", Repo: "demo", Kind: "build", Name: "ci", Tree: tree, Status: "success", Runner: "lab", ArtifactSHA: sha("a"), CreatedAt: at(50 * day), FinishedAt: at(50 * day)},
		{ID: "bbbb", Repo: "demo", Kind: "build", Name: "ci", Tree: strings.Repeat("f", 40), Status: "success", Runner: "lab", ArtifactSHA: sha("b"), CreatedAt: at(40 * day), FinishedAt: at(40 * day)},
		{ID: "dddd", Repo: "demo", Kind: "deploy", Name: "release", Tree: tree, Status: "success", Runner: "lab", CreatedAt: at(day), FinishedAt: at(day)},
		{ID: "eeee", Repo: "demo", Kind: "build", Name: "other", Tree: tree, Status: "running", Runner: "lab", CreatedAt: at(40 * day)},
	}
	for i := range runs {
		if err := st.InsertRun(ctx, &runs[i]); err != nil {
			t.Fatal(err)
		}
		write(c.LogPath(runs[i].ID), old)
	}
	write(c.BlobPath(sha("a")), old)                  // older build of demo/ci with K=1: collected
	write(c.BlobPath(sha("b")), old)                  // newest: kept
	write(c.BlobPath(sha("c")), old)                  // unreferenced: collected
	write(c.BlobPath(sha("d")), time.Now())           // unreferenced but fresh (upload before report): kept
	write(c.LogPath("cccc"), time.Now().Add(-40*day)) // orphan old log: collected
	write(c.ReleasePath(sha("9"), "tool"), old)
	_ = os.Chtimes(filepath.Dir(c.ReleasePath(sha("9"), "tool")), old, old)
	write(filepath.Join(c.WorkDir(), "deadbeef", "src", "f"), old)
	_ = os.Chtimes(filepath.Join(c.WorkDir(), "deadbeef"), old, old)
	write(filepath.Join(c.WorkDir(), "push-123"), time.Now().Add(-2*time.Hour))
	write(filepath.Join(c.WorkDir(), "push-new"), time.Now())

	if _, err := c.Attestation(ctx, "demo", "build", "ci", tree); err != nil {
		t.Fatalf("attestation before gc: %v", err)
	}
	res := c.GC(ctx)
	if len(res.Errors) != 0 {
		t.Fatalf("gc errors: %v", res.Errors)
	}
	if res.Blobs != 2 || res.Logs != 3 || res.Releases != 1 || res.WorkDirs != 2 || res.BytesFreed != 8 {
		t.Fatalf("gc result: %+v", res)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	for p, want := range map[string]bool{
		c.BlobPath(sha("a")): false, c.BlobPath(sha("b")): true, c.BlobPath(sha("c")): false, c.BlobPath(sha("d")): true,
		c.LogPath("aaaa"): false, c.LogPath("bbbb"): false, c.LogPath("cccc"): false,
		c.LogPath("dddd"): true, c.LogPath("eeee"): true,
		filepath.Dir(c.ReleasePath(sha("9"), "tool")): false,
		filepath.Join(c.WorkDir(), "deadbeef"):        false,
		filepath.Join(c.WorkDir(), "push-123"):        false,
		filepath.Join(c.WorkDir(), "push-new"):        true,
	} {
		if exists(p) != want {
			t.Errorf("%s exists=%v, want %v", p, !want, want)
		}
	}
	// Rows stay; the collected build is no longer reusable.
	if _, err := st.GetRun(ctx, "aaaa"); err != nil {
		t.Fatalf("run row: %v", err)
	}
	if _, err := c.Attestation(ctx, "demo", "build", "ci", tree); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("attestation after gc: %v", err)
	}
	if last := c.LastGC(); last == nil || last.Blobs != 2 {
		t.Fatalf("last gc: %+v", last)
	}
}
