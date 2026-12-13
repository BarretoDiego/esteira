import React, { useEffect, useState } from "react";
import { ActivityIndicator, Alert, RefreshControl, ScrollView, Switch, Text, View } from "react-native";
import Constants from "expo-constants";
import type { GCView, RefView } from "../../../shared/api";
import { ago, gcSummary, shortRef, shortSha } from "../../../shared/format";
import { usePoll, useNow } from "../hooks";
import { errorMessage, useSession } from "../session";
import { StatusIcon } from "../status";
import { useTheme } from "../theme";
import { CopyLine } from "../components/pairing-flow";
import { Banner, Button, Card, Chip, InfoRow, ScreenHeader, SectionTitle } from "../components/ui";

export function SettingsScreen({
  notify,
  onDispatched,
}: {
  notify: (text: string, tone?: "info" | "error" | "success") => void;
  onDispatched: (pipelineId: string) => void;
}) {
  const { c, s } = useTheme();
  const { client, session, signOut } = useSession();
  const now = useNow();
  const q = usePoll(() => client.config(), () => null, [client]);
  const cfg = q.data;

  function unpair() {
    Alert.alert(
      "Desparear este aparelho?",
      "O token sai deste aparelho. Para revogá-lo também no servidor, use outro aparelho ou rode no host: sudo -u esteira esteira admin revoke " +
        (cfg?.server.deviceId ?? "<id>"),
      [
        { text: "Voltar", style: "cancel" },
        { text: "Desparear", style: "destructive", onPress: () => signOut() },
      ],
    );
  }

  function revoke(id: string, name: string) {
    Alert.alert("Revogar aparelho?", `"${name}" perde o acesso ao Esteira imediatamente.`, [
      { text: "Voltar", style: "cancel" },
      {
        text: "Revogar",
        style: "destructive",
        onPress: async () => {
          try {
            await client.revokeDevice(id);
            notify(`${name} revogado.`, "success");
            await q.refresh();
          } catch (e) {
            notify(errorMessage(e), "error");
          }
        },
      },
    ]);
  }

  return (
    <View style={s.screen}>
      <ScreenHeader title="Ajustes" subtitle={session.serverName} />
      <ScrollView
        contentContainerStyle={{ paddingHorizontal: 16, paddingBottom: 32, gap: 10 }}
        refreshControl={<RefreshControl refreshing={q.refreshing} onRefresh={q.refresh} tintColor={c.accent} colors={[c.accent]} />}
      >
        {q.error ? <Banner text={q.error} onRetry={q.refresh} /> : null}
        {q.loading && !cfg ? <ActivityIndicator color={c.accent} style={{ marginTop: 24 }} /> : null}
        {cfg ? (
          <>
            <SectionTitle>Servidor</SectionTitle>
            <Card>
              <InfoRow label="Nome" value={cfg.server.server} />
              <InfoRow label="Versão" value={cfg.server.version} />
              <InfoRow label="Endereço" value={cfg.server.publicUrl || session.baseUrl} mono />
              <InfoRow label="Plataformas" value={cfg.server.platforms.join(", ") || "—"} />
              <InfoRow label="Paralelismo" value={`${cfg.limits.maxParallel} jobs · ${cfg.limits.cpus} CPU · ${cfg.limits.memory}`} />
              <InfoRow label="Este aparelho" value={cfg.server.device} />
            </Card>

            <SectionTitle>Executar agora</SectionTitle>
            <DispatchCard repos={cfg.repos.filter((r) => !r.readOnly).map((r) => r.name)} notify={notify} onDispatched={onDispatched} />

            <SectionTitle>Repositórios</SectionTitle>
            {cfg.repos.length === 0 ? <Text style={s.muted}>Nenhum repositório. Crie um no host com esteira admin repo-add.</Text> : null}
            {cfg.repos.map((r) => (
              <Card key={r.name} style={{ gap: 8 }}>
                <View style={s.rowBetween}>
                  <Text style={s.cardTitle}>{r.name}</Text>
                  {r.readOnly ? <Text style={s.meta}>tap Homebrew (somente leitura)</Text> : null}
                </View>
                <Text style={s.label}>Remote git</Text>
                <CopyLine text={r.remote} />
                {r.mirrors.length ? (
                  <Text style={s.meta}>Espelhos: {r.mirrors.map((m) => `${m.name} (${m.kind})`).join(", ")}</Text>
                ) : null}
              </Card>
            ))}

            <SectionTitle>Homebrew</SectionTitle>
            <Card style={{ gap: 8 }}>
              <Text style={s.muted}>Instale as fórmulas publicadas pelo Esteira em qualquer Mac da tailnet:</Text>
              <CopyLine text={cfg.tap.command} />
            </Card>

            <SectionTitle>Limpeza</SectionTitle>
            <GCCard gc={cfg.gc} notify={notify} />

            <SectionTitle>Aparelhos pareados</SectionTitle>
            <Card style={{ gap: 0, paddingVertical: 4 }}>
              {cfg.devices.map((d, i) => {
                const current = d.id === cfg.server.deviceId;
                return (
                  <View
                    key={d.id}
                    style={[{ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 10, minHeight: 56 }, i > 0 && { borderTopColor: c.border, borderTopWidth: 1 }]}
                  >
                    <View style={{ flex: 1, gap: 2 }}>
                      <Text style={s.cardTitle}>
                        {d.name}
                        {current ? <Text style={[s.meta, { color: c.accentText }]}>  · este aparelho</Text> : null}
                      </Text>
                      <Text style={s.meta}>
                        {[d.platform, d.role === "owner" ? "dono" : "convidado", d.lastSeenAt ? `visto ${ago(d.lastSeenAt, now)}` : ""].filter(Boolean).join(" · ")}
                      </Text>
                    </View>
                    {!current ? <Button variant="danger" label="Revogar" onPress={() => revoke(d.id, d.name)} /> : null}
                  </View>
                );
              })}
            </Card>
          </>
        ) : null}

        <SectionTitle>Sessão</SectionTitle>
        <Button variant="danger" icon="log-out-outline" label="Sair e desparear" onPress={unpair} />
        <Text style={[s.meta, { textAlign: "center", marginTop: 8 }]}>
          Esteira mobile {Constants.expoConfig?.version ?? ""} · AGPL-3.0
        </Text>
      </ScrollView>
    </View>
  );
}

