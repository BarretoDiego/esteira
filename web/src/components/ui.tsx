import { useState, type ReactNode } from "react";
import {
  Ban,
  Check,
  CheckCircle2,
  ChevronRight,
  Circle,
  CircleDashed,
  CircleSlash,
  Clock,
  Copy,
  Loader2,
  Recycle,
  TriangleAlert,
  XCircle,
} from "lucide-react";
import type { RunStatus, StepStatus } from "../../../shared/api";
import { duration, statusLabel } from "../../../shared/format";

export type AnyStatus = RunStatus | StepStatus;

/** Consistent status glyph: green check, red x, amber spinner, grey clock, muted slash. */
export function StatusIcon({ status, reused, size = 16 }: { status: AnyStatus; reused?: boolean; size?: number }) {
  const label = reused ? "Reaproveitado" : statusLabel[status] ?? status;
  const p = { size, "aria-label": label, role: "img" as const, strokeWidth: 2.25 };
  if (reused) return <Recycle {...p} className="st st-reused" />;
  switch (status) {
    case "success":
      return <CheckCircle2 {...p} className="st st-success" />;
    case "failed":
      return <XCircle {...p} className="st st-failed" />;
    case "running":
      return <Loader2 {...p} className="st st-running spin" />;
    case "queued":
      return <Clock {...p} className="st st-queued" />;
    case "skipped":
      return <CircleSlash {...p} className="st st-muted" />;
    case "canceled":
      return <Ban {...p} className="st st-muted" />;
    case "pending":
      return <CircleDashed {...p} className="st st-queued" />;
    default:
      return <Circle {...p} className="st st-muted" />;
  }
}

export function StatusPill({ status, reused }: { status: AnyStatus; reused?: boolean }) {
  return (
    <span className={`pill pill-${reused ? "reused" : status}`}>
      <StatusIcon status={status} reused={reused} size={13} />
      {reused ? "Reaproveitado" : statusLabel[status] ?? status}
    </span>
  );
}

export function ReuseBadge({ children }: { children?: ReactNode }) {
  return (
    <span className="pill pill-reused" title="O mesmo tree git já foi buildado: nada foi refeito">
      <Recycle size={13} strokeWidth={2.25} />
      {children ?? "Reaproveitado"}
    </span>
  );
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Plain-http origins (LAN) have no async clipboard: fall back to a hidden textarea.
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch {
      ok = false;
    }
    ta.remove();
    return ok;
  }
}

export function CopyButton({ text, label = "Copiar" }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className="icon-btn"
      title={label}
      aria-label={label}
      onClick={async () => {
        if (await copyText(text)) {
          setDone(true);
          window.setTimeout(() => setDone(false), 1400);
        }
      }}
    >
      {done ? <Check size={15} className="st-success" /> : <Copy size={15} />}
    </button>
  );
}

/** A copyable shell command. */
export function Command({ cmd, note }: { cmd: string; note?: ReactNode }) {
  return (
    <div className="command">
      {note && <div className="command-note">{note}</div>}
      <div className="command-row">
        <code>
          <span className="prompt">$</span> {cmd}
        </code>
        <CopyButton text={cmd} label="Copiar comando" />
      </div>
    </div>
  );
}

export function Disclosure({ title, children, defaultOpen }: { title: ReactNode; children: ReactNode; defaultOpen?: boolean }) {
  return (
    <details className="disclosure" open={defaultOpen}>
      <summary>
        <ChevronRight size={15} className="chev" />
        {title}
      </summary>
      <div className="disclosure-body">{children}</div>
    </details>
  );
}

export function ErrorBanner({ error, onRetry }: { error?: Error | string; onRetry?: () => void }) {
  if (!error) return null;
  const msg = typeof error === "string" ? error : error.message;
  return (
    <div className="banner banner-err" role="alert">
      <TriangleAlert size={16} />
      <span>{msg || "Erro inesperado."}</span>
      {onRetry && (
        <button type="button" className="btn btn-sm" onClick={onRetry}>
          Tentar de novo
        </button>
      )}
    </div>
  );
}

export function Notice({ children, tone = "info" }: { children: ReactNode; tone?: "info" | "warn" | "ok" }) {
  return <div className={`banner banner-${tone}`}>{children}</div>;
}

export function Loading({ label = "Carregando…" }: { label?: string }) {
  return (
    <div className="loading">
      <Loader2 size={18} className="spin" />
      {label}
    </div>
  );
}

export function Empty({ icon, title, children }: { icon?: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      {icon && <div className="empty-icon">{icon}</div>}
      <h3>{title}</h3>
      {children && <div className="empty-body">{children}</div>}
    </div>
  );
}

export function PageHeader({ title, subtitle, actions }: { title: ReactNode; subtitle?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="page-header">
      <div className="page-title">
        <h1>{title}</h1>
        {subtitle && <p className="muted">{subtitle}</p>}
      </div>
      {actions && <div className="page-actions">{actions}</div>}
    </div>
  );
}

/** Duration of something that may have finished in under a second (timestamps have 1s precision). */
export function dur(ms: number, finished: boolean): string {
  if (finished && (!ms || ms < 1000)) return "<1s";
  return duration(ms);
}

export function Platform({ value }: { value: string }) {
  const [os, arch] = value.split("/");
  const name = os === "darwin" ? "macOS" : os === "linux" ? "Linux" : os;
  return (
    <span className="platform" title={value}>
      {name}
      {arch && <span className="faint"> {arch}</span>}
    </span>
  );
}
