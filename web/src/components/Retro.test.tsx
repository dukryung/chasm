import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import type { Retro as RetroItem, RetroState } from "../api";
import { mockFetch } from "../testutil";
import { PredictionsDue } from "./PredictionsDue";
import { addDays, daysBetween, Retro } from "./Retro";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const then = {
  purpose: "금리 경로 판단",
  reflection: "이번 국면에서는 늦었다고 본다",
  date: "2026-09-30",
};
const base: RetroState = { due: "2099-01-01", today: "2026-12-30", ready: true, then, items: [] };
const item: RetroItem = {
  id: 3,
  entry_id: 7,
  body: "",
  then,
  fb_status: "",
  fb_stale: false,
  created_at: "2026-12-30T03:00:00Z",
  updated_at: "2026-12-30T03:00:00Z",
};

const show = (ui: React.ReactNode) => render(<MemoryRouter>{ui}</MemoryRouter>);

test("before its date the look-back waits, and its date can be moved", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7/retro": { status: 200, body: base },
    "PUT /api/entries/7/retro/due": { status: 200, body: { ok: true } },
  });
  show(<Retro entryId={7} version="1" />);
  const user = userEvent.setup();
  const box = await screen.findByRole("region", { name: "③ 복기" });
  expect(box).toHaveTextContent("2099-01-01 에 열려요");
  expect(within(box).getByRole("button", { name: "지금 쓰기" })).toBeInTheDocument();
  expect(within(box).queryByLabelText("지금의 생각")).not.toBeInTheDocument();

  await user.click(within(box).getByRole("button", { name: "1년 뒤" }));
  const put = fetch.mock.calls.find(([p]) => p === "/api/entries/7/retro/due")!;
  expect(JSON.parse(String(put[1]?.body))).toEqual({ due: "2027-12-30" });
  expect(await within(box).findByText(/2027-12-30 에 열려요/)).toBeInTheDocument();
});

test("on its date: write beside then, it saves itself, and the feedback tells new evidence from hindsight", async () => {
  const done: RetroItem = {
    ...item,
    body: "결국 침체 확인 뒤에 인하했다",
    fb_status: "done",
    feedback: {
      summary: "판단은 유지됐고 기준은 생기지 않았다",
      changes: [
        {
          point: "결과를 보고 확신이 커짐",
          then_quote: "늦었다고 본다",
          now_quote: "결국 침체 확인 뒤에 인하했다",
          cause: "hindsight",
          comment: "그때의 근거는 그대로다",
        },
      ],
      held: [],
      missed: [{ point: "원문의 시차 설명", source_quote: "" }],
      hindsight: { risk: "high", why: "결과로 판단을 정당화했다" },
      lesson: "판단과 함께 기준을 적는다",
      fix: { method: "m", drill: "d" },
      next_question: "기준을 적었나?",
    },
  };
  const fetch = mockFetch({
    "GET /api/entries/7/retro": [
      { status: 200, body: { ...base, due: "2026-12-30" } },
      { status: 200, body: { ...base, due: null, items: [done] } },
    ],
    "POST /api/entries/7/retros": { status: 201, body: item },
    "PATCH /api/retros/3": { status: 200, body: { ...item, body: "결국 침체 확인 뒤에 인하했다" } },
    "POST /api/retros/3/feedback": { status: 202, body: { ok: true } },
  });
  vi.useFakeTimers({ shouldAdvanceTime: true });
  show(<Retro entryId={7} version="1" />);
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });

  const box = await screen.findByRole("region", { name: "③ 복기" });
  expect(box).toHaveTextContent("복기할 때가 됐어요");
  await user.click(within(box).getByRole("button", { name: "복기 쓰기" }));

  const card = await within(box).findByRole("article");
  expect(card).toHaveTextContent("이번 국면에서는 늦었다고 본다"); // then, beside now
  expect(card).toHaveTextContent("그때로부터 91일 뒤");
  await user.type(within(card).getByLabelText("지금의 생각"), "결국 침체 확인 뒤에 인하했다");
  await vi.advanceTimersByTimeAsync(900);
  expect(await within(card).findByText("자동 저장됨")).toBeInTheDocument();
  const patch = fetch.mock.calls.filter(([p]) => p === "/api/retros/3").at(-1)!;
  expect(JSON.parse(String(patch[1]?.body))).toEqual({ body: "결국 침체 확인 뒤에 인하했다" });

  await user.click(within(card).getByRole("button", { name: "복기 피드백 받기" }));
  expect(within(card).getByText(/견주는 중/)).toBeInTheDocument();
  await vi.advanceTimersByTimeAsync(3100);
  const fb = await screen.findByLabelText("복기 피드백");
  expect(fb).toHaveTextContent("사후 확신 위험 높음");
  expect(fb).toHaveTextContent("사후 확신결과를 보고 확신이 커짐");
  expect(fb).toHaveTextContent("다음 복기 때 물어볼 것기준을 적었나?");
});

test("the library lists the entries whose look-back has come", async () => {
  mockFetch({
    "GET /api/predictions": {
      status: 200,
      body: { due: [], upcoming: [], drafts: 0, judged: 0 },
    },
    "GET /api/retros/due": {
      status: 200,
      body: [{ entry_id: 7, title: "금리 인하는 왜 늦게 오는가", due: "2026-12-01" }],
    },
  });
  show(<PredictionsDue />);
  const box = await screen.findByRole("region", { name: "돌아볼 것" });
  expect(box).toHaveTextContent("복기할 때가 된 글 1");
  expect(within(box).getByRole("link")).toHaveAttribute("href", "/entries/7#retro");
});

test("dates", () => {
  expect(addDays("2026-12-30", 90)).toBe("2027-03-30");
  expect(addDays("2026-12-30", 365)).toBe("2027-12-30");
  expect(daysBetween("2026-09-30", "2026-12-30")).toBe(91);
});

test("leaving the page before the save delay still saves the last words", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7/retro": { status: 200, body: { ...base, items: [item] } },
    "PATCH /api/retros/3": { status: 200, body: { ...item, body: "마지막" } },
  });
  const { unmount } = show(<Retro entryId={7} version="1" />);
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("지금의 생각"), "마지막");
  unmount();
  const patch = fetch.mock.calls.filter(([p]) => p === "/api/retros/3").at(-1)!;
  expect(JSON.parse(String(patch[1]?.body))).toEqual({ body: "마지막" });
});

test("a look-back that could not be saved is not sent for feedback", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7/retro": { status: 200, body: { ...base, items: [item] } },
    "PATCH /api/retros/3": { status: 500, body: { error: "저장 실패" } },
  });
  show(<Retro entryId={7} version="1" />);
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("지금의 생각"), "새 생각");
  await user.click(screen.getByRole("button", { name: "복기 피드백 받기" }));
  expect(await screen.findByText("저장하지 못했어요")).toBeInTheDocument();
  expect(fetch.mock.calls.some(([p]) => p === "/api/retros/3/feedback")).toBe(false);
});
