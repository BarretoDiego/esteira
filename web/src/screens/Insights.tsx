import { useState, type ReactNode } from "react";
import { Hourglass, PlayCircle, Recycle, Timer } from "lucide-react";
import type { Stats } from "../../../shared/api";
import { ago, duration } from "../../../shared/format";
import { useApp } from "../App";
import { client } from "../lib/session";
import { usePoll, useTick } from "../lib/hooks";
import { href, navigate } from "../lib/router";
import { Empty, ErrorBanner, Loading, PageHeader, StatusIcon } from "../components/ui";

const PERIODS = [7, 30, 90];

export function InsightsScreen({ query }: { query: URLSearchParams }) {
  const { repos } = useApp();
  const days = PERIODS.includes(Number(query.get("days"))) ? Number(query.get("days")) : 30;
  const repo = query.get("repo") ?? "";
  const now = useTick();
  const stats = usePoll(() => client.stats({ repo: repo || undefined, days }), [repo, days], 30000);
  const s = stats.data;
  const set = (k: "days" | "repo", v: string) => navigate("insights", { days: k === "days" ? v : String(days), repo: k === "repo" ? v : repo }, true);
  const reusePct = s && s.runs ? Math.round((s.reused / s.runs) * 100) : 0;

  return (
    <div className="page">
      <PageHeader title="Insights" subtitle="Quanto a Esteira buildou, quanto reaproveitou e quanto tempo isso poupou." />
      <div className="filters">
        <div className="seg" role="group" aria-label="Período">
          {PERIODS.map((p) => (
            <button key={p} className={p === days ? "on" : ""} onClick={() => set("days", String(p))}>
              {p} dias
            </button>
          ))}
        </div>
        <select className="input" value={repo} onChange={(e) => set("repo", e.target.value)} aria-label="Repositório">
          <option value="">Todos os repositórios</option>
          {repos
            .filter((r) => !r.readOnly)
            .map((r) => (
              <option key={r.name} value={r.name}>
                {r.name}
              </option>
            ))}
        </select>
      </div>
      <ErrorBanner error={stats.error} onRetry={stats.reload} />
      {!s ? (
        <Loading />
      ) : (
        <>
          <div className="kpis">
            <Kpi icon={<PlayCircle size={18} />} label="Execuções de jobs" value={String(s.runs)} />
            <Kpi icon={<Recycle size={18} />} label="Reaproveitado" value={`${reusePct}%`} sub={`${s.reused} de ${s.runs}`} tone="reused" />
            <Kpi icon={<Hourglass size={18} />} label="Tempo economizado pelo reuso" value={duration(s.savedMs)} tone="ok" />
            <Kpi icon={<Timer size={18} />} label="Tempo de build gasto" value={duration(s.buildMs)} />
          </div>
          <div className="card">
            <div className="card-title">Por dia</div>
            <DailyChart daily={s.daily} />
          </div>
          <div className="card">
            <div className="card-title">Por job</div>
            {s.jobs.length === 0 ? (
              <Empty title="Sem execuções no período" />
            ) : (
              <table className="table table-stats">
                <thead>
                  <tr>
                    <th>Job</th>
                    <th className="num">Execuções</th>
                    <th className="num">Taxa de sucesso</th>
                    <th className="num">p50</th>
                    <th className="num">p90</th>
                    <th className="num">Economizado</th>
                    <th>Último</th>
                  </tr>
                </thead>
                <tbody>
                  {s.jobs.map((j) => {
                    const ok = j.success + j.reused;
                    const den = ok + j.failed;
                    const rate = den ? Math.round((ok / den) * 100) : undefined;
                    return (
                      <tr key={j.repo + j.kind + j.name}>
                        <td data-label="Job">
                          <strong>{j.name}</strong>
                          <div className="faint small">
                            <a href={href("pipelines", { repo: j.repo })}>{j.repo}</a> · {j.kind === "deploy" ? "deploy" : "build"}
                          </div>
                        </td>
                        <td data-label="Execuções" className="num">
                          {j.runs}
                          {j.reused > 0 && <div className="small"><span className="reused-text">{" "}({j.reused} reaprov.)</span></div>}
                        </td>
                        <td data-label="Taxa de sucesso" className="num">
                          {rate === undefined ? "—" : <RateBar pct={rate} />}
                        </td>
                        <td data-label="p50" className="num">{duration(j.p50Ms)}</td>
                        <td data-label="p90" className="num">{duration(j.p90Ms)}</td>
                        <td data-label="Economizado" className="num">{j.savedMs ? duration(j.savedMs) : "—"}</td>
                        <td data-label="Último">
                          <span className="row gap-sm">
                            <StatusIcon status={j.lastStatus} size={14} />
                            <span className="faint small">{ago(j.lastAt, now)}</span>
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>
        </>
      )}
    </div>
  );
}

function Kpi({ icon, label, value, sub, tone }: { icon: ReactNode; label: string; value: string; sub?: string; tone?: "ok" | "reused" }) {
  return (
    <div className={`kpi ${tone ? "kpi-" + tone : ""}`}>
      <div className="kpi-icon">{icon}</div>
      <div className="kpi-value">{value}</div>
      <div className="kpi-label">{label}</div>
      {sub && <div className="kpi-sub faint">{sub}</div>}
    </div>
  );
}

function RateBar({ pct }: { pct: number }) {
  return (
    <span className="rate">
      <span className="rate-bar">
        <span style={{ width: `${pct}%` }} className={pct >= 90 ? "good" : pct >= 60 ? "mid" : "bad"} />
      </span>
      {pct}%
    </span>
  );
}

const SERIES = [
  { key: "success", label: "Sucesso", cls: "bar-success" },
  { key: "reused", label: "Reaproveitado", cls: "bar-reused" },
  { key: "failed", label: "Falhou", cls: "bar-failed" },
] as const;

function DailyChart({ daily }: { daily: Stats["daily"] }) {
  const [hover, setHover] = useState<number>();
  const W = 720;
  const H = 200;
  const pad = { l: 30, r: 8, t: 10, b: 24 };
  const max = Math.max(1, ...daily.map((d) => d.success + d.failed + d.reused));
  const nice = max <= 4 ? max : Math.ceil(max / 4) * 4;
  const iw = W - pad.l - pad.r;
  const ih = H - pad.t - pad.b;
  const step = iw / Math.max(1, daily.length);
  const bw = Math.max(2, Math.min(26, step * 0.68));
  const y = (v: number) => pad.t + ih - (v / nice) * ih;
  const ticks = nice <= 4 ? Array.from({ length: nice + 1 }, (_, i) => i) : [0, nice / 4, nice / 2, (3 * nice) / 4, nice];
  const labelEvery = Math.ceil(daily.length / 8);
  const fmt = (iso: string) => {
    const [, m, d] = iso.split("-");
    return `${d}/${m}`;
  };
  const total = daily.reduce((a, d) => a + d.success + d.failed + d.reused, 0);
  const h = hover !== undefined ? daily[hover] : undefined;

  return (
    <div className="chart">
      <div className="legend">
        {SERIES.map((s) => (
          <span key={s.key}>
            <i className={s.cls} /> {s.label}
          </span>
        ))}
        <span className="grow" />
        {h ? (
          <span className="small">
            <strong>{fmt(h.date)}</strong>: {h.success} sucesso · {h.reused} reaproveitados · {h.failed} falhas
          </span>
        ) : (
          <span className="faint small">{total} jobs no período</span>
        )}
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} className="chart-svg" role="img" aria-label="Jobs por dia: sucesso, reaproveitado e falha" onMouseLeave={() => setHover(undefined)}>
        {ticks.map((t) => (
          <g key={t}>
            <line x1={pad.l} x2={W - pad.r} y1={y(t)} y2={y(t)} className={t === 0 ? "axis" : "grid"} />
            <text x={pad.l - 6} y={y(t) + 3.5} className="tick" textAnchor="end">
              {t}
            </text>
          </g>
        ))}
        {daily.map((d, i) => {
          const x = pad.l + i * step + (step - bw) / 2;
          let acc = 0;
          return (
            <g key={d.date} onMouseEnter={() => setHover(i)} onClick={() => setHover(i)}>
              <rect x={pad.l + i * step} y={pad.t} width={step} height={ih} className={hover === i ? "hover-col on" : "hover-col"} />
              {SERIES.map((s) => {
                const v = d[s.key];
                if (!v) return null;
                const y0 = y(acc);
                acc += v;
                const y1 = y(acc);
                return <rect key={s.key} x={x} y={y1} width={bw} height={Math.max(0, y0 - y1 - 1)} rx={2} className={s.cls} />;
              })}
              <title>{`${fmt(d.date)}: ${d.success} sucesso, ${d.reused} reaproveitados, ${d.failed} falhas`}</title>
              {(daily.length - 1 - i) % labelEvery === 0 && (
                <text x={pad.l + i * step + step / 2} y={H - 7} className="tick" textAnchor="middle">
                  {fmt(d.date)}
                </text>
              )}
            </g>
          );
        })}
      </svg>
    </div>
  );
}
