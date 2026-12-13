import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronRight, Cpu, Download, FlaskConical, Loader2, Recycle, Square, Timer, X } from "lucide-react";
import type { PipelineSummary, RunView, Step, StepGroup } from "../../../shared/api";
import { ago, duration, isActive, runnerLabel, shortSha, statusLabel, waitsForDevice } from "../../../shared/format";
import { client } from "../lib/session";
import { usePoll } from "../lib/hooks";
import { href } from "../lib/router";
import { LogViewer } from "./LogViewer";
import { Command, dur, ErrorBanner, Notice, Platform, StatusIcon, StatusPill } from "./ui";

function stepDuration(s: Pick<Step, "startedAt" | "finishedAt" | "status">, now: number): string {
  if (!s.startedAt) return "";
  const end = s.finishedAt ?? (s.status === "running" ? now / 1000 : s.startedAt);
  const ms = (end - s.startedAt) * 1000;
  return s.status === "running" ? duration(ms) : dur(ms, true);
}

export function JobPanel({ run, pipeline, onClose, onChanged }: { run: RunView; pipeline: PipelineSummary; onClose: () => void; onChanged: () => void }) {
  const active = isActive(run.status);
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const original = usePoll(() => (run.reusedFrom ? client.run(run.reusedFrom) : Promise.resolve(undefined)), [run.reusedFrom ?? ""], 0);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!active) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [active]);

  // Expanded steps: failed ones open by themselves, as does the one running now.
  const [open, setOpen] = useState<Set<number>>(new Set());
  const auto = useRef<{ id: string; seen: Set<string> }>({ id: "", seen: new Set() });
  useEffect(() => {
    if (auto.current.id !== run.id) {
      auto.current = { id: run.id, seen: new Set() };
      setOpen(new Set());
    }
    const add: number[] = [];
    const del: number[] = [];
    for (const s of run.steps) {
      const k = `${s.index}:${s.status}`;
      if (auto.current.seen.has(k)) continue;
      auto.current.seen.add(k);
      if (s.status === "failed" || s.status === "running") add.push(s.index);
      // A step that finished green collapses again unless the user opened it.
      if (s.status === "success" && auto.current.seen.has(`${s.index}:running`)) del.push(s.index);
    }
    if (add.length || del.length)
      setOpen((o) => {
        const n = new Set(o);
        del.forEach((i) => n.delete(i));
        add.forEach((i) => n.add(i));
        return n;
      });
  }, [run.id, run.steps]);

  async function act(label: string, fn: () => Promise<unknown>) {
    setBusy(label);
    setError(undefined);
    try {
      await fn();
      onChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
  }

  async function download() {
    if (!run.artifactSha256) return;
    await act("download", async () => {
      const resp = await client.artifact(run.artifactSha256!);
      const blob = await resp.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `artifacts-${run.artifactSha256!.slice(0, 12)}.tar.gz`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 10000);
    });
  }

  const orig = original.data;
  const reused = !!run.reusedFrom;
  const darwin = run.platform.startsWith("darwin/");

  return (
    <section className="panel job-panel" aria-label={`Job ${run.name}`}>
      <div className="job-head">
        <StatusIcon status={run.status} reused={reused} size={22} />
        <div className="job-title">
          <h2>{run.name}</h2>
          <div className="job-meta">
            <span className="kind-tag">{run.kind === "deploy" ? "Deploy" : "Build"}</span>
            <Platform value={run.platform} />
            {run.runner && (
              <span>
                <Cpu size={13} /> {runnerLabel(run.runner)}
              </span>
            )}
            <span>
              <Timer size={13} /> {active && run.startedAt ? duration(now - Date.parse(run.startedAt)) : dur(run.durationMs, run.status !== "skipped")}
            </span>
            {run.startedAt && <span className="faint">{ago(run.startedAt, now)}</span>}
          </div>
        </div>
        <div className="job-actions">
          {run.artifactSha256 && (
            <button className="btn" onClick={() => void download()} disabled={busy === "download"}>
              {busy === "download" ? <Loader2 size={15} className="spin" /> : <Download size={15} />}
              <span className="hide-sm">Artefatos</span>
            </button>
          )}
          {active && (
            <button className="btn btn-danger" onClick={() => void act("cancel", () => client.cancelRun(run.id))} disabled={busy === "cancel"}>
              <Square size={14} /> <span className="hide-sm">Cancelar</span>
            </button>
          )}
          <button className="icon-btn" aria-label="Fechar job" onClick={onClose}>
            <X size={18} />
          </button>
        </div>
      </div>

      <ErrorBanner error={error} />

      {reused && (
        <div className="reuse-box">
          <Recycle size={20} />
          <div>
            <strong>
              Reaproveitado{orig ? ` do build ${orig.runner ? `de ${runnerLabel(orig.runner)}` : ""}` : ""}
            </strong>
            <p>
              O tree <code>{shortSha(run.tree)}</code> já tinha sido buildado
              {orig?.finishedAt ? ` ${ago(orig.finishedAt, now)}` : ""}
              {orig && orig.commit !== run.commit ? <> no commit <code>{shortSha(orig.commit)}</code></> : null}. Nada foi refeito: os passos, o log e os
              artefatos abaixo são os do build original{orig ? `, que levou ${duration(orig.finishedAt && orig.startedAt ? Date.parse(orig.finishedAt) - Date.parse(orig.startedAt) : 0)}` : ""}.
            </p>
            {orig?.pipelineId && orig.pipelineId !== pipeline.id && (
              <a href={href(`pipelines/${orig.pipelineId}/runs/${orig.id}`)}>Abrir execução original</a>
            )}
          </div>
        </div>
      )}

      {run.status === "skipped" && (
        <Notice tone={waitsForDevice(run) ? "info" : "warn"}>
          <div>
            <strong>{waitsForDevice(run) ? "Aguardando o Mac." : `Nenhum runner para ${run.platform}.`}</strong> {run.detail}
            {run.deviceRun && (
              <div className="mt">
                {run.deviceRun.status === "running" ? "Rodando agora" : `Última execução: ${statusLabel[run.deviceRun.status].toLowerCase()}`} em {runnerLabel(run.deviceRun.runner)}.{" "}
                {run.deviceRun.pipelineId && <a href={href(`pipelines/${run.deviceRun.pipelineId}/runs/${run.deviceRun.runId}`)}>Abrir execução no Mac</a>}
              </div>
            )}
            {darwin && (
              <div className="mt">
                Rode no Mac, dentro do repositório, para executar e reportar este job:
                <Command cmd={`esteira run --job ${run.name}`} />
              </div>
            )}
          </div>
        </Notice>
      )}
      {run.detail && run.status !== "skipped" && !reused && <div className={`detail ${run.status === "failed" ? "detail-err" : ""}`}>{run.detail}</div>}

      {run.report && <TestReportBox r={run.report} />}

      {!active && run.status !== "skipped" && run.logAvailable === false ? (
        <Notice tone="info">Log indisponível para esta execução. O registro do job preserva o resultado.</Notice>
      ) : run.steps.length > 0 && (active || run.status === "skipped" || run.steps.some((step) => step.status !== "pending")) ? (
        <ol className="steps">
          {run.steps.map((s) => {
            const isOpen = open.has(s.index);
            return (
              <li key={s.index} className={`step ${isOpen ? "open" : ""} step-${s.status}`}>
                <button
                  className="step-head"
                  aria-expanded={isOpen}
                  onClick={() =>
                    setOpen((o) => {
                      const n = new Set(o);
                      if (n.has(s.index)) n.delete(s.index);
                      else n.add(s.index);
                      return n;
                    })
                  }
                >
                  <ChevronRight size={15} className="chev" />
                  <StatusIcon status={s.status} size={15} />
                  <span className="step-name ellipsis">{s.name}</span>
                  {s.status === "failed" && s.exitCode !== 0 && <span className="faint small">código {s.exitCode}</span>}
                  <span className="step-dur faint">{stepDuration(s, now)}</span>
                </button>
                {isOpen && (
                  <div className="step-body">
                    {s.status === "pending" ? (
                      <div className="log-empty">{active ? "Este passo ainda não começou." : "Este passo não chegou a rodar."}</div>
                    ) : s.groups?.length ? (
                      <>
                        <GroupList runId={run.id} groups={s.groups} live={active} now={now} path={`${s.index}`} />
                        <FullLog label="Log completo do passo">
                          <LogViewer runId={run.id} offset={s.offset} length={s.length} live={s.status === "running" && active} toEnd={s.status === "failed"} />
                        </FullLog>
                      </>
                    ) : (
                      <LogViewer runId={run.id} offset={s.offset} length={s.length} live={s.status === "running" && active} toEnd={s.status === "failed"} />
                    )}
                  </div>
                )}
              </li>
            );
          })}
        </ol>
      ) : run.status !== "skipped" ? (
        <div className="steps-raw">
          <div className="side-title">Log</div>
          <LogViewer runId={run.id} live={active} emptyText={run.status === "queued" ? "Na fila, aguardando um runner." : "Sem saída."} />
        </div>
      ) : null}

      <div className="job-foot faint small">
        <span>Run {run.id}</span>
        <span>commit {shortSha(run.commit)}</span>
        <span>tree {shortSha(run.tree)}</span>
        <span>{statusLabel[run.status]}</span>
        {run.artifactSha256 && <span title={run.artifactSha256}>artefato {run.artifactSha256.slice(0, 12)}</span>}
      </div>
    </section>
  );
}

