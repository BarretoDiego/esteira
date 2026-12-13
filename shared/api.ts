// Esteira API types and client, shared by web (web/) and mobile (mobile/).
// Mirrors internal/api/views.go, internal/store/store.go and internal/report/report.go.
// Pure TypeScript with fetch: no DOM or React Native imports.

export type RunStatus = "queued" | "running" | "success" | "failed" | "skipped" | "canceled";
export type StepStatus = "pending" | "running" | "success" | "failed";
export type Trigger = "push" | "rerun" | "dispatch" | "local";

export interface MirrorResult {
  name: string;
  ok: boolean;
  error?: string;
}

export interface Pipeline {
  id: string;
  repo: string;
  ref: string;
  commit: string;
  tree: string;
  before?: string;
  trigger: Trigger;
  actor: string;
  message: string;
  author: string;
  status: RunStatus;
  mirrors: MirrorResult[];
  createdAt: string;
  finishedAt?: string;
  /** Set when a pipeline running on a device (`esteira run`) was asked to stop. */
  cancelRequested?: boolean;
}

/** What POST /v1/pipelines/{id}/cancel did. */
export interface CancelResult {
  /** Runs stopped on the server, or asked to stop on a device. */
  canceled: number;
  /** Pipeline status after the request ("canceled" when it was still queued). */
  status: RunStatus;
  /** A device was asked to stop (local pipelines). */
  cancelRequested?: boolean;
}

export interface PipelineSummary extends Pipeline {
  jobs: number;
  succeeded: number;
  failedJobs: number;
  reused: number;
  active: number;
  skipped: number;
  durationMs: number;
}

export interface TestCase {
  suite: string;
  name: string;
  message?: string;
}

export interface TestReport {
  files: number;
  tests: number;
  failures: number;
  errors: number;
  skipped: number;
  timeMs: number;
  failed?: TestCase[];
}

export interface Step {
  index: number;
  name: string;
  status: StepStatus;
  exitCode: number;
  startedAt?: number; // unix seconds
  finishedAt?: number;
  offset: number; // log byte range
  length: number;
  /** Subtasks the step printed (esteira_group / ::group::), nested up to 3 levels. */
  groups?: StepGroup[];
}

/** A named section of a step's output, with its own byte range in the log. */
export interface StepGroup {
  name: string;
  status: StepStatus;
  startedAt?: number; // unix seconds
  finishedAt?: number;
  offset: number;
  length: number;
  groups?: StepGroup[];
}

export interface Run {
  id: string;
  pipelineId?: string;
  repo: string;
  kind: "build" | "deploy";
  name: string;
  tree: string;
  commit: string;
  ref: string;
  platform: string;
  status: RunStatus;
  runner: string;
  reusedFrom?: string;
  artifactSha256?: string;
  detail?: string;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  stepNames?: string[];
  report?: TestReport;
}

export interface RunView extends Run {
  durationMs: number;
  steps: Step[];
  logAvailable?: boolean;
  /** Innermost running group of the running step. */
  currentGroup?: string;
  /** For a job the server skipped (no runner): the newest run of it on a device. */
  deviceRun?: { pipelineId: string; runId: string; status: RunStatus; runner: string };
}

export interface PipelineDetail {
  pipeline: PipelineSummary;
  runs: RunView[];
}

export interface GitHubWorkflowRun {
  id: number;
  name: string;
  run_attempt?: number;
  head_sha: string;
  head_branch: string;
  event: string;
  status: string;
  conclusion: string;
  created_at: string;
}

export interface GitHubWorkflowJob {
  id: number;
  name: string;
  status: string;
  conclusion: string;
  runner_name: string;
}

export interface GitHubActionsSource {
  mirror: string;
  repository: string;
  runs: GitHubWorkflowRun[];
  total: number;
  error?: string;
}

export interface Mirror {
  repo: string;
  name: string;
  url: string;
  kind: "github" | "bitbucket" | "git";
  sshKeySecret?: string;
  statusTokenSecret?: string;
}

export interface RepoView {
  name: string;
  remote: string;
  mirrors: Mirror[];
  latest?: Pipeline;
  readOnly?: boolean;
}

export interface RefView {
  ref: string;
  commit: string;
  pipeline?: Pipeline;
}

export interface JobView {
  name: string;
  kind: "build" | "deploy";
  platform: string;
  image?: string;
  steps: string[];
  /** Jobs a deploy depends on, in the order their artifacts are extracted. */
  needs?: string[];
  artifacts?: string[];
  reports?: string[];
  secrets?: string[];
  triggers: string;
  runnableBy: string[];
  attested?: Run;
}

