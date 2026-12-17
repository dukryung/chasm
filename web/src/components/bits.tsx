import { useState, type CSSProperties } from "react";
import { api, ApiError, type Category, type EntrySummary } from "../api";

/** Pill buttons to pick one category (or none), with an inline "new category" input. */
export function CategoryPicker({
  categories,
  value,
  onChange,
  onCreated,
  allowAll,
}: {
  categories: Category[];
  value: number | null;
  onChange: (id: number | null) => void;
  onCreated?: (c: Category) => void;
  /** Library filter mode: first pill is "전체" (null). */
  allowAll?: boolean;
}) {
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [error, setError] = useState("");

  async function add() {
    if (!name.trim()) return setAdding(false);
    try {
      const c = await api.createCategory(name);
      onCreated?.(c);
      onChange(c.id);
      setName("");
      setAdding(false);
      setError("");
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "만들지 못했습니다");
    }
  }

  return (
    <div>
      <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }} role="group" aria-label="카테고리">
        {allowAll && (
          <button type="button" style={pill(value === null)} onClick={() => onChange(null)}>
            전체
          </button>
        )}
        {categories.map((c) => (
          <button
            type="button"
            key={c.id}
            style={pill(value === c.id)}
            aria-pressed={value === c.id}
            onClick={() => onChange(!allowAll && value === c.id ? null : c.id)}
          >
            {c.name}
          </button>
        ))}
        {onCreated &&
          (adding ? (
            <input
              autoFocus
              aria-label="새 카테고리 이름"
              placeholder="이름 입력 후 Enter"
              value={name}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  add();
                }
                if (e.key === "Escape") setAdding(false);
              }}
              onBlur={add}
              style={{ ...pill(false), width: 160, outline: "none" }}
            />
          ) : (
            <button
              type="button"
              style={{ ...pill(false), borderStyle: "dashed", color: "var(--muted)" }}
              onClick={() => setAdding(true)}
            >
              + 새 카테고리
            </button>
          ))}
      </div>
      {error && (
        <p role="alert" style={{ margin: "8px 0 0", fontSize: 13, color: "var(--red)" }}>
          {error}
        </p>
      )}
    </div>
  );
}

export function pill(on: boolean): CSSProperties {
  return {
    height: 32,
    padding: "0 12px",
    borderRadius: 999,
    fontSize: 13,
    cursor: "pointer",
    border: `1px solid ${on ? "var(--fg)" : "var(--border)"}`,
    background: on ? "var(--fg)" : "transparent",
    color: on ? "var(--bg)" : "var(--fg-2)",
    transition: "background-color .2s, border-color .2s, color .2s",
  };
}

const STEPS = ["①", "②", "A", "③", "B"] as const;

/** Which of ① ② A ③ B are done: ① my purpose, ② the author's intent, ③ my thoughts; A and B are feedbacks. */
export function stepFlags(e: Pick<EntrySummary, "filled" | "status">): boolean[] {
  const has = (f: string) => e.filled.includes(f as never);
  return [
    has("purpose"),
    has("intent"),
    e.status !== "draft",
    has("reflection"),
    e.status === "b_done",
  ];
}

export function StepBoxes({ flags }: { flags: boolean[] }) {
  const next = flags.indexOf(false);
  const done = flags.filter(Boolean).length;
  return (
    <span style={{ display: "flex", gap: 4 }} role="img" aria-label={`5단계 중 ${done}단계 완료`}>
      {STEPS.map((l, i) => (
        <span
          key={l}
          style={{
            width: 24,
            height: 24,
            display: "inline-flex",
            alignItems: "center",
            justifyContent: "center",
            borderRadius: 4,
            fontFamily: "var(--mono)",
            fontSize: 11,
            ...(flags[i]
              ? { background: "var(--fg)", color: "var(--bg)" }
              : i === next
                ? { border: "1px solid var(--fg)", color: "var(--fg)" }
                : { border: "1px dashed var(--border-strong)", color: "var(--muted)" }),
          }}
        >
          {l}
        </span>
      ))}
    </span>
  );
}

export function KindBadge({ kind }: { kind: string }) {
  return (
    <span
      style={{
        fontFamily: "var(--mono)",
        fontSize: 11,
        padding: "1px 6px",
        border: "1px solid var(--border)",
        borderRadius: 4,
        color: "var(--fg-2)",
      }}
    >
      {kind.toUpperCase()}
    </span>
  );
}

/** "2026-12-16T09:00:00Z" → "12/16" (local time). */
export function shortDate(iso: string): string {
  const d = new Date(iso);
  return `${d.getMonth() + 1}/${String(d.getDate()).padStart(2, "0")}`;
}

/** Reading time at ~500 Korean characters a minute. */
export function minutes(runes: number): number {
  return Math.max(1, Math.round(runes / 500));
}
