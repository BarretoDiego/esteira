import { useState, type ReactNode } from "react";
import { Beer, CheckCircle2, Eraser, GitFork, KeyRound, Laptop, Loader2, LogOut, Pencil, Plus, Server, ShieldAlert, Trash2 } from "lucide-react";
import type { ConfigView, GCView, Mirror, RepoView } from "../../../shared/api";
import { ago, gcSummary } from "../../../shared/format";
import { useApp } from "../App";
import { client } from "../lib/session";
import { usePoll, useTick } from "../lib/hooks";
import { Command, CopyButton, Disclosure, ErrorBanner, Loading, Notice, PageHeader, Platform } from "../components/ui";

const REPO_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;
const MIRROR_RE = /^[a-z0-9][a-z0-9_-]{0,39}$/;

export function SettingsScreen() {
  const { me, shell, signOut, reloadRepos } = useApp();
  const cfg = usePoll(() => client.config(), [], 0);
  const c = cfg.data;
  const reload = () => {
    cfg.reload();
    reloadRepos();
  };

  return (
    <div className="page">
      <PageHeader
        title="Configuração"
        subtitle="Servidor, repositórios, espelhos e aparelhos. Valores de segredos nunca passam pela API."
        actions={
          !shell && (
            <button
              className="btn btn-ghost"
              onClick={() => {
                if (window.confirm("Esquecer o token deste navegador? Você vai precisar parear de novo.")) signOut();
              }}
            >
              <LogOut size={15} /> Sair deste navegador
            </button>
          )
        }
      />
      <ErrorBanner error={cfg.error} onRetry={cfg.reload} />
      {!c ? (
        <Loading />
      ) : (
        <>
          <ServerCard c={c} />
          <ReposCard c={c} reload={reload} />
          <SecretsCard c={c} />
          <DevicesCard c={c} currentId={me.deviceId} reload={cfg.reload} />
          <TapCard c={c} />
          <GCCard gc={c.gc} />
        </>
      )}
    </div>
  );
}

