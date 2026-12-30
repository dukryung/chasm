import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import {
  api,
  ApiError,
  type Retro as RetroItem,
  type RetroCause,
  type RetroFeedback,
  type RetroState,
  type RetroThen,
} from "../api";
import { RichText } from "../rich";
import { dday } from "./Predictions";

const POLL_MS = 3000;
const SAVE_MS = 800;

const CAUSE: Record<RetroCause, { label: string; tone: string }> = {
  new_evidence: { label: "새 근거", tone: "var(--green)" },
  hindsight: { label: "사후 확신", tone: "var(--red)" },
  reframing: { label: "관점 변화", tone: "var(--blue)" },
  unclear: { label: "이유 불분명", tone: "var(--muted)" },
};

const RISK = {
  low: { label: "사후 확신 위험 낮음", tone: "var(--green)" },
  medium: { label: "사후 확신 위험 보통", tone: "var(--orange)" },
  high: { label: "사후 확신 위험 높음", tone: "var(--red)" },
} as const;

/** YYYY-MM-DD `days` after `from` (a YYYY-MM-DD date). */
export function addDays(from: string, days: number): string {
  const [y, m, d] = from.split("-").map(Number);
  const t = new Date(y, m - 1, d + days);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
}

/** Whole days from one YYYY-MM-DD date to another. */
export function daysBetween(from: string, to: string): number {
  const at = (s: string) => {
    const [y, m, d] = s.split("-").map(Number);
    return new Date(y, m - 1, d).getTime();
  };
  return Math.round((at(to) - at(from)) / 86400000);
}

