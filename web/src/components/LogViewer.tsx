import { useEffect, useMemo, useRef, useState } from "react";
import { cleanLog } from "../../../shared/format";
import { client } from "../lib/session";
import { ErrorBanner, Loading } from "./ui";

const CHUNK = 4 << 20; // server caps one read at 4 MiB
const MAX_BYTES = 16 << 20; // beyond this the viewer shows the head and says so

/**
 * Shows the log bytes [offset, offset+length) of a run. With `live`, it tails from
 * `offset` instead, polling the next offset until the caller turns `live` off (then
 * it reloads the exact final range so the next step's lines never leak in).
 */
export function LogViewer({ runId, offset = 0, length, live, toEnd, emptyText = "Sem saída." }: { runId: string; offset?: number; length?: number; live: boolean; toEnd?: boolean; emptyText?: string }) {
  const [text, setText] = useState<string>();
  const [error, setError] = useState<Error>();
  const [truncated, setTruncated] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const mode = live ? "tail" : `fixed:${length ?? -1}`;

  useEffect(() => {
    let alive = true;
    let timer: number | undefined;
    setError(undefined);
    setTruncated(false);
    if (live) {
      let next = offset;
      let acc = "";
      const tail = async () => {
        try {
          const c = await client.log(runId, next, CHUNK);
          if (!alive) return;
          if (c.text) {
            acc += c.text;
            next = c.nextOffset;
          }
          setText(acc);
        } catch (e) {
          if (alive) setError(e as Error);
        }
        if (alive) timer = window.setTimeout(tail, 1500);
      };
      void tail();
    } else {
      const end = length !== undefined && length >= 0 ? offset + length : Infinity;
      (async () => {
        let pos = offset;
        let acc = "";
        try {
          while (pos < end) {
            const want = Math.min(CHUNK, end - pos);
            const c = await client.log(runId, pos, want);
            if (!alive) return;
            if (!c.text || c.nextOffset <= pos) break;
            acc += c.text;
            pos = c.nextOffset;
            if (pos - offset >= MAX_BYTES) {
              setTruncated(pos < end);
              break;
            }
          }
          setText(acc);
        } catch (e) {
          if (alive) setError(e as Error);
        }
      })();
    }
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runId, offset, mode]);

  const lines = useMemo(() => {
    if (text === undefined) return [];
    const out = cleanLog(text)
      .split("\n")
      .map((l) => {
        // Progress bars redraw with \r: keep only the final state of the line.
        const i = l.lastIndexOf("\r", l.length - 2);
        return (i >= 0 ? l.slice(i + 1) : l).replace(/\r$/, "");
      });
    if (out.length && out[out.length - 1] === "") out.pop();
    return out;
  }, [text]);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    if (live ? stick.current : toEnd) el.scrollTop = el.scrollHeight;
    else if (!live) el.scrollTop = 0;
  }, [lines, live, toEnd]);

  if (error && text === undefined) return <ErrorBanner error={error} />;
  if (text === undefined) return <Loading label="Carregando log…" />;
  return (
    <div
      className="log"
      ref={box}
      onScroll={(e) => {
        const el = e.currentTarget;
        stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
      }}
    >
      {lines.length === 0 ? (
        <div className="log-empty">{live ? "Aguardando saída…" : emptyText}</div>
      ) : (
        <ol className="log-lines">
          {lines.map((l, i) => (
            <li key={i} className={lineClass(l)}>
              <span className="ln" aria-hidden="true">
                {i + 1}
              </span>
              <span className="lt">{l || " "}</span>
            </li>
          ))}
        </ol>
      )}
      {truncated && <div className="log-empty">Log muito grande: mostrando os primeiros 16 MiB. Use <code>esteira logs {runId}</code> para ver tudo.</div>}
      {live && <div className="log-live">ao vivo</div>}
    </div>
  );
}

function lineClass(l: string): string | undefined {
  if (/^(error|erro|fatal|panic|FAIL\b|--- FAIL)/i.test(l)) return "l-err";
  if (/^(warning|warn|aviso)\b/i.test(l)) return "l-warn";
  if (/^\+ /.test(l)) return "l-cmd";
  return undefined;
}
