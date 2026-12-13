import React, { useEffect, useRef, useState } from "react";
import { Animated, Pressable, Text, View, type StyleProp, type ViewStyle } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { Ionicons } from "@expo/vector-icons";
import { useTheme } from "../theme";

type IconName = React.ComponentProps<typeof Ionicons>["name"];

export function ScreenHeader({
  title,
  subtitle,
  onBack,
  right,
}: {
  title: string;
  subtitle?: string;
  onBack?: () => void;
  right?: React.ReactNode;
}) {
  const { c, s } = useTheme();
  const insets = useSafeAreaInsets();
  return (
    <View
      style={{
        paddingTop: insets.top + 6,
        paddingHorizontal: onBack ? 6 : 18,
        paddingBottom: 8,
        flexDirection: "row",
        alignItems: "center",
        gap: 4,
        backgroundColor: c.bg,
        borderBottomColor: c.border,
        borderBottomWidth: onBack ? 1 : 0,
      }}
    >
      {onBack ? (
        <Pressable accessibilityRole="button" accessibilityLabel="Voltar" onPress={onBack} style={s.iconBtn}>
          <Ionicons name="arrow-back" size={22} color={c.text} />
        </Pressable>
      ) : null}
      <View style={{ flex: 1, minHeight: 48, justifyContent: "center" }}>
        <Text accessibilityRole="header" numberOfLines={1} style={onBack ? [s.brand, { fontSize: 18 }] : [s.title, { fontSize: 26 }]}>
          {title}
        </Text>
        {subtitle ? (
          <Text numberOfLines={1} style={s.subBrand}>
            {subtitle}
          </Text>
        ) : null}
      </View>
      {right}
    </View>
  );
}

export function Card({ children, style }: { children: React.ReactNode; style?: StyleProp<ViewStyle> }) {
  const { s } = useTheme();
  return <View style={[s.card, style]}>{children}</View>;
}

export function SectionTitle({ children, right }: { children: React.ReactNode; right?: React.ReactNode }) {
  const { s } = useTheme();
  return (
    <View style={[s.rowBetween, { marginTop: 10, marginBottom: 2, minHeight: 28 }]}>
      <Text accessibilityRole="header" style={[s.label, { textTransform: "uppercase", letterSpacing: 0.6 }]}>
        {children}
      </Text>
      {right}
    </View>
  );
}

export function Chip({
  label,
  active,
  onPress,
  icon,
}: {
  label: string;
  active?: boolean;
  onPress: () => void;
  icon?: IconName;
}) {
  const { c, s } = useTheme();
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityState={{ selected: !!active }}
      onPress={onPress}
      style={[s.chip, active && s.chipActive]}
    >
      {icon ? <Ionicons name={icon} size={15} color={active ? c.accentText : c.muted} /> : null}
      <Text style={[s.chipText, active && s.chipTextActive]}>{label}</Text>
    </Pressable>
  );
}

export function Segmented<T extends string | number>({
  options,
  value,
  onChange,
  label,
}: {
  options: { value: T; label: string }[];
  value: T;
  onChange: (v: T) => void;
  label: string;
}) {
  const { c } = useTheme();
  return (
    <View
      accessibilityRole="tablist"
      accessibilityLabel={label}
      style={{ flexDirection: "row", backgroundColor: c.surface, borderRadius: 12, padding: 3, borderColor: c.border, borderWidth: 1 }}
    >
      {options.map((o) => {
        const selected = o.value === value;
        return (
          <Pressable
            key={String(o.value)}
            accessibilityRole="tab"
            accessibilityState={{ selected }}
            onPress={() => onChange(o.value)}
            style={{
              flex: 1,
              minHeight: 40,
              borderRadius: 9,
              alignItems: "center",
              justifyContent: "center",
              backgroundColor: selected ? c.elevated : "transparent",
            }}
          >
            <Text style={{ color: selected ? c.text : c.muted, fontWeight: selected ? "700" : "600", fontSize: 13.5 }}>
              {o.label}
            </Text>
          </Pressable>
        );
      })}
    </View>
  );
}