function GCCard({ gc }: { gc: GCView }) {
  const now = useTick(30000);
  const [view, setView] = useState(gc);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const last = view.last;

  async function run() {
    setBusy(true);
    setError(undefined);
    try {
      setView(await client.gc());
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="card">
      <div className="card-title">
        <Eraser size={16} /> Limpeza
      </div>
      <p className="faint">
        A cada hora o servidor apaga artefatos antigos (mantém os {view.keepArtifacts} builds mais recentes de cada job e tudo dos últimos {view.keepDays} dias), releases fora do tap, logs com mais de {view.keepLogDays} dias, pastas de trabalho abandonadas e imagens Docker órfãs. Os registros das execuções ficam.
      </p>
      <div className="kv-grid">
        <Row k="Última limpeza">{last ? <span title={new Date(last.at).toLocaleString("pt-BR")}>{ago(last.at, now)}</span> : "ainda não rodou"}</Row>
        {last && <Row k="Resultado">{gcSummary(last)}</Row>}
      </div>
      {last?.errors?.length ? <Notice tone="warn">{last.errors.join(" · ")}</Notice> : null}
      <ErrorBanner error={error} />
      <div>
        <button className="btn" onClick={() => void run()} disabled={busy}>
          {busy ? <Loader2 size={15} className="spin" /> : <Eraser size={15} />} Limpar agora
        </button>
      </div>
    </div>
  );
}

function Row({ k, children }: { k: string; children: ReactNode }) {
  return (
    <div className="kv">
      <div className="kv-k">{k}</div>
      <div className="kv-v">{children}</div>
    </div>
  );
}

function ServerCard({ c }: { c: ConfigView }) {
  const s = c.server;
  return (
    <div className="card">
      <div className="card-title">
        <Server size={16} /> Servidor
      </div>
      <div className="kv-grid">
        <Row k="Nome">{s.server || "—"}</Row>
        <Row k="Versão">{s.version}</Row>
        <Row k="URL pública">
          <span className="mono ellipsis">{s.publicUrl || "—"}</span>
          {s.publicUrl && <CopyButton text={s.publicUrl} />}
        </Row>
        <Row k="Plataformas">
          <div className="chips">
            {s.platforms.map((p) => (
              <Platform key={p} value={p} />
            ))}
          </div>
        </Row>
        <Row k="Runner">{c.limits.runner}</Row>
        <Row k="Jobs em paralelo">{c.limits.maxParallel}</Row>
        <Row k="Limites por job">
          {c.limits.cpus} CPU · {c.limits.memory} · {c.limits.pids} processos
        </Row>
        <Row k="known_hosts">
          {c.knownHosts ? (
            <span className="ok-text">
              <CheckCircle2 size={14} /> configurado
            </span>
          ) : (
            <span className="warn-text">
              <ShieldAlert size={14} /> ausente: espelhos por SSH vão falhar
            </span>
          )}
        </Row>
      </div>
      {!c.knownHosts && (
        <Command cmd="ssh-keyscan github.com bitbucket.org | sudo -u esteira esteira admin known-hosts" note="No servidor, registre as chaves de host dos espelhos (confira as impressões digitais publicadas por cada forja):" />
      )}
    </div>
  );
}

function ReposCard({ c, reload }: { c: ConfigView; reload: () => void }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<string>();
  const repos = c.repos.filter((r) => !r.readOnly);
  const valid = REPO_RE.test(name);

  async function create() {
    setBusy(true);
    setError(undefined);
    try {
      await client.createRepo(name);
      setCreated(name);
      setName("");
      reload();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="card">
      <div className="card-title">
        <GitFork size={16} /> Repositórios
      </div>
      <form
        className="row gap wrap"
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) void create();
        }}
      >
        <input
          className="input mono grow"
          placeholder="nome-do-repo"
          value={name}
          onChange={(e) => setName(e.target.value.toLowerCase())}
          aria-label="Nome do novo repositório"
          aria-invalid={!!name && !valid}
        />
        <button className="btn btn-primary" type="submit" disabled={!valid || busy}>
          <Plus size={15} /> Criar repositório
        </button>
      </form>
      {name && !valid && <div className="faint small">Use letras minúsculas, números, ponto, hífen ou sublinhado (até 64).</div>}
      <ErrorBanner error={error} />
      {created && <Notice tone="ok">Repositório {created} criado. Configure o remote abaixo e faça o primeiro push.</Notice>}
      {repos.length === 0 && <p className="faint">Nenhum repositório ainda.</p>}
      <div className="repo-cards">
        {repos.map((r) => (
          <RepoBlock key={r.name} r={r} secrets={[...(c.secrets[r.name] ?? []).map((n) => ({ n, scope: r.name })), ...(c.secrets._global ?? []).map((n) => ({ n, scope: "_global" }))]} reload={reload} />
        ))}
      </div>
    </div>
  );
}

function RepoBlock({ r, secrets, reload }: { r: RepoView; secrets: { n: string; scope: string }[]; reload: () => void }) {
  const [editing, setEditing] = useState<Mirror | "new">();
  const [error, setError] = useState<string>();
  return (
    <div className="repo-block">
      <div className="repo-block-head">
        <strong>{r.name}</strong>
      </div>
      <Row k="Remote">
        <span className="mono ellipsis" title={r.remote}>
          {r.remote}
        </span>
        <CopyButton text={r.remote} label="Copiar URL do remote" />
      </Row>
      <Command cmd={`esteira remote add ${r.name}`} note="No Mac, dentro do repositório (configura o remote e a credencial):" />
      <Command cmd="git push esteira main" />

      <div className="mirrors">
        <div className="mirrors-head">
          <span className="side-title">Espelhos</span>
          {!editing && (
            <button className="btn btn-sm" onClick={() => setEditing("new")}>
              <Plus size={14} /> Adicionar espelho
            </button>
          )}
        </div>
        <ErrorBanner error={error} />
        {r.mirrors.length === 0 && !editing && <p className="faint small">Nenhum espelho. Cada push pode ser replicado para GitHub, Bitbucket ou outro git por SSH.</p>}
        {r.mirrors.map((m) =>
          editing !== "new" && editing?.name === m.name ? (
            <MirrorForm key={m.name} repo={r.name} initial={m} secrets={secrets} onDone={() => { setEditing(undefined); reload(); }} onCancel={() => setEditing(undefined)} />
          ) : (
            <div className="mirror-row" key={m.name}>
              <span className={`kind-tag kind-${m.kind}`}>{m.kind}</span>
              <div className="grow">
                <div>
                  <strong>{m.name}</strong> <span className="mono small faint">{m.url}</span>
                </div>
                <div className="faint small">
                  chave SSH: <code>{m.sshKeySecret || "—"}</code>
                  {m.statusTokenSecret && (
                    <>
                      {" "}
                      · token de status: <code>{m.statusTokenSecret}</code>
                    </>
                  )}
                </div>
              </div>
              <button className="icon-btn" aria-label={`Editar ${m.name}`} onClick={() => setEditing(m)}>
                <Pencil size={15} />
              </button>
              <button
                className="icon-btn danger"
                aria-label={`Remover ${m.name}`}
                onClick={async () => {
                  if (!window.confirm(`Remover o espelho ${m.name}? Os pushes deixam de ser replicados para ${m.url}.`)) return;
                  setError(undefined);
                  try {
                    await client.deleteMirror(r.name, m.name);
                    reload();
                  } catch (e) {
                    setError(e instanceof Error ? e.message : String(e));
                  }
                }}
              >
                <Trash2 size={15} />
              </button>
            </div>
          ),
        )}
        {editing === "new" && <MirrorForm repo={r.name} secrets={secrets} onDone={() => { setEditing(undefined); reload(); }} onCancel={() => setEditing(undefined)} />}
      </div>
    </div>
  );
}

