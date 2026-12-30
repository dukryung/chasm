import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import {
  api,
  ApiError,
  type Judgment,
  type Outcome,
  type Prediction,
  type PredictionKind,
  type PredictionReview,
  type Reasoning,
} from "../api";

const POLL_MS = 3000;

export const KIND: Record<PredictionKind, string> = {
  prediction: "예측",
  guess: "추측",
  assumption: "가정",
};

export const OUTCOME: Record<Outcome, string> = {
  right: "맞음",
  partial: "일부 맞음",
  wrong: "틀림",
  unknown: "판단 불가",
};

const REASONING: Record<Reasoning, string> = { sound: "타당했다", flawed: "문제가 있었다" };

const HELD = { held: "버팀", failed: "무너짐", unclear: "알 수 없음" } as const;

/** Outcome and reasoning together: skill, luck, bad luck, or something to learn. */
export function quadrant(
  outcome: string,
  reasoning: string,
): { label: string; tone: string } | null {
  if (outcome === "right" && reasoning === "sound") return { label: "실력", tone: "var(--green)" };
  if (outcome === "right" && reasoning === "flawed") return { label: "운", tone: "var(--orange)" };
  if (outcome === "wrong" && reasoning === "sound") return { label: "불운", tone: "var(--blue)" };
  if (outcome === "wrong" && reasoning === "flawed")
    return { label: "배울 것", tone: "var(--red)" };
  return null;
}

/** "D-12", "오늘", "3일 지남" from a YYYY-MM-DD date. */
export function dday(date: string, today = new Date()): string {
  if (!date) return "";
  const [y, m, d] = date.split("-").map(Number);
  const due = new Date(y, m - 1, d);
  const now = new Date(today.getFullYear(), today.getMonth(), today.getDate());
  const days = Math.round((due.getTime() - now.getTime()) / 86400000);
  if (days > 0) return `D-${days}`;
  if (days === 0) return "오늘";
  return `${-days}일 지남`;
}

function tomorrow(): string {
  const t = new Date();
  t.setDate(t.getDate() + 1);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
}

const errText = (e: unknown) => (e instanceof ApiError ? e.message : "요청에 실패했어요");

/**
 * The predictions, guesses and assumptions in ②: drafted by the feedback, made checkable and
 * confirmed by the user (then frozen), judged when their date comes, and reviewed by the AI.
 * `version` changes when a new feedback finishes, so its drafts are fetched again.
 */
