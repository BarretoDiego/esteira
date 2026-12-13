// Package runner executes a job or deploy script, either in a hardened container
// (linux platforms) or natively (darwin platforms, only on a matching host).
package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/selfstream-hub/esteira/internal/recipe"
)

// Spec describes one execution.
type Spec struct {
	RunID     string
	Repo      string
	Platform  string // linux/amd64, darwin/arm64...
	Image     string
	Script    string
	Workspace string // host dir mounted at /workspace (or cwd for native)
	Caches    []string
	Network   bool
	CPUs      float64
	Memory    string
	Timeout   time.Duration
	Env       map[string]string
	// SecretsDir, when set, is mounted read-only at /run/secrets (deploy only).
	SecretsDir string
}

// Limits are host defaults applied when a job does not set its own.
type Limits struct {
	CPUs   float64
	Memory string
	Pids   int
}

// DockerArgs builds the `docker run` argument list. Kept pure for testing: the
// security posture of every build lives here.
func DockerArgs(s Spec, lim Limits) []string {
	cpus, mem := s.CPUs, s.Memory
	if cpus <= 0 {
		cpus = lim.CPUs
	}
	if mem == "" {
		mem = lim.Memory
	}
	pids := lim.Pids
	if pids <= 0 {
		pids = 4096
	}
	args := []string{
		"run", "--rm", "--init",
		"--name", "esteira-" + s.RunID,
		"--label", "org.selfstream.esteira.run=" + s.RunID,
		"--platform", s.Platform,
		"--pull", "missing",
		// Package managers need ownership changes inside the container; nothing else.
		"--cap-drop", "ALL",
		"--cap-add", "CHOWN", "--cap-add", "DAC_OVERRIDE", "--cap-add", "FOWNER",
		"--cap-add", "FSETID", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "KILL",
		"--security-opt", "no-new-privileges=true",
		"--pids-limit", strconv.Itoa(pids),
		"--ipc", "private",
		"--tmpfs", "/tmp:rw,exec,nosuid,size=4g",
		"-v", s.Workspace + ":/workspace",
		"-w", "/workspace",
		"-e", "HOME=/root",
	}
	if cpus > 0 {
		args = append(args, "--cpus", strconv.FormatFloat(cpus, 'f', -1, 64))
	}
	if mem != "" {
		args = append(args, "--memory", mem, "--memory-swap", mem)
	}
	if s.Network {
		args = append(args, "--network", "bridge")
	} else {
		args = append(args, "--network", "none")
	}
	for _, c := range s.Caches {
		args = append(args, "--mount", "type=volume,src="+CacheVolume(s.Repo, s.Platform, c)+",dst="+c)
	}
	if s.SecretsDir != "" {
		args = append(args, "--mount", "type=bind,src="+s.SecretsDir+",dst=/run/secrets,readonly")
	}
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+s.Env[k])
	}
	return append(args, "--entrypoint", "/bin/sh", s.Image, "-ec", s.Script)
}

// CacheVolume names the cache volume. Caches are scoped per repo and platform so a
// compromised dependency in one project cannot poison another project's cache.
func CacheVolume(repo, platform, path string) string {
	sum := sha256.Sum256([]byte(platform + "\x00" + path))
	return "esteira-cache-" + repo + "-" + hex.EncodeToString(sum[:])[:12]
}

// Exec runs spec and streams combined output to log. Docker is used for linux
// platforms; darwin runs natively and only on a darwin host of the same arch.
func Exec(ctx context.Context, s Spec, lim Limits, log io.Writer) error {
	if s.Timeout <= 0 {
		s.Timeout = time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()

	var cmd *exec.Cmd
	if strings.HasPrefix(s.Platform, "darwin/") {
		if recipe.HostPlatform() != s.Platform {
			return fmt.Errorf("platform %s cannot run on %s", s.Platform, recipe.HostPlatform())
		}
		cmd = exec.CommandContext(ctx, "/bin/sh", "-ec", s.Script)
		cmd.Dir = s.Workspace
		cmd.Env = os.Environ()
		for k, v := range s.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	} else {
		cmd = exec.CommandContext(ctx, "docker", DockerArgs(s, lim)...)
		cmd.Env = os.Environ()
		// Killing the CLI does not stop the container; remove it explicitly.
		cmd.Cancel = func() error {
			_ = exec.Command("docker", "rm", "-f", "esteira-"+s.RunID).Run()
			return cmd.Process.Kill()
		}
	}
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("tempo esgotado após %s", s.Timeout)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("saiu com código %d", ee.ExitCode())
	}
	return err
}

// Cleanup empties dir from inside a throwaway container, for files owned by
// subordinate uids that the host user cannot delete.
func Cleanup(dir, image string) error {
	return exec.Command("docker", "run", "--rm", "--network", "none", "--cap-drop", "ALL",
		"--cap-add", "DAC_OVERRIDE", "--cap-add", "FOWNER",
		"-v", dir+":/w", "--entrypoint", "/bin/sh", image, "-c", "rm -rf /w/* /w/.[!.]* /w/..?*").Run()
}

// CappedWriter stops writing after Max bytes, noting the truncation once.
type CappedWriter struct {
	W         io.Writer
	Max       int64
	n         int64
	truncated bool
}

func (c *CappedWriter) Write(p []byte) (int, error) {
	if c.n >= c.Max {
		if !c.truncated {
			c.truncated = true
			_, _ = io.WriteString(c.W, "\n[esteira] log truncated\n")
		}
		return len(p), nil
	}
	room := c.Max - c.n
	q := p
	if int64(len(q)) > room {
		q = q[:room]
	}
	n, err := c.W.Write(q)
	c.n += int64(n)
	if err != nil {
		return n, err
	}
	return len(p), nil
}

// StageSecrets copies the named secrets from dir into a fresh 0700 directory and
// returns it. Missing secrets fail the deploy instead of running half-configured.
func StageSecrets(srcDirs []string, names []string, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	for _, n := range names {
		var data []byte
		var err error
		for _, d := range srcDirs {
			data, err = os.ReadFile(filepath.Join(d, n))
			if err == nil {
				break
			}
		}
		if err != nil {
			return fmt.Errorf("segredo %q não configurado", n)
		}
		if err := os.WriteFile(filepath.Join(dst, n), data, 0o400); err != nil {
			return err
		}
	}
	return nil
}
