import "react-native-url-polyfill/auto";
import React, { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Alert, BackHandler, View } from "react-native";
import { StatusBar } from "expo-status-bar";
import { SafeAreaProvider, useSafeAreaInsets } from "react-native-safe-area-context";
import * as Linking from "expo-linking";
import type { PipelineSummary, RunView } from "../shared/api";
import { PairingFlow } from "./src/components/pairing-flow";
import { DOCK_HEIGHT, TabBar, Toast, type Tab, type ToastMessage } from "./src/components/ui";
import { InsightsScreen } from "./src/screens/insights";
import { JobScreen } from "./src/screens/job";
import { PipelineScreen } from "./src/screens/pipeline";
import { RunnersScreen } from "./src/screens/runners";
import { RunsScreen } from "./src/screens/runs";
import { SettingsScreen } from "./src/screens/settings";
import { loadSession, saveSession, SessionProvider, type Session } from "./src/session";
import { ThemeProvider, useTheme } from "./src/theme";

type Route =
  | { name: "pipeline"; id: string; initial?: PipelineSummary }
  | { name: "job"; runId: string; initial?: RunView };

function isPairLink(url: string | null): url is string {
  return !!url && /^esteira:\/\/pair\?/i.test(url);
}

export default function App() {
  return (
    <SafeAreaProvider>
      <ThemeProvider>
        <EsteiraApp />
      </ThemeProvider>
    </SafeAreaProvider>
  );
}

function EsteiraApp() {
  const { c, s, dark } = useTheme();
  const [booting, setBooting] = useState(true);
  const [session, setSession] = useState<Session | null>(null);
  const [reason, setReason] = useState("");
  const [pairUri, setPairUri] = useState("");
  const sessionRef = useRef<Session | null>(null);
  sessionRef.current = session;

  useEffect(() => {
    loadSession().then((saved) => {
      setSession(saved);
      setBooting(false);
    });
  }, []);

  // esteira://pair?... opens the pairing flow prefilled (cold start or while running).
  useEffect(() => {
    const handle = (url: string | null) => {
      if (!isPairLink(url)) return;
      if (sessionRef.current) {
        Alert.alert("Parear com outro servidor?", "Este aparelho já está pareado. Desparear e usar o novo link?", [
          { text: "Manter", style: "cancel" },
          {
            text: "Usar novo link",
            style: "destructive",
            onPress: () => {
              void saveSession(null);
              setSession(null);
              setReason("");
              setPairUri(url);
            },
          },
        ]);
        return;
      }
      setPairUri(url);
    };
    Linking.getInitialURL().then(handle).catch(() => undefined);
    const sub = Linking.addEventListener("url", (e) => handle(e.url));
    return () => sub.remove();
  }, []);

  const onConnected = useCallback(async (next: Session) => {
    await saveSession(next);
    setReason("");
    setPairUri("");
    setSession(next);
  }, []);

  const onSignOut = useCallback((why?: string) => {
    void saveSession(null);
    setReason(why ?? "");
    setSession(null);
  }, []);

  if (booting) {
    return (
      <View style={s.center}>
        <StatusBar style={dark ? "light" : "dark"} />
        <ActivityIndicator color={c.accent} />
      </View>
    );
  }
  if (!session) {
    return <PairingFlow initialUri={pairUri} reason={reason} onConnected={onConnected} />;
  }
  return (
    <SessionProvider key={session.baseUrl + session.token} session={session} onSignOut={onSignOut}>
      <Main />
    </SessionProvider>
  );
}

function Main() {
  const { s, dark } = useTheme();
  const insets = useSafeAreaInsets();
  const [tab, setTab] = useState<Tab>("runs");
  const [stack, setStack] = useState<Route[]>([]);
  const [active, setActive] = useState(0);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);

  const notify = useCallback((text: string, tone: ToastMessage["tone"] = "info") => {
    setToast({ id: ++toastId.current, text, tone });
  }, []);
  const hideToast = useCallback((id: number) => setToast((t) => (t?.id === id ? null : t)), []);
  const push = useCallback((r: Route) => setStack((st) => [...st, r]), []);
  const pop = useCallback(() => setStack((st) => st.slice(0, -1)), []);
  const replace = useCallback((r: Route) => setStack((st) => [...st.slice(0, -1), r]), []);

  useEffect(() => {
    const sub = BackHandler.addEventListener("hardwareBackPress", () => {
      if (stack.length) {
        pop();
        return true;
      }
      if (tab !== "runs") {
        setTab("runs");
        return true;
      }
      return false;
    });
    return () => sub.remove();
  }, [stack.length, tab, pop]);

  const top = stack[stack.length - 1];

  return (
    <View style={s.screen}>
      <StatusBar style={dark ? "light" : "dark"} />
      {/* Tabs stay mounted under pushed screens so lists keep their scroll and data. */}
      <View style={{ flex: 1, display: top ? "none" : "flex" }}>
        <View style={{ flex: 1 }}>
          {tab === "runs" ? (
            <RunsScreen onOpen={(p) => push({ name: "pipeline", id: p.id, initial: p })} onActiveCount={setActive} />
          ) : tab === "runners" ? (
            <RunnersScreen />
          ) : tab === "insights" ? (
            <InsightsScreen />
          ) : (
            <SettingsScreen
              notify={notify}
              onDispatched={(id) => {
                setTab("runs");
                push({ name: "pipeline", id });
              }}
            />
          )}
        </View>
        <TabBar active={tab} onSelect={setTab} badge={active} />
      </View>
      {top?.name === "pipeline" ? (
        <PipelineScreen
          key={top.id}
          id={top.id}
          initial={top.initial}
          onBack={pop}
          onOpenRun={(run) => push({ name: "job", runId: run.id, initial: run })}
          onOpenPipeline={(next) => replace({ name: "pipeline", id: next })}
          notify={notify}
        />
      ) : top?.name === "job" ? (
        <JobScreen key={top.runId} runId={top.runId} initial={top.initial} onBack={pop} onOpenRun={(id) => push({ name: "job", runId: id })} notify={notify} />
      ) : null}
      <Toast message={toast} bottom={(top ? 16 : DOCK_HEIGHT + 12) + insets.bottom} onHide={hideToast} />
    </View>
  );
}
