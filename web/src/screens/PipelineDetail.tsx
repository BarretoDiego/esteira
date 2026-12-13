import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowDown, ArrowLeft, GitBranch, GitCommitHorizontal, Loader2, RefreshCw, Recycle, Square, Timer, User, Zap } from "lucide-react";
import type { MirrorResult, PipelineDetail, PipelineSummary, RunView } from "../../../shared/api";
import { ago, duration, isActive, runnerLabel, runProgress, shortRef, shortSha, statusLabel, triggerLabel, waitsForDevice } from "../../../shared/format";
import { useApp } from "../App";
import { client } from "../lib/session";
import { useMedia, usePoll, useTick } from "../lib/hooks";
import { href, navigate } from "../lib/router";
import { JobPanel } from "../components/JobPanel";
import { GitHubActions } from "../components/GitHubActions";
import { CopyButton, dur, Empty, ErrorBanner, Loading, Platform, ReuseBadge, StatusIcon, StatusPill } from "../components/ui";

export function PipelineScreen({ id, runId }: { id: string; runId?: string }) {
  const now = useTick(5000);
  const detail = usePoll(() => client.pipeline(id), [id], (d) => (d && (isActive(d.pipeline.status) || d.runs.some((r) => isActive(r.status))) ? 2500 : 15000));
  const d = detail.data;

  if (detail.loading && !d) return <div className="page"><Loading /></div>;
  if (!d)
    return (
      <div className="page">
        <BackLink />
        <ErrorBanner error={detail.error ?? "Execução não encontrada."} onRetry={detail.reload} />
      </div>
    );
  const selected = runId ? d.runs.find((r) => r.id === runId) : undefined;
  return (
    <div className="page">
      <BackLink repo={d.pipeline.repo} />
      <Header p={d.pipeline} now={now} reload={detail.reload} />
      <ErrorBanner error={detail.error} />
      <Graph d={d} selected={runId} />
      {selected ? (
        <JobPanel
          key={selected.id}
          run={selected}
          pipeline={d.pipeline}
          onClose={() => navigate(`pipelines/${id}`)}
          onChanged={detail.reload}
        />
      ) : (
        d.runs.length > 0 && <p className="hint faint">Clique num job para ver os passos, o log, os testes e os artefatos.</p>
      )}
      <GitHubActions pipeline={d.pipeline} />
    </div>
  );
}

function BackLink({ repo }: { repo?: string }) {
  return (
    <a className="back" href={href("pipelines", repo ? { repo } : undefined)}>
      <ArrowLeft size={15} /> {repo ? `Execuções de ${repo}` : "Execuções"}
    </a>
  );
}

