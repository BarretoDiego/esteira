import React from "react";
import { FlatList, RefreshControl, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { RunnerView } from "../../../shared/api";
import { ago } from "../../../shared/format";
import { usePoll, useNow } from "../hooks";
import { useSession } from "../session";
import { useTheme } from "../theme";
import { Banner, EmptyState, ScreenHeader } from "../components/ui";

export function RunnersScreen() {
  const { c, s } = useTheme();
  const { client } = useSession();
  const now = useNow();
  const q = usePoll(() => client.runners(), (r) => (r?.some((x) => x.busy > 0) ? 5000 : 15000), [client]);
  const data = q.data ?? [];
  return (
    <View style={s.screen}>
      <ScreenHeader title="Runners" subtitle="Servidor e aparelhos que executam jobs" />
      <FlatList
        data={data}
        keyExtractor={(r) => r.kind + r.name}
        contentContainerStyle={{ paddingHorizontal: 16, paddingBottom: 24, gap: 10 }}
        refreshControl={<RefreshControl refreshing={q.refreshing} onRefresh={q.refresh} tintColor={c.accent} colors={[c.accent]} />}
        ListHeaderComponent={q.error ? <Banner text={q.error} onRetry={q.refresh} /> : null}
        ListEmptyComponent={
          q.loading ? null : (
            <EmptyState icon="hardware-chip-outline" title="Nenhum runner" text="Instale o Esteira em um Mac e rode esteira login para executar jobs de outras plataformas." />
          )
        }
        renderItem={({ item }) => <RunnerCard r={item} now={now} />}
      />
    </View>
  );
}

function RunnerCard({ r, now }: { r: RunnerView; now: number }) {
  const { c, s } = useTheme();
  const cap = r.capacity ?? 0;
  const label = `${r.name}, ${r.online ? "online" : "offline"}, ${r.busy} ocupado${cap ? ` de ${cap}` : ""}`;
  return (
    <View accessible accessibilityLabel={label} style={s.card}>
      <View style={s.rowNoWrap}>
        <View style={{ width: 40, height: 40, borderRadius: 12, backgroundColor: c.accentSoft, alignItems: "center", justifyContent: "center" }}>
          <Ionicons name={r.kind === "server" ? "server-outline" : "laptop-outline"} size={20} color={c.accent} />
        </View>
        <View style={{ flex: 1 }}>
          <Text numberOfLines={1} style={s.cardTitle}>
            {r.name}
          </Text>
          <Text style={s.meta}>{r.kind === "server" ? "Servidor" : "Aparelho"}</Text>
        </View>
        <View style={[s.pill, { backgroundColor: r.online ? c.successSoft : c.surface }]}>
          <View style={{ width: 8, height: 8, borderRadius: 4, backgroundColor: r.online ? c.success : c.subtle }} />
          <Text style={[s.pillText, { color: r.online ? c.success : c.muted }]}>{r.online ? "Online" : "Offline"}</Text>
        </View>
      </View>
      <View style={[s.row, { gap: 6 }]}>
        {r.platforms.length === 0 ? <Text style={s.meta}>Sem plataformas: só acompanha (app ou painel).</Text> : null}
        {r.platforms.map((p) => (
          <View key={p} style={[s.pill, { backgroundColor: c.surface }]}>
            <Text style={[s.pillText, { color: c.text, fontWeight: "600" }]}>{p}</Text>
          </View>
        ))}
      </View>
      <View style={s.rowBetween}>
        <Text style={[s.meta, s.num]}>
          {r.busy > 0 ? `Ocupado: ${r.busy}${cap ? `/${cap}` : ""}` : `Livre${cap ? ` · capacidade ${cap}` : ""}`}
          {r.waiting > 0 ? ` · ${r.waiting} na fila` : ""}
        </Text>
        {r.lastSeen ? <Text style={s.meta}>visto {ago(r.lastSeen, now)}</Text> : null}
      </View>
    </View>
  );
}
