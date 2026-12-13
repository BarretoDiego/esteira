import { useCallback, useEffect, useRef, useState } from "react";

export interface Poll<T> {
  data: T | undefined;
  error: Error | undefined;
  loading: boolean;
  reload: () => void;
}

/**
 * Loads `fn` and reloads it on an interval. `interval` may depend on the last data
 * (fast while something is active). Paused while the tab is hidden.
 */
export function usePoll<T>(fn: () => Promise<T>, deps: unknown[], interval: number | ((d: T | undefined) => number) = 0): Poll<T> {
  const key = JSON.stringify(deps);
  const [state, setState] = useState<{ key: string; data?: T; error?: Error; loaded: boolean }>({ key, loaded: false });
  const [nonce, setNonce] = useState(0);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const intRef = useRef(interval);
  intRef.current = interval;

  useEffect(() => {
    let alive = true;
    let timer: number | undefined;
    let last: T | undefined;
    const schedule = (ms: number) => {
      if (alive && ms > 0) timer = window.setTimeout(tick, ms);
    };
    const tick = async () => {
      if (document.visibilityState === "hidden") {
        schedule(2000);
        return;
      }
      try {
        const d = await fnRef.current();
        if (!alive) return;
        last = d;
        setState({ key, data: d, loaded: true });
      } catch (e) {
        if (!alive) return;
        const err = e instanceof Error ? e : new Error(String(e));
        setState((s) => ({ key, data: s.key === key ? s.data : undefined, error: err, loaded: true }));
      }
      const i = intRef.current;
      schedule(typeof i === "function" ? i(last) : i);
    };
    void tick();
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, nonce]);

  const reload = useCallback(() => setNonce((n) => n + 1), []);
  const same = state.key === key;
  return { data: same ? state.data : undefined, error: same ? state.error : undefined, loading: !same || !state.loaded, reload };
}

/** Re-renders every `ms` so relative times ("há 3 min") stay fresh. */
export function useTick(ms = 30000): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), ms);
    return () => window.clearInterval(t);
  }, [ms]);
  return now;
}

export function useMedia(query: string): boolean {
  const [m, setM] = useState(() => window.matchMedia(query).matches);
  useEffect(() => {
    const mq = window.matchMedia(query);
    const on = () => setM(mq.matches);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, [query]);
  return m;
}
