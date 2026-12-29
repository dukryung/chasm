import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api, ApiError, type Category, type Entry, type Field, type Text } from "../api";
import { KindBadge, minutes, shortDate } from "../components/bits";
import {
  FeedbackAView,
  FeedbackBView,
  FeedbackPending,
  staleFields,
  useFeedback,
} from "../components/Feedback";
import {
  collectMarks,
  flash,
  HighlightContext,
  paragraphs,
  pieces,
  type HighlightLinks,
  type Mark,
  type Piece,
} from "../highlight";
import { useAutosave } from "../useAutosave";
import { RichEditor } from "../components/RichEditor";
import { countRunes, Figure, imageOf, maskImages, RichText } from "../rich";

export function EntryPage() {
  const id = Number(useParams().id);
  const [entry, setEntry] = useState<Entry | null>(null);
  const [categories, setCategories] = useState<Category[]>([]);
  const [error, setError] = useState("");

  useEffect(() => {
    setEntry(null);
    api
      .entry(id)
      .then(setEntry)
      .catch((e) => setError(e instanceof ApiError ? e.message : "불러오지 못했습니다"));
    api
      .categories()
      .then(setCategories)
      .catch(() => undefined);
  }, [id]);

  if (error)
    return (
      <p role="alert" style={{ color: "var(--red)" }}>
        {error} · <Link to="/">라이브러리로</Link>
      </p>
    );
  if (!entry) return null;
  return (
    <Editor
      key={entry.id}
      entry={entry}
      categories={categories}
      setCategories={setCategories}
      onSourceSaved={(text) => setEntry({ ...entry, text })}
    />
  );
}

// A new entry without a category gets an AI suggestion within a minute or so.
const SUGGESTION_WAIT_MS = 3 * 60_000;

