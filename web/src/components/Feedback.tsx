import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { useHighlights } from "../highlight";
import { GrowthPoints, Practices, Unconscious } from "./Closing";
import { ThoughtFlow } from "./ThoughtFlow";
import {
  api,
  ApiError,
  type Feedback,
  type FeedbackState,
  type Field,
  type Finding,
  type FindingStatus,
  type ResultA,
  type ResultB,
  type Stage,
} from "../api";

const POLL_MS = 3000;

/**
 * Loads the entry's feedback and polls while a run is going (or while a fresh entry waits for
 * its category suggestion).
 */
export function useFeedback(entryId: number, waitSuggestion: boolean) {
  const [state, setState] = useState<FeedbackState | null>(null);
  const [error, setError] = useState("");
  // One polling chain at a time; start() replaces it. Nothing polls once the page is gone:
  // a chain checks `alive` after every await, and start() does nothing after unmount.
  const chain = useRef<{ alive: boolean; timer?: ReturnType<typeof setTimeout> }>({
    alive: false,
  });
  const mounted = useRef(false);
  // Waiting for the category suggestion: at most 10 polls per page visit, not per reload.
  const suggestionPolls = useRef(0);

  const stop = () => {
    chain.current.alive = false;
    clearTimeout(chain.current.timer);
  };

  const start = useCallback(async (): Promise<void> => {
    stop();
    if (!mounted.current) return;
    const me: { alive: boolean; timer?: ReturnType<typeof setTimeout> } = { alive: true };
    chain.current = me;
    const load = async (): Promise<void> => {
      try {
        const s = await api.feedback(entryId);
        if (!me.alive) return;
        setState(s);
        setError("");
        const running = s.a?.status === "running" || s.b?.status === "running";
        const waiting = waitSuggestion && !s.suggestion && suggestionPolls.current < 10;
        if (running || waiting) {
          if (!running) suggestionPolls.current++;
          me.timer = setTimeout(load, POLL_MS);
        }
      } catch (e) {
        if (!me.alive) return;
        setError(e instanceof ApiError ? e.message : "피드백을 불러오지 못했습니다");
        me.timer = setTimeout(load, POLL_MS * 3);
      }
    };
    return load();
  }, [entryId, waitSuggestion]);

  useEffect(() => {
    mounted.current = true;
    void start();
    return () => {
      mounted.current = false;
      stop();
    };
  }, [start]);

  const request = useCallback(
    async (stage: Stage) => {
      await api.requestFeedback(entryId, stage);
      await start();
    },
    [entryId, start],
  );

  return { state, error, reload: start, request };
}

const FIELD_LABEL: Record<Field, string> = {
  purpose: "①",
  intent: "화자의 의도",
  reflection: "②",
};
const MATCH: Record<string, string> = {
  close: "글의 의도와 거의 같음",
  partial: "글의 의도와 일부만 같음",
  different: "글의 의도와 다르게 읽음",
};
const FIT: Record<string, string> = {
  fit: "글의 의도와 맞음",
  partial: "글의 의도와 일부만 맞음",
  misfit: "글의 의도와 맞지 않음",
};

// ---- shared pieces ----

export function Card({
  label,
  title,
  children,
}: {
  label: string;
  title: string;
  children: ReactNode;
}) {
  return (
    <section className="card rise" aria-label={label} style={{ padding: 24 }}>
      <div
        style={{
          fontFamily: "var(--mono)",
          fontSize: 12,
          color: "var(--muted)",
          textTransform: "uppercase",
          letterSpacing: "0.04em",
        }}
      >
        {label}
      </div>
      <h3 style={{ margin: "6px 0 0", fontSize: 18, fontWeight: 600, letterSpacing: "-0.01em" }}>
        {title}
      </h3>
      {children}
    </section>
  );
}

