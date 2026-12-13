// Pairing v2 helpers shared by the web and mobile clients (copied from Enxame mobile, pure JS for Hermes).

export interface ParsedPairingURI {
  scheme: string;
  version: number;
  name: string;
  pair: string;
  urls: string[];
  fp?: string;
}

const SECRET_HEX_RE = /^[0-9a-f]{32}$/i;
const FORBIDDEN_PARAMS = ["token", "mastertoken", "apikey", "api_key", "password", "secret"];

export function parsePairingURI(raw: string): ParsedPairingURI {
  const trimmed = raw.trim();
  const match = /^([a-z][a-z0-9+.-]*):\/\/pair\?(.+)$/i.exec(trimmed);
  if (!match) {
    throw new Error("URI inválida. Esperado enxame://pair?v=2&...");
  }
  const scheme = match[1].toLowerCase();
  const params = new URLSearchParams(match[2]);
  for (const forbidden of FORBIDDEN_PARAMS) {
    if (params.has(forbidden)) {
      throw new Error(`Parâmetro proibido no QR: ${forbidden}`);
    }
  }
  if (params.get("v") !== "2") {
    throw new Error("Apenas Pareamento v2 (v=2) é suportado.");
  }
  const name = (params.get("name") || "").trim();
  const pair = (params.get("pair") || "").trim().toLowerCase();
  const urls = params
    .getAll("url")
    .map((u) => u.trim().replace(/\/$/, ""))
    .filter((u) => u.startsWith("https://") || u.startsWith("http://127.0.0.1"));
  const fp = (params.get("fp") || "").trim().toLowerCase() || undefined;
  if (!name || !SECRET_HEX_RE.test(pair) || urls.length === 0) {
    throw new Error("QR de pareamento incompleto ou malformado.");
  }
  return { scheme, version: 2, name, pair, urls, fp };
}

export function generateNonceHex(randomBytes: (n: number) => Uint8Array): string {
  return Array.from(randomBytes(8), (b) => b.toString(16).padStart(2, "0")).join("");
}

// Pure-JS SHA-256 + HMAC-SHA256 so Pairing v2 works identically in Hermes (Android/iOS) and Node.
const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

function rotr(x: number, n: number): number {
  return (x >>> n) | (x << (32 - n));
}

function sha256(msg: Uint8Array): Uint8Array {
  const bitLen = msg.length * 8;
  const padLen = ((msg.length + 9 + 63) >> 6) << 6;
  const buf = new Uint8Array(padLen);
  buf.set(msg);
  buf[msg.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(padLen - 8, Math.floor(bitLen / 0x100000000), false);
  view.setUint32(padLen - 4, bitLen >>> 0, false);

  let h0 = 0x6a09e667;
  let h1 = 0xbb67ae85;
  let h2 = 0x3c6ef372;
  let h3 = 0xa54ff53a;
  let h4 = 0x510e527f;
  let h5 = 0x9b05688c;
  let h6 = 0x1f83d9ab;
  let h7 = 0x5be0cd19;

  const w = new Uint32Array(64);
  for (let i = 0; i < padLen; i += 64) {
    for (let j = 0; j < 16; j++) w[j] = view.getUint32(i + j * 4, false);
    for (let j = 16; j < 64; j++) {
      const s0 = rotr(w[j - 15], 7) ^ rotr(w[j - 15], 18) ^ (w[j - 15] >>> 3);
      const s1 = rotr(w[j - 2], 17) ^ rotr(w[j - 2], 19) ^ (w[j - 2] >>> 10);
      w[j] = (w[j - 16] + s0 + w[j - 7] + s1) >>> 0;
    }
    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    let f = h5;
    let g = h6;
    let h = h7;
    for (let j = 0; j < 64; j++) {
      const S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + K[j] + w[j]) >>> 0;
      const S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      h = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
    h5 = (h5 + f) >>> 0;
    h6 = (h6 + g) >>> 0;
    h7 = (h7 + h) >>> 0;
  }

  const out = new Uint8Array(32);
  const outView = new DataView(out.buffer);
  [h0, h1, h2, h3, h4, h5, h6, h7].forEach((v, idx) => outView.setUint32(idx * 4, v, false));
  return out;
}

function hmacSha256(key: Uint8Array, msg: Uint8Array): Uint8Array {
  const blockSize = 64;
  let k = key.length > blockSize ? sha256(key) : key;
  const kPad = new Uint8Array(blockSize);
  kPad.set(k);
  const oKey = new Uint8Array(blockSize + 32);
  const iKey = new Uint8Array(blockSize + msg.length);
  for (let i = 0; i < blockSize; i++) {
    oKey[i] = kPad[i] ^ 0x5c;
    iKey[i] = kPad[i] ^ 0x36;
  }
  iKey.set(msg, blockSize);
  oKey.set(sha256(iKey), blockSize);
  return sha256(oKey);
}

function hexToBytes(hex: string): Uint8Array {
  const clean = hex.trim();
  const out = new Uint8Array(clean.length / 2);
  for (let i = 0; i < out.length; i++) {
    out[i] = parseInt(clean.slice(i * 2, i * 2 + 2), 16);
  }
  return out;
}

function utf8Bytes(s: string): Uint8Array {
  const out: number[] = [];
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code < 0x80) out.push(code);
    else if (code < 0x800) out.push(0xc0 | (code >> 6), 0x80 | (code & 0x3f));
    else out.push(0xe0 | (code >> 12), 0x80 | ((code >> 6) & 0x3f), 0x80 | (code & 0x3f));
  }
  return new Uint8Array(out);
}

export function computeVerificationCode(secretHex: string, nonce: string): string {
  const mac = hmacSha256(hexToBytes(secretHex), utf8Bytes(nonce));
  const view = new DataView(mac.buffer);
  const code = view.getUint32(0, false) % 1_000_000;
  return String(code).padStart(6, "0");
}

export function formatCode(code: string): string {
  return code.length === 6 ? `${code.slice(0, 3)} ${code.slice(3)}` : code;
}
