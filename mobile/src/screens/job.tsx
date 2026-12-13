import React, { useEffect, useRef, useState } from "react";
import { ActivityIndicator, Alert, Pressable, RefreshControl, ScrollView, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import * as Clipboard from "expo-clipboard";
import type { EsteiraClient, RunView, Step, StepGroup, StepStatus, TestReport } from "../../../shared/api";
import { cleanLog, duration, isActive, runnerLabel, runProgress, shortSha, statusLabel, waitsForDevice } from "../../../shared/format";
import { usePoll, useNow } from "../hooks";
import { errorMessage, useSession } from "../session";
import { ReusedBadge, StatusIcon, StatusPill } from "../status";
import { animateNextLayout, useTheme } from "../theme";
import { Banner, Button, Card, InfoRow, ScreenHeader, SectionTitle } from "../components/ui";

/** Max log bytes kept per step on screen (the tail). */
const MAX_LOG = 64 * 1024;
const TAIL_MS = 1500;

export function JobScreen({
  runId,
  initial,
  onBack,
  onOpenRun,
  notify,
}: {
  runId: string;
  initial?: RunView;
  onBack: () => void;
  /** Opens another job (the device run of a job waiting for the Mac). */
  onOpenRun?: (runId: string) => void;
  notify: (text: string, tone?: "info" | "error" | "success") => void;
}) {
  const { c, s, reduceMotion } = useTheme();
  const { client } = useSession();
  const now = useNow(1000);
  const [open, setOpen] = useState<Set<number>>(() => new Set());
  const autoOpened = useRef(false);
  const [canceling, setCanceling] = useState(false);
  const q = usePoll(() => client.run(runId), (r) => (!r || isActive(r.status) ? 2000 : null), [client, runId]);
  const run = q.data ?? initial;
  const active = run ? isActive(run.status) : false;

  // Open the failed step (or the running one) the first time steps are known.
  useEffect(() => {
    if (!run || autoOpened.current || !run.steps.length) return;
    autoOpened.current = true;
    const target = run.steps.find((st) => st.status === "failed") ?? run.steps.find((st) => st.status === "running");
    if (target) setOpen(new Set([target.index]));
  }, [run]);

  function toggle(i: number) {
    animateNextLayout(reduceMotion);
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(i)) next.delete(i);
      else next.add(i);
      return next;
    });
  }

  function cancel() {
    if (!run) return;
    const device = run.runner.startsWith("device:");
    Alert.alert("Cancelar job?", device ? `Pede ao aparelho que interrompa "${run.name}" (e os jobs seguintes).` : `Interrompe "${run.name}" no servidor.`, [
      { text: "Voltar", style: "cancel" },
      {
        text: "Cancelar job",
        style: "destructive",
        onPress: async () => {
          setCanceling(true);
          try {
            const r = await client.cancelRun(run.id);
            notify(r.canceled ? (device ? "Cancelamento pedido ao aparelho." : "Job cancelado.") : "O job não está mais rodando.", r.canceled ? "success" : "info");
            await q.refresh();
          } catch (e) {
            notify(errorMessage(e), "error");
          } finally {
            setCanceling(false);
          }
        },
      },
    ]);
  }

  const startedMs = run?.startedAt ? Date.parse(run.startedAt) : 0;
  const dur = run ? (active && startedMs ? duration(now - startedMs) : duration(run.durationMs)) : "";

  return (
    <View style={s.screen}>
      <ScreenHeader title={run?.name ?? "Job"} subtitle={run ? `${run.kind === "deploy" ? "Deploy" : "Build"} · ${run.platform}` : undefined} onBack={onBack} />
      <ScrollView
        contentContainerStyle={{ padding: 16, gap: 10, paddingBottom: 40 }}
        refreshControl={<RefreshControl refreshing={q.refreshing} onRefresh={q.refresh} tintColor={c.accent} colors={[c.accent]} />}
      >
        {q.error ? <Banner text={q.error} onRetry={q.refresh} /> : null}
        {run ? (
          <Card>
            <View style={s.rowNoWrap}>
              <StatusIcon status={run.status} size={26} />
              <StatusPill status={run.status} />
              {run.reusedFrom ? <ReusedBadge /> : null}
              <View style={{ flex: 1 }} />
              <Text style={[s.meta, s.num]}>{run.reusedFrom ? "" : dur}</Text>
            </View>
            <InfoRow label="Plataforma" value={run.platform} />
            <InfoRow label="Runner" value={run.status === "skipped" ? (waitsForDevice(run) ? "Aguardando o Mac" : "Nenhum disponível") : run.runner ? runnerLabel(run.runner) : "—"} />
            {active && runProgress(run) ? <InfoRow label="Progresso" value={runProgress(run)} /> : null}
            <InfoRow label="Commit" value={`${shortSha(run.commit)} · árvore ${shortSha(run.tree)}`} mono />
            {run.startedAt ? <InfoRow label="Início" value={new Date(run.startedAt).toLocaleString("pt-BR")} /> : null}
            {run.artifactSha256 ? <InfoRow label="Artefato" value={shortSha(run.artifactSha256) + "…"} mono /> : null}
            {run.detail ? <Text selectable style={run.status === "failed" ? s.errorText : s.muted}>{run.detail}</Text> : null}
            {active ? (
              <Button variant="danger" icon="stop-circle-outline" label="Cancelar job" busy={canceling} onPress={cancel} />
            ) : null}
          </Card>
        ) : null}

        {run?.reusedFrom ? (
          <View style={[s.banner, { backgroundColor: c.infoSoft, alignItems: "flex-start", paddingVertical: 12 }]}>
            <Ionicons name="repeat" size={20} color={c.info} />
            <Text style={{ color: c.text, flex: 1, fontSize: 13.5, lineHeight: 19 }}>
              Reaproveitado de {runnerLabel(run.runner) || "outro runner"}: esta mesma árvore git já tinha sido construída, então o Esteira não
              reconstruiu. Etapas e log abaixo são da execução original.
            </Text>
          </View>
        ) : null}

        {run?.status === "skipped" ? (
          <Banner
            tone="info"
            text={
              waitsForDevice(run)
                ? run.deviceRun?.status === "running"
                  ? `Rodando agora no Mac (${runnerLabel(run.deviceRun.runner)}). Abra a execução local para acompanhar.`
                  : run.deviceRun
                    ? `Aguardando o Mac: rode esteira run. Última execução no Mac: ${statusLabel[run.deviceRun.status].toLowerCase()}.`
                    : "Aguardando o Mac: rode esteira run no repositório para executar e reportar este job."
                : `Pulado: nenhum runner atende a plataforma ${run.platform}. Veja a aba Runners.`
            }
          />
        ) : null}
        {run?.deviceRun && onOpenRun ? (
          <Button icon="laptop-outline" label="Abrir execução no Mac" onPress={() => onOpenRun(run.deviceRun!.runId)} />
        ) : null}

        {run?.report ? <ReportCard report={run.report} /> : null}

        {run && run.steps.length ? (
          <>
            <SectionTitle>Etapas</SectionTitle>
            <View style={{ gap: 8 }}>
              {run.steps.map((st) => (
                <StepItem
                  key={st.index}
                  client={client}
                  runId={run.id}
                  step={st}
                  runActive={active}
                  open={open.has(st.index)}
                  onToggle={() => toggle(st.index)}
                  now={now}
                />
              ))}
            </View>
          </>
        ) : run && !q.loading ? (
          <Text style={[s.muted, { textAlign: "center", marginTop: 8 }]}>
            {active ? "Aguardando o runner começar…" : "Este job não tem etapas registradas."}
          </Text>
        ) : null}
        {!run && q.loading ? <ActivityIndicator color={c.accent} style={{ marginTop: 24 }} /> : null}
      </ScrollView>
    </View>
  );
}

