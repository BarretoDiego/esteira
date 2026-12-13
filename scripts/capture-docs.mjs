// Gera as capturas de tela de docs/screenshots/ com dados fictícios.
//
//   PLAYWRIGHT_CORE=/caminho/para/node_modules/playwright-core \
//   CHROMIUM_PATH=/caminho/para/Chromium  node scripts/capture-docs.mjs
//
// Sobe `go run ./scripts/docs-demo` (servidor real + seed fictício em diretório
// temporário, porta livre), pareia o navegador com o token do seed e captura as telas.
// Desktop 1440x900 @2x; celular (PWA) 390x844 @3x; tema escuro.
import { spawn, execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const out = join(root, "docs", "screenshots");
mkdirSync(out, { recursive: true });
const only = process.argv.slice(2);

const pw = await import(process.env.PLAYWRIGHT_CORE ? pathToFileURL(join(process.env.PLAYWRIGHT_CORE, "index.js")).href : "playwright-core");
const chromium = pw.chromium ?? pw.default.chromium;

const data = mkdtempSync(join(tmpdir(), "esteira-docs-"));
const bin = join(data, "docs-demo");
execFileSync("go", ["build", "-o", bin, "./scripts/docs-demo"], { cwd: root, stdio: "inherit" });
const demo = spawn(bin, ["-data", join(data, "state"), "-port", "0"], { cwd: root, stdio: ["ignore", "pipe", "inherit"] });
const { url, token } = await new Promise((resolve, reject) => {
  let buf = "";
  demo.stdout.on("data", (d) => {
    buf += d;
    const line = buf.split("\n").find((l) => l.startsWith("{"));
    if (line) resolve(JSON.parse(line));
  });
  demo.on("exit", (c) => reject(new Error("docs-demo terminou com código " + c)));
});

const api = async (p) => (await fetch(url + p, { headers: { Authorization: "Bearer " + token } })).json();
const { pipelines } = await api("/v1/pipelines?limit=200");
const find = (f) => pipelines.find(f);
const running = find((p) => p.status === "running");
const ok = find((p) => p.repo === "loja-api" && p.status === "success" && p.reused === 0 && p.jobs === 3);
const failed = find((p) => p.status === "failed" && p.repo === "loja-api");
const detail = async (id) => (await api("/v1/pipelines/" + id)).runs;

// Abre o passo indicado e rola até o painel do job para o log ficar visível.
const openStep = (label, { top = ".job-panel", groups = false } = {}) => async (page) => {
  const head = page.locator(".step-head", { hasText: label }).first();
  if ((await head.getAttribute("aria-expanded")) !== "true") await head.click();
  await page.waitForTimeout(900);
  if (groups) {
    const closed = page.locator(".step.open .groups .group-head[aria-expanded=false]");
    for (let n = await closed.count(); n > 0; n = await closed.count()) await closed.first().click();
    await page.waitForTimeout(900);
  }
  await page.evaluate((sel) => {
    const el = document.querySelector(sel) ?? document.querySelector(".steps");
    el?.scrollIntoView({ block: "start" });
  }, top);
};

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH, args: ["--hide-scrollbars"] });

async function shot(name, { mobile = false, route, prepare, full = false }) {
  if (only.length && !only.includes(name)) return;
  const ctx = await browser.newContext({
    viewport: mobile ? { width: 390, height: 844 } : { width: 1440, height: 900 },
    deviceScaleFactor: mobile ? 3 : 2,
    isMobile: mobile,
    hasTouch: mobile,
    colorScheme: "dark",
    locale: "pt-BR",
    timezoneId: "America/Sao_Paulo",
  });
  await ctx.addInitScript((t) => localStorage.setItem("esteira.token", t), token);
  const page = await ctx.newPage();
  await page.goto(url + "/#/" + route);
  await page.waitForLoadState("networkidle");
  await page.waitForTimeout(1200);
  // Cabeçalhos "sticky" de passos/grupos cobrem o log em capturas rolando a página: desativa só aqui.
  await page.addStyleTag({ content: ".step.open .step-head, .group-head { position: static !important; }" });
  if (prepare) await prepare(page);
  await page.waitForTimeout(600);
  await page.screenshot({ path: join(out, name + ".png"), fullPage: full });
  await ctx.close();
  console.log("ok", name);
}

try {
  await shot("execucoes-desktop", { route: "pipelines" });
  const okRuns = await detail(ok.id);
  const ci = okRuns.find((r) => r.name === "ci");
  await shot("execucao-detalhe-desktop", { route: `pipelines/${ok.id}/runs/${ci.id}` });
  await shot("execucao-log-desktop", { route: `pipelines/${ok.id}/runs/${ci.id}`, prepare: openStep("Testes", { top: ".steps", groups: true }) });
  const failRuns = await detail(failed.id);
  await shot("execucao-falha-desktop", { route: `pipelines/${failed.id}/runs/${failRuns[0].id}`, prepare: openStep("Testes", { top: ".steps" }) });
  const liveRuns = await detail(running.id);
  await shot("execucao-ao-vivo-desktop", { route: `pipelines/${running.id}/runs/${liveRuns[0].id}`, prepare: openStep("Build", { top: ".steps" }) });
  await shot("receitas-desktop", { route: "receitas?repo=loja-api" });
  await shot("runners-desktop", { route: "runners" });
  await shot("insights-desktop", { route: "insights" });
  await shot("configuracao-desktop", { route: "config" });
  await shot("execucoes-mobile", { mobile: true, route: "pipelines" });
  await shot("execucao-detalhe-mobile", { mobile: true, route: `pipelines/${ok.id}/runs/${ci.id}` });
} finally {
  await browser.close();
  demo.kill("SIGTERM");
  setTimeout(() => rmSync(data, { recursive: true, force: true }), 500);
}