const localDate = (iso: string) => {
  const t = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}`;
};

const errText = (e: unknown) => (e instanceof ApiError ? e.message : "요청에 실패했어요");

/**
 * ③ 복기: some time after the feedback, what I think now beside what I wrote then (①② as the
 * first feedback saw them). It opens on its date (90 days by default); it can be written earlier,
 * and again later. The AI can tell new evidence from hindsight in how the thinking moved.
 */
export function Retro({ entryId, version }: { entryId: number; version: string }) {
  const [st, setSt] = useState<RetroState | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(
    () =>
      api
        .retro(entryId)
        .then((s) => {
          setSt(s);
          setError("");
        })
        .catch(() => setError("복기를 불러오지 못했어요")),
    [entryId],
  );
  useEffect(() => {
    load();
  }, [load, version]);

  const running = st?.items.some((r) => r.fb_status === "running") ?? false;
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(load, POLL_MS);
    return () => window.clearInterval(t);
  }, [running, load]);

  const { hash } = useLocation();
  const box = useRef<HTMLElement>(null);
  const loaded = st !== null;
  useEffect(() => {
    if (loaded && hash === "#retro") box.current?.scrollIntoView?.({ block: "start" });
  }, [loaded, hash]);

  if (!st || !st.ready || !st.then) return null;
  const { today } = st;
  const isDue = st.due !== null && st.due <= today;
  const locked = st.items.length === 0 && !isDue;

  const act = (f: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    f()
      .catch((e) => setError(errText(e)))
      .finally(() => setBusy(false));
  };
  const schedule = (due: string | null) =>
    act(() => api.setRetroDue(entryId, due).then(() => setSt({ ...st, due })));
  const write = () =>
    act(() =>
      api
        .createRetro(entryId, "")
        .then((r) => setSt({ ...st, items: [...st.items, r], due: isDue ? null : st.due })),
    );
  const replace = (r: RetroItem) =>
    setSt((s) => s && { ...s, items: s.items.map((x) => (x.id === r.id ? r : x)) });

  return (
    <section
      id="retro"
      ref={box}
      className="card rise"
      aria-label="③ 복기"
      style={{ padding: 24, scrollMarginTop: 80 }}
    >
      <div style={{ display: "flex", alignItems: "baseline", gap: 12, flexWrap: "wrap" }}>
        <div style={{ fontSize: 12, color: "var(--muted)", letterSpacing: ".04em" }}>③ 복기</div>
        <h2 style={{ margin: 0, fontSize: 18, fontWeight: 600, flex: 1 }}>
          시간이 지난 뒤 다시 보기
        </h2>
      </div>
      <p style={{ margin: "8px 0 0", fontSize: 13, lineHeight: 1.65, color: "var(--muted)" }}>
        {st.then.date} 에 쓴 ①② 를 옆에 두고 지금의 생각을 씁니다. 생각이 바뀌었다면 새 근거
        때문인지, 결과를 알고 나서 그때도 알았다고 맞추는 것(사후 확신)인지 가려 봐요.
      </p>

      <Schedule
        due={st.due}
        today={today}
        busy={busy}
        onPick={schedule}
        prompt={isDue ? "복기할 때가 됐어요" : undefined}
      />

      {locked ? (
        <div style={{ marginTop: 16, fontSize: 14, color: "var(--fg-2)", lineHeight: 1.7 }}>
          {st.due
            ? `${st.due} 에 열려요. 그때의 생각이 조금 흐려질 즈음 다시 봐야, 무엇이 바뀌었는지 또렷이 보여요.`
            : "다음 복기 날짜를 정하지 않았어요."}{" "}
          <button
            type="button"
            className="btn"
            disabled={busy}
            onClick={write}
            style={{ marginLeft: 4 }}
          >
            지금 쓰기
          </button>
        </div>
      ) : (
        <div style={{ marginTop: 16 }}>
          <button className="btn btn-primary" disabled={busy} onClick={write}>
            {st.items.length === 0 ? "복기 쓰기" : "새 복기 쓰기"}
          </button>
        </div>
      )}
      {error && (
        <p role="alert" style={{ color: "var(--red)", fontSize: 14 }}>
          {error}
        </p>
      )}

      {[...st.items].reverse().map((r) => (
        <RetroCard key={r.id} r={r} onChange={replace} />
      ))}
    </section>
  );
}

function Schedule({
  due,
  today,
  busy,
  onPick,
  prompt,
}: {
  due: string | null;
  today: string;
  busy: boolean;
  onPick: (due: string | null) => void;
  prompt?: string;
}) {
  const options: [string, string | null][] = [
    ["30일 뒤", addDays(today, 30)],
    ["90일 뒤", addDays(today, 90)],
    ["1년 뒤", addDays(today, 365)],
    ["안 함", null],
  ];
  return (
    <div
      style={{
        marginTop: 14,
        display: "flex",
        gap: 8,
        alignItems: "center",
        flexWrap: "wrap",
        fontSize: 13,
      }}
    >
      {prompt ? (
        <strong style={{ color: "var(--orange)" }}>{prompt}</strong>
      ) : (
        <span style={{ color: "var(--fg-2)" }}>
          다음 복기:{" "}
          {due ? (
            <strong style={{ color: "var(--fg)" }}>
              {due} · {dday(due)}
            </strong>
          ) : (
            "정하지 않음"
          )}
        </span>
      )}
      <span style={{ color: "var(--muted)" }}>· 바꾸기</span>
      {options.map(([label, d]) => (
        <button
          key={label}
          type="button"
          className="btn"
          disabled={busy || d === due}
          onClick={() => onPick(d)}
          style={{ height: 28, padding: "0 10px", fontSize: 12 }}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

function Column({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div style={{ flex: "1 1 280px", minWidth: 0 }}>
      <div style={{ fontSize: 12, color: "var(--muted)", marginBottom: 6 }}>{title}</div>
      {children}
    </div>
  );
}

function ThenView({ then }: { then: RetroThen }) {
  const style = { fontSize: 14, lineHeight: 1.7, color: "var(--fg-2)" };
  return (
    <div
      style={{
        padding: "10px 12px",
        border: "1px solid var(--border)",
        borderRadius: 6,
        background: "var(--bg)",
      }}
    >
      <div style={{ fontSize: 12, fontWeight: 600, color: "var(--fg)" }}>① 나의 목적</div>
      <RichText text={then.purpose || "—"} style={style} />
      {then.intent && (
        <>
          <div style={{ marginTop: 10, fontSize: 12, fontWeight: 600, color: "var(--fg)" }}>
            화자의 의도 (예전)
          </div>
          <RichText text={then.intent} style={style} />
        </>
      )}
      <div style={{ marginTop: 10, fontSize: 12, fontWeight: 600, color: "var(--fg)" }}>
        ② 나의 생각
      </div>
      <RichText text={then.reflection || "—"} style={style} />
    </div>
  );
}

function RetroCard({ r, onChange }: { r: RetroItem; onChange: (r: RetroItem) => void }) {
  const [body, setBody] = useState(r.body);
  const [state, setState] = useState<"" | "saving" | "saved" | "failed">("");
  const [error, setError] = useState("");
  const [asking, setAsking] = useState(false);
  const saved = useRef(r.body);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const saving = useRef<Promise<boolean>>(Promise.resolve(true));
  const latest = useRef(body);
  latest.current = body;

  /** Saves text; resolves false when it could not (the error is shown). */
  const save = useCallback(
    (text: string): Promise<boolean> => {
      if (text === saved.current) return saving.current;
      setState("saving");
      saving.current = api
        .updateRetro(r.id, text)
        .then((nr) => {
          saved.current = text;
          setState("saved");
          onChange(nr);
          return true;
        })
        .catch((e) => {
          setState("failed");
          setError(errText(e));
          return false;
        });
      return saving.current;
    },
    [r.id, onChange],
  );
  useEffect(() => {
    if (body === saved.current) return;
    clearTimeout(timer.current);
    timer.current = setTimeout(() => save(body), SAVE_MS);
    return () => clearTimeout(timer.current);
  }, [body, save]);

  // Leaving the page or closing the tab within the save delay still keeps the last words.
  useEffect(() => {
    const flush = () => {
      if (latest.current === saved.current) return;
      const text = latest.current;
      const keepalive = new TextEncoder().encode(JSON.stringify({ body: text })).length < 60_000;
      api.updateRetro(r.id, text, keepalive).then(
        () => (saved.current = text),
        () => {},
      );
    };
    window.addEventListener("pagehide", flush);
    return () => {
      window.removeEventListener("pagehide", flush);
      clearTimeout(timer.current);
      flush();
    };
  }, [r.id]);

  const created = localDate(r.created_at);
  const after = r.then.date ? daysBetween(r.then.date, created) : 0;
  const ask = async () => {
    if (asking) return;
    setAsking(true);
    setError("");
    try {
      clearTimeout(timer.current);
      if (!(await save(body))) return;
      await api.retroFeedback(r.id);
      onChange({ ...r, body, fb_status: "running", fb_error: "" });
    } catch (e) {
      setError(errText(e));
    } finally {
      setAsking(false);
    }
  };

  return (
    <article
      aria-label={`복기 ${created}`}
      style={{ marginTop: 20, paddingTop: 16, borderTop: "1px solid var(--border)" }}
    >
      <div style={{ fontSize: 13, color: "var(--fg-2)" }}>
        <strong style={{ color: "var(--fg)" }}>{created}</strong> 의 복기 · 그때로부터 {after}일 뒤
      </div>
      <div style={{ marginTop: 10, display: "flex", gap: 16, flexWrap: "wrap" }}>
        <Column title={`그때 (${r.then.date})`}>
          <ThenView then={r.then} />
        </Column>
        <Column title="지금">
          <textarea
            aria-label="지금의 생각"
            value={body}
            rows={10}
            onChange={(e) => setBody(e.target.value)}
            onBlur={() => save(body)}
            placeholder="그때의 생각 가운데 지금도 맞다고 보는 것, 바뀐 것과 바뀐 이유(그 뒤 새로 알게 된 사실), 그때 놓친 것."
            style={{
              width: "100%",
              padding: "10px 12px",
              border: "1px solid var(--border)",
              borderRadius: 6,
              fontSize: 14,
              lineHeight: 1.7,
            }}
          />
          <div style={{ marginTop: 4, fontSize: 12, color: "var(--muted)", minHeight: 16 }}>
            {state === "saving" && "저장 중…"}
            {state === "saved" && "자동 저장됨"}
            {state === "failed" && <span style={{ color: "var(--red)" }}>저장하지 못했어요</span>}
          </div>
        </Column>
      </div>
      <div
        style={{ marginTop: 10, display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}
      >
        {r.fb_status !== "running" && (
          <button className="btn btn-primary" disabled={asking || body.trim() === ""} onClick={ask}>
            {r.fb_status === "done" ? "복기 피드백 다시 받기" : "복기 피드백 받기"}
          </button>
        )}
        {r.fb_status === "running" && (
          <span style={{ fontSize: 13, color: "var(--fg-2)" }}>
            AI 가 그때와 지금을 견주는 중이에요… 1~2분 걸려요.
          </span>
        )}
        {r.fb_stale && (
          <span style={{ fontSize: 12, color: "var(--orange)" }}>
            피드백을 받은 뒤 복기를 고쳤어요
          </span>
        )}
      </div>
      {error && (
        <p role="alert" style={{ margin: "8px 0 0", color: "var(--red)", fontSize: 13 }}>
          {error}
        </p>
      )}
      {r.fb_status === "failed" && (
        <p role="alert" style={{ margin: "8px 0 0", color: "var(--red)", fontSize: 13 }}>
          복기 피드백에 실패했어요: {r.fb_error}
        </p>
      )}
      {r.fb_status === "done" && r.feedback && <RetroFeedbackView f={r.feedback} />}
    </article>
  );
}

function Pill({ children, tone }: { children: ReactNode; tone: string }) {
  return (
    <span
      style={{
        fontSize: 12,
        padding: "2px 8px",
        borderRadius: 999,
        border: `1px solid ${tone}`,
        color: tone,
        whiteSpace: "nowrap",
      }}
    >
      {children}
    </span>
  );
}

function Sub({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div style={{ marginTop: 14 }}>
      <div style={{ fontSize: 13, fontWeight: 600, color: "var(--fg)" }}>{title}</div>
      <div style={{ marginTop: 4 }}>{children}</div>
    </div>
  );
}

function Q({ children }: { children: ReactNode }) {
  return <span style={{ color: "var(--fg-2)", fontSize: 13 }}>「{children}」</span>;
}

function RetroFeedbackView({ f }: { f: RetroFeedback }) {
  const risk = RISK[f.hindsight.risk];
  return (
    <div
      aria-label="복기 피드백"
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
        <span style={{ fontSize: 13, fontWeight: 600, color: "var(--fg)" }}>복기 피드백</span>
        {risk && <Pill tone={risk.tone}>{risk.label}</Pill>}
      </div>
      <p style={{ margin: "8px 0 0", color: "var(--fg)" }}>{f.summary}</p>
      {f.hindsight.why && <p style={{ margin: "6px 0 0" }}>{f.hindsight.why}</p>}
      {f.changes.length > 0 && (
        <Sub title="바뀐 생각과 그 이유">
          {f.changes.map((c, i) => (
            <div key={i} style={{ marginTop: i ? 10 : 0 }}>
              <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
                <Pill tone={CAUSE[c.cause]?.tone ?? "var(--muted)"}>
                  {CAUSE[c.cause]?.label ?? c.cause}
                </Pill>
                <span style={{ color: "var(--fg)" }}>{c.point}</span>
              </div>
              {c.then_quote && (
                <div>
                  그때 <Q>{c.then_quote}</Q>
                </div>
              )}
              <div>
                지금 <Q>{c.now_quote}</Q>
              </div>
              <div>{c.comment}</div>
            </div>
          ))}
        </Sub>
      )}
      {f.held.length > 0 && (
        <Sub title="지금 봐도 버티는 생각">
          {f.held.map((h, i) => (
            <div key={i}>
              {h.point} <Q>{h.then_quote}</Q>
            </div>
          ))}
        </Sub>
      )}
      {f.missed.length > 0 && (
        <Sub title="그때 원문에 이미 있었는데 놓친 것">
          {f.missed.map((m, i) => (
            <div key={i}>
              {m.point} {m.source_quote && <Q>{m.source_quote}</Q>}
            </div>
          ))}
        </Sub>
      )}
      {f.lesson && <Sub title="다음 글에 가져갈 것">{f.lesson}</Sub>}
      {(f.fix.method || f.fix.drill) && (
        <div style={{ marginTop: 12, borderLeft: "2px solid var(--blue)", paddingLeft: 12 }}>
          {f.fix.method && (
            <div>
              <span style={{ color: "var(--blue)", fontWeight: 600 }}>고치는 방법 · </span>
              {f.fix.method}
            </div>
          )}
          {f.fix.drill && (
            <div style={{ marginTop: 4 }}>
              <span style={{ color: "var(--blue)", fontWeight: 600 }}>지금 해 보기 · </span>
              {f.fix.drill}
            </div>
          )}
        </div>
      )}
      {f.next_question && <Sub title="다음 복기 때 물어볼 것">{f.next_question}</Sub>}
    </div>
  );
}