/** A byte range of the log: a whole step or one of its groups. */
type LogRange = { offset: number; length: number; status: StepStatus };

function stepDuration(st: Pick<Step, "startedAt" | "finishedAt">, now: number): string {
  if (!st.startedAt) return "";
  const end = st.finishedAt ? st.finishedAt * 1000 : now;
  return duration(end - st.startedAt * 1000);
}

function StepItem({
  client,
  runId,
  step,
  runActive,
  open,
  onToggle,
  now,
}: {
  client: EsteiraClient;
  runId: string;
  step: Step;
  runActive: boolean;
  open: boolean;
  onToggle: () => void;
  now: number;
}) {
  const { c, s } = useTheme();
  const failed = step.status === "failed";
  return (
    <View style={[s.card, { padding: 0, gap: 0, overflow: "hidden" }, failed && { borderColor: c.danger }]}>
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        accessibilityLabel={`Etapa ${step.index + 1}: ${step.name}, ${statusLabel[step.status]}`}
        onPress={onToggle}
        style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 10, minHeight: 52, paddingHorizontal: 12, opacity: pressed ? 0.75 : 1 })}
      >
        <Ionicons name={open ? "chevron-down" : "chevron-forward"} size={16} color={c.muted} />
        <StatusIcon status={step.status} size={20} />
        <Text numberOfLines={2} style={[s.text, { flex: 1, fontWeight: "600" }]}>
          {step.name}
        </Text>
        {failed && step.exitCode ? <Text style={[s.meta, { color: c.dangerText }]}>saída {step.exitCode}</Text> : null}
        <Text style={[s.meta, s.num]}>{stepDuration(step, now)}</Text>
      </Pressable>
      {open ? (
        step.groups?.length ? (
          <View style={{ borderTopColor: c.border, borderTopWidth: 1, paddingVertical: 4 }}>
            {step.groups.map((g, i) => (
              <GroupItem key={i} client={client} runId={runId} group={g} depth={0} runActive={runActive} now={now} />
            ))}
            <FullLogToggle label="Log completo da etapa">
              <StepLog client={client} runId={runId} step={step} runActive={runActive} />
            </FullLogToggle>
          </View>
        ) : (
          <StepLog client={client} runId={runId} step={step} runActive={runActive} />
        )
      ) : null}
    </View>
  );
}

