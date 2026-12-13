// Display helpers shared by web and mobile (pt-BR).
import type { RunStatus, RunView, StepStatus } from "./api";

export const statusLabel: Record<RunStatus | StepStatus, string> = {
  queued: "Na fila",
  running: "Rodando",
  success: "Sucesso",
  failed: "Falhou",
  skipped: "Pulado",
  canceled: "Cancelado",
  pending: "Pendente",
};

export const triggerLabel: Record<string, string> = {
  push: "push",
  rerun: "reexecução",
  dispatch: "manual",
  local: "local",
};

export function duration(ms: number): string {
  if (!ms || ms < 0) return "—";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  const h = Math.floor(m / 60);
  return `${h}h ${m % 60}m`;
}

export function shortRef(ref: string): string {
  return ref.replace(/^refs\/heads\//, "").replace(/^refs\/tags\//, "tag ");
}

export function shortSha(sha: string): string {
  return sha ? sha.slice(0, 7) : "";
}

export function ago(iso?: string, now = Date.now()): string {
  if (!iso) return "";
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return "";
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 60) return "agora";
  if (s < 3600) return `há ${Math.floor(s / 60)} min`;
  if (s < 86400) return `há ${Math.floor(s / 3600)} h`;
  return `há ${Math.floor(s / 86400)} d`;
}

export function runnerLabel(runner: string): string {
  return runner.replace(/^device:/, "");
}

/** Removes ANSI escape sequences and the step markers from log text. */
export function cleanLog(text: string): string {
  return text
    .replace(/\u001b\[[0-9;?]*[ -/]*[@-~]/g, "")
    .replace(/^##\[esteira-(?:step|group|endgroup) [^\n]*\]\n?/gm, "")
    .replace(/^::(?:group::[^\n]*|endgroup::)\n?/gm, "");
}

export function isActive(s: RunStatus): boolean {
  return s === "queued" || s === "running";
}

/** Byte count in binary units, pt-BR decimal comma ("1,5 GB"). */
export function bytes(n: number): string {
  if (!n || n < 1024) return `${n || 0} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 ? 1 : 0).replace(".", ",")} ${units[i]}`;
}

/** One-line summary of a garbage collection. */
export function gcSummary(r: { bytesFreed: number; blobs: number; releases: number; logs: number; workDirs: number; volumes: number; images?: string }): string {
  const parts = [`${bytes(r.bytesFreed)} liberados`];
  if (r.blobs) parts.push(`${r.blobs} artefato${r.blobs > 1 ? "s" : ""}`);
  if (r.releases) parts.push(`${r.releases} release${r.releases > 1 ? "s" : ""}`);
  if (r.logs) parts.push(`${r.logs} log${r.logs > 1 ? "s" : ""}`);
  if (r.workDirs) parts.push(`${r.workDirs} pasta${r.workDirs > 1 ? "s" : ""} de trabalho`);
  if (r.volumes) parts.push(`${r.volumes} volume${r.volumes > 1 ? "s" : ""} de cache`);
  if (r.images && r.images !== "0B") parts.push(`imagens: ${r.images}`);
  return parts.join(" · ");
}

/** "passo 2/5 · Grupo atual" for a running job card. */
export function runProgress(run: Pick<RunView, "status" | "steps" | "currentGroup">): string {
  const total = run.steps.length;
  if (run.status !== "running" || total === 0) return "";
  const running = run.steps.findIndex((s) => s.status === "running");
  const done = run.steps.filter((s) => s.status === "success" || s.status === "failed").length;
  const n = running >= 0 ? running + 1 : Math.min(done + 1, total);
  return `passo ${n}/${total}${run.currentGroup ? ` · ${run.currentGroup}` : ""}`;
}

/** A job skipped because only a device (the Mac) can run its platform. */
export function waitsForDevice(run: Pick<RunView, "status" | "platform" | "reusedFrom">): boolean {
  return run.status === "skipped" && !run.reusedFrom && run.platform.startsWith("darwin/");
}
