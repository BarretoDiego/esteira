import { useEffect, useState } from "react";

export interface Route {
  path: string[];
  query: URLSearchParams;
}

function parse(): Route {
  const raw = window.location.hash.replace(/^#\/?/, "");
  const [p, q = ""] = raw.split("?");
  return { path: p.split("/").filter(Boolean).map(decodeURIComponent), query: new URLSearchParams(q) };
}

export function useRoute(): Route {
  const [route, setRoute] = useState(parse);
  useEffect(() => {
    const on = () => setRoute(parse());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return route;
}

export function href(path: string, query?: Record<string, string | undefined>): string {
  const q = query ? Object.entries(query).filter(([, v]) => v) : [];
  return "#/" + path.replace(/^\//, "") + (q.length ? "?" + new URLSearchParams(q as [string, string][]).toString() : "");
}

export function navigate(path: string, query?: Record<string, string | undefined>, replace = false): void {
  const h = href(path, query);
  if (replace) window.history.replaceState(null, "", h);
  else window.location.hash = h.slice(1);
  if (replace) window.dispatchEvent(new HashChangeEvent("hashchange"));
}
