import React, { createContext, useContext, useEffect, useMemo, useState } from "react";
import { AccessibilityInfo, LayoutAnimation, Platform, StyleSheet, useColorScheme } from "react-native";

export interface Palette {
  bg: string;
  elevated: string;
  surface: string;
  surfaceStrong: string;
  border: string;
  text: string;
  muted: string;
  subtle: string;
  accent: string;
  accentSoft: string;
  accentText: string;
  onAccent: string;
  success: string;
  successSoft: string;
  danger: string;
  dangerSoft: string;
  dangerText: string;
  warning: string;
  warningSoft: string;
  info: string;
  infoSoft: string;
  backdrop: string;
  shadow: string;
}

// Same palette approach as Enxame mobile; accent from the Esteira icon (belt teal, golden box).
const dark: Palette = {
  bg: "#070b0e",
  elevated: "#0f161a",
  surface: "#162026",
  surfaceStrong: "#1f2c33",
  border: "#24333a",
  text: "#eef2f6",
  muted: "#94a3b8",
  subtle: "#64748b",
  accent: "#19e6c4",
  accentSoft: "rgba(25, 230, 196, 0.14)",
  accentText: "#5ff5dc",
  onAccent: "#04201b",
  success: "#4ade80",
  successSoft: "rgba(74, 222, 128, 0.14)",
  danger: "#ef4444",
  dangerSoft: "rgba(239, 68, 68, 0.14)",
  dangerText: "#fca5a5",
  warning: "#fbbf24",
  warningSoft: "rgba(251, 191, 36, 0.14)",
  info: "#38bdf8",
  infoSoft: "rgba(56, 189, 248, 0.14)",
  backdrop: "rgba(0, 0, 0, 0.66)",
  shadow: "rgba(0, 0, 0, 0.45)",
};

const light: Palette = {
  bg: "#f6f7f9",
  elevated: "#ffffff",
  surface: "#f1f5f9",
  surfaceStrong: "#e2e8f0",
  border: "#dce3ec",
  text: "#0f172a",
  muted: "#475569",
  subtle: "#64748b",
  accent: "#0d9488",
  accentSoft: "rgba(13, 148, 136, 0.12)",
  accentText: "#0f766e",
  onAccent: "#ffffff",
  success: "#16a34a",
  successSoft: "rgba(22, 163, 74, 0.12)",
  danger: "#dc2626",
  dangerSoft: "rgba(220, 38, 38, 0.1)",
  dangerText: "#b91c1c",
  warning: "#b45309",
  warningSoft: "rgba(217, 119, 6, 0.12)",
  info: "#0284c7",
  infoSoft: "rgba(2, 132, 199, 0.1)",
  backdrop: "rgba(15, 23, 42, 0.45)",
  shadow: "rgba(15, 23, 42, 0.18)",
};

