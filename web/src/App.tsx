import { createContext, useCallback, useContext, useEffect, useState } from "react";
import { BarChart3, Cpu, FileCode2, GitBranch, Menu, PlayCircle, Settings, X } from "lucide-react";
import { ApiError, type Me, type RepoView } from "../../shared/api";
import { client, detectShell, getToken, onUnauthorized, setToken } from "./lib/session";
import { usePoll } from "./lib/hooks";
import { href, useRoute } from "./lib/router";
import { Loading, StatusIcon } from "./components/ui";
import { PairingScreen } from "./screens/Pairing";
import { PipelinesScreen } from "./screens/Pipelines";
import { PipelineScreen } from "./screens/PipelineDetail";
import { RecipesScreen } from "./screens/Recipes";
import { RunnersScreen } from "./screens/Runners";
import { InsightsScreen } from "./screens/Insights";
import { SettingsScreen } from "./screens/Settings";

interface AppCtx {
  me: Me;
  shell: boolean;
  repos: RepoView[];
  reloadRepos: () => void;
  signOut: () => void;
}

const Ctx = createContext<AppCtx | null>(null);

export function useApp(): AppCtx {
  const c = useContext(Ctx);
  if (!c) throw new Error("App context missing");
  return c;
}

type Phase = { kind: "boot" } | { kind: "pair"; reason?: string } | { kind: "ready"; me: Me; shell: boolean };