export interface RecipeView {
  ref: string;
  commit: string;
  tree: string;
  jobs: JobView[];
  homebrew?: { name: string; platforms: string[]; triggers: string }[];
  error?: string;
}

export interface RunnerView {
  name: string;
  kind: "server" | "device";
  platforms: string[];
  capacity?: number;
  busy: number;
  waiting: number;
  lastSeen?: string;
  online: boolean;
  deviceId?: string;
}

export interface JobStat {
  repo: string;
  kind: "build" | "deploy";
  name: string;
  runs: number;
  success: number;
  failed: number;
  canceled: number;
  skipped: number;
  reused: number;
  p50Ms: number;
  p90Ms: number;
  savedMs: number;
  lastStatus: RunStatus;
  lastAt: string;
}

export interface Stats {
  since: string;
  runs: number;
  reused: number;
  savedMs: number;
  buildMs: number;
  jobs: JobStat[];
  daily: { date: string; success: number; failed: number; reused: number }[];
}

export interface Me {
  server: string;
  version: string;
  publicUrl: string;
  deviceId: string;
  device: string;
  platforms: string[];
}

export interface PairedDevice {
  id: string;
  name: string;
  platform?: string;
  role: "owner" | "friend";
  createdAt: string;
  lastSeenAt?: string;
}

export interface ConfigView {
  server: Me;
  repos: RepoView[];
  secrets: Record<string, string[]>; // scope -> names (never values)
  devices: PairedDevice[];
  tap: { url: string; command: string; tailnetUsers?: string[] | null };
  knownHosts: boolean;
  limits: { maxParallel: number; cpus: number; memory: string; pids: number; runner: string };
  gc: GCView;
}

/** One garbage collection of artifacts, releases, logs, work dirs and Docker. */
export interface GCResult {
  at: string;
  durationMs: number;
  bytesFreed: number;
  blobs: number;
  releases: number;
  logs: number;
  workDirs: number;
  volumes: number;
  /** Docker's "Total reclaimed space" for dangling images. */
  images?: string;
  errors?: string[];
}

export interface GCView {
  keepArtifacts: number;
  keepDays: number;
  keepLogDays: number;
  last?: GCResult;
}

export interface LogChunk {
  text: string;
  nextOffset: number;
  status: RunStatus;
  size?: number;
}

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) {
    super(message);
  }
}

export interface ClientOptions {
  /** Server origin, e.g. https://homelab.sua-tailnet.ts.net:8580. Empty = same origin (web, desktop shell). */
  baseUrl: string;
  /** Owner device token. Empty when the desktop shell injects it. */
  token: () => string | null | undefined;
  fetch?: typeof fetch;
}

export class EsteiraClient {
  constructor(private opts: ClientOptions) {}

  private url(path: string): string {
    return this.opts.baseUrl.replace(/\/$/, "") + path;
  }

