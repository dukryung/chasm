import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { useAutosave } from "./useAutosave";

type Call = { body: string; keepalive: boolean; resolve: (status: number) => void };
let calls: Call[];

beforeEach(() => {
  vi.useFakeTimers();
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(
      (_path: string, init: RequestInit) =>
        new Promise<Response>((done, fail) => {
          const body = JSON.parse(String(init.body)).body;
          calls.push({
            body,
            keepalive: !!init.keepalive,
            resolve: (status) =>
              status === 0
                ? fail(new TypeError("network"))
                : done(
                    new Response(
                      JSON.stringify(
                        status < 300
                          ? { field: "intent", body, version: 1, updated_at: "" }
                          : { error: `HTTP ${status}` },
                      ),
                      { status },
                    ),
                  ),
          });
        }),
    ),
  );
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const settle = () => act(async () => {});

test("one save at a time: a change typed during a save waits, and the newest wins", async () => {
  const { result } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("a"));
  await act(async () => vi.advanceTimersByTime(800));
  expect(calls.map((c) => c.body)).toEqual(["a"]);

  act(() => result.current.change("ab"));
  await act(async () => vi.advanceTimersByTime(800));
  expect(calls).toHaveLength(1); // still waiting for the first save

  calls[0].resolve(200);
  await settle();
  await act(async () => vi.advanceTimersByTime(800));
  expect(calls.map((c) => c.body)).toEqual(["a", "ab"]);
  calls[1].resolve(200);
  await settle();
  expect(result.current.state).toBe("saved");
});

test("an older save that fails does not bring back old text", async () => {
  const { result } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("old"));
  await act(async () => vi.advanceTimersByTime(800));
  act(() => result.current.change("new"));
  calls[0].resolve(0); // network error on "old"
  await settle();
  expect(result.current.state).toBe("retrying");
  await act(async () => vi.advanceTimersByTime(3000));
  expect(calls.map((c) => c.body)).toEqual(["old", "new"]);
});

test("a refused save (4xx) stops instead of retrying forever", async () => {
  const { result } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("x"));
  await act(async () => vi.advanceTimersByTime(800));
  calls[0].resolve(404);
  await settle();
  expect(result.current.state).toBe("failed");
  expect(result.current.error).toBe("HTTP 404");
  await act(async () => vi.advanceTimersByTime(30_000));
  expect(calls).toHaveLength(1);
});

test("leaving the editor sends the last change at once, and no retries follow", async () => {
  const { result, unmount } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("마지막 문장"));
  unmount();
  expect(calls).toEqual([expect.objectContaining({ body: "마지막 문장", keepalive: false })]);
  calls[0].resolve(0);
  await settle();
  await act(async () => vi.advanceTimersByTime(30_000));
  expect(calls).toHaveLength(1);
});

test("closing the tab sends newer text with keepalive even while a save runs", async () => {
  const { result } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("a"));
  await act(async () => vi.advanceTimersByTime(800));
  act(() => result.current.change("ab"));
  act(() => {
    window.dispatchEvent(new Event("pagehide"));
  });
  expect(calls.map((c) => [c.body, c.keepalive])).toEqual([
    ["a", false],
    ["ab", true],
  ]);
});

test("a long Korean text is not sent with keepalive (over the byte budget)", async () => {
  const { result } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("가".repeat(8000))); // 24KB in UTF-8
  act(() => {
    window.dispatchEvent(new Event("pagehide"));
  });
  expect(calls[0].keepalive).toBe(false);
});

test("if the editor is gone and the running save fails, newer text is still sent once", async () => {
  const { result, unmount } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("old"));
  await act(async () => vi.advanceTimersByTime(800));
  act(() => result.current.change("new"));
  unmount();
  calls[0].resolve(0);
  await settle();
  expect(calls.map((c) => c.body)).toEqual(["old", "new"]);
});

test("discard drops unsaved text (entry being deleted)", async () => {
  const { result, unmount } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("지울 글"));
  act(() => result.current.discard());
  unmount();
  await act(async () => vi.advanceTimersByTime(5000));
  expect(calls).toHaveLength(0);
});

test("settle waits for the save and reports whether it reached the server", async () => {
  const { result } = renderHook(() => useAutosave(1, "intent", undefined, 800));
  act(() => result.current.change("ok"));
  let ok: boolean | undefined;
  act(() => {
    void result.current.settle().then((v) => (ok = v));
  });
  calls[0].resolve(200);
  await settle();
  await act(async () => vi.advanceTimersByTime(200));
  expect(ok).toBe(true);

  act(() => result.current.change("refused"));
  let ok2: boolean | undefined;
  act(() => {
    void result.current.settle().then((v) => (ok2 = v));
  });
  calls[1].resolve(404);
  await settle();
  await act(async () => vi.advanceTimersByTime(200));
  expect(ok2).toBe(false);
});
