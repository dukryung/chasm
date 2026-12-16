import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { mockFetch } from "../testutil";
import { useFeedback } from "./Feedback";

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const running = {
  a: {
    id: 1,
    stage: "A",
    status: "running",
    created_at: "2026-12-16T00:00:00Z",
    findings: [],
    texts: {},
  },
  b: null,
  suggestion: null,
};

const settle = () =>
  act(async () => {
    for (let i = 0; i < 5; i++) await Promise.resolve();
  });

test("polls while a run is going and stops after unmount", async () => {
  const fetch = mockFetch({ "GET /api/entries/7/feedback": { status: 200, body: running } });
  const { result, unmount } = renderHook(() => useFeedback(7, false));
  await settle();
  expect(result.current.state?.a?.status).toBe("running");
  await act(async () => vi.advanceTimersByTime(3000));
  await settle();
  expect(fetch).toHaveBeenCalledTimes(2);
  unmount();
  await act(async () => vi.advanceTimersByTime(30_000));
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("a reply arriving after unmount does not start polling again", async () => {
  let reply: (r: Response) => void = () => undefined;
  const fetch = vi.fn(() => new Promise<Response>((r) => (reply = r)));
  vi.stubGlobal("fetch", fetch);
  const { unmount } = renderHook(() => useFeedback(7, false));
  unmount();
  reply(new Response(JSON.stringify(running), { status: 200 }));
  await settle();
  await act(async () => vi.advanceTimersByTime(30_000));
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("leaving while a feedback request is on its way does not start polling", async () => {
  let accept: (r: Response) => void = () => undefined;
  const fetch = vi.fn((_path: string, init?: RequestInit) =>
    init?.method === "POST"
      ? new Promise<Response>((r) => (accept = r))
      : Promise.resolve(new Response(JSON.stringify(running), { status: 200 })),
  );
  vi.stubGlobal("fetch", fetch);
  const { result, unmount } = renderHook(() => useFeedback(7, false));
  await settle();
  const req = result.current.request("A");
  unmount();
  accept(new Response(JSON.stringify({ id: 1 }), { status: 202 }));
  await act(async () => {
    await req;
  });
  const before = fetch.mock.calls.length;
  await act(async () => vi.advanceTimersByTime(30_000));
  expect(fetch.mock.calls.length).toBe(before);
});
