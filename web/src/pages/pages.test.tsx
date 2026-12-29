import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, test, vi } from "vitest";
import type { Entry, EntrySummary } from "../api";
import { mockFetch } from "../testutil";
import { EntryPage } from "./EntryPage";
import { Library } from "./Library";
import { NewEntry } from "./NewEntry";

afterEach(() => vi.unstubAllGlobals());

const at = (path: string, routes: React.ReactNode) =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        {routes}
        <Route path="*" element={<p>다른 화면</p>} />
      </Routes>
    </MemoryRouter>,
  );

const summary: EntrySummary = {
  id: 7,
  title: "금리 인하는 왜 늦게 오는가",
  kind: "url",
  site: "example.com",
  category_id: 1,
  category: "경제",
  status: "draft",
  filled: ["intent"],
  to_review: 0,
  created_at: "2026-12-15T09:00:00Z",
  updated_at: "2026-12-15T09:00:00Z",
};

test("library lists entries and filters by category", async () => {
  const fetch = mockFetch({
    "GET /api/categories": { status: 200, body: [{ id: 1, name: "경제", entries: 1 }] },
    "GET /api/entries": { status: 200, body: [summary] },
    "GET /api/entries?category=1": { status: 200, body: [] },
  });
  at("/", <Route path="/" element={<Library />} />);
  const row = await screen.findByRole("link", { name: /금리 인하는 왜 늦게 오는가/ });
  expect(row).toHaveAttribute("href", "/entries/7");
  expect(within(row).getByRole("img")).toHaveAccessibleName("3단계 중 0단계 완료");

  await userEvent.click(screen.getByRole("button", { name: "경제" }));
  expect(await screen.findByText("이 카테고리에는 아직 글이 없어요")).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledWith("/api/entries?category=1", expect.anything());
});

test("new entry from pasted text goes to the writing screen", async () => {
  const fetch = mockFetch({
    "GET /api/categories": { status: 200, body: [] },
    "POST /api/categories": { status: 201, body: { id: 3, name: "철학", entries: 0 } },
    "POST /api/entries": { status: 201, body: { id: 42, existing_entry_id: 0 } },
  });
  at(
    "/new",
    <>
      <Route path="/new" element={<NewEntry />} />
      <Route path="/entries/:id" element={<p>작성 화면</p>} />
    </>,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "텍스트" }));
  const next = screen.getByRole("button", { name: /다음/ });
  expect(next).toBeDisabled();
  await user.type(
    screen.getByLabelText("본문"),
    "자유의지와 책임은 어떻게 이어지는가에 대한 짧은 글입니다.",
  );

  await user.click(screen.getByRole("button", { name: "+ 새 카테고리" }));
  await user.type(screen.getByLabelText("새 카테고리 이름"), "철학{Enter}");
  expect(await screen.findByRole("button", { name: "철학", pressed: true })).toBeInTheDocument();

  await user.click(next);
  expect(await screen.findByText("작성 화면")).toBeInTheDocument();
  const call = fetch.mock.calls.find(([p, i]) => p === "/api/entries" && i?.method === "POST")!;
  expect(JSON.parse(String(call[1]?.body))).toMatchObject({ kind: "text", category_id: 3 });
});

test("a link shows its text before saving and warns when already read", async () => {
  mockFetch({
    "GET /api/categories": { status: 200, body: [] },
    "POST /api/fetch": [
      { status: 422, body: { error: "본문을 찾지 못했습니다" } },
      {
        status: 200,
        body: {
          title: "읽은 글",
          text: "본문",
          url: "https://x.example/a",
          site: "x.example",
          runes: 1500,
          existing_entry_id: 7,
        },
      },
    ],
  });
  at("/new", <Route path="/new" element={<NewEntry />} />);
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("글 주소"), "https://x.example/a");
  await user.click(screen.getByRole("button", { name: "가져오기" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("본문을 찾지 못했습니다");
  await user.click(screen.getByRole("button", { name: "가져오기" }));
  expect(await screen.findByText(/1,500자 · 약 3분/)).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "지난 기록 보기" })).toHaveAttribute(
    "href",
    "/entries/7",
  );
  expect(screen.getByRole("button", { name: /다음/ })).toBeEnabled();
});

const entry: Entry = {
  ...summary,
  filled: [],
  url: "https://example.com/a",
  text: "첫 문단입니다.\n\n둘째 문단입니다.",
  has_file: false,
  texts: {},
};

