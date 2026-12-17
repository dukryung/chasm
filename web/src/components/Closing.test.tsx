import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import type { Feedback, ResultB } from "../api";
import { mockFetch } from "../testutil";
import { FeedbackBView } from "./Feedback";

afterEach(() => vi.unstubAllGlobals());

const base: ResultB = {
  summary: "요약",
  claims: [],
  gaps: [],
  drift: [],
  past_conflicts: [],
};

const fb = (r: ResultB): Feedback<ResultB> => ({
  id: 2,
  stage: "B",
  status: "done",
  created_at: "2026-12-17T00:00:00Z",
  texts: {},
  findings: [],
  result: r,
});

const view = (r: ResultB) =>
  render(
    <MemoryRouter>
      <FeedbackBView fb={fb(r)} stale="" busy={false} onRerun={() => undefined} />
    </MemoryRouter>,
  );

test("closing feedback: unconscious steps in order, weak and strong points, practices", async () => {
  mockFetch({
    "GET /api/patterns": {
      status: 200,
      body: [{ key: "confirmation", name: "확증 편향", description: "", custom: false }],
    },
  });
  view({
    ...base,
    unconscious: [
      { field: "purpose", my_quote: "근거를 모으려고", thought: "결론을 정하고 읽기 시작했어요" },
      { field: "reflection", my_quote: "그래도 늦었다", thought: "처음 결론으로 돌아갔어요" },
    ],
    weaknesses: [{ point: "기준을 밝히지 않았어요", my_quote: "늦었다" }],
    strengths: [{ point: "다시 읽고 고쳤어요", my_quote: "다시 읽으니" }],
    practices: [
      {
        title: "반대 근거 먼저",
        how: "①을 쓴 뒤 반대 근거를 하나 찾는다",
        pattern: "confirmation",
      },
    ],
  });
  const flow = screen.getByRole("region", { name: "무의식적 사고의 흐름" });
  const steps = within(flow).getAllByRole("listitem");
  expect(steps[0]).toHaveTextContent("결론을 정하고 읽기 시작했어요");
  expect(steps[0]).toHaveTextContent("① 나의 목적 · 「근거를 모으려고」");
  expect(steps[1]).toHaveTextContent("③ 나의 생각");
  expect(screen.getByRole("region", { name: "부족한 점" })).toHaveTextContent(
    "기준을 밝히지 않았어요",
  );
  expect(screen.getByRole("region", { name: "더 발전시킬 점" })).toHaveTextContent(
    "다시 읽고 고쳤어요",
  );
  const practices = screen.getByRole("region", { name: "추천 연습" });
  expect(practices).toHaveTextContent("반대 근거 먼저");
  expect(await within(practices).findByText("확증 편향 겨냥")).toBeInTheDocument();
});

test("a feedback B made before the closing part still shows its single practice", () => {
  view({ ...base, practice: { text: "반대 근거를 먼저 적어 보기", pattern: "" } });
  expect(screen.getByText("반대 근거를 먼저 적어 보기")).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "무의식적 사고의 흐름" })).not.toBeInTheDocument();
});
