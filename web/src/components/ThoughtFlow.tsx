import type { ReactNode } from "react";
import type { Feedback, ResultB } from "../api";

/**
 * Feedback B as a flow chart: from why I read (① purpose) and what I read (② intent), through each claim of ③ in the
 * order I wrote them, to the AI's summary. Evidence feeds a claim from the left, hidden premises
 * hold it up from the right (dashed), and the places where my thinking drifted from ①②, left a
 * gap or contradicts an earlier entry are marked on the claim they belong to.
 */

const WORD = /[\p{L}\p{N}]/gu;
const squash = (s: string) => (s.match(WORD) ?? []).join("").toLowerCase();

/** Whether two quotes of my own text point at the same place (one contains the other). */
function same(a: string, b: string) {
  const [x, y] = [squash(a), squash(b)];
  return x.length >= 4 && y.length >= 4 && (x.includes(y) || y.includes(x));
}

const clip = (s: string, n: number) => {
  const r = [...s.trim()];
  return r.length > n ? r.slice(0, n).join("") + "…" : r.join("");
};

type Note = { tone: "red" | "orange" | "blue"; label: string; text: string };

export function ThoughtFlow({ fb }: { fb: Feedback<ResultB> }) {
  const r = fb.result;
  if (!r || r.claims.length === 0) return null;

  // Attach each drift, gap and conflict to the claim whose quote it points at; the rest go last.
  const notes: Note[][] = r.claims.map(() => []);
  const loose: Note[] = [];
  const driftFrom = { purpose: [] as number[], intent: [] as number[], reflection: [] as number[] };
  const attach = (quote: string, note: Note) => {
    const i = r.claims.findIndex((c) => same(c.my_quote, quote));
    (i >= 0 ? notes[i] : loose).push(note);
    return i;
  };
  for (const d of r.drift) {
    const i = attach(d.my_quote, {
      tone: "red",
      label: `${d.earlier_field === "purpose" ? "①" : "화자의 의도"} 와 어긋남`,
      text: d.point,
    });
    if (i >= 0) driftFrom[d.earlier_field]?.push(i + 1);
  }
  for (const g of r.gaps)
    attach(g.my_quote ?? "", { tone: "orange", label: "빈틈", text: g.point });
  for (const c of r.past_conflicts)
    attach(c.my_quote, { tone: "blue", label: "예전 글과 어긋남", text: c.question });

  const start = (field: "intent" | "purpose", title: string) => {
    const text = fb.texts[field] ?? "";
    const to = driftFrom[field];
    return (
      <Node title={title} tone={to.length ? "red" : undefined}>
        {clip(text, 90) || "—"}
        {to.length > 0 && (
          <div style={{ marginTop: 6, fontSize: 12, color: "var(--red)" }}>
            ↓ 주장 {to.join(", ")} 에서 달라짐
          </div>
        )}
      </Node>
    );
  };

  return (
    <figure aria-label="생각의 흐름도" style={{ margin: "20px 0 0" }}>
      <figcaption style={{ fontSize: 13, fontWeight: 600, color: "var(--fg)" }}>
        생각의 흐름
      </figcaption>
      <Legend />
      <div
        style={{ marginTop: 12, display: "flex", flexDirection: "column", alignItems: "stretch" }}
      >
        <Row center={start("purpose", "① 나의 목적 (읽기 전)")} />
        {(fb.texts.intent ?? "").trim() !== "" && (
          <>
            <Down />
            <Row center={start("intent", "내가 읽은 의도 (예전)")} />
          </>
        )}
        {r.claims.map((c, i) => (
          <div key={i} style={{ display: "contents" }}>
            <Down label={i === 0 ? "② 나의 생각" : undefined} />
            <Row
              left={
                c.evidence.length > 0 && (
                  <Side items={c.evidence} title="근거" tone="var(--green)" />
                )
              }
              right={
                c.hidden_premises.length > 0 && (
                  <Side items={c.hidden_premises} title="숨은 전제" tone="var(--orange)" dashed />
                )
              }
              leftArrow={c.evidence.length > 0 ? "→" : undefined}
              rightArrow={c.hidden_premises.length > 0 ? "⇠" : undefined}
              center={
                <Node
                  title={`주장 ${i + 1}`}
                  tone={notes[i].some((n) => n.tone === "red") ? "red" : undefined}
                  strong
                >
                  {c.claim}
                  {notes[i].map((n, k) => (
                    <NoteLine key={k} note={n} />
                  ))}
                </Node>
              }
            />
          </div>
        ))}
        {loose.length > 0 && (
          <>
            <Down />
            <Row
              center={
                <Node title="흐름 밖에서 짚은 것">
                  {loose.map((n, k) => (
                    <NoteLine key={k} note={n} />
                  ))}
                </Node>
              }
            />
          </>
        )}
        <Down />
        <Row
          center={
            <Node title="AI 정리" tone="blue">
              {r.summary}
            </Node>
          }
        />
      </div>
    </figure>
  );
}

