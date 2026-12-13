// Package gitx wraps the git CLI. Every call passes arguments as a slice (no shell),
// validates refs and object names first, and disables hooks and credential prompts.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// ZeroSHA is what git reports as the old/new value of a created/deleted ref.
const ZeroSHA = "0000000000000000000000000000000000000000"

var (
	shaRe  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	refRe  = regexp.MustCompile(`^refs/(heads|tags)/[A-Za-z0-9._/@+-]{1,200}$`)
	repoRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// ValidSHA reports whether s is a full SHA-1 or SHA-256 object name.
func ValidSHA(s string) bool { return shaRe.MatchString(s) }

// ValidRef accepts branch and tag refs without traversal or option-like segments.
func ValidRef(ref string) bool {
	return refRe.MatchString(ref) && !strings.Contains(ref, "..") && !strings.Contains(ref, "//") &&
		!strings.HasSuffix(ref, "/") && !strings.HasSuffix(ref, ".lock")
}

// ValidRepoName is the slug used in URLs and on disk.
func ValidRepoName(name string) bool {
	return repoRe.MatchString(name) && !strings.Contains(name, "..") && !strings.HasSuffix(name, ".git")
}

// Git runs git with a fixed, minimal environment. Dir is the repository (bare or worktree).
type Git struct {
	Dir string
	// Env is appended to the base environment (e.g. GIT_SSH_COMMAND for mirrors).
	Env []string
}

func (g Git) cmd(ctx context.Context, args ...string) *exec.Cmd {
	full := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "protocol.file.allow=never"}, args...)
	c := exec.CommandContext(ctx, "git", full...)
	c.Dir = g.Dir
	c.Env = append(baseEnv(), g.Env...)
	return c
}

func baseEnv() []string {
	env := []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
	for _, k := range []string{"PATH", "HOME", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Output runs git and returns trimmed stdout, with stderr folded into the error.
func (g Git) Output(ctx context.Context, args ...string) (string, error) {
	var out, errb bytes.Buffer
	c := g.cmd(ctx, args...)
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// Tree resolves the tree object of a commit-ish.
func (g Git) Tree(ctx context.Context, rev string) (string, error) {
	return g.Output(ctx, "rev-parse", "--verify", "--end-of-options", rev+"^{tree}")
}

// Commit resolves a commit-ish to its full SHA.
func (g Git) Commit(ctx context.Context, rev string) (string, error) {
	return g.Output(ctx, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
}

// ReadFile returns a file at a commit, or (nil, nil) when it does not exist.
func (g Git) ReadFile(ctx context.Context, commit, path string) ([]byte, error) {
	if !ValidSHA(commit) {
		return nil, errors.New("invalid commit")
	}
	if _, err := g.Output(ctx, "cat-file", "-e", commit+":"+path); err != nil {
		return nil, nil
	}
	var out, errb bytes.Buffer
	c := g.cmd(ctx, "cat-file", "blob", commit+":"+path)
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("git cat-file: %w: %s", err, errb.String())
	}
	return out.Bytes(), nil
}

// Refs returns ref name -> object SHA for branches and tags.
func (g Git) Refs(ctx context.Context) (map[string]string, error) {
	out, err := g.Output(ctx, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/tags")
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if sha, ref, ok := strings.Cut(line, " "); ok {
			refs[ref] = sha
		}
	}
	return refs, nil
}

// Export writes the tree of commit into dir without .git metadata, using git archive
// piped into an in-process tar extractor that refuses paths escaping dir.
func (g Git) Export(ctx context.Context, commit, dir string) error {
	if !ValidSHA(commit) {
		return errors.New("invalid commit")
	}
	c := g.cmd(ctx, "archive", "--format=tar", commit)
	stdout, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	var errb bytes.Buffer
	c.Stderr = &errb
	if err := c.Start(); err != nil {
		return err
	}
	exErr := ExtractTar(stdout, dir)
	_, _ = io.Copy(io.Discard, stdout)
	if err := c.Wait(); err != nil {
		return fmt.Errorf("git archive: %w: %s", err, errb.String())
	}
	return exErr
}

// IsClean reports whether a worktree has no staged, unstaged or untracked changes.
func (g Git) IsClean(ctx context.Context) (bool, error) {
	out, err := g.Output(ctx, "status", "--porcelain", "--untracked-files=normal")
	return out == "", err
}

// InitBare creates a hardened bare repository for push ingress.
func InitBare(ctx context.Context, dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	g := Git{Dir: filepath.Dir(dir)}
	if _, err := g.Output(ctx, "init", "--bare", "--quiet", dir); err != nil {
		return err
	}
	_ = os.RemoveAll(filepath.Join(dir, "hooks"))
	b := Git{Dir: dir}
	for _, kv := range [][2]string{
		{"http.receivepack", "true"},
		{"http.uploadpack", "true"},
		{"receive.fsckObjects", "true"},
		{"transfer.fsckObjects", "true"},
		{"receive.denyNonFastForwards", "false"},
		{"receive.denyDeleteCurrent", "warn"},
		{"core.hooksPath", "/dev/null"},
		{"uploadpack.allowFilter", "true"},
	} {
		if _, err := b.Output(ctx, "config", kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}
