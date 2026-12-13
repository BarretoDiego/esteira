import React, { useState } from "react";
import { Alert, Pressable, RefreshControl, ScrollView, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { PipelineSummary, RunView } from "../../../shared/api";
import { ago, duration, isActive, runnerLabel, runProgress, shortRef, shortSha, statusLabel, triggerLabel, waitsForDevice } from "../../../shared/format";
import { usePoll, useNow } from "../hooks";
import { errorMessage, useSession } from "../session";
import { ReusedBadge, StatusIcon, StatusPill } from "../status";
import { useTheme } from "../theme";
import { Banner, Button, Card, InfoRow, ScreenHeader, SectionTitle } from "../components/ui";
import { firstLine } from "./runs";

export function PipelineScreen({
  id,
  initial,
  onBack,
  onOpenRun,
  onOpenPipeline,
  notify,
}: {
  id: string;
  initial?: PipelineSummary;
  onBack: () => void;
  onOpenRun: (run: RunView) => void;
  /** Replaces this screen with another pipeline (the one a rerun created). */
  onOpenPipeline: (id: string) => void;
  notify: (text: string, tone?: "info" | "error" | "success") => void;
}) {
  const { c, s } = useTheme();
  const { client } = useSession();
  const now = useNow(5000);
  const [busy, setBusy] = useState("");
  const q = usePoll(
    () => client.pipeline(id),
    (d) => (!d || isActive(d.pipeline.status) || d.runs.some((r) => isActive(r.status)) ? 2500 : null),
    [client, id],
  );
  const p = q.data?.pipeline ?? initial;
  const runs = q.data?.runs ?? [];
  const active = p ? isActive(p.status) || runs.some((r) => isActive(r.status)) : false;

  async function act(kind: "rerun" | "force" | "cancel") {
    if (!p) return;
    setBusy(kind);
    try {
      if (kind === "cancel") {
        const r = await client.cancelPipeline(p.id);
        if (r.cancelRequested) notify("Cancelamento pedido ao aparelho: ele interrompe o job em até 3 s.", "success");
        else if (r.canceled) notify(`${r.canceled} job(s) cancelado(s).`, "success");
        else if (r.status === "canceled") notify("Execução cancelada antes de começar.", "success");
        else notify("Nada para cancelar.", "info");
        await q.refresh();
      } else {
        const r = await client.rerun(p.id, kind === "force");
        notify(kind === "force" ? "Reexecução forçada enfileirada." : "Reexecução enfileirada.", "success");
        onOpenPipeline(r.pipelineId);
      }
    } catch (e) {
      notify(errorMessage(e), "error");
    } finally {
      setBusy("");
    }
  }

  function confirm(kind: "rerun" | "force" | "cancel") {
    const texts = {
      rerun: ["Reexecutar?", "Jobs com a mesma árvore git já construída serão reaproveitados.", "Reexecutar"],
      force: ["Reexecutar forçado?", "Ignora o reaproveitamento e reconstrói todos os jobs do zero.", "Reconstruir tudo"],
      cancel: [
        "Cancelar execução?",
        p?.trigger === "local" ? "O aparelho que roda esta execução interrompe o job atual e não roda os seguintes." : "Os jobs na fila ou rodando no servidor serão interrompidos.",
        "Cancelar execução",
      ],
    }[kind];
    Alert.alert(texts[0], texts[1], [
      { text: "Voltar", style: "cancel" },
      { text: texts[2], style: kind === "cancel" ? "destructive" : "default", onPress: () => void act(kind) },
    ]);
  }

  const builds = runs.filter((r) => r.kind === "build");
  const deploys = runs.filter((r) => r.kind === "deploy");

  return (
    <View style={s.screen}>
      <ScreenHeader title={p ? `${p.repo} · ${shortRef(p.ref)}` : "Execução"} subtitle={p ? shortSha(p.commit) : undefined} onBack={onBack} />
      <ScrollView
        contentContainerStyle={{ padding: 16, gap: 10, paddingBottom: 32 }}
        refreshControl={<RefreshControl refreshing={q.refreshing} onRefresh={q.refresh} tintColor={c.accent} colors={[c.accent]} />}
      >
        {q.error ? <Banner text={q.error} onRetry={q.refresh} /> : null}
        {p ? (
          <Card>
            <View style={s.rowNoWrap}>
              <StatusIcon status={p.status} size={26} />
              <StatusPill status={p.status} />
              <View style={{ flex: 1 }} />
              <Text style={[s.meta, s.num]}>
                {isActive(p.status) ? duration(now - Date.parse(p.createdAt)) : duration(p.durationMs)}
              </Text>
            </View>
            <Text selectable style={[s.sectionTitle, { fontSize: 17, lineHeight: 23 }]}>
              {firstLine(p.message) || "(sem mensagem)"}
            </Text>
            <InfoRow label="Repositório" value={p.repo} />
            <InfoRow label="Ref" value={shortRef(p.ref)} />
            <InfoRow label="Commit" value={p.commit} mono />
            <InfoRow label="Gatilho" value={`${triggerLabel[p.trigger] ?? p.trigger}${p.actor ? ` por ${p.actor}` : ""}`} />
            {p.author ? <InfoRow label="Autor" value={p.author} /> : null}
            <InfoRow label="Início" value={`${new Date(p.createdAt).toLocaleString("pt-BR")} (${ago(p.createdAt, now)})`} />
            <View style={[s.row, { gap: 6 }]}>
              <CountPill n={p.jobs} label="jobs" color={c.muted} />
              <CountPill n={p.succeeded} label="sucesso" color={c.success} />
              <CountPill n={p.failedJobs} label="falha" color={c.danger} />
              <CountPill n={p.active} label="em andamento" color={c.warning} />
              <CountPill n={p.skipped} label="pulado" color={c.subtle} />
              {p.reused > 0 ? <ReusedBadge label={`${p.reused} reaproveitado${p.reused > 1 ? "s" : ""}`} /> : null}
            </View>
          </Card>
        ) : null}

        {p ? (
          <View style={{ gap: 8 }}>
            {p.trigger === "local" ? (
              <Text style={s.meta}>Execução local: reexecute no próprio aparelho com esteira run --force.</Text>
            ) : (
              <View style={{ flexDirection: "row", gap: 8 }}>
                <Button style={{ flex: 1 }} label="Reexecutar" icon="refresh" busy={busy === "rerun"} disabled={!!busy} onPress={() => confirm("rerun")} />
                <Button style={{ flex: 1 }} label="Forçado" icon="hammer-outline" busy={busy === "force"} disabled={!!busy} onPress={() => confirm("force")} accessibilityHint="Reexecuta reconstruindo tudo" />
              </View>
            )}
            {active ? (
              <Button variant="danger" label="Cancelar execução" icon="stop-circle-outline" busy={busy === "cancel"} disabled={!!busy} onPress={() => confirm("cancel")} />
            ) : null}
          </View>
        ) : null}

        <JobGroup title="Build" runs={builds} onOpen={onOpenRun} now={now} />
        <JobGroup title="Deploy" runs={deploys} onOpen={onOpenRun} now={now} />

        {p && p.mirrors?.length ? (
          <>
            <SectionTitle>Espelhos</SectionTitle>
            <Card style={{ gap: 0, paddingVertical: 4 }}>
              {p.mirrors.map((m, i) => (
                <View key={m.name} style={[{ flexDirection: "row", gap: 12, alignItems: "center", minHeight: 52, paddingVertical: 8 }, i > 0 && { borderTopColor: c.border, borderTopWidth: 1 }]}>
                  <StatusIcon status={m.ok ? "success" : "failed"} />
                  <View style={{ flex: 1 }}>
                    <Text style={s.cardTitle}>{m.name}</Text>
                    <Text selectable style={m.ok ? s.meta : [s.meta, { color: c.dangerText }]}>
                      {m.ok ? "Espelhado" : m.error || "Falhou"}
                    </Text>
                  </View>
                </View>
              ))}
            </Card>
          </>
        ) : null}

        {!q.loading && runs.length === 0 && p ? (
          <Text style={[s.muted, { textAlign: "center", marginTop: 12 }]}>Nenhum job nesta execução (receita sem jobs para esta ref?).</Text>
        ) : null}
      </ScrollView>
    </View>
  );
}

function CountPill({ n, label, color }: { n: number; label: string; color: string }) {
  const { c, s } = useTheme();
  if (!n) return null;
  return (
    <View style={[s.pill, { backgroundColor: c.surface }]}>
      <Text style={[s.pillText, s.num, { color }]}>
        {n} {label}
      </Text>
    </View>
  );
}

function JobGroup({ title, runs, onOpen, now }: { title: string; runs: RunView[]; onOpen: (r: RunView) => void; now: number }) {
  const { c, s } = useTheme();
  if (!runs.length) return null;
  return (
    <>
      <SectionTitle>{title}</SectionTitle>
      <Card style={{ gap: 0, paddingVertical: 4 }}>
        {runs.map((r, i) => {
          const dur = isActive(r.status) && r.startedAt ? duration(now - Date.parse(r.startedAt)) : duration(r.durationMs);
          let sub = `${r.platform}${r.runner ? ` · ${runnerLabel(r.runner)}` : ""}`;
          const waiting = waitsForDevice(r);
          const shown = waiting ? (r.deviceRun?.status ?? "queued") : r.status;
          if (r.status === "running" && runProgress(r)) sub = runProgress(r);
          else if (waiting) sub = r.deviceRun?.status === "running" ? "Rodando no Mac" : r.deviceRun && r.deviceRun.status !== "skipped" ? `No Mac: ${statusLabel[r.deviceRun.status].toLowerCase()}` : "Aguardando o Mac: rode esteira run";
          else if (r.status === "skipped") sub = `Sem runner para ${r.platform}`;
          return (
            <Pressable
              key={r.id}
              accessibilityRole="button"
              accessibilityLabel={`${r.name}, ${statusLabel[r.status]}${r.reusedFrom ? ", reaproveitado" : ""}`}
              accessibilityHint="Abre etapas e log do job"
              onPress={() => onOpen(r)}
              style={({ pressed }) => [
                { flexDirection: "row", gap: 12, alignItems: "center", minHeight: 60, paddingVertical: 10, opacity: pressed ? 0.7 : 1 },
                i > 0 && { borderTopColor: c.border, borderTopWidth: 1 },
              ]}
            >
              <StatusIcon status={shown} />
              <View style={{ flex: 1, gap: 3 }}>
                <Text numberOfLines={1} style={s.cardTitle}>
                  {r.name}
                </Text>
                <Text numberOfLines={1} style={s.meta}>
                  {sub}
                </Text>
                {r.reusedFrom ? <ReusedBadge label={`Reaproveitado de ${runnerLabel(r.runner) || "outro runner"}`} /> : null}
              </View>
              <Text style={[s.meta, s.num]}>{r.reusedFrom ? "—" : dur}</Text>
              <Ionicons name="chevron-forward" size={18} color={c.subtle} />
            </Pressable>
          );
        })}
      </Card>
    </>
  );
}