// FullLog mounts its log only when opened, so a collapsed one fetches nothing.
function FullLog({ label, children }: { label: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <div className={`full-log ${open ? "open" : ""}`}>
      <button className="group-head faint" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <ChevronRight size={13} className="chev" />
        <span className="small">{label}</span>
      </button>
      {open && children}
    </div>
  );
}

// GroupList shows the subtasks of a step; expanding one loads only its byte range.
function GroupList({ runId, groups, live, now, path }: { runId: string; groups: StepGroup[]; live: boolean; now: number; path: string }) {
  const [toggled, setToggled] = useState<Record<string, boolean>>({});
  return (
    <ol className="groups">
      {groups.map((g, i) => {
        const key = `${path}.${i}`;
        const isOpen = toggled[key] ?? (g.status === "running" || g.status === "failed");
        const running = g.status === "running" && live;
        return (
          <li key={key} className={`group ${isOpen ? "open" : ""} group-${g.status}`}>
            <button className="group-head" aria-expanded={isOpen} onClick={() => setToggled((t) => ({ ...t, [key]: !isOpen }))}>
              <ChevronRight size={13} className="chev" />
              <StatusIcon status={g.status} size={13} />
              <span className="step-name ellipsis">{g.name}</span>
              <span className="step-dur faint">{stepDuration(g, now)}</span>
            </button>
            {isOpen && (
              <div className="group-body">
                {g.groups?.length ? (
                  <>
                    <GroupList runId={runId} groups={g.groups} live={live} now={now} path={key} />
                    <FullLog label="Log completo do grupo">
                      <LogViewer runId={runId} offset={g.offset} length={g.length} live={running} toEnd={g.status === "failed"} emptyText="Sem saída neste grupo." />
                    </FullLog>
                  </>
                ) : (
                  <LogViewer runId={runId} offset={g.offset} length={g.length} live={running} toEnd={g.status === "failed"} emptyText="Sem saída neste grupo." />
                )}
              </div>
            )}
          </li>
        );
      })}
    </ol>
  );
}

