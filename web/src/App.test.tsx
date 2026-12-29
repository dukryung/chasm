import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { mobius } from "./components/MobiusLogo";
import { mockFetch } from "./testutil";

afterEach(() => vi.unstubAllGlobals());

const renderApp = () =>
  render(
    <MemoryRouter>
      <App />
    </MemoryRouter>,
  );

test("logs in with ID and password and shows the library", async () => {
  const fetch = mockFetch({
    "GET /api/me": { status: 401, body: { error: "로그인이 필요합니다" } },
    "GET /api/health": { status: 200, body: { ok: true, password_set: true } },
    "POST /api/login": [
      { status: 401, body: { error: "아이디 또는 비밀번호가 맞지 않습니다" } },
      { status: 200, body: { ok: true } },
    ],
  });
  renderApp();
  const user = userEvent.setup();

  const id = await screen.findByLabelText("아이디");
  const input = screen.getByLabelText("비밀번호");
  const go = screen.getByRole("button", { name: "들어가기" });
  await user.type(input, "wrong pass");
  expect(go).toBeDisabled(); // no ID yet
  await user.type(id, "owner");
  await user.click(go);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "아이디 또는 비밀번호가 맞지 않습니다",
  );

  await user.clear(input);
  await user.type(input, "correct horse");
  await user.click(screen.getByRole("button", { name: "들어가기" }));
  expect(await screen.findByRole("heading", { name: "라이브러리" })).toBeInTheDocument();

  const login = fetch.mock.calls.filter(([p]) => p === "/api/login").at(-1)!;
  expect(login[1]?.headers).toEqual({ "Content-Type": "application/json" });
  expect(JSON.parse(String(login[1]?.body))).toEqual({
    username: "owner",
    password: "correct horse",
  });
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
  expect(await screen.findByLabelText("아이디")).toBeInTheDocument();
});

test("logging out of every device asks first, then returns to the login screen", async () => {
  const fetch = mockFetch({
    "GET /api/me": { status: 200, body: { user_id: 1 } },
    "POST /api/logout-all": { status: 200, body: { ok: true } },
    "GET /api/health": { status: 200, body: { ok: true, password_set: true } },
  });
  const confirm = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true);
  vi.stubGlobal("confirm", confirm);
  renderApp();
  const all = await screen.findByRole("button", { name: "모든 기기에서 로그아웃" });
  await userEvent.click(all);
  expect(fetch.mock.calls.some(([p]) => p === "/api/logout-all")).toBe(false);
  await userEvent.click(all);
  expect(await screen.findByLabelText("아이디")).toBeInTheDocument();
  expect(fetch.mock.calls.some(([p]) => p === "/api/logout-all")).toBe(true);
});

test("an ended session asks to log in again before logging out everywhere", async () => {
  mockFetch({
    "GET /api/me": { status: 200, body: { user_id: 1 } },
    "POST /api/logout-all": { status: 401, body: { error: "로그인이 필요합니다" } },
    "GET /api/health": { status: 200, body: { ok: true, password_set: true } },
  });
  vi.stubGlobal(
    "confirm",
    vi.fn(() => true),
  );
  const alert = vi.fn();
  vi.stubGlobal("alert", alert);
  renderApp();
  await userEvent.click(await screen.findByRole("button", { name: "모든 기기에서 로그아웃" }));
  expect(await screen.findByLabelText("아이디")).toBeInTheDocument();
  expect(alert).toHaveBeenCalledWith(expect.stringContaining("다시 로그인한 뒤"));
});

test("the logo is a Möbius strip: going once around flips the band", () => {
  for (const v of [-0.4, 0, 0.3]) {
    const start = mobius(0, v);
    const end = mobius(2 * Math.PI, -v); // one lap later, the other edge
    start.forEach((c, i) => expect(c).toBeCloseTo(end[i]));
  }
});