function createStyles(c: Palette) {
  return StyleSheet.create({
    screen: { flex: 1, backgroundColor: c.bg },
    center: { flex: 1, backgroundColor: c.bg, alignItems: "center", justifyContent: "center", gap: 12 },
    brand: { color: c.text, fontSize: 21, fontWeight: "700" },
    subBrand: { color: c.muted, fontSize: 12.5, marginTop: 2 },
    title: { color: c.text, fontSize: 23, fontWeight: "700", flexShrink: 1 },
    sectionTitle: { color: c.text, fontSize: 15, fontWeight: "700" },
    cardTitle: { color: c.text, fontSize: 15, fontWeight: "600", flexShrink: 1, lineHeight: 20 },
    text: { color: c.text, fontSize: 14, lineHeight: 20 },
    muted: { color: c.muted, fontSize: 13, lineHeight: 19 },
    meta: { color: c.muted, fontSize: 12.5, lineHeight: 17 },
    label: { color: c.muted, fontSize: 12.5, fontWeight: "600" },
    mono: { color: c.accentText, fontSize: 12, fontFamily: Platform.select({ ios: "Menlo", default: "monospace" }), lineHeight: 17 },
    num: { fontVariant: ["tabular-nums"] },
    errorText: { color: c.dangerText, fontSize: 13, lineHeight: 19 },
    card: {
      backgroundColor: c.elevated,
      borderColor: c.border,
      borderWidth: 1,
      borderRadius: 16,
      borderCurve: "continuous",
      padding: 14,
      gap: 10,
    },
    row: { flexDirection: "row", alignItems: "center", gap: 8, flexWrap: "wrap" },
    rowNoWrap: { flexDirection: "row", alignItems: "center", gap: 8 },
    rowBetween: { flexDirection: "row", alignItems: "center", justifyContent: "space-between", gap: 8 },
    divider: { height: StyleSheet.hairlineWidth, backgroundColor: c.border },
    primaryBtn: {
      backgroundColor: c.accent,
      paddingHorizontal: 16,
      minHeight: 48,
      borderRadius: 12,
      borderCurve: "continuous",
      alignItems: "center",
      justifyContent: "center",
      flexDirection: "row",
      gap: 8,
    },
    primaryBtnText: { color: c.onAccent, fontWeight: "700", fontSize: 14.5 },
    secondaryBtn: {
      backgroundColor: c.surface,
      borderColor: c.border,
      borderWidth: 1,
      paddingHorizontal: 14,
      minHeight: 48,
      borderRadius: 12,
      borderCurve: "continuous",
      alignItems: "center",
      justifyContent: "center",
      flexDirection: "row",
      gap: 6,
    },
    secondaryBtnText: { color: c.text, fontSize: 13.5, fontWeight: "600" },
    dangerBtnText: { color: c.dangerText, fontSize: 13.5, fontWeight: "600" },
    iconBtn: {
      width: 48,
      height: 48,
      borderRadius: 14,
      alignItems: "center",
      justifyContent: "center",
    },
    input: {
      backgroundColor: c.surface,
      borderColor: c.border,
      borderWidth: 1,
      borderRadius: 12,
      borderCurve: "continuous",
      paddingHorizontal: 12,
      paddingVertical: 12,
      minHeight: 48,
      color: c.text,
      fontSize: 14.5,
    },
    chip: {
      backgroundColor: c.surface,
      borderColor: c.border,
      borderWidth: 1,
      paddingHorizontal: 14,
      minHeight: 44,
      justifyContent: "center",
      alignItems: "center",
      flexDirection: "row",
      gap: 6,
      borderRadius: 999,
    },
    chipActive: { backgroundColor: c.accentSoft, borderColor: c.accent },
    chipText: { color: c.muted, fontSize: 13 },
    chipTextActive: { color: c.accentText, fontWeight: "700" },
    chipWrap: { flexDirection: "row", flexWrap: "wrap", gap: 8 },
    pill: {
      paddingHorizontal: 8,
      paddingVertical: 3,
      borderRadius: 8,
      alignSelf: "flex-start",
      flexDirection: "row",
      alignItems: "center",
      gap: 4,
    },
    pillText: { fontSize: 11.5, fontWeight: "700" },
    banner: {
      flexDirection: "row",
      alignItems: "center",
      gap: 10,
      borderRadius: 14,
      borderCurve: "continuous",
      paddingHorizontal: 14,
      paddingVertical: 10,
      minHeight: 48,
    },
    progressTrack: { height: 6, backgroundColor: c.surfaceStrong, borderRadius: 999, overflow: "hidden" },
    sheetBackdrop: { flex: 1, backgroundColor: c.backdrop, justifyContent: "flex-end" },
    sheetCard: {
      backgroundColor: c.elevated,
      borderTopLeftRadius: 22,
      borderTopRightRadius: 22,
      borderCurve: "continuous",
      borderColor: c.border,
      borderWidth: 1,
      borderBottomWidth: 0,
      paddingHorizontal: 18,
      paddingTop: 8,
    },
    sheetGrabber: {
      alignSelf: "center",
      width: 40,
      height: 5,
      borderRadius: 999,
      backgroundColor: c.surfaceStrong,
      marginBottom: 8,
    },
  });
}

export type AppStyles = ReturnType<typeof createStyles>;

interface ThemeValue {
  c: Palette;
  s: AppStyles;
  dark: boolean;
  reduceMotion: boolean;
}

const ThemeContext = createContext<ThemeValue | null>(null);

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const scheme = useColorScheme();
  const [reduceMotion, setReduceMotion] = useState(false);

  useEffect(() => {
    let mounted = true;
    AccessibilityInfo.isReduceMotionEnabled()
      .then((value) => { if (mounted) setReduceMotion(value); })
      .catch(() => {});
    const sub = AccessibilityInfo.addEventListener("reduceMotionChanged", setReduceMotion);
    return () => {
      mounted = false;
      sub.remove();
    };
  }, []);

  const value = useMemo<ThemeValue>(() => {
    const isDark = scheme !== "light";
    const c = isDark ? dark : light;
    return { c, s: createStyles(c), dark: isDark, reduceMotion };
  }, [scheme, reduceMotion]);

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeValue {
  const value = useContext(ThemeContext);
  if (!value) throw new Error("useTheme fora do ThemeProvider");
  return value;
}

/** Animates the next layout change unless the user asked the system to reduce motion. */
export function animateNextLayout(reduceMotion: boolean) {
  if (reduceMotion) return;
  LayoutAnimation.configureNext({
    duration: 180,
    create: { type: "easeInEaseOut", property: "opacity" },
    update: { type: "easeInEaseOut" },
    delete: { type: "easeInEaseOut", property: "opacity" },
  });
}
