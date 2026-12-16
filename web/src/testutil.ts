import { vi } from "vitest";

export type Reply = { status: number; body: unknown };

/**
 * Fake server: answers by "METHOD path", in order for repeated calls (the last reply repeats).
 * Unknown calls fail the request so a test notices them.
 */
export function mockFetch(routes: Record<string, Reply | Reply[]>) {
  const fn = vi.fn(async (path: string, init?: RequestInit) => {
    const key = `${init?.method ?? "GET"} ${path}`;
    const r = routes[key];
    const reply = Array.isArray(r) ? (r.length > 1 ? r.shift() : r[0]) : r;
    if (!reply) throw new Error(`unexpected ${key}`);
    return new Response(JSON.stringify(reply.body), { status: reply.status });
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}
