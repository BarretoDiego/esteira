package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"

	"github.com/selfstream-hub/esteira/internal/forge"
	"github.com/selfstream-hub/esteira/internal/store"
)

type githubActionsView struct {
	Mirror     string              `json:"mirror"`
	Repository string              `json:"repository"`
	Total      int                 `json:"total"`
	Runs       []forge.WorkflowRun `json:"runs"`
	Error      string              `json:"error,omitempty"`
}

func (s *Server) actionSources(w http.ResponseWriter, r *http.Request) (store.Pipeline, []store.Mirror, bool) {
	st := s.ctl.Store()
	p, err := st.GetPipeline(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "Execução não encontrada.")
		return p, nil, false
	}
	mirrors, err := st.Mirrors(r.Context(), p.Repo)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Não foi possível ler os espelhos.")
		return p, nil, false
	}
	return p, mirrors, true
}

func (s *Server) githubActions(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	p, mirrors, ok := s.actionSources(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out := []githubActionsView{}
	for _, m := range mirrors {
		if m.Kind != "github" {
			continue
		}
		repo, err := forge.GitHubRepository(m.URL)
		item := githubActionsView{Mirror: m.Name, Repository: repo, Runs: []forge.WorkflowRun{}}
		if err == nil {
			var runs forge.WorkflowRuns
			runs, err = s.ctl.GitHubWorkflows(ctx, m, p.Commit)
			if err == nil {
				item.Total, item.Runs = runs.Total, runs.Runs
			}
		}
		if err != nil {
			item.Error = err.Error()
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}

func (s *Server) githubActionJobs(w http.ResponseWriter, r *http.Request, _ *pairing.PairedDevice) {
	id, idErr := strconv.ParseInt(r.PathValue("run"), 10, 64)
	attempt, attemptErr := strconv.Atoi(r.PathValue("attempt"))
	if idErr != nil || attemptErr != nil || id < 1 || attempt < 1 {
		writeErr(w, http.StatusBadRequest, "bad_request", "Execução ou tentativa inválida.")
		return
	}
	p, mirrors, ok := s.actionSources(w, r)
	if !ok {
		return
	}
	for _, m := range mirrors {
		if m.Kind != "github" || m.Name != r.PathValue("mirror") {
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		jobs, err := s.ctl.GitHubWorkflowJobs(ctx, m, p.Commit, id, attempt)
		if err != nil {
			writeErr(w, http.StatusBadGateway, "github_actions", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"total": jobs.Total, "jobs": jobs.Jobs})
		return
	}
	writeErr(w, http.StatusNotFound, "not_found", "Espelho GitHub não encontrado.")
}