function Editor({
  entry,
  categories,
  setCategories,
  onSourceSaved,
}: {
  entry: Entry;
  categories: Category[];
  setCategories: (c: Category[]) => void;
  onSourceSaved: (text: string) => void;
}) {
  const navigate = useNavigate();
  const intent = useAutosave(entry.id, "intent", entry.texts.intent);
  const purpose = useAutosave(entry.id, "purpose", entry.texts.purpose);
  const reflection = useAutosave(entry.id, "reflection", entry.texts.reflection);
  const [category, setCategory] = useState<number | null>(entry.category_id);
  const [startedAt] = useState(() => Date.now());
  const fresh =
    entry.category_id === null && startedAt - Date.parse(entry.created_at) < SUGGESTION_WAIT_MS;
  const feedback = useFeedback(entry.id, fresh);
  const [asking, setAsking] = useState(false);
  const [askError, setAskError] = useState("");

  const fbA = feedback.state?.a ?? null;
  const fbB = feedback.state?.b ?? null;
  const aDone = fbA?.status === "done";
  // Once feedback A has been seen, re-running it does not lock ③ again.
  const [aSeen, setASeen] = useState(entry.status !== "draft");
  useEffect(() => {
    if (aDone) setASeen(true);
  }, [aDone]);
  const firstDone = intent.value.trim() !== "" && purpose.value.trim() !== "";
  // ② opens once ① (my purpose, before reading) is written; text already in ② keeps it open.
  const secondOpen = purpose.value.trim() !== "" || intent.value.trim() !== "";
  // ③ opens after feedback A (entries written before M2 keep their ③ open).
  const thirdOpen =
    aSeen || (entry.texts.reflection?.body ?? "").trim() !== "" || reflection.value.trim() !== "";
  const current = { intent: intent.value, purpose: purpose.value, reflection: reflection.value };

  // Highlights in the source: where the AI found the grounds for its judgements.
  const marks = useMemo(
    () => collectMarks(maskImages(entry.text), fbA, fbB),
    [entry.text, fbA, fbB],
  );
  const sourceRef = useRef<HTMLDivElement>(null);
  const [activeMark, setActiveMark] = useState("");
  const links = useMemo<HighlightLinks>(
    () => ({
      numberOf: (id) => marks.find((m) => m.id === `f${id}`)?.n,
      showInSource: (id) => {
        setActiveMark(`f${id}`);
        flash(() => sourceRef.current?.querySelector(`[data-mark="f${id}"]`) ?? null);
      },
    }),
    [marks],
  );

  async function remove() {
    if (!window.confirm("이 글과 ①②③ 기록을 모두 지울까요?")) return;
    try {
      await api.deleteEntry(entry.id);
    } catch (e) {
      window.alert(e instanceof ApiError ? e.message : "지우지 못했습니다");
      return;
    }
    [intent, purpose, reflection].forEach((f) => f.discard());
    navigate("/");
  }

  const fields = [intent, purpose, reflection];
  const failed = fields.find((f) => f.state === "failed" || f.state === "retrying");
  const busy = fields.some((f) => f.state === "saving" || f.state === "dirty");
  // Feedback waits for the text to be saved: no requests while a save is pending or failed.
  const unsaved = busy || fields.some((f) => f.state === "failed" || f.state === "retrying");

  // Feedback reads the saved text, so it waits until every field is saved.
  async function ask(stage: "A" | "B") {
    setAsking(true);
    setAskError("");
    try {
      const saved = await Promise.all(fields.map((f) => f.settle()));
      if (saved.includes(false)) {
        setAskError("글이 저장되지 않아 피드백을 요청하지 않았어요. 저장된 뒤에 다시 눌러 주세요.");
        return;
      }
      await feedback.request(stage);
    } catch (e) {
      setAskError(e instanceof ApiError ? e.message : "요청하지 못했습니다");
    } finally {
      setAsking(false);
    }
  }

  const suggestion = feedback.state?.suggestion ?? null;
  async function applySuggestion() {
    if (!suggestion) return;
    try {
      let target = categories.find((c) => c.name === suggestion.category);
      if (!target) {
        target = await api.createCategory(suggestion.category);
        setCategories([...categories, target]);
      }
      await api.setCategory(entry.id, target.id);
      setCategory(target.id);
      await feedback.reload();
    } catch (e) {
      setAskError(e instanceof ApiError ? e.message : "카테고리를 바꾸지 못했습니다");
    }
  }
  const status = failed
    ? failed.state === "failed"
      ? `저장 안 됨 · ${failed.error}`
      : "저장 실패 · 다시 시도 중"
    : busy
      ? "저장 중…"
      : fields.some((f) => f.state === "saved")
        ? "자동 저장됨"
        : "";

  return (
    <HighlightContext.Provider value={links}>
      <div style={{ display: "flex", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
        <Link to="/" style={{ fontSize: 14, color: "var(--muted)" }}>
          라이브러리
        </Link>
        <span style={{ color: "var(--border-strong)" }}>/</span>
        <span
          style={{
            fontSize: 14,
            color: "var(--fg-2)",
            maxWidth: 420,
            whiteSpace: "nowrap",
            overflow: "hidden",
            textOverflow: "ellipsis",
          }}
        >
          {entry.title}
        </span>
        <div style={{ flex: 1 }} />
        <span
          aria-live="polite"
          style={{
            fontFamily: "var(--mono)",
            fontSize: 12,
            color: failed ? "var(--red)" : "var(--muted)",
          }}
        >
          {status}
        </span>
        <select
          aria-label="카테고리"
          value={category ?? ""}
          onChange={async (e) => {
            const v = e.target.value ? Number(e.target.value) : null;
            setCategory(v);
            await api
              .setCategory(entry.id, v)
              .then(() => feedback.reload())
              .catch(() => setCategory(entry.category_id));
          }}
          style={{
            height: 32,
            padding: "0 8px",
            borderRadius: 6,
            border: "1px solid var(--border)",
            background: "var(--bg)",
            color: "var(--fg-2)",
            fontSize: 13,
          }}
        >
          <option value="">카테고리 없음</option>
          {categories.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
        <button className="btn" style={{ height: 32, fontSize: 13 }} onClick={remove}>
          삭제
        </button>
      </div>

      {suggestion && category === null && (
        <div
          className="rise"
          style={{
            marginTop: 16,
            padding: "10px 14px",
            border: "1px solid var(--border)",
            borderRadius: 8,
            display: "flex",
            gap: 12,
            alignItems: "center",
            flexWrap: "wrap",
            fontSize: 14,
          }}
        >
          <span style={{ fontFamily: "var(--mono)", fontSize: 12, color: "var(--muted)" }}>
            AI 추천
          </span>
          <strong>{suggestion.category}</strong>
          {suggestion.is_new && (
            <span style={{ fontSize: 12, color: "var(--muted)" }}>(새 카테고리)</span>
          )}
          <span style={{ flex: 1, color: "var(--fg-2)", fontSize: 13 }}>{suggestion.reason}</span>
          <button className="btn" style={{ height: 30, fontSize: 13 }} onClick={applySuggestion}>
            적용
          </button>
          <button
            className="btn"
            style={{ height: 30, fontSize: 13 }}
            onClick={() => api.dismissSuggestion(entry.id).then(() => feedback.reload())}
          >
            닫기
          </button>
        </div>
      )}

      <ol
        aria-label="진행 단계"
        style={{
          margin: "20px 0 0",
          padding: 0,
          listStyle: "none",
          display: "flex",
          gap: 8,
          flexWrap: "wrap",
          fontSize: 13,
        }}
      >
        <Step done={purpose.value.trim() !== ""}>① 나의 목적</Step>
        <Step done={intent.value.trim() !== ""}>② 화자의 의도</Step>
        <Step done={aSeen}>피드백 A</Step>
        <Step done={reflection.value.trim() !== ""}>③ 나의 생각</Step>
        <Step done={fbB?.status === "done" || entry.status === "b_done"}>피드백 B</Step>
      </ol>

      <div
        style={{
          marginTop: 24,
          display: "flex",
          flexWrap: "wrap",
          gap: 32,
          alignItems: "flex-start",
        }}
      >
        <Source
          entry={entry}
          onSaved={onSourceSaved}
          marks={marks}
          active={activeMark}
          bodyRef={sourceRef}
          onMark={(m) => {
            setActiveMark(m.id);
            if (m.kind === "finding")
              flash(() => document.getElementById(`finding-${m.id.slice(1)}`));
          }}
        />

        <section
          aria-label="나의 기록"
          style={{
            flex: "1 1 480px",
            minWidth: 0,
            display: "flex",
            flexDirection: "column",
            gap: 24,
          }}
        >
          <FieldEditor
            entryId={entry.id}
            field="purpose"
            label="① 이 글에서 얻고 싶은 것"
            hint="본문을 읽기 전에(제목만 보거나 훑어본 상태에서) 적어요. 무엇을 확인하거나 배우고 싶은지, 왜 이 글을 골랐는지."
            rows={5}
            {...purpose}
          />
          {secondOpen ? (
            <FieldEditor
              entryId={entry.id}
              field="intent"
              label="② 화자가 말하려는 것"
              hint="글을 다 읽고, AI 의 해석을 보기 전에 화자가 하려던 말을 내 말로 요약해요."
              rows={6}
              {...intent}
            />
          ) : (
            <Locked title="② 화자가 말하려는 것">
              ① 목적을 먼저 적으면 열립니다. 읽기 전에 무엇을 얻고 싶은지부터 정해요.
            </Locked>
          )}

          {askError && (
            <p role="alert" style={{ margin: 0, color: "var(--red)", fontSize: 14 }}>
              {askError}
            </p>
          )}
          {feedback.error && (
            <p role="alert" style={{ margin: 0, color: "var(--red)", fontSize: 14 }}>
              {feedback.error}
            </p>
          )}

          {aDone && fbA ? (
            <FeedbackAView
              fb={fbA}
              stale={staleFields(fbA, current, ["purpose", "intent"])}
              busy={asking || unsaved}
              onRerun={() => ask("A")}
            />
          ) : (
            <FeedbackPending
              stage="A"
              fb={fbA}
              ready={firstDone}
              busy={asking || unsaved}
              hint={
                firstDone
                  ? "AI 가 글의 의도와 내 읽기를 비교하고, 목적이 타당한지 짚어 줍니다."
                  : "① 목적과 ② 화자의 의도를 쓰면 받을 수 있어요. 그전까지 AI 의 해석은 보이지 않아요."
              }
              onRequest={() => ask("A")}
            />
          )}

          {thirdOpen ? (
            <FieldEditor
              entryId={entry.id}
              field="reflection"
              label="③ 나의 생각"
              hint="① 나의 목적과 ② 화자의 의도가 맞았는지, 읽고 난 감상과 생각. 동의하지 않는 부분은 왜 그런지도 적어 주세요."
              rows={10}
              {...reflection}
            />
          ) : (
            <Locked title="③ 나의 생각">피드백 A 를 받은 뒤에 열립니다.</Locked>
          )}

          {thirdOpen &&
            (fbB?.status === "done" ? (
              <FeedbackBView
                fb={fbB}
                stale={staleFields(fbB, current, ["purpose", "intent", "reflection"])}
                busy={asking || unsaved}
                onRerun={() => ask("B")}
              />
            ) : (
              <FeedbackPending
                stage="B"
                fb={fbB}
                ready={aSeen && reflection.value.trim() !== ""}
                busy={asking || unsaved}
                hint={
                  aSeen
                    ? "③을 쓰면 마지막 피드백으로 생각의 흐름을 그리고, 무의식적으로 따라간 생각, 부족한 점과 더 발전시킬 점, 다음에 해 볼 연습을 추천해 줍니다."
                    : "피드백 A 를 받은 뒤에 받을 수 있어요."
                }
                onRequest={() => ask("B")}
              />
            ))}
        </section>
      </div>
    </HighlightContext.Provider>
  );
}

function Step({ done, children }: { done: boolean; children: ReactNode }) {
  return (
    <li
      style={{
        padding: "6px 12px",
        borderRadius: 999,
        ...(done
          ? { background: "var(--fg)", color: "var(--bg)" }
          : { border: "1px dashed var(--border-strong)", color: "var(--muted)" }),
      }}
    >
      {children}
    </li>
  );
}

function Source({
  entry,
  onSaved,
  marks,
  active,
  bodyRef,
  onMark,
}: {
  entry: Entry;
  onSaved: (text: string) => void;
  marks: Mark[];
  active: string;
  bodyRef: React.RefObject<HTMLDivElement | null>;
  onMark: (m: Mark) => void;
}) {
  const paras = entry.text ? paragraphs(entry.text) : [];
  const kinds = new Set(marks.map((m) => m.kind));
  const runes = countRunes(entry.text);
  const [draft, setDraft] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const save = async () => {
    if (draft === null) return;
    setSaving(true);
    setSaveError("");
    try {
      await api.updateSource(entry.id, draft);
      onSaved(draft.trim());
      setDraft(null);
    } catch (e) {
      setSaveError(e instanceof ApiError ? e.message : "저장하지 못했어요");
    } finally {
      setSaving(false);
    }
  };
  const meta =
    entry.kind === "url"
      ? entry.site
      : entry.kind === "pdf"
        ? `PDF · ${entry.pages ?? "?"}쪽`
        : "붙여넣기";
  return (
    <article
      aria-label="원문"
      className="card"
      style={{ flex: "1 1 460px", minWidth: 0, position: "sticky", top: 24 }}
    >
      <div
        style={{
          display: "flex",
          justifyContent: "space-between",
          alignItems: "center",
          gap: 12,
          padding: "12px 20px",
          borderBottom: "1px solid var(--border)",
        }}
      >
        <span
          style={{
            display: "flex",
            alignItems: "center",
            gap: 8,
            fontSize: 12,
            color: "var(--muted)",
            fontFamily: "var(--mono)",
          }}
        >
          <KindBadge kind={entry.kind} /> {meta} · {runes.toLocaleString()}자 · 약 {minutes(runes)}
          분 · {shortDate(entry.created_at)}
        </span>
        {entry.kind === "url" && entry.url && (
          <a
            href={entry.url}
            target="_blank"
            rel="noreferrer noopener"
            style={{ fontSize: 13, color: "var(--blue)" }}
          >
            원본 열기 ↗
          </a>
        )}
        <span style={{ display: "flex", gap: 14, alignItems: "center" }}>
          {entry.has_file && (
            <a
              href={`/api/entries/${entry.id}/file`}
              target="_blank"
              rel="noreferrer"
              style={{ fontSize: 13, color: "var(--blue)" }}
            >
              PDF 열기 ↗
            </a>
          )}
          {draft === null && (
            <button
              type="button"
              onClick={() => setDraft(entry.text)}
              style={{
                border: 0,
                background: "none",
                padding: 0,
                color: "var(--blue)",
                fontSize: 13,
                cursor: "pointer",
              }}
            >
              원문 고치기
            </button>
          )}
        </span>
      </div>
      {marks.length > 0 && <Legend kinds={kinds} />}
      <div ref={bodyRef} style={{ padding: "24px 28px", maxHeight: "70vh", overflowY: "auto" }}>
        <h2
          style={{
            margin: 0,
            fontSize: 22,
            fontWeight: 600,
            letterSpacing: "-0.02em",
            lineHeight: 1.35,
          }}
        >
          {entry.title}
        </h2>
        {draft !== null ? (
          <div style={{ marginTop: 16 }}>
            <p style={{ margin: "0 0 8px", fontSize: 13, color: "var(--muted)" }}>
              빠진 그림이나 표를 넣고 글을 다듬을 수 있어요. 저장하면 AI 도 고친 원문과 그림을
              봅니다. 이미 받은 피드백의 형광 표시는 바뀐 글에서 다시 찾아요.
            </p>
            <RichEditor
              id="source-editor"
              value={draft}
              onChange={setDraft}
              minRows={16}
              pdf={
                entry.kind === "pdf" && entry.has_file && entry.pages
                  ? { entryId: entry.id, pages: entry.pages }
                  : undefined
              }
            />
            <div style={{ display: "flex", gap: 8, marginTop: 12, alignItems: "center" }}>
              <button
                type="button"
                className="btn btn-primary"
                onClick={save}
                disabled={saving || draft.trim() === ""}
              >
                {saving ? "저장 중…" : "원문 저장"}
              </button>
              <button
                type="button"
                className="btn"
                onClick={() => {
                  setDraft(null);
                  setSaveError("");
                }}
                disabled={saving}
              >
                취소
              </button>
              {saveError && (
                <span role="alert" style={{ color: "var(--red)", fontSize: 13 }}>
                  {saveError}
                </span>
              )}
            </div>
          </div>
        ) : paras.length === 0 ? (
          <p style={{ marginTop: 16, color: "var(--fg-2)", fontSize: 14, lineHeight: 1.7 }}>
            이 PDF 에서는 텍스트를 뽑지 못했어요 (스캔본이거나 글꼴 문제). 위의 "PDF 열기"로 원본을
            보며 쓰세요. AI 는 PDF 를 그대로 읽습니다.
          </p>
        ) : (
          paras.map(([from, to]) => {
            const img = imageOf(entry.text.slice(from, to));
            if (img) return <Figure key={from} {...img} />;
            return (
              <p
                key={from}
                style={{
                  margin: "16px 0 0",
                  fontSize: 15,
                  lineHeight: 1.85,
                  color: "var(--fg-2)",
                  whiteSpace: "pre-wrap",
                }}
              >
                {pieces(entry.text, from, to, marks).map((pc, k) =>
                  pc.marks.length === 0 ? (
                    pc.text
                  ) : (
                    <Highlight key={k} piece={pc} active={active} onMark={onMark} />
                  ),
                )}
              </p>
            );
          })
        )}
      </div>
    </article>
  );
}

function FieldEditor({
  entryId,
  field,
  label,
  hint,
  rows,
  value,
  change,
  version,
  flush,
}: {
  entryId: number;
  field: Field;
  label: string;
  hint: string;
  rows: number;
  value: string;
  change: (v: string) => void;
  version: number;
  flush: () => void;
}) {
  const [history, setHistory] = useState<Text[] | null>(null);
  const id = `field-${field}`;
  return (
    <div>
      <div
        style={{
          display: "flex",
          justifyContent: "space-between",
          alignItems: "baseline",
          gap: 12,
        }}
      >
        <label htmlFor={id} style={{ fontSize: 18, fontWeight: 600, letterSpacing: "-0.01em" }}>
          {label}
        </label>
        <span
          style={{
            display: "flex",
            gap: 12,
            alignItems: "baseline",
            fontFamily: "var(--mono)",
            fontSize: 12,
            color: "var(--muted)",
          }}
        >
          {countRunes(value)}자
          {version > 1 && (
            <button
              type="button"
              onClick={async () => setHistory(history ? null : await api.versions(entryId, field))}
              style={{
                border: 0,
                background: "none",
                padding: 0,
                color: "var(--blue)",
                font: "inherit",
                cursor: "pointer",
              }}
              aria-expanded={history !== null}
            >
              버전 {version} · 기록
            </button>
          )}
        </span>
      </div>
      <p style={{ margin: "6px 0 0", fontSize: 14, color: "var(--muted)" }}>{hint}</p>
      <RichEditor
        id={id}
        value={value}
        onChange={change}
        onBlur={flush}
        minRows={rows}
        style={{ marginTop: 12 }}
      />
      {history && (
        <div
          className="card rise"
          style={{ marginTop: 8, padding: 16, display: "flex", flexDirection: "column", gap: 12 }}
        >
          {history.map((t) => (
            <div key={t.version}>
              <div style={{ fontFamily: "var(--mono)", fontSize: 12, color: "var(--muted)" }}>
                버전 {t.version} · {new Date(t.updated_at).toLocaleString()}
              </div>
              {t.body ? (
                <RichText
                  text={t.body}
                  style={{ marginTop: 4, fontSize: 14, lineHeight: 1.6, color: "var(--fg-2)" }}
                />
              ) : (
                <p style={{ margin: "4px 0 0", fontSize: 14, color: "var(--fg-2)" }}>(비어 있음)</p>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function Locked({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        gap: 14,
        padding: "16px 18px",
        border: "1px dashed var(--border-strong)",
        borderRadius: 8,
        background: "var(--surface)",
      }}
    >
      <svg width="20" height="20" viewBox="0 0 20 20" aria-hidden="true" style={{ flex: "none" }}>
        <rect
          x="4"
          y="9"
          width="12"
          height="8"
          rx="1.5"
          fill="none"
          stroke="var(--muted)"
          strokeWidth="1.5"
        />
        <path d="M7 9V6.5a3 3 0 0 1 6 0V9" fill="none" stroke="var(--muted)" strokeWidth="1.5" />
      </svg>
      <div>
        <div style={{ fontSize: 14, fontWeight: 500 }}>{title}</div>
        <div style={{ marginTop: 2, fontSize: 13, color: "var(--muted)", lineHeight: 1.6 }}>
          {children}
        </div>
      </div>
    </div>
  );
}

const MARK_ORDER = { finding: 0, missed: 1, intent: 2 } as const;

/** One highlighted run of text; overlapping marks nest, findings outermost. */
function Highlight({
  piece,
  active,
  onMark,
}: {
  piece: Piece;
  active: string;
  onMark: (m: Mark) => void;
}) {
  const sorted = [...piece.marks].sort((p, q) => MARK_ORDER[p.kind] - MARK_ORDER[q.kind]);
  let node: ReactNode = piece.text;
  for (let i = sorted.length - 1; i >= 0; i--) {
    const m = sorted[i];
    node = (
      <mark
        key={m.id}
        data-mark={m.id}
        className={`hl hl-${m.kind}${active === m.id ? " active" : ""}`}
        title={m.label}
        // Findings lead to their card (by mouse or keyboard); the innermost mark takes the click.
        {...(m.kind === "finding" && {
          role: "button",
          tabIndex: 0,
          "aria-label": `지적 ${m.n}: ${m.label}`,
          onClick: (e: React.MouseEvent) => {
            e.stopPropagation();
            onMark(m);
          },
          onKeyDown: (e: React.KeyboardEvent) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              e.stopPropagation();
              onMark(m);
            }
          },
        })}
      >
        {node}
        {/* The finding's number goes after the last piece of its passage. */}
        {m.n !== undefined && piece.end === m.end && <sup aria-label={`지적 ${m.n}`}>{m.n}</sup>}
      </mark>
    );
  }
  return node;
}

const LEGEND = {
  finding: { label: "지적의 근거", className: "hl hl-finding" },
  missed: { label: "내가 놓친 것", className: "hl hl-missed" },
  intent: { label: "글의 의도 근거", className: "hl hl-intent" },
} as const;

function Legend({ kinds }: { kinds: Set<Mark["kind"]> }) {
  return (
    <div
      style={{
        display: "flex",
        gap: 14,
        flexWrap: "wrap",
        padding: "10px 20px",
        borderBottom: "1px solid var(--border)",
        fontSize: 12,
        color: "var(--muted)",
      }}
    >
      {(Object.keys(LEGEND) as Mark["kind"][])
        .filter((k) => kinds.has(k))
        .map((k) => (
          <span key={k}>
            <mark className={LEGEND[k].className} style={{ cursor: "default" }}>
              {LEGEND[k].label}
            </mark>
          </span>
        ))}
      <span>· 노란 표시를 누르면 (Enter 도 됨) 해당 지적으로 갑니다</span>
    </div>
  );
}
