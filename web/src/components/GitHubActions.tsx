import { useState } from "react";
import { ChevronRight, ExternalLink, Github, RefreshCw } from "lucide-react";
import type { GitHubActionsSource, GitHubWorkflowRun, Pipeline, RunStatus } from "../../../shared/api";
import { isActive, shortSha } from "../../../shared/format";
import { client } from "../lib/session";
import { usePoll } from "../lib/hooks";
import { ErrorBanner, StatusIcon } from "./ui";

const states: Record<string, [RunStatus, string]> = {
  success: ["success", "Sucesso"],
  failure: ["failed", "Falhou"],
  startup_failure: ["failed", "Falha ao iniciar"],
  timed_out: ["failed", "Tempo esgotado"],
  cancelled: ["canceled", "Cancelado"],
  skipped: ["skipped", "Pulado"],
  neutral: ["skipped", "Neutro"],
  stale: ["skipped", "Expirado"],
  queued: ["queued", "Na fila"],
  pending: ["queued", "Pendente"],
  requested: ["queued", "Solicitado"],
  waiting: ["queued", "Aguardando"],
  action_required: ["queued", "Requer ação"],
  in_progress: ["running", "Em execução"],
  completed: ["skipped", "Concluído"],
};

function ActionStatus({ status, conclusion }: { status: string; conclusion: string }) {
  const value = conclusion || status;
  const [style, label] = states[value] ?? ["queued", value || "Sem status"];
  return <span className={`pill pill-${style}`}><StatusIcon status={style} size={13} />{label}</span>;
}

export function GitHubActions({ pipeline }: { pipeline: Pipeline }) {
  const [refresh, setRefresh] = useState(0);
  const sources = usePoll(() => client.githubActions(pipeline.id), [pipeline.id], (items) => {
    const justFinished = Date.now() - Date.parse(pipeline.finishedAt ?? "") < 5 * 60_000;
    const waitingForGitHub = items?.some((item) => item.runs.some((run) => run.status !== "completed"));
    return isActive(pipeline.status) || justFinished || waitingForGitHub ? 120_000 : 0;
  });

  return (
    <section className="card action-panel" aria-labelledby="github-actions-title">
      <div className="row gap wrap">
        <h2 className="card-title grow" id="github-actions-title"><Github size={17} /> GitHub Actions</h2>
        <button className="btn btn-sm" type="button" onClick={() => {
          sources.reload();
          setRefresh((value) => value + 1);
        }}>
          <RefreshCw size={13} /> Atualizar
        </button>
      </div>
      <p className="small muted">
        Workflows do mesmo commit <code title={pipeline.commit}>{shortSha(pipeline.commit)}</code> nos espelhos GitHub.
      </p>
      <ErrorBanner error={sources.error} onRetry={sources.reload} />
      {sources.loading && <p className="small faint" role="status">Consultando workflows…</p>}
      {sources.data?.length === 0 && <p className="small faint">Nenhum espelho GitHub configurado para este repositório.</p>}
      {sources.data?.map((source) => (
        <div className="action-source" key={source.mirror}>
          <h3 className="small">{source.repository || source.mirror}</h3>
          {source.error && (
            <p className="small st-failed">
              {source.error}. Em repositórios privados, o token do espelho precisa de leitura de Actions.
            </p>
          )}
          {!source.error && source.runs.length === 0 && <p className="small faint">Nenhum workflow registrado para este commit.</p>}
          <ul className="action-list">
            {source.runs.map((run) => <Workflow key={run.id} run={run} source={source} pipelineId={pipeline.id} refresh={refresh} />)}
          </ul>
          {source.total > source.runs.length && <p className="small faint">Exibindo {source.runs.length} dos {source.total} workflows.</p>}
        </div>
      ))}
    </section>
  );
}

function Workflow({ run, source, pipelineId, refresh }: { run: GitHubWorkflowRun; source: GitHubActionsSource; pipelineId: string; refresh: number }) {
  const [open, setOpen] = useState(false);
  const attempt = run.run_attempt || 1;
  const url = `https://github.com/${source.repository}/actions/runs/${run.id}`;
  return (
    <li className="action-item">
      <div className="action-row">
        <button type="button" className="action-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
          <ChevronRight size={15} />
          <span className="grow">
            <strong>{run.name || "Workflow"}</strong>
            <span className="action-meta faint small">
              #{run.id}{run.event && ` / ${run.event}`}{run.head_branch && ` / ${run.head_branch}`}{attempt > 1 && ` / tentativa ${attempt}`}
            </span>
          </span>
        </button>
        <ActionStatus status={run.status} conclusion={run.conclusion} />
        <a className="icon-btn" href={url} target="_blank" rel="noreferrer" title="Abrir workflow no GitHub" aria-label={`Abrir ${run.name || "workflow"} no GitHub`}>
          <ExternalLink size={15} />
        </a>
      </div>
      {open && <WorkflowJobs key={attempt} pipelineId={pipelineId} mirror={source.mirror} run={run} attempt={attempt} refresh={refresh} />}
    </li>
  );
}

function WorkflowJobs({ pipelineId, mirror, run, attempt, refresh }: { pipelineId: string; mirror: string; run: GitHubWorkflowRun; attempt: number; refresh: number }) {
  const result = usePoll(() => client.githubActionJobs(pipelineId, mirror, run.id, attempt), [pipelineId, mirror, run.id, attempt, run.status, refresh],
    run.status === "completed" ? 0 : 120_000);
  return (
    <div className="action-jobs">
      <ErrorBanner error={result.error} onRetry={result.reload} />
      {result.loading && <p className="small faint" role="status">Consultando jobs…</p>}
      {result.data?.jobs.length === 0 && <p className="small faint">Nenhum job registrado nesta tentativa.</p>}
      {result.data && result.data.jobs.length > 0 && (
        <ul className="action-list">
          {result.data.jobs.map((job) => (
            <li className="action-job" key={job.id}>
              <span className="grow">
                {job.name}
                <span className="action-meta faint small">{job.runner_name || "Runner não informado"}</span>
              </span>
              <ActionStatus status={job.status} conclusion={job.conclusion} />
            </li>
          ))}
        </ul>
      )}
      {result.data && result.data.total > result.data.jobs.length && (
        <p className="small faint">Exibindo {result.data.jobs.length} dos {result.data.total} jobs.</p>
      )}
    </div>
  );
}
