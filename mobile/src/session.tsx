import React, { createContext, useCallback, useContext, useMemo, useRef } from "react";
import * as SecureStore from "expo-secure-store";
import { ApiError, EsteiraClient } from "../../shared/api";

/** Paired server + per-device token. Only stored in the OS keystore (expo-secure-store). */
export interface Session {
  baseUrl: string;
  token: string;
  serverName: string;
}

const SESSION_KEY = "esteira.session.v1";

export async function loadSession(): Promise<Session | null> {
  try {
    const raw = await SecureStore.getItemAsync(SESSION_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Session;
    return parsed.baseUrl && parsed.token ? parsed : null;
  } catch {
    return null;
  }
}

export async function saveSession(session: Session | null): Promise<void> {
  if (!session) {
    await SecureStore.deleteItemAsync(SESSION_KEY);
    return;
  }
  await SecureStore.setItemAsync(SESSION_KEY, JSON.stringify(session));
}

export const UNAUTHORIZED_REASON =
  "O servidor não reconhece mais este aparelho (token revogado ou expirado). Pareie novamente.";

/**
 * Builds the shared client with a fetch that reports 401 once, so any screen that gets
 * an unauthorized answer sends the user back to pairing with a reason.
 */
export function createClient(session: Session, onUnauthorized: () => void): EsteiraClient {
  const guarded: typeof fetch = async (input, init) => {
    const resp = await fetch(input, init);
    if (resp.status === 401) onUnauthorized();
    return resp;
  };
  return new EsteiraClient({ baseUrl: session.baseUrl, token: () => session.token, fetch: guarded });
}

interface SessionValue {
  session: Session;
  client: EsteiraClient;
  signOut: (reason?: string) => void;
}

const SessionContext = createContext<SessionValue | null>(null);

export function SessionProvider({
  session,
  onSignOut,
  children,
}: {
  session: Session;
  onSignOut: (reason?: string) => void;
  children: React.ReactNode;
}) {
  const signedOut = useRef(false);
  const signOut = useCallback(
    (reason?: string) => {
      if (signedOut.current) return;
      signedOut.current = true;
      onSignOut(reason);
    },
    [onSignOut],
  );
  const value = useMemo<SessionValue>(
    () => ({ session, client: createClient(session, () => signOut(UNAUTHORIZED_REASON)), signOut }),
    [session, signOut],
  );
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionValue {
  const v = useContext(SessionContext);
  if (!v) throw new Error("useSession fora do SessionProvider");
  return v;
}

/** pt-BR message for any error thrown by the client. */
export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 401) return UNAUTHORIZED_REASON;
    if (e.status === 404) return "Não encontrado no servidor.";
    if (e.status >= 500) return `Erro no servidor (${e.status}). ${e.message || ""}`.trim();
    return e.message || `Erro ${e.status}`;
  }
  if (e instanceof TypeError || (e instanceof Error && /network/i.test(e.message))) {
    return "Sem conexão com o servidor. Verifique a rede (Tailscale ligado?).";
  }
  return e instanceof Error ? e.message : String(e);
}