function Block({ title, children, tone }: { title: string; children: ReactNode; tone?: string }) {
  return (
    <div style={{ marginTop: 20 }}>
      <div style={{ fontSize: 13, fontWeight: 600, color: tone ?? "var(--fg)" }}>{title}</div>
      <div style={{ marginTop: 6, fontSize: 14, lineHeight: 1.7, color: "var(--fg-2)" }}>
        {children}
      </div>
    </div>
  );
}

function Quote({ children, mine }: { children: ReactNode; mine?: boolean }) {
  return (
    <blockquote
      style={{
        margin: "6px 0 0",
        padding: "6px 12px",
        borderLeft: `2px solid ${mine ? "var(--blue)" : "var(--border-strong)"}`,
        color: "var(--fg-2)",
        fontSize: 14,
        lineHeight: 1.6,
      }}
    >
      「{children}」
    </blockquote>
  );
}

function Meta({ fb }: { fb: Feedback<unknown> }) {
  const parts = [
    fb.model,
    fb.effort,
    fb.duration_ms ? `${Math.round(fb.duration_ms / 1000)}초` : "",
    fb.input_tokens ? `입력 ${fb.input_tokens.toLocaleString()}` : "",
    fb.output_tokens ? `출력 ${fb.output_tokens.toLocaleString()} 토큰` : "",
  ].filter(Boolean);
  return (
    <div style={{ marginTop: 20, fontFamily: "var(--mono)", fontSize: 11, color: "var(--muted)" }}>
      {parts.join(" · ")}
    </div>
  );
}

/** A run in progress, failed, or not started yet. */
/** B is now the one feedback; A only exists on entries written the old way. */
export const stageName = (stage: Stage) => (stage === "B" ? "피드백" : `피드백 ${stage}`);

export function FeedbackPending({
  stage,
  fb,
  ready,
  hint,
  busy,
  onRequest,
}: {
  stage: Stage;
  fb: Feedback<unknown> | null;
  ready: boolean;
  hint: string;
  busy: boolean;
  onRequest: () => void;
}) {
  const [now, setNow] = useState(() => Date.now());
  const running = fb?.status === "running";
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [running]);

  if (running) {
    const secs = Math.max(0, Math.round((now - Date.parse(fb.created_at)) / 1000));
    return (
      <div
        role="status"
        className="card"
        style={{ padding: "18px 20px", display: "flex", alignItems: "center", gap: 14 }}
      >
        <span className="pulse" aria-hidden="true" />
        <div>
          <div style={{ fontSize: 14, fontWeight: 500 }}>
            {stageName(stage)} 를 만드는 중… <span style={{ color: "var(--muted)" }}>{secs}초</span>
          </div>
          <div style={{ marginTop: 2, fontSize: 13, color: "var(--muted)" }}>
            AI 가 원문을 읽고 내 글과 비교하고 있어요. 보통 1~3분 걸리고, 다른 화면에 가도 계속
            돕니다.
          </div>
        </div>
      </div>
    );
  }
  return (
    <div
      className="card"
      style={{ padding: "18px 20px", display: "flex", alignItems: "center", gap: 16 }}
    >
      <div style={{ flex: 1 }}>
        <div style={{ fontSize: 14, fontWeight: 500 }}>{stageName(stage)}</div>
        <div
          style={{
            marginTop: 2,
            fontSize: 13,
            color: fb?.status === "failed" ? "var(--red)" : "var(--muted)",
            lineHeight: 1.6,
          }}
          role={fb?.status === "failed" ? "alert" : undefined}
        >
          {fb?.status === "failed" ? `받지 못했어요 · ${fb.error}` : hint}
        </div>
      </div>
      <button className="btn btn-primary" disabled={!ready || busy} onClick={onRequest}>
        {fb?.status === "failed" ? "다시 시도" : `${stageName(stage)} 받기`}
      </button>
    </div>
  );
}

