import { useState } from "react";
import { AlertTriangle, Beer, FileCode2, Loader2, Play, Zap } from "lucide-react";
import type { JobView } from "../../../shared/api";
import { ago, shortRef, shortSha } from "../../../shared/format";
import { useApp } from "../App";
import { client } from "../lib/session";
import { usePoll } from "../lib/hooks";
import { href, navigate } from "../lib/router";
import { Empty, ErrorBanner, Loading, Notice, PageHeader, Platform, ReuseBadge, StatusIcon } from "../components/ui";

export function RecipesScreen({ query }: { query: URLSearchParams }) {
  const { repos } = useApp();
  const userRepos = repos.filter((r) => !r.readOnly);
  const repo = query.get("repo") || userRepos[0]?.name || "";
  const refs = usePoll(() => (repo ? client.refs(repo) : Promise.resolve([])), [repo], 30000);
  const defaultRef = refs.data?.find((r) => r.ref === "refs/heads/main")?.ref ?? refs.data?.[0]?.ref ?? "refs/heads/main";
  const ref = query.get("ref") || defaultRef;
  const recipe = usePoll(() => (repo && refs.data ? client.recipe(repo, ref) : Promise.resolve(undefined)), [repo, ref, !!refs.data], 20000);
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();

  async function run(force: boolean) {
    if (force && !window.confirm("Executar forçado refaz todos os jobs, mesmo os já buildados para este tree. Continuar?")) return;
    setBusy(force ? "force" : "run");
    setError(undefined);
    try {
      const res = await client.dispatch(repo, ref, force);
      navigate(`pipelines/${res.pipelineId}`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
  }

  if (!repo)
    return (
      <div className="page">
        <PageHeader title="Receitas" />
        <Empty icon={<FileCode2 size={28} />} title="Nenhum repositório">
          <p>
            Crie um em <a href={href("config")}>Configuração</a>.
          </p>
        </Empty>
      </div>
    );

  const r = recipe.data;
  const jobs = r?.jobs.filter((j) => j.kind === "build") ?? [];
  const deploys = r?.jobs.filter((j) => j.kind === "deploy") ?? [];

  return (
    <div className="page">
      <PageHeader
        title="Receitas"
        subtitle="O que o .esteira.yml de cada ref pede, onde pode rodar e o que já tem build."
        actions={
          <>
            <button className="btn btn-primary" disabled={!!busy || !r || !!r.error || !r.commit} onClick={() => void run(false)}>
              {busy === "run" ? <Loader2 size={15} className="spin" /> : <Play size={15} />} Executar agora
            </button>
            <button className="btn" disabled={!!busy || !r || !!r.error || !r.commit} onClick={() => void run(true)} title="Refaz mesmo o que já foi buildado">
              {busy === "force" ? <Loader2 size={15} className="spin" /> : <Zap size={15} />} Forçado
            </button>
          </>
        }
      />
      <div className="filters">
        <select className="input" value={repo} onChange={(e) => navigate("receitas", { repo: e.target.value }, true)} aria-label="Repositório">
          {userRepos.map((x) => (
            <option key={x.name} value={x.name}>
              {x.name}
            </option>
          ))}
        </select>
        <select className="input" value={ref} onChange={(e) => navigate("receitas", { repo, ref: e.target.value }, true)} aria-label="Ref" disabled={!refs.data?.length}>
          {(refs.data?.length ? refs.data : [{ ref, commit: "" }]).map((x) => (
            <option key={x.ref} value={x.ref}>
              {shortRef(x.ref)}
            </option>
          ))}
        </select>
        {r?.commit && (
          <span className="faint small mono">
            {shortSha(r.commit)} · tree {shortSha(r.tree)}
          </span>
        )}
      </div>
      <ErrorBanner error={error} />
      <ErrorBanner error={refs.error ?? recipe.error} />
      {refs.data && refs.data.length === 0 ? (
        <Empty icon={<FileCode2 size={28} />} title="Repositório vazio">
          <p>Faça o primeiro push para ver a receita.</p>
        </Empty>
      ) : !r ? (
        <Loading />
      ) : r.error ? (
        <Notice tone="warn">
          <div>
            <strong>Não foi possível ler a receita.</strong> <span className="mono small">{r.error}</span>
          </div>
        </Notice>
      ) : (
        <>
          <JobTable title="Jobs" jobs={jobs} />
          {deploys.length > 0 && <JobTable title="Deploys" jobs={deploys} />}
          {r.homebrew && r.homebrew.length > 0 && (
            <div className="card">
              <div className="card-title">
                <Beer size={16} /> Fórmulas Homebrew
              </div>
              <table className="table">
                <thead>
                  <tr>
                    <th>Fórmula</th>
                    <th>Plataformas</th>
                    <th>Publica em</th>
                  </tr>
                </thead>
                <tbody>
                  {r.homebrew.map((f) => (
                    <tr key={f.name}>
                      <td data-label="Fórmula">
                        <strong>{f.name}</strong>
                      </td>
                      <td data-label="Plataformas">
                        <div className="chips">
                          {f.platforms.map((p) => (
                            <Platform key={p} value={p} />
                          ))}
                        </div>
                      </td>
                      <td data-label="Publica em" className="faint">
                        {f.triggers || "—"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function JobTable({ title, jobs }: { title: string; jobs: JobView[] }) {
  return (
    <div className="card">
      <div className="card-title">{title}</div>
      {jobs.length === 0 ? (
        <p className="faint">Nenhum.</p>
      ) : (
        <table className="table table-jobs">
          <thead>
            <tr>
              <th>Nome</th>
              <th>Plataforma</th>
              <th>Passos</th>
              <th>Gatilhos</th>
              <th>Pode rodar em</th>
              <th>Build para este tree</th>
            </tr>
          </thead>
          <tbody>
            {jobs.map((j) => (
              <tr key={j.kind + j.name}>
                <td data-label="Nome">
                  <strong>{j.name}</strong>
                  {j.needs?.length ? <div className="faint small">precisa de {j.needs.join(", ")}</div> : null}
                  {j.image && <div className="faint small mono ellipsis" title={j.image}>{j.image}</div>}
                </td>
                <td data-label="Plataforma">
                  <Platform value={j.platform} />
                </td>
                <td data-label="Passos">
                  <ol className="step-list">
                    {j.steps.map((s, i) => (
                      <li key={i}>{s}</li>
                    ))}
                  </ol>
                  {(j.artifacts?.length || j.reports?.length || j.secrets?.length) ? (
                    <div className="faint small">
                      {j.artifacts?.length ? <div>artefatos: {j.artifacts.join(", ")}</div> : null}
                      {j.reports?.length ? <div>relatórios: {j.reports.join(", ")}</div> : null}
                      {j.secrets?.length ? <div>segredos: {j.secrets.join(", ")}</div> : null}
                    </div>
                  ) : null}
                </td>
                <td data-label="Gatilhos" className="faint">
                  {j.triggers || "todo push"}
                </td>
                <td data-label="Pode rodar em">
                  {j.runnableBy.length ? (
                    <div className="chips">
                      {j.runnableBy.map((n) => (
                        <span className="chip" key={n}>
                          {n}
                        </span>
                      ))}
                    </div>
                  ) : (
                    <span className="warn-text" title="Nenhum runner com esta plataforma">
                      <AlertTriangle size={14} /> nenhum runner
                      {j.platform.startsWith("darwin/") && <div className="faint small">rode `esteira run` no Mac</div>}
                    </span>
                  )}
                </td>
                <td data-label="Build para este tree">
                  {j.attested ? (
                    <a className="attested" href={j.attested.pipelineId ? href(`pipelines/${j.attested.pipelineId}/runs/${j.attested.id}`) : undefined}>
                      <ReuseBadge>já buildado</ReuseBadge>
                      <span className="faint small">{ago(j.attested.finishedAt ?? j.attested.createdAt)}</span>
                    </a>
                  ) : (
                    <span className="faint small">
                      <StatusIcon status="pending" size={13} /> ainda não
                    </span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