function MirrorForm({ repo, initial, secrets, onDone, onCancel }: { repo: string; initial?: Mirror; secrets: { n: string; scope: string }[]; onDone: () => void; onCancel: () => void }) {
  const [m, setM] = useState<Mirror>(initial ?? { repo, name: "", kind: "github", url: "", sshKeySecret: "", statusTokenSecret: "" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const set = (k: keyof Mirror, v: string) => setM((x) => ({ ...x, [k]: v }));
  const urlOk = /^(git@|ssh:\/\/)/.test(m.url);
  const valid = MIRROR_RE.test(m.name) && urlOk && !!m.sshKeySecret;
  // Repo secrets shadow global ones with the same name.
  const names = Array.from(new Map(secrets.map((s) => [s.n, s])).values()).sort((a, b) => a.n.localeCompare(b.n));
  const placeholder = m.kind === "bitbucket" ? "git@bitbucket.org:workspace/repo.git" : m.kind === "github" ? "git@github.com:dono/repo.git" : "ssh://git@host/repo.git";

  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      await client.putMirror({ ...m, repo, statusTokenSecret: m.kind === "git" ? "" : m.statusTokenSecret });
      onDone();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const secretOptions = (
    <>
      {names.map((s) => (
        <option key={s.n} value={s.n}>
          {s.n} {s.scope === "_global" ? "(global)" : `(${repo})`}
        </option>
      ))}
    </>
  );

  return (
    <form
      className="mirror-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (valid) void save();
      }}
    >
      <div className="form-grid">
        <label className="field">
          <span className="field-label">Nome</span>
          <input className="input mono" value={m.name} disabled={!!initial} onChange={(e) => set("name", e.target.value.toLowerCase())} placeholder="github" />
        </label>
        <label className="field">
          <span className="field-label">Tipo</span>
          <select className="input" value={m.kind} onChange={(e) => set("kind", e.target.value)}>
            <option value="github">GitHub</option>
            <option value="bitbucket">Bitbucket</option>
            <option value="git">Git (SSH genérico)</option>
          </select>
        </label>
        <label className="field span-2">
          <span className="field-label">URL SSH</span>
          <input className="input mono" value={m.url} onChange={(e) => set("url", e.target.value.trim())} placeholder={placeholder} aria-invalid={!!m.url && !urlOk} />
          {m.url && !urlOk && <span className="faint small">Só SSH (git@… ou ssh://…): credenciais nunca vão na URL.</span>}
        </label>
        <label className="field">
          <span className="field-label">Segredo da chave SSH</span>
          <select className="input" value={m.sshKeySecret ?? ""} onChange={(e) => set("sshKeySecret", e.target.value)}>
            <option value="">Escolha…</option>
            {secretOptions}
          </select>
        </label>
        {m.kind !== "git" && (
          <label className="field">
            <span className="field-label">Segredo do token de status (opcional)</span>
            <select className="input" value={m.statusTokenSecret ?? ""} onChange={(e) => set("statusTokenSecret", e.target.value)}>
              <option value="">Nenhum (não publica status)</option>
              {secretOptions}
            </select>
          </label>
        )}
      </div>
      {names.length === 0 && (
        <Notice tone="warn">
          Nenhum segredo em <code>{repo}</code> nem em <code>_global</code>. Crie a chave no servidor primeiro (veja Segredos abaixo).
        </Notice>
      )}
      <ErrorBanner error={error} />
      <div className="row gap">
        <button className="btn btn-primary" type="submit" disabled={!valid || busy}>
          Salvar espelho
        </button>
        <button className="btn btn-ghost" type="button" onClick={onCancel}>
          Cancelar
        </button>
      </div>
    </form>
  );
}

function SecretsCard({ c }: { c: ConfigView }) {
  const scopes = Object.entries(c.secrets).filter(([s]) => s !== "esteira-tap" && (s === "_global" || c.repos.some((r) => r.name === s && !r.readOnly)));
  return (
    <div className="card">
      <div className="card-title">
        <KeyRound size={16} /> Segredos
      </div>
      <p className="muted small">
        A API só mostra os nomes. Os valores são gravados no servidor, lidos da entrada padrão, e ficam disponíveis para os deploys e espelhos daquele repositório (ou de todos, em <code>_global</code>).
      </p>
      <Command cmd="sudo -u esteira esteira admin secret-set <repo|_global> <nome> < arquivo" />
      <div className="secret-scopes">
        {scopes.map(([scope, names]) => (
          <div key={scope} className="secret-scope">
            <div className="side-title">{scope === "_global" ? "_global (todos os repositórios)" : scope}</div>
            {names.length ? (
              <div className="chips">
                {names.map((n) => (
                  <span key={n} className="chip mono">
                    {n}
                  </span>
                ))}
              </div>
            ) : (
              <span className="faint small">nenhum</span>
            )}
          </div>
        ))}
      </div>
      <Disclosure title="Exemplo: chave de deploy para um espelho no GitHub">
        <Command cmd={`ssh-keygen -t ed25519 -N "" -C esteira -f ./esteira-mirror`} note="1. Gere um par de chaves (fora do repositório):" />
        <Command cmd="sudo -u esteira esteira admin secret-set meu-repo github-deploy-key < ./esteira-mirror" note="2. Grave a chave privada como segredo:" />
        <p className="faint small">3. Cadastre esteira-mirror.pub como deploy key com escrita no GitHub, apague os arquivos locais e escolha o segredo no formulário do espelho.</p>
      </Disclosure>
    </div>
  );
}

function DevicesCard({ c, currentId, reload }: { c: ConfigView; currentId: string; reload: () => void }) {
  const now = useTick();
  const [error, setError] = useState<string>();
  return (
    <div className="card">
      <div className="card-title">
        <Laptop size={16} /> Aparelhos pareados
      </div>
      <ErrorBanner error={error} />
      <div className="devices">
        {c.devices.map((d) => {
          const current = d.id === currentId;
          return (
            <div key={d.id} className="device-row">
              <div className="grow">
                <div>
                  <strong>{d.name}</strong> {current && <span className="pill pill-success">este aparelho</span>} <span className="faint small">{d.role === "owner" ? "dono" : "amigo"}</span>
                </div>
                <div className="faint small">
                  {d.platform || "—"} · pareado {ago(d.createdAt, now)}
                  {d.lastSeenAt && ` · visto ${ago(d.lastSeenAt, now)}`}
                </div>
              </div>
              {!current && (
                <button
                  className="btn btn-sm btn-danger"
                  onClick={async () => {
                    if (!window.confirm(`Revogar ${d.name}? O token deste aparelho para de funcionar na hora.`)) return;
                    setError(undefined);
                    try {
                      await client.revokeDevice(d.id);
                      reload();
                    } catch (e) {
                      setError(e instanceof Error ? e.message : String(e));
                    }
                  }}
                >
                  Revogar
                </button>
              )}
            </div>
          );
        })}
      </div>
      <Command cmd="sudo -u esteira esteira admin pair" note="Para parear outro aparelho, gere um link no servidor:" />
    </div>
  );
}

function TapCard({ c }: { c: ConfigView }) {
  const users = c.tap.tailnetUsers ?? [];
  return (
    <div className="card">
      <div className="card-title">
        <Beer size={16} /> Tap do Homebrew
      </div>
      <p className="muted small">Fórmulas declaradas em <code>homebrew:</code> nos .esteira.yml são publicadas aqui quando o gatilho bate (ex.: tags v*).</p>
      <Command cmd={c.tap.command} />
      <div className="faint small">
        {users.length ? <>Leitura sem token liberada na tailnet para: {users.join(", ")}</> : "Leitura exige token de aparelho (nenhum usuário da tailnet liberado)."}
      </div>
    </div>
  );
}