export function Predictions({ entryId, version }: { entryId: number; version: string }) {
  const [list, setList] = useState<Prediction[] | null>(null);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);

  const load = useCallback(
    () =>
      api
        .predictions(entryId)
        .then((ps) => {
          setList(ps);
          setError("");
        })
        .catch(() => setError("예측을 불러오지 못했어요")),
    [entryId],
  );
  useEffect(() => {
    load();
  }, [load, version]);

  const running = list?.some((p) => p.review_status === "running") ?? false;
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(load, POLL_MS);
    return () => window.clearInterval(t);
  }, [running, load]);

  // From the library's "확인할 때가 된 예측" link (…#predictions): scroll here once loaded.
  const { hash } = useLocation();
  const box = useRef<HTMLElement>(null);
  const loaded = list !== null;
  useEffect(() => {
    if (loaded && hash === "#predictions") box.current?.scrollIntoView?.({ block: "start" });
  }, [loaded, hash]);

  const replace = (p: Prediction) =>
    setList((ps) => (ps ?? []).map((x) => (x.id === p.id ? p : x)));

  if (list === null) return error ? <p style={{ color: "var(--red)" }}>{error}</p> : null;

  return (
    <section
      id="predictions"
      ref={box}
      className="card rise"
      aria-label="예측 채점"
      style={{ padding: 24, scrollMarginTop: 80 }}
    >
      <div style={{ display: "flex", alignItems: "baseline", gap: 12, flexWrap: "wrap" }}>
        <div style={{ fontSize: 12, color: "var(--muted)", letterSpacing: ".04em" }}>예측</div>
        <h2 style={{ margin: 0, fontSize: 18, fontWeight: 600, flex: 1 }}>나중에 채점할 예측</h2>
        <button className="btn" onClick={() => setAdding((v) => !v)}>
          {adding ? "닫기" : "+ 직접 추가"}
        </button>
      </div>
      <p style={{ margin: "8px 0 0", fontSize: 13, lineHeight: 1.65, color: "var(--muted)" }}>
        ② 에 쓴 예측·추측·가정을 나중에 맞았는지 가릴 수 있는 문장으로 고정해 둡니다. 판정 기준과
        확인일, 확신(%)을 정해 확정하면 더는 고칠 수 없어요. 확인일이 되면 결과와 추론을 따로
        채점합니다.
      </p>
      {error && (
        <p role="alert" style={{ color: "var(--red)", fontSize: 14 }}>
          {error}
        </p>
      )}
      {adding && (
        <AddForm
          entryId={entryId}
          onAdded={(p) => {
            setList((ps) => [...(ps ?? []), p]);
            setAdding(false);
          }}
        />
      )}
      {list.length === 0 && !adding && (
        <p style={{ marginTop: 16, fontSize: 14, color: "var(--fg-2)" }}>
          피드백이 ② 에서 찾은 예측이 아직 없어요. 확인해 보고 싶은 예측이 있으면 직접 추가하세요.
        </p>
      )}
      {list.map((p) => (
        <PredictionCard
          key={p.id}
          p={p}
          onChange={replace}
          onGone={() => setList((ps) => (ps ?? []).filter((x) => x.id !== p.id))}
        />
      ))}
    </section>
  );
}

function AddForm({ entryId, onAdded }: { entryId: number; onAdded: (p: Prediction) => void }) {
  const [statement, setStatement] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  return (
    <form
      style={{ marginTop: 16, display: "flex", gap: 8 }}
      onSubmit={(e) => {
        e.preventDefault();
        if (!statement.trim() || busy) return;
        setBusy(true);
        api
          .addPrediction(entryId, { statement: statement.trim() })
          .then(onAdded)
          .catch((err) => setError(errText(err)))
          .finally(() => setBusy(false));
      }}
    >
      <input
        aria-label="새 예측 문장"
        value={statement}
        onChange={(e) => setStatement(e.target.value)}
        placeholder="예: 2027년 말까지 ○○의 매출이 ○○% 넘게 늘어난다"
        style={{ ...inputStyle, flex: 1 }}
      />
      <button className="btn btn-primary" disabled={!statement.trim() || busy}>
        추가
      </button>
      {error && <span style={{ color: "var(--red)", fontSize: 13 }}>{error}</span>}
    </form>
  );
}

const inputStyle = {
  width: "100%",
  padding: "8px 10px",
  border: "1px solid var(--border)",
  borderRadius: 6,
  fontSize: 14,
  lineHeight: 1.6,
} as const;

function Label({ children }: { children: ReactNode }) {
  return (
    <div style={{ fontSize: 12, color: "var(--muted)", marginTop: 12, marginBottom: 4 }}>
      {children}
    </div>
  );
}

function Pill({ children, tone }: { children: ReactNode; tone?: string }) {
  return (
    <span
      style={{
        fontSize: 12,
        padding: "2px 8px",
        borderRadius: 999,
        border: `1px solid ${tone ?? "var(--border-strong)"}`,
        color: tone ?? "var(--fg-2)",
        whiteSpace: "nowrap",
      }}
    >
      {children}
    </span>
  );
}

