import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { infinityPath } from "./components/InfinityLogo";

type Reply = { status: number; body: unknown };

/** Fake server: answers by "METHOD path", in order for repeated calls. */
function mockFetch(routes: Record<string, Reply | Reply[]>) {
  const fn = vi.fn(async (path: string, init?: RequestInit) => {
    const key = `${init?.method ?? "GET"} ${path}`;
    const r = routes[key];
    const reply = Array.isArray(r) ? r.shift() : r;
    if (!reply) throw new Error(`unexpected ${key}`);
    return new Response(JSON.stringify(reply.body), { status: reply.status });
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

afterEach(() => vi.unstubAllGlobals());

const renderApp = () =>
  render(
    <MemoryRouter>
      <App />
    </MemoryRouter>,
  );

test("logs in with the password and shows the library", async () => {
  const fetch = mockFetch({
    "GET /api/me": { status: 401, body: { error: "로그인이 필요합니다" } },
    "GET /api/health": { status: 200, body: { ok: true, password_set: true } },
    "POST /api/login": [
      { status: 401, body: { error: "비밀번호가 맞지 않습니다" } },
      { status: 200, body: { ok: true } },
    ],
  });
  renderApp();
  const user = userEvent.setup();

  const input = await screen.findByPlaceholderText("비밀번호");
  await user.type(input, "wrong pass");
  await user.click(screen.getByRole("button", { name: "들어가기" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("비밀번호가 맞지 않습니다");

  await user.clear(input);
  await user.type(input, "correct horse");
  await user.click(screen.getByRole("button", { name: "들어가기" }));
  expect(await screen.findByRole("heading", { name: "라이브러리" })).toBeInTheDocument();

  const login = fetch.mock.calls.filter(([p]) => p === "/api/login").at(-1)!;
  expect(login[1]?.headers).toEqual({ "Content-Type": "application/json" });
  expect(JSON.parse(String(login[1]?.body))).toEqual({ password: "correct horse" });
});

test("tells how to set a password when none exists", async () => {
  mockFetch({
    "GET /api/me": { status: 401, body: {} },
    "GET /api/health": { status: 200, body: { ok: true, password_set: false } },
  });
  renderApp();
  expect(await screen.findByText("go run ./cmd/chasm set-password")).toBeInTheDocument();
  expect(screen.queryByPlaceholderText("비밀번호")).not.toBeInTheDocument();
});

test("logout returns to the login screen", async () => {
  mockFetch({
    "GET /api/me": { status: 200, body: { user_id: 1 } },
    "POST /api/logout": { status: 200, body: { ok: true } },
    "GET /api/health": { status: 200, body: { ok: true, password_set: true } },
  });
  renderApp();
  await userEvent.click(await screen.findByRole("button", { name: "로그아웃" }));
  expect(await screen.findByPlaceholderText("비밀번호")).toBeInTheDocument();
});

test("infinity path is closed and symmetric", () => {
  const nums = infinityPath(8).replace(/[MLZ]/g, " ").trim().split(/\s+/).map(Number);
  const pts = Array.from({ length: nums.length / 2 }, (_, i) => [nums[2 * i], nums[2 * i + 1]]);
  expect(pts[0]).toEqual(pts.at(-1));
  expect(pts[0][0] + pts[4][0]).toBeCloseTo(100); // left and right tips mirror around x=50
  for (const [x, y] of pts) {
    expect(x).toBeGreaterThanOrEqual(0);
    expect(x).toBeLessThanOrEqual(100);
    expect(y).toBeGreaterThanOrEqual(0);
    expect(y).toBeLessThanOrEqual(50);
  }
});
