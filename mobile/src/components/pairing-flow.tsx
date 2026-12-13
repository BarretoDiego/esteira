import React, { useEffect, useRef, useState } from "react";
import { ActivityIndicator, Platform, Pressable, ScrollView, Switch, Text, TextInput, View } from "react-native";
import { StatusBar } from "expo-status-bar";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { Ionicons } from "@expo/vector-icons";
import { CameraView, useCameraPermissions } from "expo-camera";
import * as Clipboard from "expo-clipboard";
import * as Crypto from "expo-crypto";
import Constants from "expo-constants";
import { ApiError, EsteiraClient, pairAck, pairClaim, pairPoll } from "../../../shared/api";
import { computeVerificationCode, formatCode, generateNonceHex } from "../../../shared/pairing";
import { parseEsteiraPairing } from "../pairing-uri";
import { errorMessage, type Session } from "../session";
import { useTheme } from "../theme";
import { Banner, Button } from "./ui";

const POLL_MS = 2000;

function defaultDeviceName(): string {
  const n = Constants.deviceName?.trim();
  if (n) return n;
  return Platform.OS === "ios" ? "iPhone (Esteira)" : "Android (Esteira)";
}

export function PairingFlow({
  initialUri,
  reason,
  onConnected,
}: {
  initialUri: string;
  reason?: string;
  onConnected: (s: Session) => Promise<void>;
}) {
  const { c, s, dark } = useTheme();
  const insets = useSafeAreaInsets();
  const [uri, setUri] = useState(initialUri);
  const [deviceName, setDeviceName] = useState(defaultDeviceName);
  const [scanning, setScanning] = useState(false);
  const scanHandled = useRef(false);
  const [permission, requestPermission] = useCameraPermissions();
  const [code, setCode] = useState("");
  const [requestId, setRequestId] = useState("");
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const cancelled = useRef(false);

  const [showAdv, setShowAdv] = useState(false);
  const [overrideUrl, setOverrideUrl] = useState("");
  const [manualToken, setManualToken] = useState("");
  const [allowHttp, setAllowHttp] = useState(false);

  useEffect(() => {
    // Deep links only prefill: the user reviews the device name and taps "Parear".
    if (initialUri) setUri(initialUri);
  }, [initialUri]);

  useEffect(
    () => () => {
      cancelled.current = true;
    },
    [],
  );

  function checkScheme(url: string) {
    if (url.startsWith("https://")) return;
    if (url.startsWith("http://") && (allowHttp || url.startsWith("http://127.0.0.1") || url.startsWith("http://localhost"))) return;
    throw new Error("Use https:// (URL do servidor na tailnet). http:// só é aceito em Avançado, para depuração na LAN.");
  }

  async function startPairing(targetUri: string) {
    if (busy) return;
    setError("");
    setCode("");
    setRequestId("");
    setBusy(true);
    cancelled.current = false;
    try {
      const p = parseEsteiraPairing(targetUri, showAdv ? overrideUrl : "");
      checkScheme(p.baseUrl);
      const nonce = generateNonceHex((n) => Crypto.getRandomBytes(n));
      const expected = computeVerificationCode(p.secret, nonce);
      const platform = Platform.OS === "ios" ? "esteira-ios" : "esteira-android";
      setStatus(`Contatando ${p.baseUrl}…`);
      let claim;
      try {
        claim = await pairClaim(p.baseUrl, { secret: p.secret, device: deviceName.trim() || defaultDeviceName(), platform, nonce });
      } catch (e) {
        if (e instanceof ApiError) throw e;
        throw new Error(`Não foi possível contatar ${p.baseUrl}. Verifique se a Tailscale está ligada.`);
      }
      if (claim.code !== expected) {
        throw new Error("O código de verificação do servidor não confere. Pareamento abortado por segurança (servidor diferente do link?).");
      }
      setCode(claim.code);
      setRequestId(claim.requestId);
      setStatus(`Aguardando aprovação em "${p.name}"…`);

      const deadline = Date.now() + Math.max(30, claim.expiresInSec || 300) * 1000;
      while (Date.now() < deadline) {
        await new Promise((r) => setTimeout(r, POLL_MS));
        if (cancelled.current) throw new Error("Pareamento cancelado.");
        let poll;
        try {
          poll = await pairPoll(p.baseUrl, claim.requestId, p.secret);
        } catch {
          continue; // transient network error: keep waiting
        }
        if (poll.status === "approved" && poll.token) {
          await onConnected({ baseUrl: p.baseUrl, token: poll.token, serverName: p.name });
          await pairAck(p.baseUrl, claim.requestId, p.secret).catch(() => undefined);
          return;
        }
        if (poll.status === "denied") throw new Error("O pareamento foi recusado no servidor.");
        if (poll.status === "expired") throw new Error("O pedido expirou. Gere um novo link com esteira admin pair.");
      }
      throw new Error("Tempo esgotado aguardando aprovação. Gere um novo link e tente de novo.");
    } catch (e) {
      if (!cancelled.current || (e instanceof Error && e.message === "Pareamento cancelado.")) {
        setError(errorMessage(e));
      }
      setCode("");
      setStatus("");
    } finally {
      setBusy(false);
    }
  }

  async function connectWithToken() {
    setError("");
    setBusy(true);
    try {
      const url = overrideUrl.trim().replace(/\/$/, "");
      checkScheme(url);
      const token = manualToken.trim();
      const client = new EsteiraClient({ baseUrl: url, token: () => token });
      const me = await client.me();
      await onConnected({ baseUrl: url, token, serverName: me.server || url });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const approveCmd = requestId ? `sudo -u esteira esteira admin approve ${requestId}` : "";

  return (
    <View style={s.screen}>
      <StatusBar style={dark ? "light" : "dark"} translucent />
      <ScrollView
        keyboardShouldPersistTaps="handled"
        contentContainerStyle={{
          paddingHorizontal: 20,
          paddingTop: Math.max(insets.top, 20) + 16,
          paddingBottom: Math.max(insets.bottom, 20) + 24,
          gap: 14,
        }}
      >
        <View style={{ width: 56, height: 56, borderRadius: 18, alignItems: "center", justifyContent: "center", backgroundColor: c.accentSoft }}>
          <Ionicons name="git-branch" size={28} color={c.accent} />
        </View>
        <Text accessibilityRole="header" style={[s.brand, { fontSize: 26 }]}>
          Esteira
        </Text>
        <Text style={s.muted}>
          Acompanhe e controle o seu CI/CD pessoal. Para começar, pareie este aparelho com o servidor Esteira do seu homelab.
        </Text>

        {reason ? <Banner text={reason} /> : null}

        <View style={[s.card, { gap: 6 }]}>
          <Text style={s.label}>No servidor, gere o link de pareamento:</Text>
          <CopyLine text="sudo -u esteira esteira admin pair" />
        </View>

        {scanning ? (
          <View style={{ height: 320, borderRadius: 16, overflow: "hidden", gap: 8 }}>
            <CameraView
              style={{ flex: 1 }}
              barcodeScannerSettings={{ barcodeTypes: ["qr"] }}
              onBarcodeScanned={({ data }) => {
                if (scanHandled.current) return;
                scanHandled.current = true;
                setScanning(false);
                setUri(data);
                void startPairing(data);
              }}
            />
            <Button label="Fechar câmera" icon="close" onPress={() => setScanning(false)} />
          </View>
        ) : (
          <Button
            variant="primary"
            icon="qr-code-outline"
            label="Escanear QR Code"
            disabled={busy}
            onPress={async () => {
              setError("");
              const granted = permission?.granted || (await requestPermission()).granted;
              if (!granted) {
                setError("Sem permissão de câmera. Cole o link esteira://pair abaixo.");
                return;
              }
              scanHandled.current = false;
              setScanning(true);
            }}
          />
        )}

        <Text style={s.label}>Ou cole o link esteira://pair?v=2…</Text>
        <TextInput
          accessibilityLabel="Link de pareamento"
          style={s.input}
          placeholder="esteira://pair?v=2&name=homelab&pair=…"
          placeholderTextColor={c.subtle}
          value={uri}
          onChangeText={setUri}
          autoCapitalize="none"
          autoCorrect={false}
        />
        <Text style={s.label}>Nome deste aparelho</Text>
        <TextInput
          accessibilityLabel="Nome deste aparelho"
          style={s.input}
          placeholder="Nome deste aparelho"
          placeholderTextColor={c.subtle}
          value={deviceName}
          onChangeText={setDeviceName}
        />
        <Button
          label={busy ? "Pareando…" : "Parear"}
          icon="link"
          disabled={busy || !uri.trim()}
          onPress={() => void startPairing(uri)}
        />

        {code ? (
          <View style={[s.card, { borderColor: c.accent, alignItems: "stretch" }]}>
            <Text style={[s.muted, { textAlign: "center" }]}>Confira se o servidor mostra o mesmo código:</Text>
            <Text
              selectable
              accessibilityLabel={`Código ${code.split("").join(" ")}`}
              style={[s.num, { color: c.accent, fontSize: 40, fontWeight: "800", letterSpacing: 6, textAlign: "center" }]}
            >
              {formatCode(code)}
            </Text>
            <Text style={s.label}>No servidor, confira e aprove:</Text>
            <CopyLine text="sudo -u esteira esteira admin pending" />
            <CopyLine text={approveCmd} />
            <View style={[s.rowNoWrap, { justifyContent: "center", marginTop: 4 }]}>
              <ActivityIndicator color={c.accent} />
              <Text accessibilityLiveRegion="polite" style={s.muted}>
                {status}
              </Text>
            </View>
            <Button
              label="Cancelar"
              onPress={() => {
                cancelled.current = true;
              }}
            />
          </View>
        ) : busy && status ? (
          <Text accessibilityLiveRegion="polite" style={s.muted}>
            {status}
          </Text>
        ) : null}

        {error ? <Banner text={error} /> : null}

        <Pressable
          accessibilityRole="button"
          accessibilityState={{ expanded: showAdv }}
          style={{ minHeight: 44, justifyContent: "center" }}
          onPress={() => setShowAdv((v) => !v)}
        >
          <View style={s.rowNoWrap}>
            <Ionicons name={showAdv ? "chevron-down" : "chevron-forward"} size={16} color={c.muted} />
            <Text style={[s.label, { fontSize: 13.5 }]}>Avançado (URL manual, token, http na LAN)</Text>
          </View>
        </Pressable>

        {showAdv ? (
          <View style={{ gap: 10 }}>
            <Text style={s.meta}>
              Use só para depuração. A URL abaixo substitui a do link no pareamento. Sem a opção http, apenas https é aceito.
            </Text>
            <TextInput
              accessibilityLabel="URL do servidor"
              style={s.input}
              placeholder="https://homelab.sua-tailnet.ts.net:8580"
              placeholderTextColor={c.subtle}
              value={overrideUrl}
              onChangeText={setOverrideUrl}
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="url"
            />
            <View style={[s.rowBetween, { minHeight: 48 }]}>
              <Text style={[s.text, { flex: 1 }]}>Permitir http:// (LAN, sem criptografia)</Text>
              <Switch
                accessibilityLabel="Permitir http na LAN"
                value={allowHttp}
                onValueChange={setAllowHttp}
                trackColor={{ true: c.accent, false: c.surfaceStrong }}
              />
            </View>
            <TextInput
              accessibilityLabel="Token do aparelho"
              style={s.input}
              placeholder="Token do aparelho (opcional)"
              placeholderTextColor={c.subtle}
              secureTextEntry
              value={manualToken}
              onChangeText={setManualToken}
              autoCapitalize="none"
              autoCorrect={false}
            />
            <Button
              label="Conectar com token"
              icon="key-outline"
              disabled={busy || !overrideUrl.trim() || !manualToken.trim()}
              onPress={() => void connectWithToken()}
            />
          </View>
        ) : null}
      </ScrollView>
    </View>
  );
}

export function CopyLine({ text }: { text: string }) {
  const { c, s } = useTheme();
  const [copied, setCopied] = useState(false);
  if (!text) return null;
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`Copiar: ${text}`}
      onPress={async () => {
        await Clipboard.setStringAsync(text);
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      }}
      style={{
        flexDirection: "row",
        alignItems: "center",
        gap: 8,
        backgroundColor: c.surface,
        borderRadius: 10,
        paddingHorizontal: 12,
        paddingVertical: 10,
        minHeight: 44,
      }}
    >
      <Text selectable style={[s.mono, { flex: 1 }]}>
        {text}
      </Text>
      <Ionicons name={copied ? "checkmark" : "copy-outline"} size={18} color={copied ? c.success : c.muted} />
    </Pressable>
  );
}
