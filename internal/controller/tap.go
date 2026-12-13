package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"text/template"

	"github.com/selfstream-hub/esteira/internal/gitx"
	"github.com/selfstream-hub/esteira/internal/recipe"
	"github.com/selfstream-hub/esteira/internal/store"
)

// TapRepo is the read-only git repository served as a Homebrew tap:
//
//	brew tap <you>/esteira https://<host>:8580/git/homebrew-tap.git
const TapRepo = "homebrew-tap"

var versionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,40}$`)

// Tap keeps the Homebrew tap: one Formula/<name>.rb per recipe formula, updated
// when a matching tag pipeline is green. Commits are written with git plumbing
// into the bare repo, so no working tree or network is involved.
type Tap struct {
	ctl *Controller
	mu  sync.Mutex
}

type tapAsset struct {
	OS, Arch, URL, SHA string
}

var formulaTmpl = template.Must(template.New("f").Parse(`# Gerado pela Esteira a partir de {{.Repo}}@{{.Tag}}. Não edite: a próxima tag sobrescreve.
class {{.Class}} < Formula
  desc "{{.Desc}}"
  homepage "{{.Homepage}}"
  version "{{.Version}}"
{{- if .License}}
  license "{{.License}}"
{{- end}}
{{range $os, $assets := .ByOS}}
  on_{{$os}} do
{{- range $assets}}
    on_{{.Arch}} do
      url "{{.URL}}"
      sha256 "{{.SHA}}"
    end
{{- end}}
  end
{{end}}
  def install
    bin.install Dir["*"].first => "{{.Bin}}"
  end

  test do
    assert_predicate bin/"{{.Bin}}", :executable?
  end
