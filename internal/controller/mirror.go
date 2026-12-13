package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/store"
)

func (c *Controller) mirrorToken(m store.Mirror) string {
	if !mirrorSecretRe.MatchString(m.StatusTokenSecret) {
		return ""
	}
	for _, dir := range c.SecretsDirs(m.Repo) {
		if b, err := os.ReadFile(filepath.Join(dir, m.StatusTokenSecret)); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func (c *Controller) GitHubWorkflows(ctx context.Context, m store.Mirror, commit string) (forge.WorkflowRuns, error) {
	repo, err := forge.GitHubRepository(m.URL)
	if err != nil {
		return forge.WorkflowRuns{}, err
	}
	return c.forge.ListWorkflowRuns(ctx, repo, c.mirrorToken(m), commit)
}

func (c *Controller) GitHubWorkflowJobs(ctx context.Context, m store.Mirror, commit string, id int64, attempt int) (forge.WorkflowJobs, error) {
	repo, err := forge.GitHubRepository(m.URL)
	if err != nil {
		return forge.WorkflowJobs{}, err
	}
	return c.forge.ListWorkflowJobs(ctx, repo, c.mirrorToken(m), commit, id, attempt)
}

var (
	mirrorRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	mirrorSecretRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// ValidateMirror checks a mirror definition before it is stored.
func ValidateMirror(m store.Mirror) error {
	if !mirrorRe.MatchString(m.Name) {
		return errors.New("invalid mirror name")
	}
	if !strings.HasPrefix(m.URL, "git@") && !strings.HasPrefix(m.URL, "ssh://") {
		return errors.New("mirror url must be ssh (git@host:owner/repo.git); credentials never go in URLs")
	}
	if strings.ContainsAny(m.URL, " \t\n'\"`$;|&") || strings.HasPrefix(m.URL, "-") {
		return errors.New("invalid characters in mirror url")
	}
	switch m.Kind {
	case "github", "bitbucket":
		if _, _, _, err := forge.ParseRemote(m.URL); err != nil {
			return err
		}
	case "git":
		if m.StatusTokenSecret != "" {
			return errors.New("status tokens need kind github or bitbucket")
		}
	default:
		return errors.New("kind must be github, bitbucket or git")
	}
	if !mirrorSecretRe.MatchString(m.SSHKeySecret) {
		return errors.New("sshKeySecret is required")
	}
	if m.StatusTokenSecret != "" && !mirrorSecretRe.MatchString(m.StatusTokenSecret) {
		return errors.New("invalid statusTokenSecret")
	}
	return nil
}