function Header({ p, now, reload }: { p: PipelineSummary; now: number; reload: () => void }) {
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const active = isActive(p.status) || p.active > 0;
  const local = p.trigger === "local";
  const [title, ...rest] = p.message.split("\n");
  const body = rest.join("\n").trim();

  async function rerun(force: boolean) {
    if (force && !window.confirm("Reexecutar forçado refaz todos os jobs, mesmo os que já têm build para este tree. Continuar?")) return;
    setBusy(force ? "force" : "rerun");
    setError(undefined);
    try {
      const res = await client.rerun(p.id, force);
      navigate(`pipelines/${res.pipelineId}`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
  }

  async function cancel() {
    setBusy("cancel");
    setError(undefined);
    try {
      await client.cancelPipeline(p.id);
      reload();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="pheader">
      <div className="pheader-top">
        <StatusIcon status={p.status} size={26} />
        <div className="pheader-title">
          <h1 title={p.message}>{title || "(sem mensagem)"}</h1>
          <div className="pheader-meta">
            <span className="repo-tag">{p.repo}</span>
            <span className="ref-tag">
              <GitBranch size={12} /> {shortRef(p.ref)}
            </span>
            <span className="mono" title={p.commit}>
              <GitCommitHorizontal size={13} /> {shortSha(p.commit)}
              <CopyButton text={p.commit} label="Copiar SHA" />
            </span>
            {p.author && <span title="Autor do commit">{p.author}</span>}
          </div>
        </div>
        <div className="pheader-actions">
          {active ? (
            <button className="btn btn-danger" onClick={() => void cancel()} disabled={!!busy}>
              {busy === "cancel" ? <Loader2 size={15} className="spin" /> : <Square size={14} />} Cancelar
            </button>
          ) : null}
          <button className="btn" onClick={() => void rerun(false)} disabled={!!busy || local} title={local ? "Execuções locais rodam no aparelho: use esteira run --force lá" : "Roda de novo; jobs já buildados para este tree são reaproveitados"}>
            {busy === "rerun" ? <Loader2 size={15} className="spin" /> : <RefreshCw size={15} />} Reexecutar
          </button>
          <button className="btn" onClick={() => void rerun(true)} disabled={!!busy || local} title="Refaz todos os jobs, mesmo os que já têm build">
            {busy === "force" ? <Loader2 size={15} className="spin" /> : <Zap size={15} />} <span>Forçado</span>
          </button>
        </div>
      </div>
      {local && active && p.cancelRequested && <p className="hint faint">Cancelamento pedido: o aparelho interrompe o job na próxima consulta (até 3 s).</p>}
      {body && <pre className="commit-body">{body}</pre>}
      <div className="pheader-stats">
        <StatusPill status={p.status} />
        <span>
          <User size={13} /> {triggerLabel[p.trigger] ?? p.trigger} por <strong>{p.actor || "—"}</strong>
        </span>
        <span title={new Date(p.createdAt).toLocaleString("pt-BR")}>{ago(p.createdAt, now)}</span>
        <span>
          <Timer size={13} /> {dur(p.durationMs, !active)}
        </span>
        <span>
          {p.jobs} {p.jobs === 1 ? "job" : "jobs"}
        </span>
        {p.reused > 0 && (
          <ReuseBadge>
            {p.reused === p.jobs ? "Tudo reaproveitado" : `${p.reused} reaproveitado${p.reused > 1 ? "s" : ""}`}
          </ReuseBadge>
        )}
        {p.failedJobs > 0 && <span className="pill pill-failed">{p.failedJobs} com falha</span>}
      </div>
      <ErrorBanner error={error} />
    </div>
  );
}

// ---- Graph: Build → Deploy → Espelhos ----

type Node =
  | { kind: "run"; key: string; run: RunView }
  | { kind: "mirror"; key: string; name: string; result?: MirrorResult; pending: boolean };

interface Edge {
  from: string;
  to: string;
  dim: boolean;
}

function Graph({ d, selected }: { d: PipelineDetail; selected?: string }) {
  const { repos } = useApp();
  const narrow = useMedia("(max-width: 760px)");
  const builds = d.runs.filter((r) => r.kind === "build");
  const deploys = d.runs.filter((r) => r.kind === "deploy");
  const p = d.pipeline;

  // Deploy → job links: the run does not carry `needs`, so read it from the recipe at this ref.
  const recipe = usePoll(
    () => (deploys.length ? client.recipe(p.repo, p.ref).catch(() => undefined) : Promise.resolve(undefined)),
    [p.repo, p.ref, deploys.length > 0],
    0,
  );
  const needs = useMemo(() => {
    const m = new Map<string, string[]>();
    for (const j of recipe.data?.jobs ?? []) if (j.kind === "deploy" && j.needs?.length) m.set(j.name, j.needs);
    return m;
  }, [recipe.data]);

  const configured = repos.find((r) => r.name === p.repo)?.mirrors ?? [];
  const mirrorNames = Array.from(new Set([...configured.map((m) => m.name), ...p.mirrors.map((m) => m.name)]));
  const done = !isActive(p.status);

  // Execution order: builds, then the mirror push (so the forge has the commit), then deploys.
  const cols: { title: string; nodes: Node[] }[] = [
    { title: "Build", nodes: builds.map((r) => ({ kind: "run" as const, key: r.id, run: r })) },
    {
      title: "Espelhos",
      nodes: mirrorNames.map((n) => {
        const result = p.mirrors.find((m) => m.name === n);
        return { kind: "mirror" as const, key: "mirror:" + n, name: n, result, pending: !result && !done };
      }),
    },
    { title: "Deploy", nodes: deploys.map((r) => ({ kind: "run" as const, key: r.id, run: r })) },
  ].filter((c) => c.nodes.length > 0);

  const edges: Edge[] = [];
  for (const dep of deploys) {
    const need = needs.get(dep.name);
    const src = need ? builds.filter((b) => need.includes(b.name)) : builds;
    for (const b of src) edges.push({ from: b.id, to: dep.id, dim: !need && builds.length > 1 });
  }
  for (const n of mirrorNames) for (const b of builds) edges.push({ from: b.id, to: "mirror:" + n, dim: false });

  if (cols.length === 0)
    return (
      <Empty title="Nenhum job nesta execução">
        <p>O <code>.esteira.yml</code> deste commit não tem jobs para este gatilho, ou a receita não pôde ser lida.</p>
      </Empty>
    );

  return <GraphCanvas cols={cols} edges={edges} selected={selected} pipelineId={p.id} narrow={narrow} />;
}

function GraphCanvas({ cols, edges, selected, pipelineId, narrow }: { cols: { title: string; nodes: Node[] }[]; edges: Edge[]; selected?: string; pipelineId: string; narrow: boolean }) {
  const wrap = useRef<HTMLDivElement>(null);
  const refs = useRef(new Map<string, HTMLElement>());
  const [paths, setPaths] = useState<{ d: string; dim: boolean; key: string }[]>([]);
  const [size, setSize] = useState({ w: 0, h: 0 });

  const measure = useCallback(() => {
    const el = wrap.current;
    if (!el || narrow) {
      setPaths((p) => (p.length ? [] : p));
      return;
    }
    const base = el.getBoundingClientRect();
    const out: { d: string; dim: boolean; key: string }[] = [];
    for (const e of edges) {
      const a = refs.current.get(e.from)?.getBoundingClientRect();
      const b = refs.current.get(e.to)?.getBoundingClientRect();
      if (!a || !b) continue;
      const x1 = a.right - base.left + el.scrollLeft;
      const y1 = a.top + a.height / 2 - base.top;
      const x2 = b.left - base.left + el.scrollLeft;
      const y2 = b.top + b.height / 2 - base.top;
      const mx = (x1 + x2) / 2;
      out.push({ key: `${e.from}>${e.to}`, dim: e.dim, d: `M${x1},${y1} C${mx},${y1} ${mx},${y2} ${x2},${y2}` });
    }
    const w = el.scrollWidth;
    const h = el.scrollHeight;
    setSize((s) => (s.w === w && s.h === h ? s : { w, h }));
    setPaths((prev) => (JSON.stringify(prev) === JSON.stringify(out) ? prev : out));
  }, [edges, narrow]);

  useLayoutEffect(measure);
  useEffect(() => {
    const el = wrap.current;
    if (!el) return;
    const ro = new ResizeObserver(() => measure());
    ro.observe(el);
    return () => ro.disconnect();
  }, [measure]);

  return (
    <div className="graph-wrap">
      <div className={`graph ${narrow ? "graph-narrow" : ""}`} ref={wrap}>
        {!narrow && (
          <svg className="graph-lines" width={size.w} height={size.h} aria-hidden="true">
            {paths.map((p) => (
              <path key={p.key} d={p.d} className={p.dim ? "edge dim" : "edge"} />
            ))}
          </svg>
        )}
        {cols.map((c, i) => (
          <div className="gcol" key={c.title}>
            {narrow && i > 0 && (
              <div className="gcol-arrow" aria-hidden="true">
                <ArrowDown size={16} />
              </div>
            )}
            <div className="gcol-title">{c.title}</div>
            {c.nodes.map((n) => (
              <div
                key={n.key}
                className="gnode-slot"
                ref={(el) => {
                  if (el) refs.current.set(n.key, el);
                  else refs.current.delete(n.key);
                }}
              >
                {n.kind === "run" ? <RunCard run={n.run} selected={selected === n.run.id} pipelineId={pipelineId} /> : <MirrorCard n={n} />}
              </div>
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}

function RunCard({ run, selected, pipelineId }: { run: RunView; selected: boolean; pipelineId: string }) {
  const reused = !!run.reusedFrom;
  const total = run.steps.length;
  const doneSteps = run.steps.filter((s) => s.status === "success" || s.status === "failed").length;
  // A darwin job the server skipped is not a failure: it waits for `esteira run` on the Mac.
  const waiting = waitsForDevice(run);
  const shown = waiting ? (run.deviceRun?.status ?? "queued") : run.status;
  return (
    <a
      className={`gnode gnode-${reused ? "reused" : shown} ${selected ? "selected" : ""}`}
      href={href(selected ? `pipelines/${pipelineId}` : `pipelines/${pipelineId}/runs/${run.id}`)}
      aria-current={selected ? "true" : undefined}
    >
      <div className="gnode-top">
        <StatusIcon status={shown} reused={reused} size={16} />
        <span className="gnode-name ellipsis" title={run.name}>
          {run.name}
        </span>
        <span className="gnode-dur faint">{reused || run.status === "skipped" || run.status === "queued" ? "" : run.status === "running" && run.startedAt ? duration(Date.now() - Date.parse(run.startedAt)) : dur(run.durationMs, true)}</span>
      </div>
      <div className="gnode-sub">
        <Platform value={run.platform} />
        {reused ? (
          <span className="reused-text reuse-origin" title={run.runner ? `Build original em ${runnerLabel(run.runner)}` : undefined}>
            <Recycle size={11} /> <span className="ellipsis">{run.runner ? `de ${runnerLabel(run.runner)}` : "Reaproveitado"}</span>
          </span>
        ) : waiting ? (
          <span className="faint ellipsis">
            {run.deviceRun?.status === "running" ? "rodando no Mac" : run.deviceRun && run.deviceRun.status !== "skipped" ? `no Mac: ${statusLabel[run.deviceRun.status].toLowerCase()}` : "aguardando o Mac"}
          </span>
        ) : run.status === "skipped" ? (
          <span className="faint">sem runner</span>
        ) : run.status === "running" && total > 0 ? (
          <span className="faint ellipsis" title={runProgress(run)}>
            {runProgress(run)}
          </span>
        ) : run.runner ? (
          <span className="faint ellipsis">{runnerLabel(run.runner)}</span>
        ) : null}
      </div>
      {run.status === "running" && total > 0 && (
        <div className="gnode-progress">
          <span style={{ width: `${(doneSteps / total) * 100}%` }} />
        </div>
      )}
    </a>
  );
}

function MirrorCard({ n }: { n: Extract<Node, { kind: "mirror" }> }) {
  const status = n.result ? (n.result.ok ? "success" : "failed") : n.pending ? "queued" : "skipped";
  return (
    <div className={`gnode gnode-mirror gnode-${status}`} title={n.result?.error ?? (n.pending ? "Aguardando" : n.result ? "Espelhado" : "Não espelhado nesta execução")}>
      <div className="gnode-top">
        <StatusIcon status={status} size={16} />
        <span className="gnode-name ellipsis">{n.name}</span>
      </div>
      <div className="gnode-sub">
        <span className={n.result && !n.result.ok ? "st-failed ellipsis" : "faint"}>
          {n.result ? (n.result.ok ? "espelhado" : n.result.error || "falhou") : n.pending ? "aguardando" : "não espelhado"}
        </span>
      </div>
    </div>
  );
}