export function Banner({ text, tone = "danger", onRetry }: { text: string; tone?: "danger" | "info"; onRetry?: () => void }) {
  const { c, s } = useTheme();
  const bg = tone === "danger" ? c.dangerSoft : c.infoSoft;
  const fg = tone === "danger" ? c.dangerText : c.info;
  return (
    <View accessibilityLiveRegion="polite" style={[s.banner, { backgroundColor: bg }]}>
      <Ionicons name={tone === "danger" ? "alert-circle" : "information-circle"} size={20} color={fg} />
      <Text style={{ color: fg, flex: 1, fontSize: 13, lineHeight: 18 }}>{text}</Text>
      {onRetry ? (
        <Pressable accessibilityRole="button" onPress={onRetry} style={{ minHeight: 44, justifyContent: "center", paddingHorizontal: 6 }}>
          <Text style={{ color: fg, fontWeight: "700" }}>Tentar de novo</Text>
        </Pressable>
      ) : null}
    </View>
  );
}

export function EmptyState({ icon, title, text }: { icon: IconName; title: string; text?: string }) {
  const { c, s } = useTheme();
  return (
    <View style={{ alignItems: "center", paddingVertical: 48, paddingHorizontal: 24, gap: 10 }}>
      <View style={{ width: 64, height: 64, borderRadius: 20, backgroundColor: c.accentSoft, alignItems: "center", justifyContent: "center" }}>
        <Ionicons name={icon} size={30} color={c.accent} />
      </View>
      <Text style={[s.sectionTitle, { textAlign: "center" }]}>{title}</Text>
      {text ? <Text style={[s.muted, { textAlign: "center" }]}>{text}</Text> : null}
    </View>
  );
}

export function Button({
  label,
  icon,
  onPress,
  variant = "secondary",
  disabled,
  busy,
  accessibilityHint,
  style,
}: {
  label: string;
  icon?: IconName;
  onPress: () => void;
  variant?: "primary" | "secondary" | "danger";
  disabled?: boolean;
  busy?: boolean;
  accessibilityHint?: string;
  style?: StyleProp<ViewStyle>;
}) {
  const { c, s } = useTheme();
  const base = variant === "primary" ? s.primaryBtn : s.secondaryBtn;
  const fg = variant === "primary" ? c.onAccent : variant === "danger" ? c.dangerText : c.text;
  const textStyle = variant === "primary" ? s.primaryBtnText : variant === "danger" ? s.dangerBtnText : s.secondaryBtnText;
  const off = disabled || busy;
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityHint={accessibilityHint}
      accessibilityState={{ disabled: !!off, busy: !!busy }}
      disabled={off}
      onPress={onPress}
      style={({ pressed }) => [
        base,
        variant === "danger" && { backgroundColor: c.dangerSoft, borderColor: "transparent" },
        { opacity: off ? 0.55 : pressed ? 0.8 : 1 },
        style,
      ]}
    >
      {icon ? <Ionicons name={icon} size={18} color={fg} /> : null}
      <Text style={textStyle}>{busy ? "Aguarde…" : label}</Text>
    </Pressable>
  );
}

/** Label/value line used in detail cards. */
export function InfoRow({ label, value, mono }: { label: string; value: React.ReactNode; mono?: boolean }) {
  const { s } = useTheme();
  return (
    <View style={{ flexDirection: "row", gap: 12, alignItems: "flex-start" }}>
      <Text style={[s.meta, { width: 104 }]}>{label}</Text>
      {typeof value === "string" ? (
        <Text selectable style={[mono ? s.mono : s.text, { flex: 1 }]}>
          {value}
        </Text>
      ) : (
        <View style={{ flex: 1 }}>{value}</View>
      )}
    </View>
  );
}

export interface ToastMessage {
  id: number;
  text: string;
  tone: "info" | "error" | "success";
}

