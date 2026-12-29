import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, type Field, type ResultB } from "../api";

/**
 * The closing part of feedback B: the chain of thoughts that ran without my noticing, what was
 * missing and what I can grow, and practices to try on the next text.
 */

const STEP_FIELD: Record<Field, string> = {
  purpose: "① 나의 목적",
  intent: "화자의 의도 (예전)",
  reflection: "② 나의 생각",
};

export function Unconscious({ steps }: { steps: NonNullable<ResultB["unconscious"]> }) {
  if (steps.length === 0) return null;
  return (
    <section aria-label="무의식적 사고의 흐름" style={{ marginTop: 20 }}>
      <div style={{ fontSize: 13, fontWeight: 600, color: "var(--fg)" }}>무의식적 사고의 흐름</div>
      <div style={{ marginTop: 2, fontSize: 12, color: "var(--muted)" }}>
        쓰는 동안 의식하지 못한 채 따라간 생각을 일어난 순서대로 보여 줍니다.
      </div>
      <ol style={{ margin: "10px 0 0", padding: 0, listStyle: "none" }}>
        {steps.map((s, i) => (
          <li key={i} style={{ display: "flex", gap: 12 }}>
            {/* The rail: a numbered dot, joined to the next step by a line. */}
            <div
              aria-hidden="true"
              style={{ display: "flex", flexDirection: "column", alignItems: "center", width: 22 }}
            >
              <span
                style={{
                  width: 22,
                  height: 22,
                  borderRadius: 999,
                  display: "grid",
                  placeItems: "center",
                  border: "1px solid var(--blue)",
                  color: "var(--blue)",
                  font: "600 11px/1 var(--mono)",
                  flexShrink: 0,
                }}
              >
                {i + 1}
              </span>
              {i < steps.length - 1 && (
                <span
                  style={{ flex: 1, width: 1, minHeight: 12, background: "var(--border-strong)" }}
                />
              )}
            </div>
            <div style={{ paddingBottom: i < steps.length - 1 ? 14 : 0, minWidth: 0 }}>
              <div style={{ fontSize: 14, lineHeight: 1.6, color: "var(--fg)" }}>{s.thought}</div>
              <div style={{ marginTop: 4, fontSize: 12, lineHeight: 1.6, color: "var(--muted)" }}>
                {STEP_FIELD[s.field] ?? s.field} · 「{s.my_quote}」
              </div>
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

type Pt = { point: string; my_quote?: string };

export function GrowthPoints({ weaknesses, strengths }: { weaknesses: Pt[]; strengths: Pt[] }) {
  if (weaknesses.length === 0 && strengths.length === 0) return null;
  const column = (title: string, tone: string, items: Pt[]) =>
    items.length > 0 && (
      <section
        aria-label={title}
        style={{
          flex: "1 1 220px",
          minWidth: 0,
          padding: "12px 14px",
          borderRadius: 8,
          border: "1px solid var(--border)",
          borderTop: `2px solid ${tone}`,
        }}
      >
        <div style={{ fontSize: 13, fontWeight: 600, color: tone }}>{title}</div>
        <ul
          style={{
            margin: "6px 0 0",
            paddingLeft: 18,
            fontSize: 14,
            lineHeight: 1.65,
            color: "var(--fg-2)",
          }}
        >
          {items.map((p, i) => (
            <li key={i} style={{ marginTop: i ? 8 : 0 }}>
              {p.point}
              {p.my_quote && (
                <div style={{ fontSize: 12, color: "var(--muted)" }}>「{p.my_quote}」</div>
              )}
            </li>
          ))}
        </ul>
      </section>
    );
  return (
    <div style={{ marginTop: 20, display: "flex", gap: 12, flexWrap: "wrap" }}>
      {column("부족한 점", "var(--orange)", weaknesses)}
      {column("더 발전시킬 점", "var(--green)", strengths)}
    </div>
  );
}

export function Practices({ practices }: { practices: NonNullable<ResultB["practices"]> }) {
  const names = usePatternNames(practices.some((p) => p.pattern));
  if (practices.length === 0) return null;
  return (
    <section aria-label="추천 연습" style={{ marginTop: 24 }}>
      <div style={{ fontSize: 13, fontWeight: 600, color: "var(--blue)" }}>
        다음 글에서 해 볼 연습
      </div>
      <ol style={{ margin: "8px 0 0", padding: 0, listStyle: "none", display: "grid", gap: 10 }}>
        {practices.map((p, i) => (
          <li
            key={i}
            style={{
              padding: "12px 14px",
              borderRadius: 8,
              background: "var(--surface-2)",
              border: "1px solid var(--border)",
            }}
          >
            <div style={{ display: "flex", gap: 8, alignItems: "baseline", flexWrap: "wrap" }}>
              <span style={{ font: "600 11px/1 var(--mono)", color: "var(--blue)" }}>
                연습 {i + 1}
              </span>
              <strong style={{ fontSize: 14 }}>{p.title}</strong>
              {p.pattern && (
                <Link
                  to={`/patterns`}
                  style={{ fontSize: 12, color: "var(--muted)" }}
                  title="사고 패턴 보기"
                >
                  {names[p.pattern] ?? p.pattern} 겨냥
                </Link>
              )}
            </div>
            <div style={{ marginTop: 4, fontSize: 14, lineHeight: 1.65, color: "var(--fg-2)" }}>
              {p.how}
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

function usePatternNames(need: boolean): Record<string, string> {
  const [names, setNames] = useState<Record<string, string>>({});
  useEffect(() => {
    if (!need) return;
    let live = true;
    api
      .patterns()
      .then((ps) => live && setNames(Object.fromEntries(ps.map((p) => [p.key, p.name]))))
      .catch(() => undefined); // the key is shown instead
    return () => {
      live = false;
    };
  }, [need]);
  return names;
}