end
`))

// ClassName converts a formula name to Homebrew's class name (foo-bar → FooBar).
func ClassName(name string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == '.' }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// Publish extracts each asset from its job artifact, stores it as a release file
// and commits the updated formula to the tap.
func (t *Tap) Publish(ctx context.Context, repo string, f recipe.Formula, tag string, byJob map[string]store.Run) error {
	version := strings.TrimPrefix(tag, "v")
	if !versionRe.MatchString(version) {
		return fmt.Errorf("tag %q is not a version", tag)
	}
	c := t.ctl
	base := strings.TrimRight(c.cfg.PublicURL, "/")
	byOS := map[string][]tapAsset{}
	plats := make([]string, 0, len(f.Assets))
	for p := range f.Assets {
		plats = append(plats, p)
	}
	sort.Strings(plats)
	for _, plat := range plats {
		a := f.Assets[plat]
		run, ok := byJob[a.Job]
		if !ok || run.Status != store.StatusSuccess || run.ArtifactSHA == "" {
			return fmt.Errorf("asset %s: job %s has no artifact for this tag", plat, a.Job)
		}
		sha, name, err := c.releaseFromArtifact(run.ArtifactSHA, a.Path)
		if err != nil {
			return fmt.Errorf("asset %s: %w", plat, err)
		}
		goos, goarch, _ := strings.Cut(plat, "/")
		osName := map[string]string{"darwin": "macos", "linux": "linux"}[goos]
		arch := map[string]string{"arm64": "arm", "amd64": "intel"}[goarch]
		byOS[osName] = append(byOS[osName], tapAsset{OS: osName, Arch: arch, URL: base + "/dl/" + sha + "/" + name, SHA: sha})
	}
	bin := f.Bin
	if bin == "" {
		bin = f.Name
	}
	homepage := f.Homepage
	if homepage == "" {
		homepage = base
	}
	desc := f.Desc
	if desc == "" {
		desc = f.Name + " (via Esteira)"
	}
	var buf strings.Builder
	err := formulaTmpl.Execute(&buf, map[string]any{
		"Repo": repo, "Tag": tag, "Class": ClassName(f.Name), "Desc": desc, "Homepage": homepage,
		"Version": version, "License": f.License, "ByOS": byOS, "Bin": bin,
	})
	if err != nil {
		return err
	}
	return t.commit(ctx, "Formula/"+f.Name+".rb", buf.String(), fmt.Sprintf("%s %s (%s@%s)", f.Name, version, repo, tag))
}

// releaseFromArtifact copies one file out of an artifact archive into releases/<sha>/.
func (c *Controller) releaseFromArtifact(blobSHA, filePath string) (string, string, error) {
	tmpDir, err := os.MkdirTemp(c.WorkDir(), "release-*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmpDir)
	if err := c.extractBlob(blobSHA, tmpDir); err != nil {
		return "", "", err
	}
	src := filepath.Join(tmpDir, filepath.FromSlash(path.Clean(filePath)))
	fi, err := os.Lstat(src)
	if err != nil || !fi.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s is not a regular file in the artifact", filePath)
	}
	in, err := os.Open(src)
	if err != nil {
		return "", "", err
	}
	defer in.Close()
	h := sha256.New()
	if _, err := io.Copy(h, in); err != nil {
		return "", "", err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	name := path.Base(filePath)
	dst := c.ReleasePath(sha, name)
	if _, err := os.Stat(dst); err == nil {
		return sha, name, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", "", err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return "", "", err
	}
	out, err := os.OpenFile(dst+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return "", "", err
	}
	if err := out.Close(); err != nil {
		return "", "", err
	}
	return sha, name, os.Rename(dst+".tmp", dst)
}

func (t *Tap) ensureRepo(ctx context.Context) error {
	c := t.ctl
	if ok, err := c.st.RepoExists(ctx, TapRepo); err != nil || ok {
		return err
	}
	if err := gitx.InitBare(ctx, c.RepoDir(TapRepo)); err != nil {
		return err
	}
	if _, err := (gitx.Git{Dir: c.RepoDir(TapRepo)}).Output(ctx, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		return err
	}
	return c.st.AddRepo(ctx, TapRepo)
}

func (t *Tap) commit(ctx context.Context, file, content, message string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.ensureRepo(ctx); err != nil {
		return err
	}
	c := t.ctl
	work, err := os.MkdirTemp(c.WorkDir(), "tap-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	tmp := filepath.Join(work, "formula.rb")
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	g := gitx.Git{Dir: c.RepoDir(TapRepo), Env: []string{
		"GIT_INDEX_FILE=" + filepath.Join(work, "index"),
		"GIT_AUTHOR_NAME=Esteira", "GIT_AUTHOR_EMAIL=esteira@localhost",
		"GIT_COMMITTER_NAME=Esteira", "GIT_COMMITTER_EMAIL=esteira@localhost",
	}}
	parent, _ := g.Output(ctx, "rev-parse", "--verify", "-q", "refs/heads/main")
	if parent != "" {
		if _, err := g.Output(ctx, "read-tree", parent); err != nil {
			return err
		}
	}
	blob, err := g.Output(ctx, "hash-object", "-w", "--", tmp)
	if err != nil {
		return err
	}
	if _, err := g.Output(ctx, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+file); err != nil {
		return err
	}
	tree, err := g.Output(ctx, "write-tree")
	if err != nil {
		return err
	}
	args := []string{"commit-tree", tree, "-m", message}
	if parent != "" {
		if cur, _ := g.Tree(ctx, parent); cur == tree {
			return nil // formula unchanged
		}
		args = append(args, "-p", parent)
	}
	commit, err := g.Output(ctx, args...)
	if err != nil {
		return err
	}
	old := parent
	if old == "" {
		old = gitx.ZeroSHA
	}
	_, err = g.Output(ctx, "update-ref", "refs/heads/main", commit, old)
	return err
}

// ErrNoRelease is returned for unknown release downloads.
var ErrNoRelease = errors.New("release not found")

// OpenRelease opens a published release file for download.
func (c *Controller) OpenRelease(sha, name string) (*os.File, error) {
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(sha) || name != path.Base(name) || strings.HasPrefix(name, ".") {
		return nil, ErrNoRelease
	}
	f, err := os.Open(c.ReleasePath(sha, name))
	if err != nil {
		return nil, ErrNoRelease
	}
	return f, nil
}