export function App() {
  const [phase, setPhase] = useState<Phase>({ kind: "boot" });
  const [bootError, setBootError] = useState<string>();

  const start = useCallback(async () => {
    setBootError(undefined);
    const shell = await detectShell();
    if (!shell && !getToken()) {
      setPhase({ kind: "pair" });
      return;
    }
    try {
      const me = await client.me();
      setPhase({ kind: "ready", me, shell: !!shell });
    } catch (e) {
      if (e instanceof ApiError && e.status === 401 && !shell) {
        setToken(null);
        setPhase({ kind: "pair", reason: "O token deste navegador foi revogado ou expirou. Pareie de novo." });
        return;
      }
      setBootError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void start();
  }, [start]);

  useEffect(() => {
    if (phase.kind !== "ready" || phase.shell) return;
    onUnauthorized(() => {
      setToken(null);
      setPhase({ kind: "pair", reason: "O servidor recusou o token deste navegador. Pareie de novo." });
    });
    return () => onUnauthorized(null);
  }, [phase]);

  if (phase.kind === "pair") {
    return (
      <PairingScreen
        reason={phase.reason}
        onPaired={(tok) => {
          setToken(tok);
          setPhase({ kind: "boot" });
          void start();
        }}
      />
    );
  }
  if (phase.kind === "boot") {
    return (
      <div className="boot">
        {bootError ? (
          <div className="boot-card">
            <h2>Não foi possível falar com a Esteira</h2>
            <p className="muted">{bootError}</p>
            <div className="row gap">
              <button className="btn btn-primary" onClick={() => void start()}>
                Tentar de novo
              </button>
              {getToken() && (
                <button
                  className="btn"
                  onClick={() => {
                    setToken(null);
                    setPhase({ kind: "pair" });
                  }}
                >
                  Parear de novo
                </button>
              )}
            </div>
          </div>
        ) : (
          <Loading label="Conectando à Esteira…" />
        )}
      </div>
    );
  }
  return (
    <Shell
      me={phase.me}
      shell={phase.shell}
      signOut={() => {
        setToken(null);
        setPhase({ kind: "pair" });
      }}
    />
  );
}

const NAV = [
  { key: "pipelines", label: "Execuções", icon: PlayCircle },
  { key: "receitas", label: "Receitas", icon: FileCode2 },
  { key: "runners", label: "Runners", icon: Cpu },
  { key: "insights", label: "Insights", icon: BarChart3 },
  { key: "config", label: "Configuração", icon: Settings },
] as const;

function Shell({ me, shell, signOut }: { me: Me; shell: boolean; signOut: () => void }) {
  const route = useRoute();
  const [drawer, setDrawer] = useState(false);
  const repos = usePoll(() => client.repos(), [], 15000);
  const section = route.path[0] ?? "pipelines";
  const activeRepo = route.query.get("repo") ?? "";
  const online = !repos.error;

  useEffect(() => setDrawer(false), [route.path.join("/"), route.query.toString()]);

  useEffect(() => {
    const label = NAV.find((n) => n.key === section)?.label ?? "Esteira";
    document.title = `${label} · Esteira`;
  }, [section]);

  const ctx: AppCtx = { me, shell, repos: repos.data ?? [], reloadRepos: repos.reload, signOut };
  const visibleRepos = (repos.data ?? []).filter((r) => !r.readOnly);

  return (
    <Ctx.Provider value={ctx}>
      <div className="layout">
        <header className="topbar">
          <button className="icon-btn menu-btn" aria-label="Menu" onClick={() => setDrawer((d) => !d)}>
            {drawer ? <X size={20} /> : <Menu size={20} />}
          </button>
          <a className="brand" href={href("pipelines")}>
            <img src="/icon.svg" alt="" width={26} height={26} />
            <span className="brand-name">Esteira</span>
          </a>
          <span className="topbar-sep" />
          <span className="server-name" title={me.publicUrl}>
            {me.server || "servidor"}
          </span>
          <span className="grow" />
          <span className={`conn ${online ? "conn-on" : "conn-off"}`} title={online ? "Conectado ao servidor" : repos.error?.message}>
            <span className="dot" />
            <span className="conn-label">{online ? "Conectado" : "Sem conexão"}</span>
          </span>
          <span className="version faint">v{me.version}</span>
        </header>
        <aside className={`sidebar ${drawer ? "open" : ""}`}>
          <nav className="nav">
            {NAV.map((n) => (
              <a key={n.key} href={href(n.key)} className={`nav-item ${section === n.key && !(n.key === "pipelines" && activeRepo) ? "active" : ""}`}>
                <n.icon size={17} />
                {n.label}
              </a>
            ))}
          </nav>
          <div className="side-section">
            <div className="side-title">Repositórios</div>
            {visibleRepos.length === 0 && <div className="side-empty faint">Nenhum repositório ainda.</div>}
            {visibleRepos.map((r) => (
              <a
                key={r.name}
                href={href("pipelines", { repo: r.name })}
                className={`repo-item ${section === "pipelines" && activeRepo === r.name ? "active" : ""}`}
                title={r.latest ? r.latest.message : "Sem execuções"}
              >
                {r.latest ? <StatusIcon status={r.latest.status} size={14} /> : <GitBranch size={14} className="faint" />}
                <span className="ellipsis">{r.name}</span>
              </a>
            ))}
          </div>
          <div className="side-foot faint">
            <div className="ellipsis" title={me.device}>
              Este aparelho: {me.device}
            </div>
            {shell && <div>Aplicativo desktop</div>}
          </div>
        </aside>
        {drawer && <div className="scrim" onClick={() => setDrawer(false)} />}
        <main className="main">
          <Screen section={section} route={route} />
        </main>
      </div>
    </Ctx.Provider>
  );
}

function Screen({ section, route }: { section: string; route: ReturnType<typeof useRoute> }) {
  switch (section) {
    case "pipelines":
      return route.path[1] ? <PipelineScreen id={route.path[1]} runId={route.path[3]} /> : <PipelinesScreen query={route.query} />;
    case "receitas":
      return <RecipesScreen query={route.query} />;
    case "runners":
      return <RunnersScreen />;
    case "insights":
      return <InsightsScreen query={route.query} />;
    case "config":
      return <SettingsScreen />;
    default:
      return <PipelinesScreen query={route.query} />;
  }
}
