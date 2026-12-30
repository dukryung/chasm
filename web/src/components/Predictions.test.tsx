import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import type { Prediction } from "../api";
import { mockFetch } from "../testutil";
import { dday, Predictions, quadrant } from "./Predictions";
import { PredictionsDue } from "./PredictionsDue";

afterEach(() => vi.unstubAllGlobals());

const base: Prediction = {
  id: 1,
  entry_id: 7,
  entry_title: "AI 펀드 서신",
  kind: "prediction",
  quote: "AI 컴퓨팅 수요는 끝없이 늘어난다",
  statement: "빅테크 4사의 2027년 설비투자 합계가 2026년보다 크다",
  criteria: "각 사 2027년 4분기 실적 발표",
  due_date: "2099-02-15",
  confidence: null,
  checkable: false,
  ai_note: "'끝없이'는 기한과 범위를 정해야 채점할 수 있어요",
  status: "draft",
  outcome: "",
  reasoning: "",
  judge_note: "",
  evidence: "",
  review_status: "",
  created_at: "2026-12-30T00:00:00Z",
};

const show = (ui: React.ReactNode) => render(<MemoryRouter>{ui}</MemoryRouter>);

test("a draft is made checkable, given how sure, then confirmed and frozen", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7/predictions": { status: 200, body: [base] },
    "PATCH /api/predictions/1": { status: 200, body: { ...base, confidence: 70 } },
    "POST /api/predictions/1/confirm": {
      status: 200,
      body: { ...base, confidence: 70, status: "open" },
    },
  });
  show(<Predictions entryId={7} version="1" />);
  const user = userEvent.setup();

  expect(await screen.findByText(/그대로는 채점할 수 없어요/)).toBeInTheDocument();
  const confirm = screen.getByRole("button", { name: "확정" });
  expect(confirm).toBeDisabled(); // how sure is not set yet

  const slider = screen.getByRole("slider", { name: "확신" });
  fireEvent.change(slider, { target: { value: "70" } });
  fireEvent.keyUp(slider);
  expect(screen.getByText("70%")).toBeInTheDocument();
  expect(confirm).toBeEnabled();
  await user.click(confirm);

  expect(await screen.findByText(/확인일 2099-02-15/)).toBeInTheDocument();
  expect(screen.getByText("확신 70%")).toBeInTheDocument();
  expect(screen.queryByRole("slider")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "판정하기" })).toBeInTheDocument();
  const patch = fetch.mock.calls.filter(
    ([p, i]) => p === "/api/predictions/1" && i?.method === "PATCH",
  );
  expect(JSON.parse(String(patch.at(-1)![1]?.body))).toMatchObject({ confidence: 70 });
});

test("judging scores the outcome and the reasoning apart, and the AI review explains it", async () => {
  const open: Prediction = { ...base, status: "open", confidence: 70 };
  const judged: Prediction = {
    ...open,
    status: "judged",
    outcome: "right",
    reasoning: "flawed",
    evidence: "4사 설비투자 합계 18% 증가",
  };
  const reviewed: Prediction = {
    ...judged,
    review_status: "done",
    review: {
      outcome: "right",
      outcome_reason: "자료상 늘었다",
      reasoning: "flawed",
      reasoning_reason: "RL 비중 그래프를 절대량으로 읽었다",
      verdict: "운(맞음·문제): 결과는 맞았지만 근거가 구성비였다",
      premises: [{ premise: "RL 비중이 곧 총수요다", held: "failed", why: "비율이었다" }],
      lesson: "그래프 축부터 확인한다",
      fix: { method: "축이 비율인지 절대량인지 먼저 본다", drill: "그 문장을 두 문장으로 나눈다" },
    },
  };
  const fetch = mockFetch({
    "GET /api/entries/7/predictions": [
      { status: 200, body: [open] },
      { status: 200, body: [reviewed] },
    ],
    "POST /api/predictions/1/judge": { status: 200, body: judged },
    "POST /api/predictions/1/review": { status: 202, body: { ok: true } },
  });
  vi.useFakeTimers({ shouldAdvanceTime: true });
  show(<Predictions entryId={7} version="1" />);
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });

  await user.click(await screen.findByRole("button", { name: "판정하기" }));
  const form = screen.getByRole("form", { name: "판정" });
  const save = within(form).getByRole("button", { name: "판정 저장" });
  expect(save).toBeDisabled();
  await user.click(within(form).getByRole("radio", { name: "맞음" }));
  await user.click(within(form).getByRole("radio", { name: "문제가 있었다" }));
  await user.type(within(form).getByLabelText("근거"), "4사 설비투자 합계 18% 증가");
  await user.click(save);

  expect(await screen.findByText("운")).toBeInTheDocument();
  const judge = fetch.mock.calls.find(([p]) => p === "/api/predictions/1/judge")!;
  expect(JSON.parse(String(judge[1]?.body))).toEqual({
    outcome: "right",
    reasoning: "flawed",
    evidence: "4사 설비투자 합계 18% 증가",
    note: "",
  });

  await user.click(screen.getByRole("button", { name: "AI 추론 평가 받기" }));
  expect(screen.getByText(/다시 보는 중/)).toBeInTheDocument();
  await vi.advanceTimersByTimeAsync(3100);
  const review = await screen.findByLabelText("AI 추론 평가");
  expect(review).toHaveTextContent("결과는 맞았지만 근거가 구성비였다");
  expect(review).toHaveTextContent("[무너짐] RL 비중이 곧 총수요다");
  expect(review).toHaveTextContent("축이 비율인지 절대량인지 먼저 본다");
  vi.useRealTimers();
});

test("the library lists the predictions whose date has come", async () => {
  mockFetch({
    "GET /api/predictions": {
      status: 200,
      body: {
        due: [{ ...base, status: "open", due_date: "2000-01-01" }],
        upcoming: [],
        drafts: 2,
        judged: 0,
      },
    },
    "GET /api/retros/due": { status: 200, body: [] },
  });
  show(<PredictionsDue />);
  const box = await screen.findByRole("region", { name: "돌아볼 것" });
  expect(box).toHaveTextContent("확인할 때가 된 예측 1");
  expect(within(box).getByRole("link")).toHaveAttribute("href", "/entries/7#predictions");
  expect(box).toHaveTextContent("확정하지 않은 예측이 2개");
});

test("quadrants and days left", () => {
  expect(quadrant("right", "sound")?.label).toBe("실력");
  expect(quadrant("right", "flawed")?.label).toBe("운");
  expect(quadrant("wrong", "sound")?.label).toBe("불운");
  expect(quadrant("wrong", "flawed")?.label).toBe("배울 것");
  expect(quadrant("partial", "sound")).toBeNull();
  const today = new Date(2026, 11, 30);
  expect(dday("2027-01-09", today)).toBe("D-10");
  expect(dday("2026-12-30", today)).toBe("오늘");
  expect(dday("2026-12-27", today)).toBe("3일 지남");
});
