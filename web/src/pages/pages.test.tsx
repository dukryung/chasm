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
  expect(within(row).getByRole("img")).toHaveAccessibleName("5단계 중 1단계 완료");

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

test("writing autosaves and opens ③ after ① and ②", async () => {
  const fetch = mockFetch({
    "GET /api/entries/7": { status: 200, body: entry },
    "GET /api/categories": { status: 200, body: [] },
    "PUT /api/entries/7/texts/intent": {
      status: 200,
      body: { field: "intent", body: "x", version: 1, updated_at: "2026-12-16T00:00:00Z" },
    },
    "PUT /api/entries/7/texts/purpose": {
      status: 200,
      body: { field: "purpose", body: "y", version: 1, updated_at: "2026-12-16T00:00:00Z" },
    },
  });
  at("/entries/7", <Route path="/entries/:id" element={<EntryPage />} />);
  const user = userEvent.setup();

  expect(await screen.findByText("둘째 문단입니다.")).toBeInTheDocument();
  expect(screen.queryByLabelText("③ 나의 생각")).not.toBeInTheDocument();

  await user.type(screen.getByLabelText("① 화자가 말하려는 것"), "늦은 인하는 실패라는 주장");
  await user.type(screen.getByLabelText("② 이 글에서 얻고 싶은 것"), "금리 경로 판단");
  expect(screen.getByLabelText("③ 나의 생각")).toBeInTheDocument();

  await waitFor(() => expect(screen.getByText("자동 저장됨")).toBeInTheDocument(), {
    timeout: 3000,
  });
  const saved = fetch.mock.calls.filter(([p]) =>
    String(p).startsWith("/api/entries/7/texts/intent"),
  );
  expect(JSON.parse(String(saved.at(-1)![1]?.body))).toEqual({ body: "늦은 인하는 실패라는 주장" });
});
