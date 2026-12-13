// Client instance and authentication for the web UI.
// Desktop shell: the gateway injects the token, so no token here and no pairing screen.
// Browser/PWA: per-device token in localStorage, obtained through Pairing v2.
import { EsteiraClient } from "../../../shared/api";

const TOKEN_KEY = "esteira.token";

function readToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

let token: string | null = readToken();
let unauthorized: (() => void) | null = null;

export function getToken(): string | null {
  return token;
}

export function setToken(t: string | null): void {
  token = t;
  try {
    if (t) localStorage.setItem(TOKEN_KEY, t);
    else localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* storage unavailable: keep the token in memory */
  }
}

export function onUnauthorized(fn: (() => void) | null): void {
  unauthorized = fn;
}

const watchedFetch: typeof fetch = async (input, init) => {
  const resp = await window.fetch(input, init);
  if (resp.status === 401 && unauthorized) unauthorized();
  return resp;
};

export const client = new EsteiraClient({ baseUrl: "", token: () => token, fetch: watchedFetch });

export interface ShellSession {
  shell: true;
  app?: string;
  paired?: boolean;
  server?: string | null;
  deviceId?: string | null;
}

/** Detects the desktop shell gateway. Outside it the SPA fallback answers HTML (or 404). */
export async function detectShell(): Promise<ShellSession | null> {
  try {
    const resp = await window.fetch("/__shell/session", { headers: { Accept: "application/json" }, cache: "no-store" });
    if (!resp.ok) return null;
    if (!(resp.headers.get("Content-Type") ?? "").includes("application/json")) return null;
    const body = await resp.json();
    return body && body.shell === true ? (body as ShellSession) : null;
  } catch {
    return null;
  }
}