function GCCard({ gc, notify }: { gc: GCView; notify: (text: string, tone?: "info" | "error" | "success") => void }) {
  const { s } = useTheme();
  const { client } = useSession();
  const now = useNow();
  const [view, setView] = useState(gc);
  const [busy, setBusy] = useState(false);
  useEffect(() => setView(gc), [gc]);
  const last = view.last;

  async function run() {
    setBusy(true);
    try {
      const v = await client.gc();
      setView(v);
      notify(v.last ? gcSummary(v.last) : "Limpeza concluída.", v.last?.errors?.length ? "info" : "success");
    } catch (e) {
      notify(errorMessage(e), "error");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card style={{ gap: 8 }}>
      <Text style={s.muted}>
        A cada hora o servidor apaga artefatos antigos (mantém os {view.keepArtifacts} builds mais recentes de cada job e tudo dos últimos {view.keepDays} dias), releases fora do tap, logs com mais de {view.keepLogDays} dias e imagens Docker órfãs.
      </Text>
      <InfoRow label="Última" value={last ? ago(last.at, now) : "ainda não rodou"} />
      {last ? <Text style={s.meta}>{gcSummary(last)}</Text> : null}
      {last?.errors?.length ? <Text style={s.errorText}>{last.errors.join(" · ")}</Text> : null}
      <Button label="Limpar agora" icon="trash-bin-outline" busy={busy} disabled={busy} onPress={() => void run()} />
    </Card>
  );
}

function DispatchCard({
  repos,
  notify,
  onDispatched,
}: {
  repos: string[];
  notify: (text: string, tone?: "info" | "error" | "success") => void;
  onDispatched: (pipelineId: string) => void;
}) {
  const { c, s } = useTheme();
  const { client } = useSession();
  const [repo, setRepo] = useState(repos[0] ?? "");
  const [refs, setRefs] = useState<RefView[]>([]);
  const [ref, setRef] = useState("");
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState("");
  const [force, setForce] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!repo && repos[0]) setRepo(repos[0]);
  }, [repos, repo]);

  useEffect(() => {
    if (!repo) return;
    let stop = false;
    setLoading(true);
    setErr("");
    setRefs([]);
    client
      .refs(repo)
      .then((rs) => {
        if (stop) return;
        // Branches first, then tags; main/master on top.
        const sorted = [...rs].sort((a, b) => rank(a.ref) - rank(b.ref) || a.ref.localeCompare(b.ref));
        setRefs(sorted);
        setRef(sorted[0]?.ref ?? "");
      })
      .catch((e) => !stop && setErr(errorMessage(e)))
      .finally(() => !stop && setLoading(false));
    return () => {
      stop = true;
    };
  }, [client, repo]);

  async function run() {
    setBusy(true);
    try {
      const r = await client.dispatch(repo, ref, force);
      notify(`Execução de ${shortRef(r.ref)} (${shortSha(r.commit)}) enfileirada.`, "success");
      onDispatched(r.pipelineId);
    } catch (e) {
      notify(errorMessage(e), "error");
    } finally {
      setBusy(false);
    }
  }

  if (!repos.length) return <Text style={s.muted}>Nenhum repositório para executar.</Text>;
  const selected = refs.find((r) => r.ref === ref);
  return (
    <Card>
      <Text style={s.label}>Repositório</Text>
      <View style={s.chipWrap}>
        {repos.map((r) => (
          <Chip key={r} label={r} active={r === repo} onPress={() => setRepo(r)} />
        ))}
      </View>
      <Text style={s.label}>Branch ou tag</Text>
      {loading ? <ActivityIndicator color={c.accent} /> : null}
      {err ? <Text style={s.errorText}>{err}</Text> : null}
      {!loading && !err && refs.length === 0 ? <Text style={s.muted}>Repositório vazio: faça o primeiro git push.</Text> : null}
      <View style={s.chipWrap}>
        {refs.slice(0, 30).map((r) => (
          <Chip key={r.ref} label={shortRef(r.ref)} icon={r.ref.startsWith("refs/tags/") ? "pricetag-outline" : "git-branch-outline"} active={r.ref === ref} onPress={() => setRef(r.ref)} />
        ))}
      </View>
      {selected ? (
        <View style={s.rowNoWrap}>
          {selected.pipeline ? <StatusIcon status={selected.pipeline.status} size={18} /> : null}
          <Text style={s.meta}>
            {shortSha(selected.commit)}
            {selected.pipeline ? " · última execução deste commit" : " · ainda não executado"}
          </Text>
        </View>
      ) : null}
      <View style={[s.rowBetween, { minHeight: 48 }]}>
        <View style={{ flex: 1 }}>
          <Text style={s.text}>Forçar reconstrução</Text>
          <Text style={s.meta}>Ignora o reaproveitamento de árvores já construídas.</Text>
        </View>
        <Switch accessibilityLabel="Forçar reconstrução" value={force} onValueChange={setForce} trackColor={{ true: c.accent, false: c.surfaceStrong }} />
      </View>
      <Button variant="primary" icon="play" label="Executar agora" busy={busy} disabled={!ref} onPress={() => void run()} />
    </Card>
  );
}

function rank(ref: string): number {
  if (ref === "refs/heads/main" || ref === "refs/heads/master") return 0;
  if (ref.startsWith("refs/heads/")) return 1;
  return 2;
}
