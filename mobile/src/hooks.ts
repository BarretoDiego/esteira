import { useCallback, useEffect, useRef, useState } from "react";
import { AppState } from "react-native";
import { ApiError } from "../../shared/api";
import { errorMessage } from "./session";

export interface Poll<T> {
  data: T | undefined;
  error: string;
  loading: boolean;
  refreshing: boolean;
  refresh: () => Promise<void>;
}

/**
 * Loads data and keeps polling while the app is in the foreground. `interval` decides the
 * next delay from the latest data (null = stop until the next refresh or foreground).
 * Responses that arrive after the inputs (deps) changed are discarded.
 */
export function usePoll<T>(
  load: () => Promise<T>,
  interval: (data: T | undefined) => number | null,
  deps: unknown[],
): Poll<T> {
  const [data, setData] = useState<T | undefined>(undefined);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const loadRef = useRef(load);
  loadRef.current = load;
  const intervalRef = useRef(interval);
  intervalRef.current = interval;
  const dataRef = useRef<T | undefined>(undefined);
  const gen = useRef(0);

  const tick = useCallback(async () => {
    const mine = gen.current;
    try {
      const d = await loadRef.current();
      if (mine !== gen.current) return;
      dataRef.current = d;
      setData(d);
      setError("");
    } catch (e) {
      if (mine !== gen.current) return;
      if (e instanceof ApiError && e.status === 401) return; // session layer handles it
      setError(errorMessage(e));
    } finally {
      if (mine === gen.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const mine = ++gen.current;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let active = AppState.currentState !== "background";
    setLoading(true);
    const loop = async () => {
      if (mine !== gen.current) return;
      if (active) await tick();
      if (mine !== gen.current) return;
      const ms = intervalRef.current(dataRef.current);
      if (ms != null && active) timer = setTimeout(loop, ms);
    };
    void loop();
    const sub = AppState.addEventListener("change", (state) => {
      const was = active;
      active = state === "active";
      if (active && !was) {
        if (timer) clearTimeout(timer);
        void loop();
      }
    });
    return () => {
      gen.current++;
      if (timer) clearTimeout(timer);
      sub.remove();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  const refresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await tick();
    } finally {
      setRefreshing(false);
    }
  }, [tick]);

  return { data, error, loading, refreshing, refresh };
}

/** Re-renders every `ms` so relative times ("há 3 min") stay fresh. */
export function useNow(ms = 30_000): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [ms]);
  return now;
}
