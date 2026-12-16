import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError, type Field, type Text } from "./api";

export type SaveState = "idle" | "dirty" | "saving" | "saved" | "retrying" | "failed";

const RETRY_MS = 3000;
const SETTLE_MS = 15_000;
// The browser allows about 64KB of keepalive requests in flight per page, shared by the three
// fields that flush together when the tab closes; each takes a third, measured in UTF-8 bytes.
const KEEPALIVE_BYTES = 20_000;
const fitsKeepalive = (body: string) =>
  new TextEncoder().encode(JSON.stringify({ body })).length < KEEPALIVE_BYTES;

export function useAutosave(entryId: number, field: Field, initial: Text | undefined, delay = 800) {
  const [value, setValue] = useState(initial?.body ?? "");
  const [state, setState] = useState<SaveState>("idle");
  const [error, setError] = useState("");
  const [version, setVersion] = useState(initial?.version ?? 0);

  const pending = useRef<string | null>(null); // newest unsaved body
  const inFlight = useRef(false);
  const lastFailed = useRef(false);
  const mounted = useRef(true);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const flushRef = useRef<(mode?: "normal" | "closing") => void>(() => undefined);

  const schedule = (ms: number) => {
    clearTimeout(timer.current);
    if (mounted.current) timer.current = setTimeout(() => flushRef.current(), ms);
  };

  const flush = useCallback(
    async (mode: "normal" | "closing" = "normal") => {
      clearTimeout(timer.current);
      if (pending.current === null) return;
      // The running save picks up newer text when it ends, unless the tab is closing.
      if (inFlight.current && mode !== "closing") return;
      const body = pending.current;
      pending.current = null;
      inFlight.current = true;
      if (mounted.current) setState("saving");
      const keepalive = mode === "closing" && fitsKeepalive(body);
      try {
        let t;
        try {
          t = await api.saveText(entryId, field, body, keepalive);
        } catch (e) {
          // A keepalive request the browser refuses (over its budget) is a TypeError: send normally.
          if (!keepalive || !(e instanceof TypeError)) throw e;
          t = await api.saveText(entryId, field, body);
        }
        lastFailed.current = false;
        if (mounted.current) {
          setVersion(t.version);
          setError("");
          setState(pending.current === null ? "saved" : "dirty");
        }
      } catch (e) {
        lastFailed.current = true;
        // Put the body back only if nothing newer was typed meanwhile.
        const newer = pending.current !== null;
        if (!newer) pending.current = body;
        const refused =
          e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 429;
        if (mounted.current) {
          setError(e instanceof ApiError ? e.message : "서버에 연결할 수 없습니다");
          setState(refused ? "failed" : "retrying");
          if (!refused) schedule(RETRY_MS);
        } else if (newer && !refused) {
          // The editor is gone and this save failed: still send the newer text once.
          inFlight.current = false;
          void flushRef.current(mode);
        }
        return;
      } finally {
        inFlight.current = false;
      }
      // Typed while this save ran: save that too (at once if the editor is gone).
      if (pending.current !== null) {
        if (mounted.current) schedule(delay);
        else void flushRef.current(mode);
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

  /** Drop unsaved changes (after the entry was deleted). */
  const discard = useCallback(() => {
    clearTimeout(timer.current);
    pending.current = null;
  }, []);

  useEffect(() => {
    mounted.current = true;
    const onHide = () => flushRef.current("closing");
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      mounted.current = false;
      clearTimeout(timer.current);
      flushRef.current(); // leaving the editor in the app: send now, no retries after this
    };
  }, []);

  /**
   * Save now and wait until the server has everything typed so far (or SETTLE_MS passes).
   * Resolves false if something is still unsaved: a save failed or is too slow.
   */
  const settle = useCallback(async () => {
    const until = Date.now() + SETTLE_MS;
    await flush();
    while (Date.now() < until && !lastFailed.current) {
      if (!inFlight.current && pending.current === null) return true;
      if (!inFlight.current) await flush();
      else await new Promise((r) => setTimeout(r, 100));
    }
    return !inFlight.current && pending.current === null && !lastFailed.current;
  }, [flush]);

  return { value, change, state, error, version, flush: () => flush(), settle, discard };
}
