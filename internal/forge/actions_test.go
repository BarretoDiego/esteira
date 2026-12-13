package forge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListGitHubActionsCorrelatesCommit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("got %s, want GET", r.Method)
		}
		switch r.URL.Path {
		case "/repos/owner/repo/actions/runs":
			if r.URL.Query().Get("head_sha") != "commit-a" {
				t.Errorf("unexpected head_sha: %s", r.URL.RawQuery)
			}
			if r.Header.Get("Authorization") != "" {
				http.Error(w, "Actions permission missing", http.StatusForbidden)
				return
			}
			fmt.Fprint(w, `{"total_count":2,"workflow_runs":[{"id":12,"head_sha":"commit-a","run_attempt":2,"status":"completed","conclusion":"success"},{"id":13,"head_sha":"commit-b"}]}`)
		case "/repos/owner/repo/actions/runs/12/attempts/2":
			fmt.Fprint(w, `{"id":12,"head_sha":"commit-a","run_attempt":2}`)
		case "/repos/owner/repo/actions/runs/12/attempts/2/jobs":
			fmt.Fprint(w, `{"total_count":1,"jobs":[{"id":23,"name":"build","runner_name":"self-hosted","status":"completed","conclusion":"failure"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := &Client{HTTP: server.Client(), GitHubAPI: server.URL}
	ctx := context.Background()
	runs, err := c.ListWorkflowRuns(ctx, "owner/repo", "status-only", "commit-a")
	if err != nil || len(runs.Runs) != 1 || runs.Runs[0].Attempt != 2 || runs.Runs[0].Conclusion != "success" {
		t.Fatalf("run lookup got %#v, %v", runs, err)
	}
	jobs, err := c.ListWorkflowJobs(ctx, "owner/repo", "", "commit-a", 12, 2)
	if err != nil || len(jobs.Jobs) != 1 || jobs.Jobs[0].Runner != "self-hosted" || jobs.Jobs[0].Conclusion != "failure" {
		t.Fatalf("job lookup got %#v, %v", jobs, err)
	}
	if _, err := c.ListWorkflowJobs(ctx, "owner/repo", "", "commit-b", 12, 2); err == nil {
		t.Fatal("read jobs of a workflow associated with a different commit")
	}
}
