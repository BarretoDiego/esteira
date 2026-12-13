import React, { useState } from "react";
import { RefreshControl, ScrollView, Text, View } from "react-native";
import type { JobStat, Stats } from "../../../shared/api";
import { duration } from "../../../shared/format";
import { usePoll } from "../hooks";
import { useSession } from "../session";
import { StatusIcon } from "../status";
import { useTheme } from "../theme";
import { Banner, Card, EmptyState, ScreenHeader, SectionTitle, Segmented } from "../components/ui";

const RANGES = [
  { value: 7, label: "7 dias" },
  { value: 30, label: "30 dias" },
  { value: 90, label: "90 dias" },
];

export function InsightsScreen() {
  const { c, s } = useTheme();
  const { client } = useSession();
  const [days, setDays] = useState(7);
  const q = usePoll(() => client.stats({ days }), () => 60_000, [client, days]);
  const st = q.data;
  const reusedPct = st && st.runs ? Math.round((st.reused / st.runs) * 100) : 0;

  return (
    <View style={s.screen}>
      <ScreenHeader title="Insights" subtitle="Execuções, reaproveitamento e tempo" />
      <ScrollView
        contentContainerStyle={{ paddingHorizontal: 16, paddingBottom: 32, gap: 12 }}
        refreshControl={<RefreshControl refreshing={q.refreshing} onRefresh={q.refresh} tintColor={c.accent} colors={[c.accent]} />}
      >
        <Segmented label="Período" options={RANGES} value={days} onChange={setDays} />
        {q.error ? <Banner text={q.error} onRetry={q.refresh} /> : null}
        {st ? (
          <>
            <View style={{ flexDirection: "row", gap: 10 }}>
              <Kpi label="Execuções" value={String(st.runs)} />
              <Kpi label="Reaproveitado" value={`${reusedPct}%`} hint={`${st.reused} jobs`} tone={c.info} />
            </View>
            <View style={{ flexDirection: "row", gap: 10 }}>
              <Kpi label="Tempo economizado" value={duration(st.savedMs)} tone={c.success} />
              <Kpi label="Tempo de build" value={duration(st.buildMs)} />
            </View>
            <DailyBars daily={st.daily} />
            <SectionTitle>Por job</SectionTitle>
            {st.jobs.length ? (
              <Card style={{ gap: 0, paddingVertical: 4 }}>
                {st.jobs.map((j, i) => (
                  <JobStatRow key={`${j.repo}/${j.kind}/${j.name}`} j={j} first={i === 0} />
                ))}
              </Card>
            ) : (
              <EmptyState icon="bar-chart-outline" title="Sem jobs no período" />
            )}
          </>
        ) : null}
      </ScrollView>
    </View>
  );
}

function Kpi({ label, value, hint, tone }: { label: string; value: string; hint?: string; tone?: string }) {
  const { c, s } = useTheme();
  return (
    <View accessible accessibilityLabel={`${label}: ${value}${hint ? `, ${hint}` : ""}`} style={[s.card, { flex: 1, gap: 4 }]}>
      <Text style={s.meta}>{label}</Text>
      <Text style={[s.num, { color: tone ?? c.text, fontSize: 24, fontWeight: "800" }]}>{value}</Text>
      {hint ? <Text style={s.meta}>{hint}</Text> : null}
    </View>
  );
}

function DailyBars({ daily }: { daily: Stats["daily"] }) {
  const { c, s } = useTheme();
  const max = Math.max(1, ...daily.map((d) => d.success + d.failed + d.reused));
  const H = 120;
  const total = daily.reduce((a, d) => a + d.success + d.failed + d.reused, 0);
  return (
    <Card>
      <Text style={s.sectionTitle}>Por dia</Text>
      {total === 0 ? (
        <Text style={s.muted}>Nenhuma execução no período.</Text>
      ) : (
        <>
          <View
            accessible
            accessibilityLabel={`Gráfico diário: ${total} jobs no período`}
            style={{ height: H, flexDirection: "row", alignItems: "flex-end", gap: daily.length > 40 ? 1 : 3 }}
          >
            {daily.map((d) => {
              const h = (n: number) => (n / max) * H;
              return (
                <View key={d.date} style={{ flex: 1, justifyContent: "flex-end" }}>
                  {d.failed ? <View style={{ height: h(d.failed), backgroundColor: c.danger, borderTopLeftRadius: 2, borderTopRightRadius: 2 }} /> : null}
                  {d.reused ? <View style={{ height: h(d.reused), backgroundColor: c.info }} /> : null}
                  {d.success ? <View style={{ height: h(d.success), backgroundColor: c.success }} /> : null}
                  {!d.failed && !d.reused && !d.success ? <View style={{ height: 2, backgroundColor: c.surfaceStrong }} /> : null}
                </View>
              );
            })}
          </View>
          <View style={s.rowBetween}>
            <Text style={s.meta}>{fmtDay(daily[0]?.date)}</Text>
            <Text style={s.meta}>{fmtDay(daily[daily.length - 1]?.date)}</Text>
          </View>
          <View style={[s.row, { gap: 14 }]}>
            <Legend color={c.success} label="Sucesso" />
            <Legend color={c.info} label="Reaproveitado" />
            <Legend color={c.danger} label="Falhou" />
          </View>
        </>
      )}
    </Card>
  );
}

function fmtDay(iso?: string): string {
  if (!iso) return "";
  const [, m, d] = iso.split("-");
  return d && m ? `${d}/${m}` : iso;
}

function Legend({ color, label }: { color: string; label: string }) {
  const { s } = useTheme();
  return (
    <View style={s.rowNoWrap}>
      <View style={{ width: 10, height: 10, borderRadius: 3, backgroundColor: color }} />
      <Text style={s.meta}>{label}</Text>
    </View>
  );
}

function JobStatRow({ j, first }: { j: JobStat; first: boolean }) {
  const { c, s } = useTheme();
  const decided = j.success + j.failed;
  const rate = decided ? Math.round((j.success / decided) * 100) : null;
  return (
    <View style={[{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, minHeight: 56 }, !first && { borderTopColor: c.border, borderTopWidth: 1 }]}>
      <StatusIcon status={j.lastStatus} size={20} />
      <View style={{ flex: 1, gap: 2 }}>
        <Text numberOfLines={1} style={s.cardTitle}>
          {j.name}
        </Text>
        <Text numberOfLines={1} style={s.meta}>
          {j.repo} · {j.kind === "deploy" ? "deploy" : "build"} · {j.runs} exec.{j.reused ? ` · ${j.reused} reaprov.` : ""}
        </Text>
      </View>
      <View style={{ alignItems: "flex-end", gap: 2 }}>
        <Text style={[s.num, { fontWeight: "700", color: rate == null ? c.muted : rate >= 90 ? c.success : rate >= 60 ? c.warning : c.danger }]}>
          {rate == null ? "—" : `${rate}%`}
        </Text>
        <Text style={[s.meta, s.num]}>
          p50 {duration(j.p50Ms)} · p90 {duration(j.p90Ms)}
        </Text>
      </View>
    </View>
  );
}
