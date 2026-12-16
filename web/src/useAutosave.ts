import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError, type Field, type Text } from "./api";

export type SaveState = "idle" | "dirty" | "saving" | "saved" | "retrying" | "failed";

const RETRY_MS = 3000;
// fetch keepalive allows about 64KB in flight; larger bodies are sent normally.
const KEEPALIVE_LIMIT = 60_000;

/**
 * Keeps one field in sync with the server.
 *
 * - Saves `delay` ms after the last keystroke, one request at a time: a change made while a save is
 *   in flight waits for it, so an older body can never land after a newer one.
 * - Network and server (5xx) failures retry every few seconds while the editor is open; a refused
 *   save (4xx: too long, logged out, deleted) stops and shows the error.
 * - Leaving the page or the editor sends the last change with keepalive, so closing the tab right
 *   after typing does not lose it.
 */
export function useAutosave(entryId: number, field: Field, initial: Text | undefined, delay = 800) {
  const [value, setValue] = useState(initial?.body ?? "");
  const [state, setState] = useState<SaveState>("idle");
  const [error, setError] = useState("");
  const [version, setVersion] = useState(initial?.version ?? 0);

  const pending = useRef<string | null>(null); // newest unsaved body
  const inFlight = useRef(false);
  const mounted = useRef(true);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const flushRef = useRef<(keepalive?: boolean) => void>(() => undefined);

  const schedule = (ms: number) => {
    clearTimeout(timer.current);
    if (mounted.current) timer.current = setTimeout(() => flushRef.current(), ms);
  };

  const flush = useCallback(
    async (keepalive = false) => {
      clearTimeout(timer.current);
      if (inFlight.current || pending.current === null) return; // the running save picks it up
      const body = pending.current;
      pending.current = null;
      inFlight.current = true;
      if (mounted.current) setState("saving");
      try {
        const t = await api.saveText(
          entryId,
          field,
          body,
          keepalive && body.length < KEEPALIVE_LIMIT,
        );
        if (mounted.current) {
          setVersion(t.version);
          setError("");
          setState(pending.current === null ? "saved" : "dirty");
        }
      } catch (e) {
        // Put the body back only if nothing newer was typed meanwhile.
        if (pending.current === null) pending.current = body;
        const refused =
          e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 429;
        if (mounted.current) {
          setError(e instanceof ApiError ? e.message : "서버에 연결할 수 없습니다");
          setState(refused ? "failed" : "retrying");
          if (!refused) schedule(RETRY_MS);
        }
        return;
      } finally {
        inFlight.current = false;
      }
      // Typed while this save ran: save that too (at once if the editor is gone).
      if (pending.current !== null) {
        if (mounted.current) schedule(keepalive ? 0 : delay);
        else void flushRef.current(true);
      }
    },
    [entryId, field, delay],
  );
  flushRef.current = flush;

  const change = useCallback(
    (v: string) => {
      setValue(v);
      pending.current = v;
      setState("dirty");
      schedule(delay);
    },
    [delay],
  );

  /** Drop unsaved changes (before deleting the entry). */
  const discard = useCallback(() => {
    clearTimeout(timer.current);
    pending.current = null;
  }, []);

  useEffect(() => {
    mounted.current = true;
    const onHide = () => flushRef.current(true);
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      mounted.current = false;
      clearTimeout(timer.current);
      flushRef.current(true); // last chance; no retries after this
    };
  }, []);

  return { value, change, state, error, version, flush: () => flush(), discard };
}
