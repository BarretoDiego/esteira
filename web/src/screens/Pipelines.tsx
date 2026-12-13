import { GitCommitHorizontal, PlayCircle, Recycle, Timer, User } from "lucide-react";
import type { PipelineSummary, RunStatus } from "../../../shared/api";
import { ago, isActive, shortRef, shortSha, triggerLabel } from "../../../shared/format";
import { useApp } from "../App";
import { client } from "../lib/session";
import { usePoll, useTick } from "../lib/hooks";
import { href, navigate } from "../lib/router";
import { Command, dur, Empty, ErrorBanner, Loading, PageHeader, StatusIcon } from "../components/ui";

const STATUSES: { value: RunStatus | ""; label: string }[] = [
  { value: "", label: "Todos os status" },
  { value: "running", label: "Rodando" },
  { value: "queued", label: "Na fila" },
  { value: "success", label: "Sucesso" },
  { value: "failed", label: "Falhou" },
  { value: "canceled", label: "Cancelado" },
  { value: "skipped", label: "Pulado" },
];

export function PipelinesScreen({ query }: { query: URLSearchParams }) {
  const { repos } = useApp();
  const repo = query.get("repo") ?? "";
  const status = (query.get("status") ?? "") as RunStatus | "";
  const now = useTick();
  const list = usePoll(
    () => client.pipelines({ repo: repo || undefined, status: status || undefined, limit: 60 }),
    [repo, status],
    (d) => (d?.some((p) => isActive(p.status)) ? 3000 : 15000),
  );
  const setFilter = (k: "repo" | "status", v: string) =>
    navigate("pipelines", { repo: k === "repo" ? v : repo, status: k === "status" ? v : status }, true);
  const userRepos = repos.filter((r) => !r.readOnly);

  return (
    <div className="page">
      <PageHeader
        title={repo ? repo : "Execuções"}
        subtitle={repo ? "Execuções deste repositório" : "Cada push, reexecução ou disparo manual vira uma execução."}
      />
      <div className="filters">
        <select className="input" value={repo} onChange={(e) => setFilter("repo", e.target.value)} aria-label="Repositório">
          <option value="">Todos os repositórios</option>
          {userRepos.map((r) => (
            <option key={r.name} value={r.name}>
              {r.name}
            </option>
          ))}
        </select>
        <select className="input" value={status} onChange={(e) => setFilter("status", e.target.value)} aria-label="Status">
          {STATUSES.map((s) => (
            <option key={s.value} value={s.value}>
              {s.label}
            </option>
          ))}
        </select>
        {list.data && <span className="faint small">{list.data.length} execuções</span>}
      </div>
      <ErrorBanner error={list.error} onRetry={list.reload} />
      {list.loading && !list.data ? (
        <Loading />
      ) : list.data && list.data.length === 0 ? (
        <Empty icon={<PlayCircle size={28} />} title={repo || status ? "Nenhuma execução com esses filtros" : "Nenhuma execução ainda"}>
          {userRepos.length > 0 ? (
            <>
              <p>Configure o remote e faça um push:</p>
              <Command cmd={`esteira remote add ${repo || userRepos[0].name}`} />
              <Command cmd="git push esteira main" />
            </>
          ) : (
            <p>
              Crie um repositório em <a href={href("config")}>Configuração</a> para começar.
            </p>
          )}
        </Empty>
      ) : (
        <div className="list">
          {list.data?.map((p) => <PipelineRow key={p.id} p={p} now={now} />)}
        </div>
      )}
    </div>
  );
}

function PipelineRow({ p, now }: { p: PipelineSummary; now: number }) {
  const allReused = p.jobs > 0 && p.reused === p.jobs;
  const title = p.message.split("\n")[0] || "(sem mensagem)";
  return (
    <a className="prow" href={href(`pipelines/${p.id}`)}>
      <div className="prow-icon">
        <StatusIcon status={p.status} size={18} />
      </div>
      <div className="prow-main">
        <div className="prow-title ellipsis" title={p.message}>
          {title}
        </div>
        <div className="prow-meta">
          <span className="repo-tag">{p.repo}</span>
          <span className="ref-tag">{shortRef(p.ref)}</span>
          <span className="mono faint">
            <GitCommitHorizontal size={13} /> {shortSha(p.commit)}
          </span>
          <span className="faint">
            <User size={12} /> {triggerLabel[p.trigger] ?? p.trigger} por {p.actor || p.author || "—"}
          </span>
        </div>
      </div>
      <div className="prow-counts">
        <span className="count">{p.jobs} {p.jobs === 1 ? "job" : "jobs"}</span>
        {p.reused > 0 && (
          <span className={`count count-reused ${allReused ? "strong" : ""}`} title="Jobs que não foram refeitos: o mesmo tree já tinha build">
            <Recycle size={12} /> {p.reused} {p.reused === 1 ? "reaproveitado" : "reaproveitados"}
          </span>
        )}
        {p.failedJobs > 0 && (
          <span className="count count-failed">
            {p.failedJobs} {p.failedJobs === 1 ? "falha" : "falhas"}
          </span>
        )}
        {p.skipped > 0 && <span className="count count-muted">{p.skipped} sem runner</span>}
        {p.active > 0 && <span className="count count-running">{p.active} ativos</span>}
      </div>
      <div className="prow-time">
        <span title="Duração">
          <Timer size={13} /> {dur(p.durationMs, !isActive(p.status))}
        </span>
        <span className="faint" title={new Date(p.createdAt).toLocaleString("pt-BR")}>
          {ago(p.createdAt, now)}
        </span>
      </div>
    </a>
  );
}
