import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import type { PracticePlan as Plan } from "../api";
import { mockFetch } from "../testutil";
import { PracticePlan } from "./PracticePlan";

afterEach(() => vi.unstubAllGlobals());

const done: Plan = {
  id: 1,
  status: "done",
  findings: 3,
  created_at: "2026-12-17T00:00:00Z",
  result: {
    overview: "결론을 먼저 정하고 읽는 습관이 여러 글에 걸쳐 보여요.",
    focus: "confirmation",
    patterns: [
      {
        pattern: "overgeneralize",
        name: "과잉 일반화",
        why: "사례 하나로 결론을 냈어요",
        my_quote: "",
        drills: [{ title: "사례 세기", how: "사례가 몇 개인지 적는다", when: "after" }],
        check_question: "다른 사례는?",
      },
      {
        pattern: "confirmation",
        name: "확증 편향",
        why: "목적에 결론이 들어 있어요",
        my_quote: "근거를 더 모으려고",
        drills: [
          { title: "반대 결론 하나", how: "① 을 쓴 뒤 반대 결론의 문장을 찾는다", when: "before" },
        ],
        check_question: "반대 근거는 무엇인가?",
      },
    ],
    routine: ["① 을 쓴 뒤 반대 결론을 하나 적는다", "③ 에서 평가어마다 기준을 쓴다"],
  },
};

test("asks for a plan, then shows the focus pattern first with its drills and the routine", async () => {
  const fetch = mockFetch({
    "GET /api/plan": [
      { status: 200, body: { plan: null, findings: 3 } },
      { status: 200, body: { plan: done, findings: 5 } },
    ],
    "POST /api/plan": { status: 202, body: { id: 1 } },
  });
  render(<PracticePlan />);
  await userEvent.click(await screen.findByRole("button", { name: "연습 계획 받기" }));
  expect(fetch.mock.calls.some(([p, i]) => p === "/api/plan" && i?.method === "POST")).toBe(true);

  const card = await screen.findByRole("region", { name: "나를 위한 연습 계획" });
  expect(card).toHaveTextContent("결론을 먼저 정하고 읽는 습관");
  const plans = within(card).getAllByRole("article");
  expect(plans[0]).toHaveAccessibleName("확증 편향 연습");
  expect(plans[0]).toHaveTextContent("먼저 연습");
  expect(plans[0]).toHaveTextContent("① 목적을 쓸 때");
  expect(plans[0]).toHaveTextContent("「근거를 더 모으려고」");
  expect(plans[0]).toHaveTextContent("읽으며 물어볼 질문 · 반대 근거는 무엇인가?");
  expect(card).toHaveTextContent("③ 에서 평가어마다 기준을 쓴다");
  // Two findings came after this plan.
  expect(card).toHaveTextContent("지적이 2개 더 쌓였어요");
  expect(within(card).getByRole("button", { name: "다시 받기" })).toBeInTheDocument();
});

test("nothing to plan from: no card", async () => {
  mockFetch({ "GET /api/plan": { status: 200, body: { plan: null, findings: 0 } } });
  const { container } = render(<PracticePlan />);
  await new Promise((r) => setTimeout(r, 0));
  expect(container).toBeEmptyDOMElement();
});

test("a running plan shows progress and no button", async () => {
  mockFetch({
    "GET /api/plan": {
      status: 200,
      body: { plan: { ...done, status: "running", result: undefined }, findings: 3 },
    },
  });
  render(<PracticePlan />);
  expect(await screen.findByRole("status")).toHaveTextContent("만드는 중");
  expect(screen.queryByRole("button")).not.toBeInTheDocument();
});

test("while a new plan is made, the last one stays with a progress note", async () => {
  mockFetch({ "GET /api/plan": { status: 200, body: { plan: done, findings: 3, running: true } } });
  render(<PracticePlan />);
  expect(await screen.findByRole("status")).toHaveTextContent("만드는 중");
  expect(
    screen.getByText("결론을 먼저 정하고 읽는 습관이 여러 글에 걸쳐 보여요."),
  ).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "다시 받기" })).not.toBeInTheDocument();
});
