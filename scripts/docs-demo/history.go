package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/report"
	"github.com/selfstream-hub/esteira/internal/store"
)

const (
	macRunner    = "device:Mac de demonstração"
	laptopRunner = "device:Notebook de demonstração"
)

// stepSpec is one step of a seeded run: its output and how long it "took".
type stepSpec struct {
	name   string
	secs   int
	exit   int
	lines  []string
	groups []groupSpec
	open   bool // still running: no end marker, last group left open
}

type groupSpec struct {
	name  string
	secs  int
	lines []string
}

// jobSpec is one run of a pipeline.
type jobSpec struct {
	kind, name, platform, runner, status string
	reuse                                string // name of the job whose first success this run reuses
	secs                                 int
	steps                                []stepSpec
	report                               *report.Summary
	artifact                             bool
	detail                               string
}

type pipeSpec struct {
	repo, ref, msg, author, trigger, actor, status string
	commit                                         int // index into repoCommits
	ago                                            time.Duration
	mirrors                                        []store.MirrorResult
	jobs                                           []jobSpec
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// writeLog renders a run log in the exact marker format the runner produces.
func writeLog(path string, start time.Time, steps []stepSpec) {
	var b strings.Builder
	t := start
	for i, s := range steps {
		fmt.Fprintf(&b, "\n##[esteira-step %d start 0 %d]\n", i, t.Unix())
		inner := t
		for _, l := range s.lines {
			b.WriteString(l + "\n")
		}
		for _, gr := range s.groups {
			fmt.Fprintf(&b, "\n##[esteira-group %d %s]\n", inner.Unix(), gr.name)
			for _, l := range gr.lines {
				b.WriteString(l + "\n")
			}
			inner = inner.Add(time.Duration(gr.secs) * time.Second)
			if s.open && gr.name == s.groups[len(s.groups)-1].name {
				continue
			}
			fmt.Fprintf(&b, "\n##[esteira-endgroup %d]\n", inner.Unix())
		}
		if s.open {
			break
		}
		t = t.Add(time.Duration(s.secs) * time.Second)
		fmt.Fprintf(&b, "\n##[esteira-step %d end %d %d]\n", i, s.exit, t.Unix())
		if s.exit != 0 {
			break
		}
	}
	_ = os.WriteFile(path, []byte(b.String()), 0o600)
}

func seedHistory(ctx context.Context, ctl *controller.Controller, st *store.Store, dir string) {
	now := time.Now()
	ok := []store.MirrorResult{{Name: "github", OK: true}, {Name: "bitbucket", OK: true}}
	var specs []pipeSpec

	apiJobs := func(passTests bool, secs int) []jobSpec {
		return []jobSpec{
			{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "success", secs: secs, artifact: true,
				steps: apiSteps(passTests), report: &report.Summary{Files: 6, Tests: 184, TimeMs: 41200}},
			{kind: "build", name: "mac", platform: "darwin/arm64", runner: macRunner, status: "success", secs: 96, artifact: true,
				steps: []stepSpec{{name: "run", secs: 96, lines: []string{"ok  \tgithub.com/demo-org/loja-api/internal/cart\t1.204s", "ok  \tgithub.com/demo-org/loja-api/internal/shipping\t0.871s", "ok  \tgithub.com/demo-org/loja-api/internal/payments\t2.310s"}}}},
			{kind: "deploy", name: "prod", platform: "linux/amd64", runner: serverName, status: "success", secs: 38,
				steps: []stepSpec{{name: "run", secs: 38, lines: []string{"==> enviando artefato dist/ (6.4 MB)", "==> trocando o symlink de release", "==> health check em /healthz: 200 OK", "deploy concluído em 38s"}}}},
		}
	}

	// Detailed, recent pipelines (these have logs, steps and reports).
	specs = append(specs,
		pipeSpec{repo: "loja-api", ref: "refs/heads/main", msg: "refactor: extrai o cliente de estoque", author: "Carla Demo", trigger: "push", actor: "Carla Demo", status: "running", commit: 3, ago: 95 * time.Second,
			jobs: []jobSpec{
				{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "running", secs: 80, steps: runningSteps()},
				{kind: "build", name: "mac", platform: "darwin/arm64", runner: macRunner, status: "skipped", detail: "aguardando o Mac: rode `esteira run`"},
			}},
		pipeSpec{repo: "loja-api", ref: "refs/heads/main", msg: "chore: ajusta mensagem de log", author: "Ana Demo", trigger: "push", actor: "Ana Demo", status: "success", commit: 5, ago: 38 * time.Minute, mirrors: ok,
			jobs: []jobSpec{
				{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "success", reuse: "ci", secs: 0},
				{kind: "build", name: "mac", platform: "darwin/arm64", runner: macRunner, status: "success", reuse: "mac", secs: 0},
				{kind: "deploy", name: "prod", platform: "linux/amd64", runner: serverName, status: "success", secs: 31,
					steps: []stepSpec{{name: "run", secs: 31, lines: []string{"==> enviando artefato dist/ (6.4 MB)", "==> trocando o symlink de release", "==> health check em /healthz: 200 OK"}}}},
			}},
		pipeSpec{repo: "loja-api", ref: "refs/heads/feat/pix", msg: "feat: pagamento por Pix (rascunho)", author: "Bruno Demo", trigger: "push", actor: "Bruno Demo", status: "failed", commit: 4, ago: 3*time.Hour + 12*time.Minute, mirrors: ok,
			jobs: []jobSpec{
				{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "failed", secs: 128, steps: failingSteps(),
					report: &report.Summary{Files: 6, Tests: 191, Failures: 2, TimeMs: 38900, Failed: []report.TestCase{
						{Suite: "payments", Name: "TestPixCobrancaExpira", Message: "esperado status \"expirada\", obtido \"pendente\""},
						{Suite: "payments", Name: "TestPixWebhookAssinaturaInvalida", Message: "esperado 401, obtido 200"}}}},
			}},
		pipeSpec{repo: "loja-api", ref: "refs/heads/main", msg: "feat: webhook de pedido pago", author: "Ana Demo", trigger: "push", actor: "Ana Demo", status: "success", commit: 2, ago: 26 * time.Hour, mirrors: ok, jobs: apiJobs(true, 251)},
		pipeSpec{repo: "loja-api", ref: "refs/tags/v1.4.0", msg: "feat: webhook de pedido pago", author: "Ana Demo", trigger: "push", actor: "Ana Demo", status: "success", commit: 2, ago: 25 * time.Hour, mirrors: ok,
			jobs: []jobSpec{
				{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "success", reuse: "ci", secs: 0},
				{kind: "build", name: "mac", platform: "darwin/arm64", runner: macRunner, status: "success", reuse: "mac", secs: 0},
			}},
		pipeSpec{repo: "loja-web", ref: "refs/heads/main", msg: "style: espaçamento da grade de produtos", author: "Carla Demo", trigger: "push", actor: "Carla Demo", status: "success", commit: 3, ago: 2*time.Hour + 20*time.Minute,
			mirrors: []store.MirrorResult{{Name: "github", OK: true}},
			jobs: []jobSpec{
				{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "success", secs: 142, artifact: true, steps: webSteps()},
				{kind: "deploy", name: "site", platform: "linux/amd64", runner: serverName, status: "success", secs: 22,
					steps: []stepSpec{{name: "run", secs: 22, lines: []string{"==> sincronizando dist/ com o servidor estático", "==> 214 arquivos, 3.1 MB", "publicado"}}}},
			}},
		pipeSpec{repo: "loja-web", ref: "refs/heads/main", msg: "feat: busca com sugestões", author: "Bruno Demo", trigger: "dispatch", actor: "Painel web (demo)", status: "success", commit: 2, ago: 29 * time.Hour,
			mirrors: []store.MirrorResult{{Name: "github", OK: true}},
			jobs: []jobSpec{
				{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: "success", secs: 151, artifact: true, steps: webSteps()},
				{kind: "deploy", name: "site", platform: "linux/amd64", runner: serverName, status: "success", secs: 25},
			}},
		pipeSpec{repo: "homelab-agent", ref: "refs/tags/v0.7.0", msg: "chore: bump 0.7.0", author: "Diego Demo", trigger: "local", actor: "Mac de demonstração", status: "success", commit: 2, ago: 5 * time.Hour,
			mirrors: []store.MirrorResult{{Name: "forgejo", OK: true}},
			jobs: []jobSpec{
				{kind: "build", name: "mac", platform: "darwin/arm64", runner: macRunner, status: "success", secs: 214, artifact: true,
					steps: []stepSpec{{name: "run", secs: 214, lines: []string{"   Compiling homelab-agent v0.7.0", "    Finished `release` profile [optimized] target(s) in 3m 34s"}}}},
				{kind: "build", name: "linux", platform: "linux/arm64", runner: serverName, status: "success", secs: 402, artifact: true,
					steps: []stepSpec{{name: "run", secs: 402, lines: []string{"running 58 tests", "test result: ok. 58 passed; 0 failed", "    Finished `release` profile [optimized] target(s) in 6m 42s"}}}},
			}},
		pipeSpec{repo: "homelab-agent", ref: "refs/heads/main", msg: "fix: reconecta ao controlador após suspensão", author: "Diego Demo", trigger: "rerun", actor: "Painel web (demo)", status: "failed", commit: 1, ago: 31 * time.Hour,
			mirrors: []store.MirrorResult{{Name: "forgejo", OK: false, Error: "chave de deploy recusada pelo forge"}},
			jobs: []jobSpec{
				{kind: "build", name: "linux", platform: "linux/arm64", runner: serverName, status: "success", secs: 389, artifact: true,
					steps: []stepSpec{{name: "run", secs: 389, lines: []string{"test result: ok. 57 passed; 0 failed"}}}},
				{kind: "build", name: "mac", platform: "darwin/arm64", runner: laptopRunner, status: "success", secs: 201, artifact: true},
			}},
	)

	// Older history for the insights charts: deterministic, no logs.
	rng := rand.New(rand.NewSource(7))
	repos := []string{"loja-api", "loja-web", "homelab-agent"}
	for d := 2; d <= 27; d++ {
		for k := 0; k < 2+rng.Intn(4); k++ {
			repo := repos[rng.Intn(3)]
			status, jstatus := "success", "success"
			r := rng.Intn(10)
			if r == 0 {
				status, jstatus = "failed", "failed"
			}
			jobs := []jobSpec{{kind: "build", name: "ci", platform: "linux/amd64", runner: serverName, status: jstatus, secs: 120 + rng.Intn(180)}}
			if repo == "homelab-agent" {
				jobs[0].name = "linux"
				jobs = append(jobs, jobSpec{kind: "build", name: "mac", platform: "darwin/arm64", runner: macRunner, status: "success", secs: 180 + rng.Intn(60)})
			}
			if r >= 8 {
				jobs[0].reuse, jobs[0].secs = jobs[0].name, 0
			}
			if status == "success" && repo != "homelab-agent" {
				dn := "prod"
				if repo == "loja-web" {
					dn = "site"
				}
				jobs = append(jobs, jobSpec{kind: "deploy", name: dn, platform: "linux/amd64", runner: serverName, status: "success", secs: 20 + rng.Intn(25)})
			}
			ci := rng.Intn(len(repoCommits[repo]))
			specs = append(specs, pipeSpec{repo: repo, ref: "refs/heads/main", msg: olderMsg(rng), author: []string{"Ana Demo", "Bruno Demo", "Carla Demo"}[rng.Intn(3)], trigger: "push", actor: "Ana Demo",
				status: status, commit: ci, ago: time.Duration(d)*24*time.Hour - time.Duration(rng.Intn(14*60))*time.Minute, jobs: jobs})
		}
	}

	first := map[string]string{} // repo|job|tree -> first successful run id
	last := map[string]string{}  // repo|job -> latest successful run id so far
	// Insert oldest first so reuse can point at an earlier success.
	for i := len(specs) - 1; i >= 0; i-- {
		insertPipeline(ctx, ctl, st, now, specs[i], first, last)
	}
}

func olderMsg(r *rand.Rand) string {
	m := []string{"fix: corrige o arredondamento de centavos", "feat: novo filtro por categoria", "chore: atualiza dependências", "perf: reduz consultas no catálogo",
		"fix: timeout no cliente de frete", "docs: atualiza o guia de integração", "refactor: simplifica o carrinho", "test: cobre o fluxo de cupom"}
	return m[r.Intn(len(m))]
}

func insertPipeline(ctx context.Context, ctl *controller.Controller, st *store.Store, now time.Time, sp pipeSpec, first, last map[string]string) {
	c := repoCommits[sp.repo][sp.commit]
	created := now.Add(-sp.ago)
	p := &store.Pipeline{Repo: sp.repo, Ref: sp.ref, Commit: c.sha, Tree: c.tree, Trigger: sp.trigger, Actor: sp.actor, Message: sp.msg,
		Author: sp.author, Status: sp.status, Mirrors: sp.mirrors, CreatedAt: ts(created)}
	end := created
	total := 0
	for _, j := range sp.jobs {
		total += j.secs
	}
	end = created.Add(time.Duration(total+6) * time.Second)
	if sp.status != "running" {
		p.FinishedAt = ts(end)
	}
	check(st.InsertPipeline(ctx, p))

	cursor := created.Add(2 * time.Second)
	for _, j := range sp.jobs {
		r := &store.Run{PipelineID: p.ID, Repo: sp.repo, Kind: j.kind, Name: j.name, Tree: c.tree, Commit: c.sha, Ref: sp.ref,
			Platform: j.platform, Status: j.status, Runner: j.runner, Detail: j.detail, CreatedAt: ts(created)}
		for _, s := range j.steps {
			r.StepNames = append(r.StepNames, s.name)
		}
		key := sp.repo + "|" + j.name + "|" + c.tree
		switch {
		case j.reuse != "":
			orig := last[sp.repo+"|"+j.reuse]
			if orig == "" {
				// no earlier success to point at: show it as a plain, fast success
				r.StartedAt, r.FinishedAt = ts(cursor), ts(cursor.Add(time.Duration(90+len(j.name))*time.Second))
				j.artifact = true
			} else {
				r.ReusedFrom = orig
				// A reused run carries the duration of the original: that is the time saved.
				saved := 90 * time.Second
				if o, err := st.GetRun(ctx, orig); err == nil {
					saved = controller.Duration(o)
				}
				r.StartedAt, r.FinishedAt = ts(created), ts(created.Add(saved))
			}
		case j.status == "skipped":
			// never started
		case j.status == "running":
			r.StartedAt = ts(cursor)
		default:
			r.StartedAt = ts(cursor)
			r.FinishedAt = ts(cursor.Add(time.Duration(j.secs) * time.Second))
		}
		if j.artifact && j.status == "success" {
			sum := sha256.Sum256([]byte(key + r.PipelineID))
			r.ArtifactSHA = hex.EncodeToString(sum[:])
		}
		if j.report != nil {
			b, _ := json.Marshal(j.report)
			r.Report = b
		}
		check(st.InsertRun(ctx, r))
		if j.status == "success" && r.ReusedFrom == "" {
			last[sp.repo+"|"+j.name] = r.ID
			if _, seen := first[key]; !seen {
				first[key] = r.ID
			}
		}
		if len(j.steps) > 0 && r.ReusedFrom == "" {
			writeLog(ctl.LogPath(r.ID), cursor, j.steps)
		}
		if j.reuse == "" {
			cursor = cursor.Add(time.Duration(j.secs) * time.Second)
		}
	}
}

// ---- seeded logs -----------------------------------------------------------

func apiSteps(pass bool) []stepSpec {
	return []stepSpec{
		{name: "Testes", secs: 74, groups: []groupSpec{
			{name: "Pacotes de domínio", secs: 41, lines: []string{
				"ok  \tgithub.com/demo-org/loja-api/internal/cart\t1.204s\tcoverage: 91.3% of statements",
				"ok  \tgithub.com/demo-org/loja-api/internal/catalog\t0.932s\tcoverage: 88.7% of statements",
				"ok  \tgithub.com/demo-org/loja-api/internal/shipping\t0.871s\tcoverage: 93.0% of statements"}},
			{name: "Integração (Postgres efêmero)", secs: 33, lines: []string{
				"ok  \tgithub.com/demo-org/loja-api/internal/orders\t12.418s",
				"ok  \tgithub.com/demo-org/loja-api/internal/payments\t9.730s"}}}},
		{name: "Lint", secs: 22, lines: []string{"golangci-lint run ./...", "0 issues."}},
		{name: "Build", secs: 31, lines: []string{"go build -trimpath -ldflags \"-s -w\" -o dist/loja-api ./cmd/loja-api", "dist/loja-api  14.2 MB"}},
	}
}

func failingSteps() []stepSpec {
	return []stepSpec{
		{name: "Testes", secs: 128, exit: 1, groups: []groupSpec{
			{name: "Pacotes de domínio", secs: 40, lines: []string{
				"ok  \tgithub.com/demo-org/loja-api/internal/cart\t1.204s",
				"ok  \tgithub.com/demo-org/loja-api/internal/shipping\t0.871s"}},
			{name: "Integração (Postgres efêmero)", secs: 86, lines: []string{
				"--- FAIL: TestPixCobrancaExpira (0.42s)",
				"    pix_test.go:88: esperado status \"expirada\", obtido \"pendente\"",
				"--- FAIL: TestPixWebhookAssinaturaInvalida (0.03s)",
				"    pix_test.go:121: esperado 401, obtido 200",
				"FAIL\tgithub.com/demo-org/loja-api/internal/payments\t9.812s"}}},
			lines: []string{"go test -json ./... | go-junit-report > out/junit.xml", "FAIL"}},
	}
}

func runningSteps() []stepSpec {
	return []stepSpec{
		{name: "Testes", secs: 61, lines: []string{"ok  \tgithub.com/demo-org/loja-api/internal/cart\t1.204s", "ok  \tgithub.com/demo-org/loja-api/internal/orders\t12.418s", "ok  \tgithub.com/demo-org/loja-api/internal/payments\t9.730s"}},
		{name: "Lint", secs: 22, lines: []string{"golangci-lint run ./...", "0 issues."}},
		{name: "Build", secs: 12, open: true, groups: []groupSpec{
			{name: "Compilando pacotes", secs: 12, lines: []string{"go build -trimpath -o dist/loja-api ./cmd/loja-api", "github.com/demo-org/loja-api/internal/stock", "github.com/demo-org/loja-api/internal/orders"}}}},
	}
}

func webSteps() []stepSpec {
	return []stepSpec{
		{name: "Instalar", secs: 38, lines: []string{"added 612 packages in 38s", "142 packages are looking for funding"}},
		{name: "Lint e tipos", secs: 49, lines: []string{"> eslint .", "> tsc --noEmit", "sem erros"}},
		{name: "Build", secs: 55, lines: []string{"vite v6.3.5 building for production...", "✓ 1184 modules transformed.", "dist/assets/index-9f3a1c.js  214.52 kB │ gzip: 68.41 kB", "✓ built in 14.82s"}},
	}
}
