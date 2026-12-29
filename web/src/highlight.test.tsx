import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import type { Entry, Feedback, Finding, ResultA, ResultB } from "./api";
import { ThoughtFlow } from "./components/ThoughtFlow";
import { collectMarks, locate, paragraphs, pieces } from "./highlight";
import { EntryPage } from "./pages/EntryPage";
import { mockFetch } from "./testutil";

afterEach(() => vi.unstubAllGlobals());

test("locate ignores spacing, punctuation and case", () => {
  const text = "Rates fell. 그러나 인하 시점은,  데이터가 결정한다!";
  const r = locate(text, "인하 시점은 데이터가 결정한다");
  expect(r && text.slice(...r)).toBe("인하 시점은,  데이터가 결정한다");
  expect(locate(text, "RATES fell")).toEqual([0, 10]);
  expect(locate(text, "없는 문장입니다")).toBeNull();
  expect(locate(text, "인하")).toBeNull(); // too short to be sure
  expect(locate("ΟΔΟΣ ΜΑΣ", "ΟΔΟΣ ΜΑΣ")).toEqual([0, 8]); // final sigma
  expect(locate("𝐀𝐁𝐂𝐃 끝", "𝐀𝐁𝐂𝐃")).toEqual([0, 8]); // surrogate pairs
});

test("pieces split at mark edges, paragraphs keep offsets", () => {
  const text = "가나다라마바사\n\n아자차카타파하";
  expect(paragraphs(text)).toEqual([
    [0, 7],
    [9, 16],
  ]);
  const m = { id: "f1", kind: "finding" as const, label: "", start: 2, end: 5 };
  expect(pieces(text, 0, 7, [m]).map((p) => [p.text, p.marks.length])).toEqual([
    ["가나", 0],
    ["다라마", 1],
    ["바사", 0],
  ]);
});

const finding = (id: number, quote: string, verified: boolean | null = true): Finding => ({
  id,
  pattern: "confirmation",
  pattern_name: "확증 편향",
  field: "intent",
  quote_user: "내 문장",
  quote_source: quote,
  source_verified: verified,
  explanation: "근거만 골랐어요",
  question: "",
  suggestion: "",
  confidence: 0.7,
  status: "proposed",
  note: "",
});

const SOURCE = "첫 문단에서 금리는 데이터가 결정한다고 말한다.\n\n둘째 문단은 시차를 묻는다.";

const fbA = (findings: Finding[]): Feedback<ResultA> => ({
  id: 1,
  stage: "A",
  status: "done",
  created_at: "2026-12-17T00:00:00Z",
  texts: {},
  findings,
  result: {
    author_intent: "시차를 묻는다",
    author_quotes: ["둘째 문단은 시차를 묻는다"],
    reading: { match: "partial", missed: [], added: [] },
    purpose: { fit: "fit", valid: true, reasoning: "", problem: "", suggestion: "" },
    next_focus: "",
  },
});

test("findings are numbered in order; unverified or missing quotes are skipped", () => {
  const marks = collectMarks(
    SOURCE,
    fbA([
      finding(1, "금리는 데이터가 결정한다"),
      finding(2, "원문에 없는 말입니다"),
      finding(3, "x", false),
    ]),
    null,
  );
  expect(marks.map((m) => [m.id, m.kind, m.n])).toEqual([
    ["f1", "finding", 1],
    ["i0", "intent", undefined],
  ]);
});

test("the source highlights a finding's grounds and the card jumps to it", async () => {
  const entry: Entry = {
    id: 7,
    title: "금리",
    kind: "text",
    site: "",
    category_id: 1,
    category: "경제",
    status: "a_done",
    filled: ["intent", "purpose"],
    to_review: 1,
    created_at: "2026-12-17T00:00:00Z",
    updated_at: "2026-12-17T00:00:00Z",
    text: SOURCE,
    has_file: false,
    texts: {
      intent: { field: "intent", body: "의도", version: 1, updated_at: "" },
      purpose: { field: "purpose", body: "목적", version: 1, updated_at: "" },
    },
  };
  mockFetch({
    "GET /api/entries/7": { status: 200, body: entry },
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/entries/7/feedback": {
      status: 200,
      body: { a: fbA([finding(9, "금리는 데이터가 결정한다")]), b: null, suggestion: null },
    },
  });
  render(
    <MemoryRouter initialEntries={["/entries/7"]}>
      <Routes>
        <Route path="/entries/:id" element={<EntryPage />} />
      </Routes>
    </MemoryRouter>,
  );
  const source = await screen.findByRole("article", { name: "원문" });
  const mark = await within(source).findByTitle(/확증 편향/);
  expect(mark).toHaveAttribute("tabindex", "0");
  expect(mark).toHaveTextContent("금리는 데이터가 결정한다");
  expect(within(mark).getByLabelText("지적 1")).toBeInTheDocument();
  expect(within(source).getByTitle(/글의 의도 근거/)).toHaveTextContent(
    "둘째 문단은 시차를 묻는다",
  );

  await userEvent.click(screen.getByRole("button", { name: /원문에서 보기/ }));
  expect(mark).toHaveClass("active");
  await waitFor(() => expect(mark).toHaveClass("flash"));

  mark.focus();
  await userEvent.keyboard("{Enter}");
  await waitFor(() => expect(document.getElementById("finding-9")).toHaveClass("flash"));
});

test("thought flow: claims in order, drift and gaps on the claim they belong to", () => {
  const fb: Feedback<ResultB> = {
    id: 2,
    stage: "B",
    status: "done",
    created_at: "2026-12-17T00:00:00Z",
    texts: { intent: "금리 인하가 늦었다는 글", purpose: "투자 판단" },
    findings: [],
    result: {
      summary: "결론이 목적에서 벗어났다",
      claims: [
        {
          claim: "인하는 늦었다",
          my_quote: "인하는 분명히 늦었다",
          evidence: ["물가 둔화"],
          hidden_premises: [],
        },
        {
          claim: "지금 사야 한다",
          my_quote: "그러니 지금 사야 한다",
          evidence: [],
          hidden_premises: ["곧 오른다"],
        },
      ],
      gaps: [{ point: "왜 지금인지 빠짐", my_quote: "지금 사야 한다" }],
      drift: [
        {
          point: "판단이 매수로 바뀜",
          my_quote: "그러니 지금 사야 한다",
          earlier_field: "purpose",
          earlier_quote: "투자 판단",
        },
      ],
      past_conflicts: [],
      unconscious: [],
      weaknesses: [],
      strengths: [],
      practices: [],
    },
  };
  render(<ThoughtFlow fb={fb} />);
  const flow = screen.getByRole("figure", { name: "생각의 흐름도" });
  const text = flow.textContent ?? "";
  expect(text.indexOf("① 나의 목적")).toBeLessThan(text.indexOf("내가 읽은 의도 (예전)"));
  expect(text.indexOf("주장 1")).toBeLessThan(text.lastIndexOf("주장 2"));
  expect(text.lastIndexOf("주장 2")).toBeLessThan(text.indexOf("AI 정리"));
  expect(text).toContain("↓ 주장 2 에서 달라짐");
  const claim2 = within(flow).getByText("지금 사야 한다").closest("div")!.parentElement!;
  expect(claim2).toHaveTextContent("① 와 어긋남 · 판단이 매수로 바뀜");
  expect(claim2).toHaveTextContent("빈틈 · 왜 지금인지 빠짐");
  expect(within(flow).getByText("곧 오른다")).toBeInTheDocument();
  expect(within(flow).getByText("물가 둔화")).toBeInTheDocument();
});
