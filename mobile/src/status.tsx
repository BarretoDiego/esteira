import React from "react";
import { ActivityIndicator, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { RunStatus, StepStatus } from "../../shared/api";
import { statusLabel } from "../../shared/format";
import { useTheme, type Palette } from "./theme";

type AnyStatus = RunStatus | StepStatus;
type IconName = React.ComponentProps<typeof Ionicons>["name"];

/** One color + icon per status, used everywhere (list, pipeline, job, steps, insights). */
export function statusTone(status: AnyStatus, c: Palette): { color: string; soft: string; icon: IconName } {
  switch (status) {
    case "success":
      return { color: c.success, soft: c.successSoft, icon: "checkmark-circle" };
    case "failed":
      return { color: c.danger, soft: c.dangerSoft, icon: "close-circle" };
    case "running":
      return { color: c.warning, soft: c.warningSoft, icon: "sync-circle" };
    case "queued":
    case "pending":
      return { color: c.muted, soft: c.surface, icon: "time-outline" };
    case "canceled":
      return { color: c.subtle, soft: c.surface, icon: "stop-circle-outline" };
    case "skipped":
    default:
      return { color: c.subtle, soft: c.surface, icon: "remove-circle-outline" };
  }
}

export function StatusIcon({ status, size = 22 }: { status: AnyStatus; size?: number }) {
  const { c } = useTheme();
  const t = statusTone(status, c);
  if (status === "running") {
    return (
      <View
        accessible
        accessibilityLabel={statusLabel[status]}
        style={{ width: size, height: size, alignItems: "center", justifyContent: "center" }}
      >
        <ActivityIndicator size="small" color={t.color} />
      </View>
    );
  }
  return <Ionicons accessibilityLabel={statusLabel[status]} name={t.icon} size={size} color={t.color} />;
}

export function StatusPill({ status }: { status: AnyStatus }) {
  const { c, s } = useTheme();
  const t = statusTone(status, c);
  return (
    <View style={[s.pill, { backgroundColor: t.soft }]}>
      <Ionicons name={t.icon} size={13} color={t.color} />
      <Text style={[s.pillText, { color: t.color }]}>{statusLabel[status]}</Text>
    </View>
  );
}

/** Highlights a run Esteira did not rebuild because that git tree was already built. */
export function ReusedBadge({ label = "Reaproveitado" }: { label?: string }) {
  const { c, s } = useTheme();
  return (
    <View
      accessible
      accessibilityLabel={label}
      style={[s.pill, { backgroundColor: c.infoSoft }]}
    >
      <Ionicons name="repeat" size={13} color={c.info} />
      <Text style={[s.pillText, { color: c.info }]}>{label}</Text>
    </View>
  );
}