/** A subtask of a step (esteira_group / ::group::); opening it loads only its bytes. */
function GroupItem({ client, runId, group, depth, runActive, now }: { client: EsteiraClient; runId: string; group: StepGroup; depth: number; runActive: boolean; now: number }) {
  const { c, s, reduceMotion } = useTheme();
  const [open, setOpen] = useState(group.status === "running" || group.status === "failed");
  const failed = group.status === "failed";
  return (
    <View>
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        accessibilityLabel={`Subtarefa ${group.name}, ${statusLabel[group.status]}`}
        onPress={() => {
          animateNextLayout(reduceMotion);
          setOpen((o) => !o);
        }}
        style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 8, minHeight: 44, paddingLeft: 24 + depth * 16, paddingRight: 12, opacity: pressed ? 0.75 : 1 })}
      >
        <Ionicons name={open ? "chevron-down" : "chevron-forward"} size={14} color={c.muted} />
        <StatusIcon status={group.status} size={16} />
        <Text numberOfLines={2} style={[s.text, { flex: 1, fontSize: 14 }, failed && { color: c.dangerText, fontWeight: "600" }]}>
          {group.name}
        </Text>
        <Text style={[s.meta, s.num]}>{stepDuration(group, now)}</Text>
      </Pressable>
      {open ? (
        group.groups?.length ? (
          group.groups.map((g, i) => <GroupItem key={i} client={client} runId={runId} group={g} depth={depth + 1} runActive={runActive} now={now} />)
        ) : (
          <View style={{ marginLeft: 24 + depth * 16 }}>
            <StepLog client={client} runId={runId} step={group} runActive={runActive} />
          </View>
        )
      ) : null}
    </View>
  );
}

function FullLogToggle({ label, children }: { label: string; children: React.ReactNode }) {
  const { c, s, reduceMotion } = useTheme();
  const [open, setOpen] = useState(false);
  return (
    <View>
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => {
          animateNextLayout(reduceMotion);
          setOpen((o) => !o);
        }}
        style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 8, minHeight: 44, paddingLeft: 24, opacity: pressed ? 0.75 : 1 })}
      >
        <Ionicons name={open ? "chevron-down" : "chevron-forward"} size={14} color={c.muted} />
        <Text style={s.label}>{label}</Text>
      </Pressable>
      {open ? children : null}
    </View>
  );
}