const noFeedback = { a: null, b: null, suggestion: null };
const feedbackA = {
  a: {
    id: 1,
    stage: "A",
    status: "done",
    created_at: "2026-12-16T00:00:00Z",
    model: "claude-opus-5-5",
    effort: "high",
    duration_ms: 61000,
    texts: { intent: "늦은 인하는 실패라는 주장", purpose: "금리 경로 판단" },
    result: {
      author_intent: "인하 시점의 시차를 묻는다.",
      author_quotes: ["이 글은 그 시차를 묻는다"],
      reading: {
        match: "partial",
        missed: [],
        added: [{ point: "판단을 덧붙임", my_quote: "실패" }],
      },
      purpose: {
        fit: "partial",
        valid: true,
        reasoning: "타당한 목적",
        problem: "",
        suggestion: "",
      },
      next_focus: "어떤 실수를 더 피하려는가?",
    },
    findings: [
      {
        id: 3,
        pattern: "confirmation",
        pattern_name: "확증 편향",
        field: "intent",
        quote_user: "실패라는 주장",
        quote_source: "",
        source_verified: null,
        explanation: "결론을 먼저 정했어요.",
        question: "반대 근거는?",
        suggestion: "",
        confidence: 0.7,
        status: "proposed",
      },
    ],
  },
  b: null,
  suggestion: null,
};

const feedbackB = {
  a: null,
  b: {
    id: 2,
    stage: "B",
    status: "done",
    created_at: "2026-12-29T00:00:00Z",
    model: "claude-opus-5-5",
    effort: "high",
    duration_ms: 61000,
    texts: { purpose: "금리 경로 판단", reflection: "늦은 인하는 모두 실패다" },
    result: {
      purpose: {
        fit: "partial",
        valid: true,
        reasoning: "타당한 목적",
        problem: "",
        suggestion: "",
      },
      summary: "요약",
      claims: [],
      gaps: [],
      drift: [],
      past_conflicts: [],
      unconscious: [],
      weaknesses: [],
      strengths: [],
      practices: [],
    },
    findings: [
      {
        ...feedbackA.a.findings[0],
        id: 4,
        pattern: "overgeneralize",
        pattern_name: "성급한 일반화",
        field: "reflection",
        quote_user: "모두 실패다",
        fix: {
          method: "본 사례 수, 반례, 맞는 범위를 먼저 센다",
          drill: "'모두'를 이 글의 사례 범위로 줄여 다시 쓴다",
        },
      },
    ],
  },
  suggestion: null,
};

test("① then ② my thoughts, then one feedback with ways to fix each pattern", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7": { status: 200, body: entry },
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/entries/7/feedback": [
      { status: 200, body: noFeedback },
      { status: 200, body: feedbackB },
    ],
    "POST /api/entries/7/feedback": { status: 202, body: { id: 2 } },
    "PUT /api/entries/7/texts/reflection": {
      status: 200,
      body: { field: "reflection", body: "x", version: 1, updated_at: "2026-12-16T00:00:00Z" },
    },
    "PUT /api/entries/7/texts/purpose": {
      status: 200,
      body: { field: "purpose", body: "y", version: 1, updated_at: "2026-12-16T00:00:00Z" },
    },
  });
  at("/entries/7", <Route path="/entries/:id" element={<EntryPage />} />);
  const user = userEvent.setup();

  expect(await screen.findByText("둘째 문단입니다.")).toBeInTheDocument();
  const ask = await screen.findByRole("button", { name: "피드백 받기" });
  expect(ask).toBeDisabled();
  expect(screen.queryByText(/화자가 말하려는 것/)).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /피드백 A/ })).not.toBeInTheDocument();

  expect(screen.queryByLabelText("② 나의 생각")).not.toBeInTheDocument();
  await user.type(screen.getByLabelText("① 이 글에서 얻고 싶은 것"), "금리 경로 판단");
  await user.type(screen.getByLabelText("② 나의 생각"), "늦은 인하는 모두 실패다");
  await waitFor(() => expect(screen.getByText("자동 저장됨")).toBeInTheDocument(), {
    timeout: 3000,
  });
  const saved = fetch.mock.calls.filter(([p]) =>
    String(p).startsWith("/api/entries/7/texts/reflection"),
  );
  expect(JSON.parse(String(saved.at(-1)![1]?.body))).toEqual({ body: "늦은 인하는 모두 실패다" });

  await user.click(screen.getByRole("button", { name: "피드백 받기" }));
  expect(await screen.findByText("성급한 일반화")).toBeInTheDocument();
  const fix = screen.getByLabelText("고치는 방법");
  expect(fix).toHaveTextContent("본 사례 수, 반례, 맞는 범위를 먼저 센다");
  expect(fix).toHaveTextContent("지금 해 보기");
  expect(screen.getByText(/나의 목적 ① — /)).toBeInTheDocument();
  const posted = fetch.mock.calls.find(
    ([p, i]) => p === "/api/entries/7/feedback" && i?.method === "POST",
  );
  expect(JSON.parse(String(posted![1]?.body))).toEqual({ stage: "B" });
});

