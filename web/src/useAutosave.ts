import { useCallback, useEffect, useRef, useState } from "react";
import { api, type Field, type Text } from "./api";

export type SaveState = "idle" | "dirty" | "saving" | "saved" | "error";

/**
 * Keeps one field in sync with the server: saves `delay` ms after the last keystroke,
 * and flushes a pending change when the page is left.
 */
export function useAutosave(entryId: number, field: Field, initial: Text | undefined, delay = 800) {
  const [value, setValue] = useState(initial?.body ?? "");
  const [state, setState] = useState<SaveState>("idle");
  const [version, setVersion] = useState(initial?.version ?? 0);
  const pending = useRef<string | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const retry = useRef<() => void>(() => undefined);

  const flush = useCallback(async () => {
    clearTimeout(timer.current);
    const body = pending.current;
    if (body === null) return;
    pending.current = null;
    setState("saving");
    try {
      const t = await api.saveText(entryId, field, body);
      setVersion(t.version);
      // A newer keystroke may have arrived while saving.
      setState(pending.current === null ? "saved" : "dirty");
    } catch {
      pending.current ??= body;
      setState("error");
      timer.current = setTimeout(() => retry.current(), 3000);
    }
  }, [entryId, field]);
  retry.current = flush;

  const change = useCallback(
    (v: string) => {
      setValue(v);
      pending.current = v;
      setState("dirty");
      clearTimeout(timer.current);
      timer.current = setTimeout(flush, delay);
    },
    [flush, delay],
  );

  useEffect(() => {
    const onHide = () => {
      if (pending.current !== null) flush();
    };
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      onHide();
    };
  }, [flush]);

  return { value, change, state, version, flush };
}
