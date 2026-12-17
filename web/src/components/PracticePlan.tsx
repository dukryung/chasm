import { useCallback, useEffect, useState, type ReactNode } from "react";
import { api, ApiError, type DrillWhen, type PlanState, type PracticePlanResult } from "../api";
import { shortDate } from "./bits";

const POLL_MS = 3000;

const WHEN: Record<DrillWhen, string> = {
  before: "① 목적을 쓸 때",
  reading: "읽는 중 · ②",
  after: "③ 을 쓸 때",
  anytime: "언제든",
};

/**
 * The practice plan: from every thinking pattern found so far, how to practise each one away.
 * Asking takes a minute or two (a background job), so the card polls while it runs.
 */
export function PracticePlan() {
  const [state, setState] = useState<PlanState | null>(null);
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState(""); // asking failed
  const [loadError, setLoadError] = useState(""); // reading failed (cleared by the next good read)

  const load = useCallback(
    () =>
      api
        .plan()
        .then((s) => {
          setState(s);
          setLoadError("");
          return s;
        })
        .catch(() => {
          setLoadError("연습 계획을 불러오지 못했습니다");
          return null;
        }),
    [],
  );
  useEffect(() => {
    load();
  }, [load]);

  const running = !!state?.running || state?.plan?.status === "running";
  useEffect(() => {
    if (!running) return;
    const t = setInterval(load, POLL_MS);
    return () => clearInterval(t);
  }, [running, load]);

  const ask = async () => {
    setAsking(true);
    setError("");
    try {
      await api.requestPlan();
      await load();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "연습 계획을 요청하지 못했습니다");
    } finally {
      setAsking(false);
    }
  };

  if (!state || (state.findings === 0 && !state.plan)) return null;
  const plan = state.plan;
  const result = plan?.status === "done" ? plan.result : undefined;
  const newer = result && plan ? state.findings - plan.findings : 0;

  return (
    <section
      aria-label="나를 위한 연습 계획"
      className="card rise"
      style={{ marginTop: 24, padding: "22px 24px" }}
    >
      <div style={{ display: "flex", gap: 12, alignItems: "baseline", flexWrap: "wrap" }}>
        <div style={{ flex: "1 1 260px", minWidth: 0 }}>
          <div style={{ fontSize: 12, fontFamily: "var(--mono)", color: "var(--muted)" }}>
            연습 계획 · AI
          </div>
          <h2 style={{ margin: "4px 0 0", fontSize: 20, fontWeight: 600 }}>나를 위한 연습 계획</h2>
          <p style={{ margin: "6px 0 0", fontSize: 13, color: "var(--muted)" }}>
            {result && plan
              ? `${shortDate(plan.created_at)} · 지적 ${plan.findings}개를 바탕으로`
              : "지금까지 짚힌 사고 패턴을 모두 보고, 패턴마다 고치는 연습 방법을 제시합니다."}
          </p>
        </div>
        {!running && (
          <button
            type="button"
            className={result ? "btn" : "btn btn-primary"}
            onClick={ask}
            disabled={asking}
          >
            {result ? "다시 받기" : "연습 계획 받기"}
          </button>
        )}
      </div>

      {newer > 0 && (
        <p style={{ margin: "12px 0 0", fontSize: 13, color: "var(--blue)" }}>
          이 계획 뒤로 지적이 {newer}개 더 쌓였어요. 다시 받으면 반영됩니다.
        </p>
      )}
      {running && (
        <p role="status" style={{ margin: "16px 0 0", fontSize: 14, color: "var(--fg-2)" }}>
          <span
            aria-hidden="true"
            style={{
              display: "inline-block",
              width: 8,
              height: 8,
              marginRight: 8,
              borderRadius: 999,
              background: "var(--blue)",
              animation: "pulse 1.4s ease-in-out infinite",
            }}
          />
          연습 계획을 만드는 중이에요. 1~2분쯤 걸립니다.
        </p>
      )}
      {[error, loadError, !running && plan?.error ? `마지막 요청이 실패했어요: ${plan.error}` : ""]
        .filter(Boolean)
        .map((msg) => (
          <p
            key={msg}
            role="alert"
            style={{ margin: "12px 0 0", fontSize: 13, color: "var(--red)" }}
          >
            {msg}
          </p>
        ))}
      {result && <PlanBody r={result} />}
    </section>
  );
}