function Findings({ findings }: { findings: Finding[] }) {
  if (findings.length === 0) return null;
  return (
    <Block title="짚어 본 사고 패턴">
      <div style={{ fontSize: 13, color: "var(--muted)" }}>
        판정이 아니라 가설이에요. 맞다고 하면 그 패턴을 추적하고, 아니라고 하면 반론을 남겨 다음
        분석에 함께 보냅니다.
      </div>
      <div style={{ display: "flex", flexDirection: "column", gap: 12, marginTop: 12 }}>
        {findings.map((f) => (
          <FindingCard key={f.id} finding={f} />
        ))}
      </div>
    </Block>
  );
}

/** "경제 글에서 3번째": how often this pattern was accepted before. */
export function recurrenceLabel(r: Finding["recurrence"]): string {
  if (!r) return "";
  if (r.before_in_category > 0 && r.category)
    return `${r.category} 글에서 ${r.before_in_category + 1}번째`;
  if (r.before > 0) return `${r.before + 1}번째`;
  return "";
}

const STATUS_LABEL: Record<FindingStatus, string> = {
  proposed: "",
  accepted: "맞다고 답함",
  rejected: "아니라고 답함",
};

export function FindingCard({ finding: f }: { finding: Finding }) {
  const [status, setStatus] = useState<FindingStatus>(f.status);
  const [note, setNote] = useState(f.note ?? "");
  const [writing, setWriting] = useState(false);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const again = recurrenceLabel(f.recurrence);
  const { numberOf, showInSource } = useHighlights();
  const n = numberOf(f.id);

  async function decide(next: FindingStatus, text = "") {
    setSaving(true);
    setError("");
    try {
      await api.decideFinding(f.id, next, text);
      setStatus(next);
      if (text) setNote(text); // undo keeps the rebuttal; "아니다" again shows it
      setWriting(false);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "저장하지 못했습니다");
    } finally {
      setSaving(false);
    }
  }

  return (
    <article
      id={`finding-${f.id}`}
      aria-label={`지적: ${f.pattern_name}`}
      style={{
        padding: 14,
        border: `1px solid ${status === "accepted" ? "var(--green)" : "var(--border)"}`,
        borderRadius: 8,
        opacity: status === "rejected" ? 0.75 : 1,
      }}
    >
      <div style={{ display: "flex", gap: 8, alignItems: "baseline", flexWrap: "wrap" }}>
        {n !== undefined && (
          <span
            aria-hidden="true"
            style={{
              padding: "0 6px",
              borderRadius: 999,
              background: "var(--mark)",
              color: "var(--bg)",
              font: "600 11px/1.6 var(--mono)",
            }}
          >
            {n}
          </span>
        )}
        <strong style={{ fontSize: 14 }}>{f.pattern_name}</strong>
        <span style={{ fontFamily: "var(--mono)", fontSize: 11, color: "var(--muted)" }}>
          {FIELD_LABEL[f.field] ?? ""} · 확신 {Math.round(f.confidence * 100)}%
        </span>
        {again && (
          <span
            style={{
              fontSize: 12,
              padding: "1px 8px",
              borderRadius: 999,
              border: "1px solid var(--orange)",
              color: "var(--orange)",
            }}
          >
            {again}
          </span>
        )}
      </div>
      <Quote mine>{f.quote_user}</Quote>
      <p style={{ margin: "8px 0 0", fontSize: 14, lineHeight: 1.7 }}>{f.explanation}</p>
      {f.quote_source && (
        <div style={{ marginTop: 6, fontSize: 13, color: "var(--muted)" }}>
          원문{f.source_verified === null ? " (PDF · 위치 확인 못 함)" : ""}
          {n !== undefined && (
            <button
              type="button"
              onClick={() => showInSource(f.id)}
              style={{
                marginLeft: 8,
                border: 0,
                background: "none",
                padding: 0,
                color: "var(--mark)",
                font: "inherit",
                cursor: "pointer",
              }}
            >
              원문에서 보기 ↗
            </button>
          )}
          <Quote>{f.quote_source}</Quote>
        </div>
      )}
      {f.question && (
        <p style={{ margin: "8px 0 0", fontSize: 14, color: "var(--fg)" }}>→ {f.question}</p>
      )}
      {f.suggestion && (
        <p style={{ margin: "6px 0 0", fontSize: 13, color: "var(--muted)" }}>
          고쳐 보기: {f.suggestion}
        </p>
      )}
      {f.fix && (f.fix.method || f.fix.drill) && (
        <div
          aria-label="고치는 방법"
          style={{
            marginTop: 10,
            padding: "10px 12px",
            borderLeft: "2px solid var(--blue)",
            background: "var(--surface-2)",
            borderRadius: 4,
            fontSize: 13,
            lineHeight: 1.65,
          }}
        >
          {f.fix.method && (
            <div>
              <span style={{ color: "var(--blue)", fontWeight: 600 }}>고치는 방법 · </span>
              {f.fix.method}
            </div>
          )}
          {f.fix.drill && (
            <div style={{ marginTop: f.fix.method ? 6 : 0 }}>
              <span style={{ color: "var(--blue)", fontWeight: 600 }}>지금 해 보기 · </span>
              {f.fix.drill}
            </div>
          )}
        </div>
      )}

      {status === "proposed" && !writing && (
        <div style={{ display: "flex", gap: 8, marginTop: 12 }}>
          <button className="btn" disabled={saving} onClick={() => decide("accepted")}>
            맞다
          </button>
          <button className="btn" disabled={saving} onClick={() => setWriting(true)}>
            아니다
          </button>
        </div>
      )}
      {writing && (
        <form
          style={{ marginTop: 12 }}
          onSubmit={(e) => {
            e.preventDefault();
            if (note.trim()) void decide("rejected", note);
          }}
        >
          <label htmlFor={`note-${f.id}`} style={{ fontSize: 13, color: "var(--fg-2)" }}>
            왜 아닌가요? 이 반론은 다음 분석에 함께 보냅니다.
          </label>
          <textarea
            id={`note-${f.id}`}
            rows={3}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            style={{
              marginTop: 6,
              width: "100%",
              padding: 10,
              border: "1px solid var(--border-strong)",
              borderRadius: 8,
              fontSize: 14,
              lineHeight: 1.6,
            }}
          />
          <div style={{ display: "flex", gap: 8, marginTop: 8 }}>
            <button className="btn btn-primary" disabled={saving || !note.trim()} type="submit">
              반론 남기기
            </button>
            <button className="btn" type="button" onClick={() => setWriting(false)}>
              취소
            </button>
          </div>
        </form>
      )}
      {status !== "proposed" && (
        <div
          style={{
            display: "flex",
            gap: 12,
            alignItems: "baseline",
            marginTop: 12,
            fontSize: 13,
            flexWrap: "wrap",
          }}
        >
          <span style={{ color: status === "accepted" ? "var(--green)" : "var(--fg-2)" }}>
            {STATUS_LABEL[status]}
          </span>
          {status === "rejected" && note && (
            <span style={{ color: "var(--muted)", flex: 1 }}>반론: {note}</span>
          )}
          <button
            type="button"
            disabled={saving}
            onClick={() => decide("proposed")}
            style={{
              border: 0,
              background: "none",
              padding: 0,
              color: "var(--blue)",
              font: "inherit",
              cursor: "pointer",
            }}
          >
            답 바꾸기
          </button>
        </div>
      )}
      {error && (
        <p role="alert" style={{ margin: "8px 0 0", color: "var(--red)", fontSize: 13 }}>
          {error}
        </p>
      )}
    </article>
  );
}

