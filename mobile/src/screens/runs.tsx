import React, { useMemo, useState } from "react";
import { FlatList, Pressable, RefreshControl, ScrollView, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { PipelineSummary, RunStatus } from "../../../shared/api";
import { ago, duration, isActive, shortRef, shortSha, statusLabel, triggerLabel } from "../../../shared/format";
import { usePoll, useNow } from "../hooks";
import { useSession } from "../session";
import { ReusedBadge, StatusIcon } from "../status";
import { useTheme } from "../theme";
import { Banner, Chip, EmptyState, ScreenHeader } from "../components/ui";

const STATUS_FILTERS: { value: RunStatus | ""; label: string }[] = [
  { value: "", label: "Todos" },
  { value: "running", label: "Rodando" },
  { value: "failed", label: "Falhou" },
  { value: "success", label: "Sucesso" },
  { value: "canceled", label: "Cancelado" },
];

export function firstLine(msg: string): string {
  return (msg || "").split("\n")[0].trim();
}

export function RunsScreen({
  onOpen,
  onActiveCount,
}: {
  onOpen: (p: PipelineSummary) => void;
  onActiveCount: (n: number) => void;
}) {
  const { c, s } = useTheme();
  const { client, session } = useSession();
  const [repo, setRepo] = useState("");
  const [status, setStatus] = useState<RunStatus | "">("");
  const now = useNow();

  const repos = usePoll(() => client.repos(), () => 60_000, [client]);
  const list = usePoll(
    async () => {
      const ps = await client.pipelines({ repo: repo || undefined, status: status || undefined, limit: 60 });
      onActiveCount(ps.filter((p) => isActive(p.status)).length);
      return ps;
    },
    (ps) => (ps?.some((p) => isActive(p.status)) ? 3000 : 15000),
    [client, repo, status],
  );

  // The Homebrew tap is read-only and never runs pipelines: no filter chip for it.
  const repoNames = useMemo(() => (repos.data ?? []).filter((r) => !r.readOnly).map((r) => r.name), [repos.data]);
  const data = list.data ?? [];

  return (
    <View style={s.screen}>
      <ScreenHeader title="Execuções" subtitle={session.serverName} />
      <FlatList
        data={data}
        keyExtractor={(p) => p.id}
        contentContainerStyle={{ paddingHorizontal: 16, paddingBottom: 24, gap: 10 }}
        refreshControl={<RefreshControl refreshing={list.refreshing} onRefresh={list.refresh} tintColor={c.accent} colors={[c.accent]} />}
        ListHeaderComponent={
          <View style={{ gap: 10, paddingBottom: 4 }}>
            {repoNames.length > 1 ? (
              <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: 8 }}>
                <Chip label="Todos os repos" icon="albums-outline" active={!repo} onPress={() => setRepo("")} />
                {repoNames.map((n) => (
                  <Chip key={n} label={n} active={repo === n} onPress={() => setRepo(repo === n ? "" : n)} />
                ))}
              </ScrollView>
            ) : null}
            <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: 8 }}>
              {STATUS_FILTERS.map((f) => (
                <Chip key={f.label} label={f.label} active={status === f.value} onPress={() => setStatus(f.value)} />
              ))}
            </ScrollView>
            {list.error ? <Banner text={list.error} onRetry={list.refresh} /> : null}
          </View>
        }
        ListEmptyComponent={
          list.loading ? null : (
            <EmptyState
              icon="git-commit-outline"
              title={repo || status ? "Nada com esses filtros" : "Nenhuma execução ainda"}
              text={repo || status ? "Troque o repositório ou o status." : "Faça git push para um repositório do Esteira, ou use Ajustes › Executar agora."}
            />
          )
        }
        renderItem={({ item }) => <PipelineRow p={item} now={now} onPress={() => onOpen(item)} />}
      />
    </View>
  );
}

function PipelineRow({ p, now, onPress }: { p: PipelineSummary; now: number; onPress: () => void }) {
  const { c, s } = useTheme();
  const msg = firstLine(p.message) || "(sem mensagem)";
  const dur = isActive(p.status) ? duration(now - Date.parse(p.createdAt)) : duration(p.durationMs);
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`${statusLabel[p.status]}: ${msg}, ${p.repo}, ${shortRef(p.ref)}`}
      accessibilityHint="Abre a execução"
      onPress={onPress}
      style={({ pressed }) => [s.card, { flexDirection: "row", gap: 12, opacity: pressed ? 0.85 : 1 }]}
    >
      <View style={{ paddingTop: 1 }}>
        <StatusIcon status={p.status} />
      </View>
      <View style={{ flex: 1, gap: 4 }}>
        <Text numberOfLines={2} style={s.cardTitle}>
          {msg}
        </Text>
        <Text numberOfLines={1} style={s.meta}>
          {p.repo} · {shortRef(p.ref)} · <Text style={{ fontFamily: s.mono.fontFamily }}>{shortSha(p.commit)}</Text>
        </Text>
        <View style={[s.row, { gap: 6 }]}>
          <Text style={s.meta}>
            {triggerLabel[p.trigger] ?? p.trigger}
            {p.actor ? ` · ${p.actor}` : ""}
          </Text>
          {p.reused > 0 ? <ReusedBadge label={`${p.reused} reaproveitado${p.reused > 1 ? "s" : ""}`} /> : null}
          {p.failedJobs > 0 && p.status !== "failed" ? (
            <Text style={[s.meta, { color: c.dangerText }]}>{p.failedJobs} falha(s)</Text>
          ) : null}
        </View>
      </View>
      <View style={{ alignItems: "flex-end", gap: 4 }}>
        <View style={s.rowNoWrap}>
          <Ionicons name="timer-outline" size={13} color={c.muted} />
          <Text style={[s.meta, s.num]}>{dur}</Text>
        </View>
        <Text style={s.meta}>{ago(p.createdAt, now)}</Text>
      </View>
    </Pressable>
  );
}
