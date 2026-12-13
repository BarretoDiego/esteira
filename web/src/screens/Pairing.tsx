import { useEffect, useRef, useState } from "react";
import { KeyRound, Link2, Loader2, ShieldCheck, ShieldX } from "lucide-react";
import { EsteiraClient, pairAck, pairClaim, pairPoll } from "../../../shared/api";
import { computeVerificationCode, formatCode, generateNonceHex, parsePairingURI } from "../../../shared/pairing";
import { Command, Disclosure, ErrorBanner, Notice } from "../components/ui";

type Step =
  | { kind: "input" }
  | { kind: "claiming" }
  | { kind: "waiting"; requestId: string; code: string; secret: string; expiresAt: number; server: string };

function platformName(): string {
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } };
  const p = nav.userAgentData?.platform || navigator.platform || "";
  if (/mac/i.test(p)) return /iphone|ipad/i.test(navigator.userAgent) ? "iOS" : "macOS";
  if (/win/i.test(p)) return "Windows";
  if (/android/i.test(navigator.userAgent)) return "Android";
  if (/iphone|ipad/i.test(navigator.userAgent)) return "iOS";
  if (/linux/i.test(p)) return "Linux";
  return p || "web";
}

export function PairingScreen({ reason, onPaired }: { reason?: string; onPaired: (token: string) => void }) {
  const [link, setLink] = useState("");
  const [step, setStep] = useState<Step>({ kind: "input" });
  const [error, setError] = useState<string>();
  const [manualToken, setManualToken] = useState("");
  const [now, setNow] = useState(Date.now());
  const done = useRef(false);

  useEffect(() => {
    if (step.kind !== "waiting") return;
    let alive = true;
    const tick = async () => {
      if (!alive || done.current) return;
      setNow(Date.now());
      if (Date.now() > step.expiresAt) {
        setError("O pedido expirou antes da aprovação. Gere um novo link no servidor.");
        setStep({ kind: "input" });
        return;
      }
      try {
        const r = await pairPoll("", step.requestId, step.secret);
        if (!alive) return;
        if (r.status === "approved" && r.token) {
          done.current = true;
          await pairAck("", step.requestId, step.secret).catch(() => undefined);
          onPaired(r.token);
          return;
        }
        if (r.status === "denied") {
          setError("O pedido foi negado no servidor.");
          setStep({ kind: "input" });
          return;
        }
        if (r.status === "expired") {
          setError("O pedido expirou. Gere um novo link com `esteira admin pair`.");
          setStep({ kind: "input" });
          return;
        }
      } catch {
        /* transient: keep polling */
      }
      if (alive) timer = window.setTimeout(tick, 2000);
    };
    let timer = window.setTimeout(tick, 2000);
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
  }, [step, onPaired]);

  async function claim() {
    setError(undefined);
    let parsed;
    try {
      parsed = parsePairingURI(link);
    } catch (e) {
      setError(e instanceof Error ? e.message.replace("enxame://", "esteira://") : String(e));
      return;
    }
    if (parsed.scheme !== "esteira") {
      setError(`Este link é do app "${parsed.scheme}", não da Esteira.`);
      return;
    }
    setStep({ kind: "claiming" });
    try {
      const nonce = generateNonceHex((n) => crypto.getRandomValues(new Uint8Array(n)));
      // Same origin: the page was served by the server we are pairing with (CSP connect-src 'self').
      const res = await pairClaim("", { secret: parsed.pair, device: `Navegador — ${platformName()}`, platform: "esteira-web", nonce });
      const expected = computeVerificationCode(parsed.pair, nonce);
      if (expected !== res.code) {
        setStep({ kind: "input" });
        setError("O código de verificação devolvido pelo servidor não confere. Pareamento recusado: este endereço pode não ser o seu servidor.");
        return;
      }
      setStep({
        kind: "waiting",
        requestId: res.requestId,
        code: res.code,
        secret: parsed.pair,
        expiresAt: Date.now() + Math.max(30, res.expiresInSec) * 1000,
        server: parsed.name,
      });
    } catch (e) {
      setStep({ kind: "input" });
      setError(e instanceof Error ? e.message : String(e));
    }
  }

  async function applyManualToken() {
    setError(undefined);
    const tok = manualToken.trim();
    if (!tok) return;
    try {
      await new EsteiraClient({ baseUrl: "", token: () => tok }).me();
      onPaired(tok);
    } catch {
      setError("Token recusado pelo servidor.");
    }
  }

  return (
    <div className="pair-page">
      <div className="pair-card">
        <div className="pair-head">
          <img src="/icon.svg" alt="" width={44} height={44} />
          <div>
            <h1>Esteira</h1>
            <p className="muted">CI/CD pessoal da SelfStream Hub</p>
          </div>
        </div>

        {reason && <Notice tone="warn">{reason}</Notice>}

        {step.kind === "waiting" ? (
          <div className="pair-wait">
            <div className="pair-step-title">
              <ShieldCheck size={18} className="st-success" /> Confirme no servidor <strong>{step.server}</strong>
            </div>
            <p className="muted">Confira se o código abaixo é o mesmo mostrado pelo comando de pendências e aprove o pedido.</p>
            <div className="pair-code" aria-label="Código de verificação">
              {formatCode(step.code)}
            </div>
            <Command cmd="sudo -u esteira esteira admin pending" note="1. Liste os pedidos e confira o código" />
            <Command cmd={`sudo -u esteira esteira admin approve ${step.requestId}`} note="2. Aprove este navegador" />
            <div className="pair-status muted">
              <Loader2 size={15} className="spin" /> Aguardando aprovação… expira em {Math.max(0, Math.round((step.expiresAt - now) / 1000))}s
            </div>
            <button
              className="btn btn-ghost"
              onClick={() => {
                setStep({ kind: "input" });
                setError(undefined);
              }}
            >
              Cancelar
            </button>
          </div>
        ) : (
          <>
            <label className="field">
              <span className="field-label">
                <Link2 size={15} /> Link de pareamento
              </span>
              <textarea
                className="input mono"
                rows={3}
                placeholder="esteira://pair?v=2&name=…&pair=…&url=…"
                value={link}
                onChange={(e) => setLink(e.target.value)}
                spellCheck={false}
                autoFocus
              />
            </label>
            <button className="btn btn-primary btn-block" disabled={!link.trim() || step.kind === "claiming"} onClick={() => void claim()}>
              {step.kind === "claiming" ? <Loader2 size={16} className="spin" /> : <KeyRound size={16} />}
              Parear este navegador
            </button>
            <Command cmd="sudo -u esteira esteira admin pair" note="Gere o link no servidor (vale poucos minutos, uso único):" />
          </>
        )}

        <ErrorBanner error={error} />
        {error && step.kind === "input" && error.includes("não confere") && (
          <div className="row gap faint small">
            <ShieldX size={14} /> Nenhum token foi salvo.
          </div>
        )}

        {step.kind !== "waiting" && (
          <Disclosure title="Avançado">
            <p className="muted small">
              Cole um token de aparelho já emitido pelo servidor. Ele fica salvo só neste navegador e pode ser revogado em Configuração → Aparelhos.
            </p>
            <div className="row gap">
              <input
                className="input mono grow"
                type="password"
                placeholder="token"
                value={manualToken}
                onChange={(e) => setManualToken(e.target.value)}
                autoComplete="off"
              />
              <button className="btn" disabled={!manualToken.trim()} onClick={() => void applyManualToken()}>
                Usar token
              </button>
            </div>
            <p className="faint small">Servidor: {window.location.origin}</p>
          </Disclosure>
        )}
      </div>
    </div>
  );
}
