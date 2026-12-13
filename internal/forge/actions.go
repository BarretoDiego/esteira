package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const actionsPageSize = 100

type WorkflowRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Attempt    int    `json:"run_attempt"`
	HeadSHA    string `json:"head_sha"`
	HeadBranch string `json:"head_branch"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	CreatedAt  string `json:"created_at"`
}

type WorkflowRuns struct {
	Total int           `json:"total_count"`
	Runs  []WorkflowRun `json:"workflow_runs"`
}

type WorkflowJob struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Runner     string `json:"runner_name"`
}

type WorkflowJobs struct {
	Total int           `json:"total_count"`
	Jobs  []WorkflowJob `json:"jobs"`
}

// GitHubRepository returns the owner/repo for a configured GitHub remote.
func GitHubRepository(remote string) (string, error) {
	host, owner, repo, err := ParseRemote(remote)
	if err != nil || host != "github.com" || owner == "." || owner == ".." || repo == "." || repo == ".." {
		return "", errors.New("espelho GitHub inválido")
	}
	return owner + "/" + repo, nil
}

// ListWorkflowRuns returns the newest workflows for this exact commit.
func (c *Client) ListWorkflowRuns(ctx context.Context, repository, token, commit string) (WorkflowRuns, error) {
	out := WorkflowRuns{Runs: []WorkflowRun{}}
	path := fmt.Sprintf("/repos/%s/actions/runs?per_page=%d&head_sha=%s", repository, actionsPageSize, url.QueryEscape(commit))
	if err := c.getActions(ctx, path, token, &out); err != nil {
		return WorkflowRuns{}, err
	}
	matching := make([]WorkflowRun, 0, len(out.Runs))
	for _, run := range out.Runs {
		if run.HeadSHA == commit {
			matching = append(matching, run)
		}
	}
	out.Runs = matching
	return out, nil
}

// ListWorkflowJobs verifies the commit before reading the jobs of this attempt.
func (c *Client) ListWorkflowJobs(ctx context.Context, repository, token, commit string, id int64, attempt int) (WorkflowJobs, error) {
	base := fmt.Sprintf("/repos/%s/actions/runs/%d/attempts/%d", repository, id, attempt)
	var run WorkflowRun
	if err := c.getActions(ctx, base, token, &run); err != nil {
		return WorkflowJobs{}, err
	}
	if run.HeadSHA != commit {
		return WorkflowJobs{}, errors.New("este workflow pertence a outro commit")
	}
	out := WorkflowJobs{Jobs: []WorkflowJob{}}
	err := c.getActions(ctx, fmt.Sprintf("%s/jobs?per_page=%d", base, actionsPageSize), token, &out)
	return out, err
}

type actionsHTTPError int

func (e actionsHTTPError) Error() string {
	return fmt.Sprintf("GitHub Actions retornou HTTP %d", e)
}

func (c *Client) getActions(ctx context.Context, path, token string, result any) error {
	err := c.getActionsJSON(ctx, path, token, result)
	var status actionsHTTPError
	if token != "" && errors.As(err, &status) &&
		(status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound) {
		publicErr := c.getActionsJSON(ctx, path, "", result)
		if publicErr == nil {
			return nil
		}
	}
	return err
}

func (c *Client) getActionsJSON(ctx context.Context, path, token string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.GitHubAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "esteira")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errors.New("falha ao conectar ao GitHub Actions")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return actionsHTTPError(resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result); err != nil {
		return errors.New("resposta inválida do GitHub Actions")
	}
	return nil
}