const TONE = { red: "var(--red)", orange: "var(--orange)", blue: "var(--blue)" } as const;

function Row({
  left,
  center,
  right,
  leftArrow,
  rightArrow,
}: {
  left?: ReactNode;
  center: ReactNode;
  right?: ReactNode;
  leftArrow?: string;
  rightArrow?: string;
}) {
  return (
    <div className="flow-row">
      <div style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0 }}>
        <div style={{ flex: 1, minWidth: 0 }}>{left}</div>
        {leftArrow && (
          <span className="flow-side-arrow" aria-hidden="true" style={{ color: "var(--green)" }}>
            {leftArrow}
          </span>
        )}
      </div>
      <div style={{ minWidth: 0 }}>{center}</div>
      <div style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0 }}>
        {rightArrow && (
          <span className="flow-side-arrow" aria-hidden="true" style={{ color: "var(--orange)" }}>
            {rightArrow}
          </span>
        )}
        <div style={{ flex: 1, minWidth: 0 }}>{right}</div>
      </div>
    </div>
  );
}

function Down({ label }: { label?: string }) {
  return (
    <div className="flow-row" aria-hidden="true">
      <div />
      <div style={{ display: "flex", flexDirection: "column", alignItems: "center" }}>
        <div style={{ width: 1, height: 14, background: "var(--border-strong)" }} />
        {label && (
          <div style={{ fontSize: 12, color: "var(--muted)", padding: "2px 0" }}>{label}</div>
        )}
        <div style={{ width: 1, height: label ? 8 : 6, background: "var(--border-strong)" }} />
        <div style={{ fontSize: 10, lineHeight: 1, color: "var(--border-strong)" }}>▼</div>
      </div>
      <div />
    </div>
  );
}

function Node({
  title,
  children,
  tone,
  strong,
}: {
  title: string;
  children: ReactNode;
  tone?: keyof typeof TONE;
  strong?: boolean;
}) {
  return (
    <div
      style={{
        padding: "10px 12px",
        borderRadius: 8,
        border: `1px solid ${tone ? TONE[tone] : "var(--border-strong)"}`,
        background: "var(--surface-2)",
        fontSize: 13,
        lineHeight: 1.6,
        color: strong ? "var(--fg)" : "var(--fg-2)",
      }}
    >
      <div
        style={{
          fontSize: 11,
          fontFamily: "var(--mono)",
          color: tone ? TONE[tone] : "var(--muted)",
        }}
      >
        {title}
      </div>
      <div style={{ marginTop: 2 }}>{children}</div>
    </div>
  );
}

function Side({
  items,
  title,
  tone,
  dashed,
}: {
  items: string[];
  title: string;
  tone: string;
  dashed?: boolean;
}) {
  return (
    <div
      style={{
        padding: "8px 10px",
        borderRadius: 8,
        border: `1px ${dashed ? "dashed" : "solid"} ${tone}`,
        fontSize: 12,
        lineHeight: 1.55,
        color: "var(--fg-2)",
      }}
    >
      <div style={{ fontSize: 11, fontFamily: "var(--mono)", color: tone }}>{title}</div>
      <ul style={{ margin: "2px 0 0", paddingLeft: 16 }}>
        {items.map((t, i) => (
          <li key={i}>{t}</li>
        ))}
      </ul>
    </div>
  );
}

function NoteLine({ note }: { note: Note }) {
  return (
    <div style={{ marginTop: 6, fontSize: 12, color: "var(--fg-2)" }}>
      <span style={{ color: TONE[note.tone], fontWeight: 600 }}>{note.label}</span> · {note.text}
    </div>
  );
}

function Legend() {
  const item = (border: string, label: string) => (
    <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
      <span style={{ width: 14, height: 10, borderRadius: 3, border }} />
      {label}
    </span>
  );
  return (
    <div
      style={{
        marginTop: 6,
        display: "flex",
        gap: 14,
        flexWrap: "wrap",
        fontSize: 12,
        color: "var(--muted)",
      }}
    >
      {item("1px solid var(--green)", "근거")}
      {item("1px dashed var(--orange)", "숨은 전제")}
      {item("1px solid var(--red)", "① 과 어긋남")}
    </div>
  );
}