test("an entry written the old way keeps its intent and feedback A, read-only", async () => {
  mockFetch({
    "GET /api/entries/7": {
      status: 200,
      body: {
        ...entry,
        status: "a_done",
        texts: {
          purpose: { field: "purpose", body: "금리 경로 판단", version: 1, updated_at: "" },
          intent: { field: "intent", body: "예전에 쓴 의도 요약", version: 1, updated_at: "" },
        },
      },
    },
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/entries/7/feedback": { status: 200, body: feedbackA },
  });
  at("/entries/7", <Route path="/entries/:id" element={<EntryPage />} />);
  const user = userEvent.setup();
  const old = await screen.findByText(/예전 방식의 기록/);
  await user.click(old);
  expect(screen.getByText("예전에 쓴 의도 요약")).toBeInTheDocument();
  expect(screen.getByText("인하 시점의 시차를 묻는다.")).toBeInTheDocument();
  expect(screen.getByLabelText("② 나의 생각")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /피드백 A/ })).not.toBeInTheDocument();
});

test("applying the AI category suggestion creates the category", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7": { status: 200, body: { ...entry, category_id: null, category: null } },
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/entries/7/feedback": [
      {
        status: 200,
        body: {
          ...noFeedback,
          suggestion: { category: "경제", reason: "금리 이야기", is_new: true },
        },
      },
      { status: 200, body: noFeedback },
    ],
    "POST /api/categories": { status: 201, body: { id: 4, name: "경제", entries: 0 } },
    "PATCH /api/entries/7": { status: 200, body: { ok: true } },
  });
  at("/entries/7", <Route path="/entries/:id" element={<EntryPage />} />);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "적용" }));
  await waitFor(() => expect(screen.queryByText("금리 이야기")).not.toBeInTheDocument());
  const patch = fetch.mock.calls.find(([, i]) => i?.method === "PATCH");
  expect(JSON.parse(String(patch![1]?.body))).toEqual({ category_id: 4 });
  expect(screen.getByLabelText("카테고리")).toHaveValue("4");
});

test("the source shows its pictures and can be edited", async () => {
  const withPicture = {
    ...entry,
    text: "첫 문단입니다.\n\n![금리 추이](img:4)\n\n둘째 문단입니다.",
  };
  const fetch = mockFetch({
    "GET /api/entries/7": { status: 200, body: withPicture },
    "GET /api/categories": { status: 200, body: [] },
    "GET /api/entries/7/feedback": { status: 200, body: noFeedback },
    "PUT /api/entries/7/source": { status: 200, body: { ok: true } },
  });
  at("/entries/7", <Route path="/entries/:id" element={<EntryPage />} />);
  const user = userEvent.setup();
  const pic = await screen.findByRole("img", { name: "금리 추이" });
  expect(pic).toHaveAttribute("src", "/api/images/4");
  expect(screen.queryByText(/img:4/)).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "원문 고치기" }));
  const first = document.getElementById("source-editor") as HTMLTextAreaElement;
  expect(first.value).toBe("첫 문단입니다.");
  await user.type(first, " 덧붙임");
  await user.click(screen.getByRole("button", { name: "원문 저장" }));
  await waitFor(() => expect(screen.getByText("첫 문단입니다. 덧붙임")).toBeInTheDocument());
  const put = fetch.mock.calls.find(([p]) => p === "/api/entries/7/source");
  expect(JSON.parse(String(put![1]?.body))).toEqual({
    text: "첫 문단입니다. 덧붙임\n\n![금리 추이](img:4)\n\n둘째 문단입니다.",
  });
  expect(screen.getByRole("img", { name: "금리 추이" })).toBeInTheDocument();
});
