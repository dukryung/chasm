import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import type { Finding, PatternStat } from "../api";
import { FindingCard, recurrenceLabel } from "../components/Feedback";
import { mockFetch } from "../testutil";
import { Library } from "./Library";
import { Patterns } from "./Patterns";

afterEach(() => vi.unstubAllGlobals());

const finding: Finding = {
  id: 9,
  pattern: "purpose_projection",
  pattern_name: "목적 투사",
  field: "intent",
  quote_user: "금리는 곧 내려간다",
  quote_source: "",
  source_verified: null,
  explanation: "원하는 결론을 글의 의도로 읽었어요",
  question: "",
  suggestion: "",
  confidence: 0.7,
  status: "proposed",
  note: "",
  recurrence: { before: 2, before_in_category: 2, category: "경제" },
};

test("recurrence label", () => {
  expect(recurrenceLabel(finding.recurrence)).toBe("경제 글에서 3번째");
  expect(recurrenceLabel({ before: 1, before_in_category: 0 })).toBe("2번째");
  expect(recurrenceLabel({ before: 0, before_in_category: 0 })).toBe("");
});

test("answering a finding: rebuttal needs a reason, and the answer can be undone", async () => {
  const fetch = mockFetch({ "PATCH /api/findings/9": { status: 200, body: { ok: true } } });
  render(<FindingCard finding={finding} />);
  expect(screen.getByText("경제 글에서 3번째")).toBeInTheDocument();

  await userEvent.click(screen.getByRole("button", { name: "아니다" }));
  const submit = screen.getByRole("button", { name: "반론 남기기" });
  expect(submit).toBeDisabled();
  await userEvent.type(screen.getByLabelText(/왜 아닌가요/), "글에 그렇게 적혀 있다");
  await userEvent.click(submit);
  expect(await screen.findByText("반론: 글에 그렇게 적혀 있다")).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledWith(
    "/api/findings/9",
    expect.objectContaining({
      method: "PATCH",
      body: JSON.stringify({ status: "rejected", note: "글에 그렇게 적혀 있다" }),
    }),
  );

  await userEvent.click(screen.getByRole("button", { name: "답 바꾸기" }));
  await userEvent.click(await screen.findByRole("button", { name: "아니다" }));
  expect(screen.getByLabelText(/왜 아닌가요/)).toHaveValue("글에 그렇게 적혀 있다");
  await userEvent.click(screen.getByRole("button", { name: "취소" }));
  await userEvent.click(await screen.findByRole("button", { name: "맞다" }));
  expect(await screen.findByText("맞다고 답함")).toBeInTheDocument();
});

const stat = (p: Partial<PatternStat>): PatternStat => ({
  key: "x",
  name: "x",
  description: "",
  custom: false,
  accepted: 0,
  rejected: 0,
  proposed: 0,
  entries: 0,
  state: "",
  ...p,
});

test("patterns page: piled-up patterns, details, and the link to entries", async () => {
  mockFetch({
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/patterns": {
      status: 200,
      body: [
        stat({
          key: "purpose_projection",
          name: "목적 투사",
          accepted: 3,
          entries: 3,
          state: "tracking",
          top_category: "경제",
          top_category_count: 3,
          last_seen: "2026-12-15T09:00:00Z",
        }),
        stat({ key: "emotional", name: "감정적 추론", rejected: 3, state: "disputed" }),
        stat({ key: "strawman", name: "허수아비" }),
      ],
    },
    "GET /api/patterns/purpose_projection/findings": {
      status: 200,
      body: [
        {
          id: 1,
          entry_id: 7,
          entry_title: "금리 글",
          stage: "A",
          field: "intent",
          quote_user: "곧 내린다",
          explanation: "",
          status: "accepted",
          created_at: "2026-12-15T09:00:00Z",
        },
      ],
    },
  });
  render(
    <MemoryRouter>
      <Patterns />
    </MemoryRouter>,
  );
  const row = await screen.findByRole("button", { name: /목적 투사/ });
  expect(row).toHaveTextContent("추적 중");
  expect(row).toHaveTextContent("경제 글 3편");
  expect(screen.getByText(/AI 도 교정 중/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /허수아비/ })).not.toBeInTheDocument();

  await userEvent.click(row);
  expect(await screen.findByRole("link", { name: "금리 글" })).toHaveAttribute(
    "href",
    "/entries/7",
  );
  expect(screen.getByRole("link", { name: /이 패턴이 나온 글 목록/ })).toHaveAttribute(
    "href",
    "/?pattern=purpose_projection",
  );
});

test("library filters by pattern from the URL", async () => {
  const fetch = mockFetch({
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/patterns": { status: 200, body: [stat({ key: "anchoring", name: "앵커링" })] },
    "GET /api/entries?pattern=anchoring": { status: 200, body: [] },
    "GET /api/entries": { status: 200, body: [] },
  });
  render(
    <MemoryRouter initialEntries={["/?pattern=anchoring"]}>
      <Routes>
        <Route path="/" element={<Library />} />
      </Routes>
    </MemoryRouter>,
  );
  expect(await screen.findByText("앵커링")).toBeInTheDocument();
  expect(await screen.findByText("조건에 맞는 글이 없어요")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "거르기 해제" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/entries", expect.anything()));
});