function PredictionCard({
  p,
  onChange,
  onGone,
}: {
  p: Prediction;
  onChange: (p: Prediction) => void;
  onGone: () => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const run = (f: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    f()
      .catch((e) => setError(errText(e)))
      .finally(() => setBusy(false));
  };
  const dismiss = () => {
    if (!window.confirm("이 예측을 뺄까요? 채점 대상에서 빠집니다.")) return;
    run(() => api.dismissPrediction(p.id).then(onGone));
  };

  return (
    <article
      aria-label={`${KIND[p.kind]}: ${p.statement}`}
      style={{ marginTop: 16, paddingTop: 16, borderTop: "1px solid var(--border)" }}
    >
      <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
        <Pill>{KIND[p.kind]}</Pill>
        {p.status === "draft" && <Pill tone="var(--orange)">확정 전</Pill>}
        {p.status === "open" && (
          <Pill tone="var(--blue)">
            확인일 {p.due_date} · {dday(p.due_date)}
          </Pill>
        )}
        {p.status === "judged" && <JudgedPills p={p} />}
        {p.confidence !== null && p.status !== "draft" && <Pill>확신 {p.confidence}%</Pill>}
      </div>
      {p.quote && (
        <blockquote
          style={{
            margin: "10px 0 0",
            padding: "4px 12px",
            borderLeft: "2px solid var(--blue)",
            color: "var(--fg-2)",
            fontSize: 13,
          }}
        >
          ② 「{p.quote}」
        </blockquote>
      )}
      {p.status === "draft" ? (
        <DraftForm p={p} busy={busy} run={run} onChange={onChange} onDismiss={dismiss} />
      ) : (
        <Frozen p={p} busy={busy} run={run} onChange={onChange} onDismiss={dismiss} />
      )}
      {error && (
        <p role="alert" style={{ margin: "8px 0 0", color: "var(--red)", fontSize: 13 }}>
          {error}
        </p>
      )}
    </article>
  );
}

function JudgedPills({ p }: { p: Prediction }) {
  const q = quadrant(p.outcome, p.reasoning);
  return (
    <>
      <Pill
        tone={
          p.outcome === "right" ? "var(--green)" : p.outcome === "wrong" ? "var(--red)" : undefined
        }
      >
        {OUTCOME[p.outcome as Outcome] ?? p.outcome}
      </Pill>
      {q && <Pill tone={q.tone}>{q.label}</Pill>}
    </>
  );
}

type Run = (f: () => Promise<unknown>) => void;

function DraftForm({
  p,
  busy,
  run,
  onChange,
  onDismiss,
}: {
  p: Prediction;
  busy: boolean;
  run: Run;
  onChange: (p: Prediction) => void;
  onDismiss: () => void;
}) {
  const [statement, setStatement] = useState(p.statement);
  const [criteria, setCriteria] = useState(p.criteria);
  const [due, setDue] = useState(p.due_date);
  const [confidence, setConfidence] = useState<number>(p.confidence ?? 50);
  const [touched, setTouched] = useState(p.confidence !== null);
  const ready = statement.trim() !== "" && criteria.trim() !== "" && due >= tomorrow() && touched;
  const [saveError, setSaveError] = useState("");
  // Saving as the user leaves a field runs on its own (not through run), so it never blocks
  // the 확정 click that caused the blur. 확정 waits for that save first, and once confirming has
  // begun a late draft reply no longer overwrites the card.
  const pending = useRef<Promise<unknown>>(Promise.resolve());
  const confirming = useRef(false);
  const keep = () => {
    pending.current = save()
      .then((np) => {
        if (confirming.current) return;
        setSaveError("");
        onChange(np);
      })
      .catch((e) => {
        if (!confirming.current) setSaveError(errText(e));
      });
  };
  const save = () =>
    api.editPrediction(p.id, {
      statement: statement.trim() || p.statement,
      criteria: criteria.trim(),
      due_date: due,
      ...(touched ? { confidence } : {}),
    });

  return (
    <div>
      {!p.checkable && p.ai_note && (
        <p style={{ margin: "10px 0 0", fontSize: 13, color: "var(--orange)", lineHeight: 1.6 }}>
          그대로는 채점할 수 없어요: {p.ai_note}
        </p>
      )}
      <Label>확인할 수 있게 쓴 문장 (무엇이, 얼마나, 언제까지)</Label>
      <textarea
        aria-label="예측 문장"
        value={statement}
        rows={2}
        onChange={(e) => setStatement(e.target.value)}
        onBlur={() => keep()}
        style={inputStyle}
      />
      <Label>판정 기준 (무엇을 보면 맞았다고 할지)</Label>
      <textarea
        aria-label="판정 기준"
        value={criteria}
        rows={2}
        onChange={(e) => setCriteria(e.target.value)}
        onBlur={() => keep()}
        style={inputStyle}
      />
      <div style={{ display: "flex", gap: 24, flexWrap: "wrap", alignItems: "flex-end" }}>
        <div>
          <Label>확인일</Label>
          <input
            type="date"
            aria-label="확인일"
            value={due}
            min={tomorrow()}
            onChange={(e) => setDue(e.target.value)}
            onBlur={() => keep()}
            style={{ ...inputStyle, width: "auto" }}
          />
        </div>
        <div style={{ flex: 1, minWidth: 220 }}>
          <Label>
            얼마나 확신하나요?{" "}
            <strong style={{ color: touched ? "var(--fg)" : "var(--muted)" }}>
              {touched ? `${confidence}%` : "정하지 않음"}
            </strong>
          </Label>
          <input
            type="range"
            aria-label="확신"
            min={5}
            max={95}
            step={5}
            value={confidence}
            onChange={(e) => {
              setConfidence(Number(e.target.value));
              setTouched(true);
            }}
            onPointerUp={() => keep()}
            onKeyUp={() => keep()}
            style={{ width: "100%" }}
          />
          <div
            style={{
              display: "flex",
              justifyContent: "space-between",
              fontSize: 11,
              color: "var(--muted)",
            }}
          >
            <span>반반도 안 됨</span>
            <span>50%</span>
            <span>거의 확실</span>
          </div>
        </div>
      </div>
      {saveError && (
        <p role="alert" style={{ margin: "8px 0 0", color: "var(--red)", fontSize: 13 }}>
          저장하지 못했어요: {saveError}
        </p>
      )}
      <div style={{ marginTop: 14, display: "flex", gap: 8, alignItems: "center" }}>
        <button
          className="btn btn-primary"
          disabled={!ready || busy}
          onClick={() =>
            run(async () => {
              await pending.current;
              confirming.current = true;
              try {
                await save();
                onChange(await api.confirmPrediction(p.id));
                setSaveError("");
              } catch (e) {
                confirming.current = false;
                throw e;
              }
            })
          }
        >
          확정
        </button>
        <button className="btn" disabled={busy} onClick={onDismiss}>
          빼기
        </button>
        {!ready && (
          <span style={{ fontSize: 12, color: "var(--muted)" }}>
            문장·판정 기준·내일 이후의 확인일·확신을 정하면 확정할 수 있어요
          </span>
        )}
      </div>
    </div>
  );
}

function Frozen({
  p,
  busy,
  run,
  onChange,
  onDismiss,
}: {
  p: Prediction;
  busy: boolean;
  run: Run;
  onChange: (p: Prediction) => void;
  onDismiss: () => void;
}) {
  const [judging, setJudging] = useState(false);
  return (
    <div>
      <p style={{ margin: "10px 0 0", fontSize: 15, lineHeight: 1.6, color: "var(--fg)" }}>
        {p.statement}
      </p>
      <p style={{ margin: "4px 0 0", fontSize: 13, color: "var(--fg-2)", lineHeight: 1.6 }}>
        판정 기준: {p.criteria}
      </p>
      {p.status === "judged" && !judging && (
        <div style={{ marginTop: 10, fontSize: 13, color: "var(--fg-2)", lineHeight: 1.65 }}>
          <div>
            내 판정: 결과 {OUTCOME[p.outcome as Outcome]}
            {p.reasoning && ` · 추론 ${REASONING[p.reasoning as Reasoning]}`}
          </div>
          {p.evidence && <div style={{ whiteSpace: "pre-wrap" }}>근거: {p.evidence}</div>}
          {p.judge_note && <div style={{ whiteSpace: "pre-wrap" }}>메모: {p.judge_note}</div>}
        </div>
      )}
      {judging ? (
        <JudgeForm
          p={p}
          busy={busy}
          onCancel={() => setJudging(false)}
          onSubmit={(j) =>
            run(() =>
              api.judgePrediction(p.id, j).then((np) => {
                onChange(np);
                setJudging(false);
              }),
            )
          }
        />
      ) : (
        <div style={{ marginTop: 12, display: "flex", gap: 8, flexWrap: "wrap" }}>
          {p.status === "open" && (
            <>
              <button className="btn btn-primary" disabled={busy} onClick={() => setJudging(true)}>
                판정하기
              </button>
              <button className="btn" disabled={busy} onClick={onDismiss}>
                빼기
              </button>
            </>
          )}
          {p.status === "judged" && (
            <>
              {p.review_status !== "running" && (
                <button
                  className="btn btn-primary"
                  disabled={busy}
                  onClick={() =>
                    run(() =>
                      api
                        .reviewPrediction(p.id)
                        .then(() => onChange({ ...p, review_status: "running", review_error: "" })),
                    )
                  }
                >
                  {p.review_status === "done" ? "추론 평가 다시 받기" : "AI 추론 평가 받기"}
                </button>
              )}
              <button
                className="btn"
                disabled={busy || p.review_status === "running"}
                onClick={() => setJudging(true)}
              >
                판정 고치기
              </button>
            </>
          )}
        </div>
      )}
      {p.review_status === "running" && (
        <p style={{ marginTop: 10, fontSize: 13, color: "var(--fg-2)" }}>
          AI 가 그때의 생각과 근거를 다시 보는 중이에요… 1~2분 걸려요.
        </p>
      )}
      {p.review_status === "failed" && (
        <p role="alert" style={{ marginTop: 10, fontSize: 13, color: "var(--red)" }}>
          추론 평가에 실패했어요: {p.review_error}
        </p>
      )}
      {p.review_status === "done" && p.review && <ReviewView r={p.review} />}
    </div>
  );
}

function Choice<T extends string>({
  name,
  options,
  value,
  onChange,
}: {
  name: string;
  options: [T, string][];
  value: T;
  onChange: (v: T) => void;
}) {
  return (
    <div role="radiogroup" aria-label={name} style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
      {options.map(([v, label]) => (
        <button
          key={v}
          type="button"
          role="radio"
          aria-checked={value === v}
          onClick={() => onChange(v)}
          className="btn"
          style={
            value === v
              ? { background: "var(--fg)", color: "var(--bg)", borderColor: "var(--fg)" }
              : undefined
          }
        >
          {label}
        </button>
      ))}
    </div>
  );
}

function JudgeForm({
  p,
  busy,
  onCancel,
  onSubmit,
}: {
  p: Prediction;
  busy: boolean;
  onCancel: () => void;
  onSubmit: (j: Judgment) => void;
}) {
  const [outcome, setOutcome] = useState<Outcome | "">((p.outcome as Outcome) || "");
  const [reasoning, setReasoning] = useState<Reasoning | "">((p.reasoning as Reasoning) || "");
  const [evidence, setEvidence] = useState(p.evidence);
  const [note, setNote] = useState(p.judge_note);
  return (
    <form
      aria-label="판정"
      onSubmit={(e) => {
        e.preventDefault();
        if (outcome) onSubmit({ outcome, reasoning, evidence, note });
      }}
      style={{ marginTop: 12 }}
    >
      <Label>결과는 판정 기준에 비춰</Label>
      <Choice
        name="결과"
        value={outcome}
        onChange={setOutcome}
        options={[
          ["right", "맞음"],
          ["partial", "일부 맞음"],
          ["wrong", "틀림"],
          ["unknown", "판단 불가"],
        ]}
      />
      <Label>결과와 따로, 그때의 추론은 (그때 알 수 있던 것으로 보아)</Label>
      <Choice
        name="추론"
        value={reasoning}
        onChange={setReasoning}
        options={[
          ["sound", "타당했다"],
          ["flawed", "문제가 있었다"],
          ["", "아직 모르겠다"],
        ]}
      />
      <Label>무슨 일이 있었나요? (숫자·사건·링크. 링크는 AI 가 읽어 봐요)</Label>
      <textarea
        aria-label="근거"
        value={evidence}
        rows={3}
        onChange={(e) => setEvidence(e.target.value)}
        style={inputStyle}
      />
      <Label>메모 (그때 무엇을 놓쳤는지 등)</Label>
      <textarea
        aria-label="메모"
        value={note}
        rows={2}
        onChange={(e) => setNote(e.target.value)}
        style={inputStyle}
      />
      <div style={{ marginTop: 12, display: "flex", gap: 8 }}>
        <button className="btn btn-primary" disabled={!outcome || busy}>
          판정 저장
        </button>
        <button type="button" className="btn" onClick={onCancel}>
          취소
        </button>
      </div>
    </form>
  );
}

function ReviewView({ r }: { r: PredictionReview }) {
  const q = quadrant(r.outcome, r.reasoning);
  return (
    <div
      aria-label="AI 추론 평가"
      style={{
        marginTop: 14,
        padding: "14px 16px",
        borderRadius: 8,
        background: "var(--surface-2)",
        fontSize: 14,
        lineHeight: 1.7,
        color: "var(--fg-2)",
      }}
    >
      <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
        <span style={{ fontSize: 13, fontWeight: 600, color: "var(--fg)" }}>AI 추론 평가</span>
        {q && <Pill tone={q.tone}>{q.label}</Pill>}
      </div>
      <p style={{ margin: "8px 0 0", color: "var(--fg)" }}>{r.verdict}</p>
      <p style={{ margin: "8px 0 0" }}>
        <strong style={{ color: "var(--fg)" }}>결과 {OUTCOME[r.outcome]}</strong> —{" "}
        {r.outcome_reason}
      </p>
      <p style={{ margin: "6px 0 0" }}>
        <strong style={{ color: "var(--fg)" }}>추론 {REASONING[r.reasoning]}</strong> —{" "}
        {r.reasoning_reason}
      </p>
      {r.premises.length > 0 && (
        <div style={{ marginTop: 10 }}>
          <div style={{ fontSize: 13, fontWeight: 600, color: "var(--fg)" }}>기대던 전제</div>
          <ul style={{ margin: "4px 0 0", paddingLeft: 18 }}>
            {r.premises.map((x, i) => (
              <li key={i}>
                <span
                  style={{
                    color:
                      x.held === "held"
                        ? "var(--green)"
                        : x.held === "failed"
                          ? "var(--red)"
                          : "var(--muted)",
                  }}
                >
                  [{HELD[x.held]}]
                </span>{" "}
                {x.premise} — {x.why}
              </li>
            ))}
          </ul>
        </div>
      )}
      {r.lesson && (
        <p style={{ margin: "10px 0 0" }}>
          <strong style={{ color: "var(--fg)" }}>다음 예측에 가져갈 것</strong> — {r.lesson}
        </p>
      )}
      {(r.fix.method || r.fix.drill) && (
        <div style={{ marginTop: 10, borderLeft: "2px solid var(--blue)", paddingLeft: 12 }}>
          {r.fix.method && (
            <div>
              <span style={{ color: "var(--blue)", fontWeight: 600 }}>고치는 방법 · </span>
              {r.fix.method}
            </div>
          )}
          {r.fix.drill && (
            <div style={{ marginTop: 4 }}>
              <span style={{ color: "var(--blue)", fontWeight: 600 }}>지금 해 보기 · </span>
              {r.fix.drill}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