function PlanBody({ r }: { r: PracticePlanResult }) {
  const focus = r.patterns.find((p) => p.pattern === r.focus);
  const rest = r.patterns.filter((p) => p !== focus);
  return (
    <>
      {r.overview && (
        <p style={{ margin: "18px 0 0", fontSize: 15, lineHeight: 1.75, color: "var(--fg)" }}>
          {r.overview}
        </p>
      )}

      {r.routine.length > 0 && (
        <div
          style={{
            marginTop: 18,
            padding: "14px 16px",
            borderRadius: 8,
            border: "1px solid var(--border)",
            background: "var(--surface-2)",
          }}
        >
          <div style={{ fontSize: 13, fontWeight: 600, color: "var(--blue)" }}>
            매 글마다 이렇게
          </div>
          <ol
            style={{
              margin: "6px 0 0",
              paddingLeft: 20,
              fontSize: 14,
              lineHeight: 1.7,
              color: "var(--fg-2)",
            }}
          >
            {r.routine.map((step, i) => (
              <li key={i}>{step}</li>
            ))}
          </ol>
        </div>
      )}

      {focus && <PatternCard p={focus} focus />}
      {rest.map((p) => (
        <PatternCard key={p.pattern} p={p} />
      ))}
    </>
  );
}

function PatternCard({ p, focus }: { p: PracticePlanResult["patterns"][number]; focus?: boolean }) {
  const head = (
    <span style={{ display: "inline-flex", gap: 8, alignItems: "baseline", flexWrap: "wrap" }}>
      {focus && (
        <span
          style={{
            padding: "0 8px",
            borderRadius: 999,
            background: "var(--blue)",
            color: "var(--bg)",
            font: "600 11px/1.7 var(--mono)",
          }}
        >
          먼저 연습
        </span>
      )}
      <strong style={{ fontSize: 15 }}>{p.name}</strong>
      <span style={{ fontSize: 12, color: "var(--muted)" }}>연습 {p.drills.length}개</span>
    </span>
  );
  const body = (
    <div style={{ marginTop: 8 }}>
      <p style={{ margin: 0, fontSize: 14, lineHeight: 1.7, color: "var(--fg-2)" }}>{p.why}</p>
      {p.my_quote && (
        <blockquote
          style={{
            margin: "8px 0 0",
            padding: "4px 12px",
            borderLeft: "2px solid var(--blue)",
            fontSize: 13,
            color: "var(--fg-2)",
          }}
        >
          「{p.my_quote}」
        </blockquote>
      )}
      <ol style={{ margin: "12px 0 0", padding: 0, listStyle: "none", display: "grid", gap: 8 }}>
        {p.drills.map((d, i) => (
          <li
            key={i}
            style={{ padding: "10px 12px", borderRadius: 8, border: "1px solid var(--border)" }}
          >
            <div style={{ display: "flex", gap: 8, alignItems: "baseline", flexWrap: "wrap" }}>
              <strong style={{ fontSize: 14 }}>{d.title}</strong>
              <span style={{ fontSize: 12, color: "var(--muted)" }}>{WHEN[d.when] ?? d.when}</span>
            </div>
            <div style={{ marginTop: 4, fontSize: 14, lineHeight: 1.65, color: "var(--fg-2)" }}>
              {d.how}
            </div>
          </li>
        ))}
      </ol>
      {p.check_question && (
        <p style={{ margin: "10px 0 0", fontSize: 14, color: "var(--fg)" }}>
          <span style={{ color: "var(--blue)" }}>읽으며 물어볼 질문 · </span>
          {p.check_question}
        </p>
      )}
    </div>
  );
  return (
    <Frame focus={focus} label={`${p.name} 연습`}>
      {focus ? (
        <>
          {head}
          {body}
        </>
      ) : (
        <details>
          <summary style={{ cursor: "pointer" }}>{head}</summary>
          {body}
        </details>
      )}
    </Frame>
  );
}

function Frame({
  focus,
  label,
  children,
}: {
  focus?: boolean;
  label: string;
  children: ReactNode;
}) {
  return (
    <article
      aria-label={label}
      style={{
        marginTop: 12,
        padding: "14px 16px",
        borderRadius: 8,
        border: `1px solid ${focus ? "var(--blue)" : "var(--border)"}`,
      }}
    >
      {children}
    </article>
  );
}
