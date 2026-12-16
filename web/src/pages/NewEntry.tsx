import { useEffect, useRef, useState, type CSSProperties } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, ApiError, type Category, type Preview } from "../api";
import { CategoryPicker, minutes } from "../components/bits";

type Tab = "url" | "text" | "pdf";
const TABS: [Tab, string][] = [
  ["url", "링크"],
  ["text", "텍스트"],
  ["pdf", "PDF"],
];

const input: CSSProperties = {
  width: "100%",
  height: 44,
  padding: "0 12px",
  border: "1px solid var(--border-strong)",
  borderRadius: 6,
  fontSize: 14,
};

export function NewEntry() {
  const navigate = useNavigate();
  const [tab, setTab] = useState<Tab>("url");
  const [categories, setCategories] = useState<Category[]>([]);
  const [cat, setCat] = useState<number | null>(null);

  const [url, setURL] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [title, setTitle] = useState("");
  const [text, setText] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [dragging, setDragging] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);

  const [busy, setBusy] = useState<"" | "fetch" | "create">("");
  const [error, setError] = useState("");

  useEffect(() => {
    api
      .categories()
      .then(setCategories)
      .catch(() => undefined);
  }, []);

  const fail = (e: unknown) =>
    setError(e instanceof ApiError ? e.message : "서버에 연결할 수 없습니다");

  async function fetchURL() {
    setBusy("fetch");
    setError("");
    setPreview(null);
    try {
      setPreview(await api.fetchPreview(url));
    } catch (e) {
      fail(e);
    } finally {
      setBusy("");
    }
  }

  const ready =
    (tab === "url" && preview !== null) ||
    (tab === "text" && text.trim().length >= 20) ||
    (tab === "pdf" && file !== null);

  async function create() {
    setBusy("create");
    setError("");
    try {
      const r =
        tab === "url"
          ? await api.createFromURL(preview?.url || url, cat)
          : tab === "text"
            ? await api.createFromText(title, text, cat)
            : await api.createFromPDF(file!, cat);
      navigate(`/entries/${r.id}`);
    } catch (e) {
      fail(e);
      setBusy("");
    }
  }

  function pickFile(f: File | undefined) {
    if (!f) return;
    if (f.type !== "application/pdf" && !f.name.toLowerCase().endsWith(".pdf")) {
      setError("PDF 파일만 올릴 수 있습니다");
      return;
    }
    if (f.size > 32 << 20) {
      setError("PDF 는 32MB 까지 올릴 수 있습니다");
      return;
    }
    setError("");
    setFile(f);
  }

  return (
    <div style={{ maxWidth: 760, margin: "0 auto" }}>
      <h1
        className="rise"
        style={{ margin: 0, fontSize: 32, fontWeight: 600, letterSpacing: "-0.03em" }}
      >
        무엇을 읽을까요?
      </h1>
      <p
        className="rise"
        style={{ margin: "8px 0 0", color: "var(--muted)", animationDelay: ".04s" }}
      >
        원문은 스냅샷으로 저장돼, 링크가 바뀌어도 기록이 남습니다.
      </p>

      <section className="card rise" style={{ marginTop: 32, animationDelay: ".08s" }}>
        <div
          role="tablist"
          aria-label="입력 방식"
          style={{ display: "flex", gap: 4, padding: 6, borderBottom: "1px solid var(--border)" }}
        >
          {TABS.map(([k, label]) => (
            <button
              key={k}
              role="tab"
              aria-selected={tab === k}
              onClick={() => {
                setTab(k);
                setError("");
              }}
              style={{
                height: 36,
                padding: "0 16px",
                border: 0,
                borderRadius: 6,
                fontSize: 14,
                cursor: "pointer",
                background: tab === k ? "var(--surface-2)" : "transparent",
                color: tab === k ? "var(--fg)" : "var(--muted)",
                fontWeight: tab === k ? 500 : 400,
              }}
            >
              {label}
            </button>
          ))}
        </div>

        <div style={{ padding: 24 }} role="tabpanel">
          {tab === "url" && (
            <>
              <label htmlFor="url" style={{ fontSize: 13, fontWeight: 500 }}>
                글 주소
              </label>
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  fetchURL();
                }}
                style={{ marginTop: 8, display: "flex", gap: 8, flexWrap: "wrap" }}
              >
                <input
                  id="url"
                  type="url"
                  required
                  placeholder="https://"
                  value={url}
                  onChange={(e) => {
                    setURL(e.target.value);
                    setPreview(null);
                  }}
                  style={{
                    ...input,
                    flex: "1 1 320px",
                    width: "auto",
                    fontFamily: "var(--mono)",
                    fontSize: 13,
                  }}
                />
                <button className="btn" style={{ height: 44 }} disabled={!url || busy !== ""}>
                  {busy === "fetch" ? "가져오는 중…" : "가져오기"}
                </button>
              </form>
              {preview && (
                <div
                  className="rise"
                  style={{
                    marginTop: 20,
                    border: "1px solid var(--border)",
                    borderRadius: 8,
                    padding: 20,
                  }}
                >
                  <div style={{ fontSize: 13, color: "var(--green)" }}>
                    본문을 가져왔습니다 · {preview.runes.toLocaleString()}자 · 약{" "}
                    {minutes(preview.runes)}분
                  </div>
                  <div style={{ marginTop: 10, fontSize: 18, fontWeight: 600 }}>
                    {preview.title}
                  </div>
                  <p
                    style={{
                      margin: "10px 0 0",
                      fontSize: 14,
                      lineHeight: 1.7,
                      color: "var(--fg-2)",
                      display: "-webkit-box",
                      WebkitLineClamp: 4,
                      WebkitBoxOrient: "vertical",
                      overflow: "hidden",
                    }}
                  >
                    {preview.text}
                  </p>
                  {preview.existing_entry_id ? (
                    <p style={{ margin: "12px 0 0", fontSize: 13, color: "var(--orange)" }}>
                      이미 읽은 글이에요.{" "}
                      <Link
                        to={`/entries/${preview.existing_entry_id}`}
                        style={{ textDecoration: "underline" }}
                      >
                        지난 기록 보기
                      </Link>{" "}
                      또는 새로 읽을 수 있어요.
                    </p>
                  ) : null}
                </div>
              )}
              <p style={{ margin: "12px 0 0", fontSize: 13, color: "var(--muted)" }}>
                유료·로그인이 필요한 글은 가져오지 못할 수 있어요. 그럴 땐 텍스트 탭에 붙여
                넣으세요.
              </p>
            </>
          )}

          {tab === "text" && (
            <>
              <label htmlFor="title" style={{ fontSize: 13, fontWeight: 500 }}>
                제목 <span style={{ color: "var(--muted)", fontWeight: 400 }}>(비우면 첫 줄)</span>
              </label>
              <input
                id="title"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                style={{ ...input, marginTop: 8 }}
              />
              <label
                htmlFor="body"
                style={{ display: "block", marginTop: 16, fontSize: 13, fontWeight: 500 }}
              >
                본문
              </label>
              <textarea
                id="body"
                placeholder="읽을 글을 붙여 넣으세요"
                value={text}
                onChange={(e) => setText(e.target.value)}
                style={{
                  ...input,
                  marginTop: 8,
                  height: 260,
                  padding: 12,
                  lineHeight: 1.7,
                  resize: "vertical",
                }}
              />
            </>
          )}

          {tab === "pdf" && (
            <div
              role="button"
              tabIndex={0}
              aria-label="PDF 고르기"
              onClick={() => fileInput.current?.click()}
              onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && fileInput.current?.click()}
              onDragOver={(e) => {
                e.preventDefault();
                setDragging(true);
              }}
              onDragLeave={() => setDragging(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragging(false);
                pickFile(e.dataTransfer.files[0]);
              }}
              style={{
                display: "flex",
                flexDirection: "column",
                alignItems: "center",
                justifyContent: "center",
                gap: 10,
                height: 220,
                border: `1px dashed ${dragging ? "var(--fg)" : "var(--border-strong)"}`,
                borderRadius: 8,
                background: dragging ? "var(--surface-2)" : "var(--bg)",
                cursor: "pointer",
                textAlign: "center",
                transition: "border-color .2s, background-color .2s",
              }}
            >
              <svg width="28" height="28" viewBox="0 0 28 28" aria-hidden="true">
                <path
                  d="M14 18V5M8.5 10.5 14 5l5.5 5.5M5 19v3.5h18V19"
                  fill="none"
                  stroke="var(--fg-2)"
                  strokeWidth="1.6"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
              {file ? (
                <>
                  <span style={{ fontSize: 15, fontWeight: 500 }}>{file.name}</span>
                  <span style={{ fontSize: 13, color: "var(--muted)" }}>
                    {(file.size / 1024 / 1024).toFixed(1)}MB · 다른 파일을 고르려면 클릭
                  </span>
                </>
              ) : (
                <>
                  <span style={{ fontSize: 15, fontWeight: 500 }}>
                    PDF 를 끌어다 놓거나 클릭해서 고르기
                  </span>
                  <span style={{ fontSize: 13, color: "var(--muted)" }}>
                    600쪽 · 32MB 까지 — 그림과 표까지 AI 가 함께 읽습니다
                  </span>
                </>
              )}
              <input
                ref={fileInput}
                type="file"
                accept="application/pdf,.pdf"
                aria-label="PDF 파일"
                style={{ display: "none" }}
                onChange={(e) => pickFile(e.target.files?.[0])}
              />
            </div>
          )}
        </div>
      </section>

      <section className="card rise" style={{ marginTop: 24, padding: 24, animationDelay: ".12s" }}>
        <div style={{ fontSize: 13, fontWeight: 500, marginBottom: 12 }}>카테고리</div>
        <CategoryPicker
          categories={categories}
          value={cat}
          onChange={setCat}
          onCreated={(c) =>
            setCategories((cs) => [...cs, c].sort((a, b) => a.name.localeCompare(b.name)))
          }
        />
        <p style={{ margin: "12px 0 0", fontSize: 13, color: "var(--muted)" }}>
          AI 카테고리 추천은 피드백과 함께 다음 단계(M2)에서 붙습니다.
        </p>
      </section>

      {error && (
        <p role="alert" style={{ margin: "16px 0 0", color: "var(--red)", fontSize: 14 }}>
          {error}
        </p>
      )}

      <div
        style={{
          marginTop: 32,
          display: "flex",
          justifyContent: "space-between",
          alignItems: "center",
          gap: 16,
        }}
      >
        <Link to="/" style={{ fontSize: 14, color: "var(--muted)" }}>
          취소
        </Link>
        <button
          className="btn btn-primary"
          style={{ height: 44, padding: "0 20px" }}
          disabled={!ready || busy !== ""}
          onClick={create}
        >
          {busy === "create"
            ? tab === "pdf"
              ? "올리는 중…"
              : "저장 중…"
            : "다음 · 화자의 의도 쓰기 →"}
        </button>
      </div>
    </div>
  );
}