/** "You edited ①② since this feedback": shown above a finished feedback. */
function Stale({ fields, onRerun, busy }: { fields: string; onRerun: () => void; busy: boolean }) {
  return (
    <div
      style={{
        marginTop: 16,
        padding: "10px 14px",
        borderRadius: 8,
        background: "var(--surface)",
        border: "1px solid var(--border)",
        fontSize: 13,
        display: "flex",
        gap: 12,
        alignItems: "center",
      }}
    >
      <span style={{ flex: 1, color: "var(--fg-2)" }}>
        이 피드백 뒤에 {fields}를 고쳤어요. 고친 글로 다시 받을 수 있어요.
      </span>
      <button
        className="btn"
        style={{ height: 30, fontSize: 13 }}
        disabled={busy}
        onClick={onRerun}
      >
        다시 받기
      </button>
    </div>
  );
}

export function staleFields(
  fb: Feedback<unknown>,
  current: Partial<Record<Field, string>>,
  fields: Field[],
) {
  return fields
    .filter((f) => (fb.texts[f] ?? "").trim() !== (current[f] ?? "").trim())
    .map((f) => FIELD_LABEL[f])
    .join("");
}

// ---- A ----

export function FeedbackAView({
  fb,
  stale,
  busy,
  onRerun,
}: {
  fb: Feedback<ResultA>;
  stale: string;
  busy: boolean;
  /** Absent: read-only (feedback A is no longer asked for). */
  onRerun?: () => void;
}) {
  const r = fb.result;
  if (!r) return null;
  return (
    <Card label="피드백 A" title="내 읽기와 글의 의도 사이">
      {stale && onRerun && <Stale fields={stale} onRerun={onRerun} busy={busy} />}
      <Block title="글이 말하는 것 · AI">
        {r.author_intent}
        {r.author_quotes.map((q, i) => (
          <Quote key={i}>{q}</Quote>
        ))}
      </Block>
      <Block title={`내가 읽은 의도 — ${MATCH[r.reading.match] ?? r.reading.match}`}>
        {r.reading.missed.length === 0 &&
          r.reading.added.length === 0 &&
          "크게 놓치거나 덧붙인 점은 없어요."}
        {r.reading.missed.map((p, i) => (
          <div key={`m${i}`} style={{ marginTop: 8 }}>
            <span style={{ color: "var(--orange)" }}>놓친 것 · </span>
            {p.point}
            {p.source_quote && <Quote>{p.source_quote}</Quote>}
          </div>
        ))}
        {r.reading.added.map((p, i) => (
          <div key={`a${i}`} style={{ marginTop: 8 }}>
            <span style={{ color: "var(--orange)" }}>덧붙인 것 · </span>
            {p.point}
            {p.my_quote && <Quote mine>{p.my_quote}</Quote>}
          </div>
        ))}
      </Block>
      <Block title={`나의 목적 ① — ${FIT[r.purpose.fit] ?? r.purpose.fit}`}>
        <div>
          <span style={{ color: r.purpose.valid ? "var(--green)" : "var(--red)" }}>
            {r.purpose.valid ? "타당해요" : "다시 볼 필요가 있어요"} ·{" "}
          </span>
          {r.purpose.reasoning}
        </div>
        {r.purpose.problem && <div style={{ marginTop: 8 }}>문제: {r.purpose.problem}</div>}
        {r.purpose.suggestion && (
          <div style={{ marginTop: 8, color: "var(--fg)" }}>고쳐 보기: {r.purpose.suggestion}</div>
        )}
      </Block>
      <Findings findings={fb.findings} />
      {r.next_focus && (
        <Block title="나의 생각을 쓰기 전에" tone="var(--blue)">
          {r.next_focus}
        </Block>
      )}
      <Meta fb={fb} />
    </Card>
  );
}