function TestReportBox({ r }: { r: NonNullable<RunView["report"]> }) {
  const bad = r.failures + r.errors;
  return (
    <div className={`report ${bad ? "report-bad" : "report-ok"}`}>
      <div className="report-head">
        <FlaskConical size={16} />
        <strong>Testes</strong>
        <StatusPill status={bad ? "failed" : "success"} />
        <span className="faint small">
          {r.files} {r.files === 1 ? "arquivo" : "arquivos"} JUnit
        </span>
      </div>
      <div className="report-kpis">
        <Kpi label="Testes" value={r.tests} />
        <Kpi label="Falhas" value={r.failures} tone={r.failures ? "err" : undefined} />
        <Kpi label="Erros" value={r.errors} tone={r.errors ? "err" : undefined} />
        <Kpi label="Pulados" value={r.skipped} />
        <Kpi label="Tempo" value={r.timeMs > 0 && r.timeMs < 1000 ? `${r.timeMs} ms` : duration(r.timeMs)} />
      </div>
      {r.failed && r.failed.length > 0 && (
        <ul className="failed-tests">
          {r.failed.map((t, i) => (
            <li key={i}>
              <StatusIcon status="failed" size={14} />
              <div>
                <div>
                  <span className="faint">{t.suite} › </span>
                  <strong>{t.name}</strong>
                </div>
                {t.message && <pre className="fail-msg">{t.message}</pre>}
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Kpi({ label, value, tone }: { label: string; value: string | number; tone?: "err" }) {
  return (
    <div className={`mini-kpi ${tone ? "mini-kpi-" + tone : ""}`}>
      <div className="mini-kpi-v">{value}</div>
      <div className="mini-kpi-l">{label}</div>
    </div>
  );
}