function StepLog({ client, runId, step, runActive }: { client: EsteiraClient; runId: string; step: LogRange; runActive: boolean }) {
  const { c, s } = useTheme();
  const [text, setText] = useState("");
  const [truncated, setTruncated] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [copied, setCopied] = useState(false);
  const tailing = step.status === "running" && runActive;

  useEffect(() => {
    let stop = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const keepTail = (t: string) => (t.length > MAX_LOG ? t.slice(t.length - MAX_LOG) : t);
    const start = step.offset + Math.max(0, step.length - MAX_LOG);
    setTruncated(step.length > MAX_LOG);
    setError("");
    if (step.status === "pending") {
      setText("");
      setLoading(false);
      return;
    }
    if (tailing) {
      // Live tail: read from the step start (or recent window) and follow the offset.
      let next = start;
      let acc = "";
      const loop = async () => {
        try {
          const chunk = await client.log(runId, next);
          if (stop) return;
          next = chunk.nextOffset;
          if (chunk.text) {
            acc = keepTail(acc + chunk.text);
            setText(acc);
          }
          setLoading(false);
          if (isActive(chunk.status)) timer = setTimeout(loop, TAIL_MS);
        } catch (e) {
          if (stop) return;
          setError(errorMessage(e));
          setLoading(false);
          timer = setTimeout(loop, TAIL_MS * 2);
        }
      };
      void loop();
    } else {
      setLoading(true);
      const limit = step.offset + step.length - start;
      if (limit <= 0) {
        setText("");
        setLoading(false);
      } else {
        client
          .log(runId, start, limit)
          .then((chunk) => {
            if (!stop) setText(chunk.text);
          })
          .catch((e) => {
            if (!stop) setError(errorMessage(e));
          })
          .finally(() => {
            if (!stop) setLoading(false);
          });
      }
    }
    return () => {
      stop = true;
      if (timer) clearTimeout(timer);
    };
    // Finished steps reload only when their byte range changes; running ones tail.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, runId, step.offset, tailing, tailing ? 0 : step.length, step.status === "pending"]);

  const shown = cleanLog(text).replace(/\s+$/, "");
  return (
    <View style={{ backgroundColor: c.surface, borderTopColor: c.border, borderTopWidth: 1, padding: 12, gap: 8 }}>
      {truncated ? <Text style={s.meta}>Mostrando o final do log (últimos 64 KB).</Text> : null}
      {error ? <Text style={s.errorText}>{error}</Text> : null}
      {loading && !shown ? (
        <ActivityIndicator color={c.accent} />
      ) : step.status === "pending" ? (
        <Text style={s.meta}>Etapa ainda não começou.</Text>
      ) : shown ? (
        <ScrollView horizontal={false} nestedScrollEnabled style={{ maxHeight: 420 }}>
          <Text selectable style={[s.mono, { color: c.text, fontSize: 11.5, lineHeight: 16 }]}>
            {shown}
          </Text>
        </ScrollView>
      ) : (
        <Text style={s.meta}>Sem saída.</Text>
      )}
      {tailing ? (
        <View style={s.rowNoWrap}>
          <ActivityIndicator size="small" color={c.warning} />
          <Text style={s.meta}>Acompanhando ao vivo…</Text>
        </View>
      ) : null}
      {shown ? (
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Copiar log da etapa"
          onPress={async () => {
            await Clipboard.setStringAsync(shown);
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          }}
          style={{ flexDirection: "row", alignItems: "center", gap: 6, minHeight: 44, alignSelf: "flex-start" }}
        >
          <Ionicons name={copied ? "checkmark" : "copy-outline"} size={16} color={copied ? c.success : c.muted} />
          <Text style={s.label}>{copied ? "Copiado" : "Copiar log"}</Text>
        </Pressable>
      ) : null}
    </View>
  );
}

function ReportCard({ report }: { report: TestReport }) {
  const { c, s } = useTheme();
  const bad = report.failures + report.errors;
  const passed = Math.max(0, report.tests - bad - report.skipped);
  return (
    <Card style={bad ? { borderColor: c.danger } : undefined}>
      <View style={s.rowNoWrap}>
        <Ionicons name="flask-outline" size={20} color={bad ? c.danger : c.success} />
        <Text style={[s.sectionTitle, { flex: 1 }]}>Testes</Text>
        <Text style={[s.meta, s.num]}>{duration(report.timeMs)}</Text>
      </View>
      <View style={{ flexDirection: "row", gap: 8 }}>
        <Metric label="Passaram" value={passed} color={c.success} />
        <Metric label="Falharam" value={bad} color={bad ? c.danger : c.muted} />
        <Metric label="Pulados" value={report.skipped} color={c.muted} />
        <Metric label="Total" value={report.tests} color={c.text} />
      </View>
      {report.failed?.length ? (
        <View style={{ gap: 8 }}>
          {report.failed.slice(0, 20).map((tc, i) => (
            <View key={`${tc.suite}-${tc.name}-${i}`} style={{ gap: 2 }}>
              <Text selectable style={[s.text, { color: c.dangerText, fontWeight: "600" }]}>
                {tc.name}
              </Text>
              <Text selectable style={s.meta}>
                {tc.suite}
              </Text>
              {tc.message ? (
                <Text selectable numberOfLines={6} style={[s.mono, { color: c.text }]}>
                  {tc.message}
                </Text>
              ) : null}
            </View>
          ))}
          {report.failed.length > 20 ? <Text style={s.meta}>+{report.failed.length - 20} falha(s) no relatório.</Text> : null}
        </View>
      ) : null}
    </Card>
  );
}

function Metric({ label, value, color }: { label: string; value: number; color: string }) {
  const { c, s } = useTheme();
  return (
    <View style={{ flex: 1, backgroundColor: c.surface, borderRadius: 10, padding: 8, alignItems: "center" }}>
      <Text style={[s.num, { color, fontSize: 18, fontWeight: "800" }]}>{value}</Text>
      <Text style={s.meta}>{label}</Text>
    </View>
  );
}
