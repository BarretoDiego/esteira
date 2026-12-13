import { Laptop, Server } from "lucide-react";
import { ago } from "../../../shared/format";
import { client } from "../lib/session";
import { usePoll, useTick } from "../lib/hooks";
import { Command, Empty, ErrorBanner, Loading, PageHeader, Platform } from "../components/ui";

export function RunnersScreen() {
  const now = useTick(10000);
  const runners = usePoll(() => client.runners(), [], 5000);
  const list = runners.data;
  return (
    <div className="page">
      <PageHeader title="Runners" subtitle="Onde os jobs podem rodar: o servidor (contêineres) e os aparelhos pareados (esteira run)." />
      <ErrorBanner error={runners.error} onRetry={runners.reload} />
      {!list ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title="Nenhum runner" />
      ) : (
        <div className="grid-cards">
          {list.map((r) => {
            const server = r.kind === "server";
            const cap = r.capacity ?? 0;
            return (
              <div key={(r.deviceId ?? "") + r.name} className={`card runner ${r.online ? "" : "runner-off"}`}>
                <div className="runner-head">
                  <div className="runner-icon">{server ? <Server size={20} /> : <Laptop size={20} />}</div>
                  <div className="grow">
                    <div className="runner-name ellipsis">{r.name}</div>
                    <div className="faint small">{server ? "Servidor" : "Aparelho pareado"}</div>
                  </div>
                  <span className={`conn ${r.online ? "conn-on" : "conn-off"}`}>
                    <span className="dot" />
                    {r.online ? "Online" : "Offline"}
                  </span>
                </div>
                <div className="chips">
                  {r.platforms.length ? r.platforms.map((p) => <Platform key={p} value={p} />) : <span className="faint small">nenhuma plataforma reportada ainda</span>}
                </div>
                {server ? (
                  <div className="runner-load">
                    <div className="load-bar" aria-label={`${r.busy} de ${cap} ocupados`}>
                      {Array.from({ length: Math.max(cap, 1) }, (_, i) => (
                        <span key={i} className={i < r.busy ? "on" : ""} />
                      ))}
                    </div>
                    <div className="small">
                      <strong>{r.busy}</strong>/{cap} ocupados
                      {r.waiting > 0 && <span className="warn-text"> · {r.waiting} na fila</span>}
                    </div>
                  </div>
                ) : (
                  <div className="small faint">{r.lastSeen ? `Visto ${ago(r.lastSeen, now)}` : "Nunca visto"}</div>
                )}
              </div>
            );
          })}
        </div>
      )}
      <div className="card">
        <div className="card-title">Rodar jobs no Mac</div>
        <p className="muted small">
          Jobs <code>darwin/*</code> rodam no aparelho. Dentro do repositório, a CLI executa os mesmos passos e reporta o resultado: o servidor não builda de novo o mesmo tree.
        </p>
        <Command cmd="esteira run" />
        <Command cmd="esteira run --job ci --deploy" note="Só um job, incluindo os deploys que dependem dele:" />
      </div>
    </div>
  );
}