// ---- B ----

export function FeedbackBView({
  fb,
  stale,
  busy,
  onRerun,
}: {
  fb: Feedback<ResultB>;
  stale: string;
  busy: boolean;
  onRerun: () => void;
}) {
  const r = fb.result;
  if (!r) return null;
  return (
    <Card label="피드백" title="생각의 흐름과 더 정확하고 빠르게 추론하는 연습">
      {stale && <Stale fields={stale} onRerun={onRerun} busy={busy} />}
      {r.purpose?.fit && (
        <Block title={`나의 목적 ① — ${FIT[r.purpose.fit] ?? r.purpose.fit}`}>
          <div>
            <span style={{ color: r.purpose.valid ? "var(--green)" : "var(--red)" }}>
              {r.purpose.valid ? "타당해요" : "다시 볼 필요가 있어요"} ·{" "}
            </span>
            {r.purpose.reasoning}
          </div>
          {r.purpose.problem && <div style={{ marginTop: 8 }}>문제: {r.purpose.problem}</div>}
          {r.purpose.suggestion && (
            <div style={{ marginTop: 8, color: "var(--fg)" }}>
              고쳐 보기: {r.purpose.suggestion}
            </div>
          )}
        </Block>
      )}
      <Unconscious steps={r.unconscious ?? []} />
      {r.claims.length > 0 ? (
        <>
          <ThoughtFlow fb={fb} />
          <details style={{ marginTop: 16 }}>
            <summary style={{ cursor: "pointer", fontSize: 13, color: "var(--fg-2)" }}>
              주장별로 자세히 (내 글의 인용 포함)
            </summary>
            {r.claims.map((c, i) => (
              <Block key={i} title={`주장 ${i + 1}`}>
                <div style={{ color: "var(--fg)" }}>{c.claim}</div>
                <Quote mine>{c.my_quote}</Quote>
                {c.evidence.length > 0 && (
                  <div style={{ marginTop: 8 }}>
                    근거
                    <ul style={{ margin: "4px 0 0", paddingLeft: 20 }}>
                      {c.evidence.map((e, j) => (
                        <li key={j}>{e}</li>
                      ))}
                    </ul>
                  </div>
                )}
                {c.hidden_premises.length > 0 && (
                  <div style={{ marginTop: 8 }}>
                    <span style={{ color: "var(--orange)" }}>숨은 전제</span>
                    <ul style={{ margin: "4px 0 0", paddingLeft: 20 }}>
                      {c.hidden_premises.map((e, j) => (
                        <li key={j}>{e}</li>
                      ))}
                    </ul>
                  </div>
                )}
              </Block>
            ))}
          </details>
        </>
      ) : (
        <Block title="요약">{r.summary}</Block>
      )}
      {r.gaps.length > 0 && (
        <Block title="논리의 빈틈">
          {r.gaps.map((g, i) => (
            <div key={i} style={{ marginTop: i ? 10 : 0 }}>
              {g.point}
              {g.my_quote && <Quote mine>{g.my_quote}</Quote>}
            </div>
          ))}
        </Block>
      )}
      {r.drift.length > 0 && (
        <Block title="① 과 어긋나는 곳">
          {r.drift.map((d, i) => (
            <div key={i} style={{ marginTop: i ? 10 : 0 }}>
              {d.point}
              <Quote mine>
                {FIELD_LABEL[d.earlier_field]} {d.earlier_quote}
              </Quote>
              <Quote mine>② {d.my_quote}</Quote>
            </div>
          ))}
        </Block>
      )}
      {r.past_conflicts.length > 0 && (
        <Block title="과거의 나와 어긋나는 곳">
          {r.past_conflicts.map((c, i) => (
            <div key={i} style={{ marginTop: i ? 12 : 0 }}>
              <span style={{ fontFamily: "var(--mono)", fontSize: 12, color: "var(--muted)" }}>
                {c.date}
              </span>{" "}
              <Link to={`/entries/${c.entry_id}`} style={{ color: "var(--blue)" }}>
                {c.title}
              </Link>
              에서는
              <Quote mine>{c.earlier_quote}</Quote>
              라고 썼어요. 이번에는
              <Quote mine>{c.my_quote}</Quote>
              <div style={{ marginTop: 6, color: "var(--fg)" }}>{c.question}</div>
            </div>
          ))}
        </Block>
      )}
      <GrowthPoints weaknesses={r.weaknesses ?? []} strengths={r.strengths ?? []} />
      <Findings findings={fb.findings} />
      {r.practices ? (
        <Practices practices={r.practices} />
      ) : (
        r.practice?.text && (
          <Block title="다음 글에서 해 볼 것" tone="var(--blue)">
            {r.practice.text}
          </Block>
        )
      )}
      <Meta fb={fb} />
    </Card>
  );
}
