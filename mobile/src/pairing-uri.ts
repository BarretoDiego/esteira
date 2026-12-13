import { parsePairingURI } from "../../shared/pairing";

export interface EsteiraPairing {
  name: string;
  secret: string;
  baseUrl: string;
}

/**
 * Parses an esteira://pair?v=2&name=…&pair=…&url=… link.
 * The server URL comes from the link's first url (https on the tailnet). `overrideUrl`
 * (Avançado) replaces it and is the only way to use plain http, for LAN debugging.
 */
export function parseEsteiraPairing(raw: string, overrideUrl = ""): EsteiraPairing {
  const trimmed = raw.trim();
  const scheme = /^([a-z][a-z0-9+.-]*):\/\//i.exec(trimmed)?.[1]?.toLowerCase();
  if (scheme && scheme !== "esteira") {
    throw new Error(`Este link é de outro app (${scheme}://). Use o link esteira://pair gerado por "esteira admin pair".`);
  }
  const override = overrideUrl.trim().replace(/\/$/, "");
  if (override) {
    if (!/^https?:\/\/[^\s/]+/i.test(override)) throw new Error("URL do servidor inválida. Use https://… ou http://… (LAN).");
    // The shared parser drops non-https URLs, so validate the rest with a placeholder url.
    const withoutUrls = trimmed.replace(/([?&])url=[^&]*/gi, "$1").replace(/&&+/g, "&").replace(/\?&/, "?");
    const parsed = parseStrict(withoutUrls + "&url=https%3A%2F%2Foverride.invalid");
    return { name: parsed.name, secret: parsed.pair, baseUrl: override };
  }
  const parsed = parseStrict(trimmed);
  const baseUrl = parsed.urls.find((u) => u.startsWith("https://")) ?? parsed.urls[0];
  return { name: parsed.name, secret: parsed.pair, baseUrl };
}

function parseStrict(raw: string) {
  try {
    return parsePairingURI(raw);
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    if (msg.startsWith("URI inválida")) throw new Error("Link inválido. Esperado esteira://pair?v=2&…");
    if (msg.includes("incompleto")) {
      throw new Error("Link de pareamento incompleto ou sem URL https. Para um servidor http na LAN, informe a URL em Avançado.");
    }
    throw e instanceof Error ? e : new Error(msg);
  }
}
