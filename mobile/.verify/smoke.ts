// Functional smoke test: runs the same shared-client calls the app makes against a local server.
import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { ApiError, EsteiraClient, pairAck, pairClaim, pairPoll } from "../../shared/api";
import { cleanLog } from "../../shared/format";
import { computeVerificationCode, generateNonceHex } from "../../shared/pairing";
import { parseEsteiraPairing } from "../src/pairing-uri";

const BIN = process.env.ESTEIRA_BIN!;
const OVERRIDE = "http://127.0.0.1:4590";
const env = { ...process.env, ESTEIRA_DATA_DIR: process.env.ESTEIRA_DATA_DIR! };
const admin = (...a: string[]) => execFileSync(BIN, ["admin", ...a], { env, encoding: "utf8" });
const ok = (m: string) => console.log("OK  ", m);
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const out = admin("pair");
  const link = /'(esteira:\/\/pair\?[^']+)'/.exec(out)![1];
  // Strict parse (as from QR): https url from the link.
  const strict = parseEsteiraPairing(link);
  ok(`parse strict → ${strict.baseUrl} (${strict.name})`);
  try { parseEsteiraPairing(link.replace("esteira://", "enxame://")); throw new Error("should refuse"); } catch (e) { ok(`refuses other scheme: ${(e as Error).message.slice(0, 40)}…`); }
  const p = parseEsteiraPairing(link, OVERRIDE); // Avançado override (http LAN debug)
  ok(`parse override → ${p.baseUrl}`);

  const nonce = generateNonceHex((n) => new Uint8Array(randomBytes(n)));
  const claim = await pairClaim(p.baseUrl, { secret: p.secret, device: "smoke (Esteira)", platform: "esteira-android", nonce });
  if (claim.code !== computeVerificationCode(p.secret, nonce)) throw new Error("code mismatch");
  ok(`claim ${claim.requestId} code ${claim.code} verified (expires ${claim.expiresInSec}s)`);
  const pending = admin("pending");
  if (!pending.includes(claim.requestId)) throw new Error("pending does not list request");
  ok("admin pending lists the request");
  let poll = await pairPoll(p.baseUrl, claim.requestId, p.secret);
  ok(`poll before approve: ${poll.status}`);
  admin("approve", claim.requestId);
  for (let i = 0; i < 10 && poll.status !== "approved"; i++) {
    await sleep(500);
    poll = await pairPoll(p.baseUrl, claim.requestId, p.secret);
  }
  if (!poll.token) throw new Error("no token");
  await pairAck(p.baseUrl, claim.requestId, p.secret);
  ok(`approved, token received, ack sent (device ${poll.deviceId})`);

  let unauthorized = 0;
  const guarded: typeof fetch = async (i, init) => { const r = await fetch(i, init); if (r.status === 401) unauthorized++; return r; };
  const client = new EsteiraClient({ baseUrl: p.baseUrl, token: () => poll.token, fetch: guarded });
  const me = await client.me();
  ok(`me: ${me.server} v${me.version} device=${me.device} platforms=${me.platforms.join(",")}`);
  const repos = await client.repos();
  ok(`repos: ${repos.map((r) => `${r.name} ${r.remote}`).join("; ")}`);

  // Push a commit with a recipe: one linux job (fails without docker) and one darwin job (skipped: no runner).
  const work = process.env.WORK!;
  const git = (...a: string[]) => execFileSync("git", a, { cwd: work, encoding: "utf8", env: { ...process.env, GIT_TERMINAL_PROMPT: "0" } });
  execFileSync("rm", ["-rf", work]);
  execFileSync("mkdir", ["-p", work]);
  git("init", "-q", "-b", "main");
  require("node:fs").writeFileSync(`${work}/.esteira.yml`, `version: 1
jobs:
  test:
    platform: linux/amd64
    image: alpine:3.20
    run: |
      echo hello from esteira
  mac:
    platform: darwin/arm64
    run: |
      echo mac
`);
  git("add", ".");
  git("-c", "user.name=Smoke", "-c", "user.email=smoke@example.invalid", "commit", "-q", "-m", "feat: primeiro commit\n\ncorpo");
  const remote = repos[0].remote.replace(/^https:\/\/[^/]+/, OVERRIDE).replace("://", `://x:${poll.token}@`);
  git("push", "-q", remote, "main");
  ok("git push to demo");

  let pipes = await client.pipelines({ limit: 60 });
  for (let i = 0; i < 30 && (!pipes.length || ["queued", "running"].includes(pipes[0].status)); i++) {
    await sleep(1000);
    pipes = await client.pipelines({ limit: 60 });
  }
  const pl = pipes[0];
  ok(`pipelines: ${pipes.length}; latest ${pl.status} "${pl.message.split("\n")[0]}" ${pl.repo} ${pl.ref} jobs=${pl.jobs} failed=${pl.failedJobs} skipped=${pl.skipped} reused=${pl.reused} ${pl.durationMs}ms`);
  ok(`filter repo=demo: ${(await client.pipelines({ repo: "demo" })).length}, status=failed: ${(await client.pipelines({ status: "failed" })).length}`);
  const det = await client.pipeline(pl.id);
  for (const r of det.runs) {
    ok(`run ${r.kind}/${r.name} ${r.platform} ${r.status} runner=${r.runner || "-"} steps=${r.steps.map((s) => `${s.name}:${s.status}[${s.offset}+${s.length}]`).join(",")} detail=${(r.detail || "").slice(0, 80)}`);
    const run = await client.run(r.id);
    const full = await client.log(run.id, 0);
    ok(`  log size=${full.size ?? 0} next=${full.nextOffset} status=${full.status}: ${JSON.stringify(cleanLog(full.text).slice(0, 120))}`);
    for (const st of run.steps) {
      const ch = await client.log(run.id, st.offset, st.length);
      ok(`  step ${st.index} "${st.name}" → ${ch.text.length} bytes`);
    }
  }
  const refs = await client.refs("demo");
  ok(`refs: ${refs.map((r) => `${r.ref}@${r.commit.slice(0, 7)} pipeline=${r.pipeline?.status ?? "-"}`).join(", ")}`);
  const d = await client.dispatch("demo", "refs/heads/main", false);
  ok(`dispatch → ${d.ref} ${d.commit.slice(0, 7)}`);
  await sleep(1500);
  await client.rerun(pl.id, true);
  ok("rerun force accepted");
  await sleep(1500);
  const c = await client.cancelPipeline((await client.pipelines())[0].id);
  ok(`cancel pipeline → canceled=${c.canceled}`);
  const after = await client.pipelines();
  ok(`pipelines now: ${after.map((x) => `${x.trigger}:${x.status}:reused=${x.reused}`).join(" | ")}`);
  const runners = await client.runners();
  ok(`runners: ${runners.map((r) => `${r.name}(${r.kind}) ${r.platforms.join("/")} online=${r.online} busy=${r.busy}/${r.capacity ?? "-"}`).join("; ")}`);
  for (const days of [7, 30, 90]) {
    const st = await client.stats({ days });
    ok(`stats ${days}d: runs=${st.runs} reused=${st.reused} saved=${st.savedMs} build=${st.buildMs} daily=${st.daily.length} jobs=${st.jobs.map((j) => `${j.name}:${j.success}/${j.runs} p50=${j.p50Ms}`).join(",")}`);
  }
  const cfg = await client.config();
  ok(`config: server=${cfg.server.server} repos=${cfg.repos.length} devices=${cfg.devices.map((x) => `${x.name}[${x.platform}]`).join(",")} tap="${cfg.tap.command}"`);
  try { await client.revokeDevice(cfg.server.deviceId); throw new Error("self revoke allowed?"); } catch (e) { ok(`self revoke refused: ${(e as ApiError).status} ${(e as ApiError).message}`); }

  // Revoke from host → next call is 401 → app returns to pairing.
  admin("revoke", cfg.server.deviceId);
  try { await client.me(); } catch (e) { ok(`after host revoke: ${(e as ApiError).status}; unauthorized hook fired=${unauthorized}`); }
}

main().catch((e) => { console.error("FAIL", e); process.exit(1); });