  private async req(method: string, path: string, body?: unknown): Promise<Response> {
    const headers: Record<string, string> = {};
    const tok = this.opts.token();
    if (tok) headers.Authorization = `Bearer ${tok}`;
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const f = this.opts.fetch ?? fetch;
    const resp = await f(this.url(path), { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
    if (!resp.ok) {
      let code = "http_" + resp.status;
      let message = resp.statusText;
      try {
        const e = await resp.json();
        code = e.error ?? code;
        message = e.message ?? message;
      } catch {
        /* not json */
      }
      throw new ApiError(resp.status, code, message);
    }
    return resp;
  }

  private async json<T>(method: string, path: string, body?: unknown): Promise<T> {
    return (await this.req(method, path, body)).json() as Promise<T>;
  }

  me = () => this.json<Me>("GET", "/v1/me");
  repos = () => this.json<{ repos: RepoView[] }>("GET", "/v1/repos").then((r) => r.repos);
  createRepo = (name: string) => this.json<{ name: string; remote: string }>("POST", "/v1/repos", { name });
  refs = (repo: string) => this.json<{ refs: RefView[] }>("GET", `/v1/repos/${enc(repo)}/refs`).then((r) => r.refs);
  recipe = (repo: string, ref = "refs/heads/main") =>
    this.json<RecipeView>("GET", `/v1/repos/${enc(repo)}/recipe?ref=${enc(ref)}`);
  dispatch = (repo: string, ref: string, force = false) =>
    this.json<{ ref: string; commit: string; pipelineId: string }>("POST", `/v1/repos/${enc(repo)}/dispatch`, { ref, force });
  putMirror = (m: Mirror) => this.json<Mirror>("PUT", `/v1/repos/${enc(m.repo)}/mirrors/${enc(m.name)}`, m);
  deleteMirror = (repo: string, name: string) => this.json("DELETE", `/v1/repos/${enc(repo)}/mirrors/${enc(name)}`);

  pipelines = (q: { repo?: string; status?: RunStatus; limit?: number } = {}) =>
    this.json<{ pipelines: PipelineSummary[] }>("GET", "/v1/pipelines" + qs(q)).then((r) => r.pipelines);
  pipeline = (id: string) => this.json<PipelineDetail>("GET", `/v1/pipelines/${enc(id)}`);
  githubActions = (id: string) =>
    this.json<{ sources: GitHubActionsSource[] }>("GET", `/v1/pipelines/${enc(id)}/github-actions`).then((r) => r.sources);
  githubActionJobs = (id: string, mirror: string, run: number, attempt: number) =>
    this.json<{ jobs: GitHubWorkflowJob[]; total: number }>("GET", `/v1/pipelines/${enc(id)}/github-actions/${enc(mirror)}/${run}/${attempt}/jobs`);
  /** Queues a new pipeline for the same commit and returns its id. */
  rerun = (id: string, force = false) =>
    this.json<{ queued: boolean; pipelineId: string }>("POST", `/v1/pipelines/${enc(id)}/rerun`, { force });
  /** Runs the garbage collector now and returns the retention policy with its result. */
  gc = () => this.json<GCView>("POST", "/v1/gc", {});
  cancelPipeline = (id: string) => this.json<CancelResult>("POST", `/v1/pipelines/${enc(id)}/cancel`, {});

  run = (id: string) => this.json<RunView>("GET", `/v1/runs/${enc(id)}`);
  cancelRun = (id: string) => this.json<{ canceled: boolean }>("POST", `/v1/runs/${enc(id)}/cancel`, {});
  /** Reads log bytes [offset, offset+limit). Use a step's offset/length to read one step. */
  log = async (id: string, offset = 0, limit = 1 << 20): Promise<LogChunk> => {
    const resp = await this.req("GET", `/v1/runs/${enc(id)}/log?offset=${offset}&limit=${limit}`);
    const text = await resp.text();
    return {
      text,
      nextOffset: Number(resp.headers.get("X-Esteira-Offset") ?? offset),
      status: (resp.headers.get("X-Esteira-Status") ?? "success") as RunStatus,
      size: resp.headers.get("X-Esteira-Size") ? Number(resp.headers.get("X-Esteira-Size")) : undefined,
    };
  };
  /** Artifact archive (.tar.gz); the caller saves the Blob/ArrayBuffer. */
  artifact = (sha: string) => this.req("GET", `/v1/blobs/${enc(sha)}`);

  runners = () => this.json<{ runners: RunnerView[] }>("GET", "/v1/runners").then((r) => r.runners);
  stats = (q: { repo?: string; days?: number } = {}) => this.json<Stats>("GET", "/v1/stats" + qs(q));
  config = () => this.json<ConfigView>("GET", "/v1/config");
  revokeDevice = (id: string) => this.json("DELETE", `/v1/devices/${enc(id)}`);
}

function enc(s: string): string {
  return encodeURIComponent(s);
}

function qs(q: Record<string, string | number | undefined>): string {
  const p = Object.entries(q).filter(([, v]) => v !== undefined && v !== "");
  return p.length ? "?" + p.map(([k, v]) => `${k}=${enc(String(v))}`).join("&") : "";
}

// ---- Pairing v2 HTTP flow (claim → poll → ack), used by web and mobile ----

export interface ClaimResponse {
  requestId: string;
  code: string;
  expiresInSec: number;
}

export interface PollResponse {
  status: "pending" | "approved" | "denied" | "expired";
  token?: string;
  deviceId?: string;
}

export async function pairClaim(baseUrl: string, body: { secret: string; device: string; platform: string; nonce: string }, f: typeof fetch = fetch): Promise<ClaimResponse> {
  const resp = await f(baseUrl.replace(/\/$/, "") + "/v1/pair/claim", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (resp.status !== 202) throw new ApiError(resp.status, "claim_rejected", "O servidor recusou o pareamento (link expirado ou já usado).");
  return resp.json();
}

export async function pairPoll(baseUrl: string, requestId: string, secret: string, f: typeof fetch = fetch): Promise<PollResponse> {
  const resp = await f(baseUrl.replace(/\/$/, "") + "/v1/pair/claim/" + enc(requestId), { headers: { "X-Pair-Secret": secret } });
  if (!resp.ok) throw new ApiError(resp.status, "poll_failed", "Falha ao consultar o pareamento.");
  return resp.json();
}

export async function pairAck(baseUrl: string, requestId: string, secret: string, f: typeof fetch = fetch): Promise<void> {
  await f(baseUrl.replace(/\/$/, "") + "/v1/pair/claim/" + enc(requestId) + "/ack", { method: "POST", headers: { "X-Pair-Secret": secret } });
}