export function Toast({ message, bottom, onHide }: { message: ToastMessage | null; bottom: number; onHide: (id: number) => void }) {
  const { c } = useTheme();
  const opacity = useRef(new Animated.Value(0)).current;
  const [shown, setShown] = useState<ToastMessage | null>(null);
  useEffect(() => {
    if (!message) return;
    setShown(message);
    opacity.setValue(0);
    Animated.timing(opacity, { toValue: 1, duration: 160, useNativeDriver: true }).start();
    const t = setTimeout(() => {
      Animated.timing(opacity, { toValue: 0, duration: 160, useNativeDriver: true }).start(() => onHide(message.id));
    }, 3500);
    return () => clearTimeout(t);
  }, [message, opacity, onHide]);
  if (!message || !shown) return null;
  const icon: IconName = shown.tone === "error" ? "alert-circle" : shown.tone === "success" ? "checkmark-circle" : "information-circle";
  const fg = shown.tone === "error" ? c.dangerText : shown.tone === "success" ? c.success : c.info;
  return (
    <Animated.View
      accessibilityLiveRegion="polite"
      pointerEvents="none"
      style={{
        position: "absolute",
        left: 16,
        right: 16,
        bottom,
        opacity,
        flexDirection: "row",
        alignItems: "center",
        gap: 10,
        backgroundColor: c.surfaceStrong,
        borderColor: c.border,
        borderWidth: 1,
        borderRadius: 14,
        paddingHorizontal: 14,
        paddingVertical: 12,
        boxShadow: `0 8px 20px ${c.shadow}`,
      }}
    >
      <Ionicons name={icon} size={20} color={fg} />
      <Text style={{ color: c.text, flex: 1, fontSize: 13.5 }}>{shown.text}</Text>
    </Animated.View>
  );
}

export type Tab = "runs" | "runners" | "insights" | "settings";

const TABS: { key: Tab; label: string; icon: IconName; activeIcon: IconName }[] = [
  { key: "runs", label: "Execuções", icon: "play-circle-outline", activeIcon: "play-circle" },
  { key: "runners", label: "Runners", icon: "hardware-chip-outline", activeIcon: "hardware-chip" },
  { key: "insights", label: "Insights", icon: "bar-chart-outline", activeIcon: "bar-chart" },
  { key: "settings", label: "Ajustes", icon: "settings-outline", activeIcon: "settings" },
];

export const DOCK_HEIGHT = 64;

export function TabBar({ active, onSelect, badge }: { active: Tab; onSelect: (t: Tab) => void; badge?: number }) {
  const { c } = useTheme();
  const insets = useSafeAreaInsets();
  return (
    <View
      accessibilityRole="tablist"
      style={{
        flexDirection: "row",
        backgroundColor: c.elevated,
        borderTopColor: c.border,
        borderTopWidth: 1,
        paddingBottom: insets.bottom,
        paddingHorizontal: 6,
      }}
    >
      {TABS.map((t) => {
        const selected = t.key === active;
        const b = t.key === "runs" ? badge : undefined;
        return (
          <Pressable
            key={t.key}
            accessibilityRole="tab"
            accessibilityLabel={b ? `${t.label}, ${b} em andamento` : t.label}
            accessibilityState={{ selected }}
            onPress={() => onSelect(t.key)}
            style={{ flex: 1, minHeight: DOCK_HEIGHT, alignItems: "center", justifyContent: "center", gap: 3 }}
          >
            <View
              style={{
                width: 56,
                height: 30,
                borderRadius: 999,
                alignItems: "center",
                justifyContent: "center",
                backgroundColor: selected ? c.accentSoft : "transparent",
              }}
            >
              <Ionicons name={selected ? t.activeIcon : t.icon} size={21} color={selected ? c.accent : c.muted} />
              {b ? (
                <View
                  style={{
                    position: "absolute",
                    top: -2,
                    right: 8,
                    minWidth: 17,
                    height: 17,
                    paddingHorizontal: 4,
                    borderRadius: 999,
                    alignItems: "center",
                    justifyContent: "center",
                    backgroundColor: c.warning,
                  }}
                >
                  <Text maxFontSizeMultiplier={1.2} style={{ fontSize: 10, fontWeight: "800", color: c.onAccent }}>
                    {b > 99 ? "99+" : b}
                  </Text>
                </View>
              ) : null}
            </View>
            <Text
              maxFontSizeMultiplier={1.3}
              numberOfLines={1}
              style={{ fontSize: 11.5, fontWeight: selected ? "700" : "600", color: selected ? c.text : c.muted }}
            >
              {t.label}
            </Text>
          </Pressable>
        );
      })}
    </View>
  );
}
