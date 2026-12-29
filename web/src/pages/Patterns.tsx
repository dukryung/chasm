import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, ApiError, type Category, type PatternFinding, type PatternStat } from "../api";
import { CategoryPicker, shortDate } from "../components/bits";
import { stageName } from "../components/Feedback";
import { PracticePlan } from "../components/PracticePlan";

const STATE: Record<string, { label: string; color: string }> = {
  tracking: { label: "추적 중", color: "var(--orange)" },
  new: { label: "답 기다림", color: "var(--blue)" },
  disputed: { label: "AI 교정 후보", color: "var(--muted)" },
};

const COLS = "minmax(0, 3fr) 100px 150px minmax(0, 1.2fr) 70px";

/** The pattern dictionary and how each pattern has piled up across entries. */
export function Patterns() {
  const [categories, setCategories] = useState<Category[]>([]);
  const [cat, setCat] = useState<number | null>(null);
  const [stats, setStats] = useState<PatternStat[] | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const [error, setError] = useState("");

  const [reload, setReload] = useState(0);

  useEffect(() => {
    api
      .categories()
      .then(setCategories)
      .catch(() => undefined);
  }, []);
  useEffect(() => {
    api
      .patterns(cat ?? undefined)
      .then((s) => {
        setStats(s);
        setError("");
      })
      .catch(() => setError("패턴을 불러오지 못했습니다"));
  }, [cat, reload]);

  const seen = stats?.filter((p) => p.accepted + p.rejected + p.proposed > 0) ?? [];
  const unseen = stats?.filter((p) => p.accepted + p.rejected + p.proposed === 0) ?? [];
  const disputed = seen.filter((p) => p.state === "disputed");

  return (
    <>
      <div className="rise">
        <h1 style={{ margin: 0, fontSize: 32, fontWeight: 600, letterSpacing: "-0.03em" }}>
          사고 패턴
        </h1>
        <p style={{ margin: "8px 0 0", color: "var(--muted)" }}>
          지적에 답한 기록이 쌓입니다. 맞다고 한 패턴은 추적하고, 아니라고 한 지적은 반론과 함께
          다음 분석에 보냅니다.
        </p>
      </div>

      <PracticePlan />

      {categories.length > 0 && (
        <div className="rise" style={{ marginTop: 28, animationDelay: ".05s" }}>
          <CategoryPicker categories={categories} value={cat} onChange={setCat} allowAll />
        </div>
      )}

      {error && (
        <p role="alert" style={{ color: "var(--red)" }}>
          {error}
        </p>
      )}

      {stats && seen.length === 0 && (
        <section
          className="card rise"
          style={{ marginTop: 24, padding: "56px 24px", textAlign: "center" }}
        >
          <p style={{ margin: 0, fontSize: 18, fontWeight: 600 }}>아직 쌓인 지적이 없어요</p>
          <p style={{ margin: "8px 0 0", color: "var(--fg-2)", fontSize: 14 }}>
            글을 읽고 피드백을 받으면, AI 가 짚은 패턴이 여기에 모입니다.
          </p>
        </section>
      )}

      {seen.length > 0 && (
        <section
          className="card rise"
          aria-label="나타난 패턴"
          style={{ marginTop: 20, overflowX: "auto", background: "transparent" }}
        >
          <div style={{ minWidth: 680 }}>
            <div
              style={{
                display: "grid",
                gridTemplateColumns: COLS,
                gap: 16,
                padding: "12px 20px",
                borderBottom: "1px solid var(--border)",
                background: "var(--surface)",
                fontFamily: "var(--mono)",
                fontSize: 12,
                color: "var(--muted)",
              }}
            >
              <span>패턴</span>
              <span>상태</span>
              <span>맞다 · 아니다 · 대기</span>
              <span>어디서</span>
              <span>마지막</span>
            </div>
            {seen.map((p) => (
              <PatternRow
                key={p.key}
                p={p}
                open={open === p.key}
                category={cat ?? undefined}
                onToggle={() => setOpen(open === p.key ? null : p.key)}
              />
            ))}
          </div>
        </section>
      )}

      {disputed.length > 0 && (
        <section className="card rise" style={{ marginTop: 20, padding: 20 }}>
          <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>AI 도 교정 중</h2>
          <p style={{ margin: "6px 0 0", fontSize: 14, color: "var(--fg-2)", lineHeight: 1.7 }}>
            {disputed.map((p) => `'${p.name}'`).join(", ")} 지적에 맞다보다 아니다가 많았어요. AI 가
            잘못 읽고 있을 수 있는 유형이라, 다음 분석부터 반론을 함께 보내 같은 오판을 줄입니다.
          </p>
        </section>
      )}

      {stats && (
        <details className="rise" style={{ marginTop: 24 }}>
          <summary style={{ cursor: "pointer", fontSize: 14, color: "var(--fg-2)" }}>
            패턴 사전 ({stats.length}개) · 아직 안 나온 패턴 {unseen.length}개 · 내 패턴 더하기
          </summary>
          <div style={{ marginTop: 12, display: "grid", gap: 8 }}>
            {stats.map((p) => (
              <div key={p.key} style={{ fontSize: 14 }}>
                <strong>{p.name}</strong>
                {p.custom && (
                  <span style={{ marginLeft: 6, fontSize: 12, color: "var(--muted)" }}>
                    내 패턴
                  </span>
                )}
                <span style={{ color: "var(--muted)" }}> — {p.description}</span>
              </div>
            ))}
          </div>
          <AddPattern onAdded={() => setReload((n) => n + 1)} />
        </details>
      )}
    </>
  );
}

function PatternRow({
  p,
  open,
  category,
  onToggle,
}: {
  p: PatternStat;
  open: boolean;
  category?: number;
  onToggle: () => void;
}) {
  const [items, setItems] = useState<PatternFinding[] | null>(null);
  useEffect(() => {
    if (!open) return;
    let alive = true;
    api
      .patternFindings(p.key, category)
      .then((f) => alive && setItems(f))
      .catch(() => alive && setItems([]));
    return () => {
      alive = false;
    };
  }, [open, p.key, category]);
  const st = STATE[p.state];
  return (
    <div style={{ borderBottom: "1px solid var(--border)" }}>
      <button
        type="button"
        className="row"
        aria-expanded={open}
        onClick={onToggle}
        style={{
          display: "grid",
          gridTemplateColumns: COLS,
          gap: 16,
          alignItems: "center",
          width: "100%",
          padding: "16px 20px",
          border: 0,
          background: "none",
          color: "inherit",
          font: "inherit",
          textAlign: "left",
          cursor: "pointer",
        }}
      >
        <span style={{ minWidth: 0 }}>
          <span style={{ display: "block", fontSize: 15, fontWeight: 500 }}>{p.name}</span>
          <span style={{ display: "block", marginTop: 2, fontSize: 13, color: "var(--muted)" }}>
            {p.description}
          </span>
        </span>
        <span style={{ fontSize: 13, color: st?.color ?? "var(--muted)" }}>{st?.label ?? ""}</span>
        <span style={{ fontFamily: "var(--mono)", fontSize: 13 }}>
          <span style={{ color: "var(--orange)" }}>{p.accepted}</span> ·{" "}
          <span style={{ color: "var(--fg-2)" }}>{p.rejected}</span> ·{" "}
          <span style={{ color: "var(--blue)" }}>{p.proposed}</span>
        </span>
        <span style={{ fontSize: 13, color: "var(--fg-2)" }}>
          {p.top_category ? `${p.top_category} 글 ${p.top_category_count}편` : "—"}
        </span>
        <span style={{ fontFamily: "var(--mono)", fontSize: 12, color: "var(--muted)" }}>
          {p.last_seen ? shortDate(p.last_seen) : ""}
        </span>
      </button>
      {open && (
        <div style={{ padding: "0 20px 16px", display: "grid", gap: 10 }}>
          {items === null && (
            <span style={{ fontSize: 13, color: "var(--muted)" }}>불러오는 중…</span>
          )}
          {items?.map((f) => (
            <div key={f.id} style={{ fontSize: 14, lineHeight: 1.6 }}>
              <Link to={`/entries/${f.entry_id}`} style={{ color: "var(--blue)" }}>
                {f.entry_title}
              </Link>
              <span style={{ marginLeft: 8, fontSize: 12, color: "var(--muted)" }}>
                {[f.category, stageName(f.stage), shortDate(f.created_at), ANSWER[f.status]]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
              <div style={{ color: "var(--fg-2)" }}>「{f.quote_user}」</div>
              {f.note && <div style={{ color: "var(--muted)" }}>반론: {f.note}</div>}
            </div>
          ))}
          <Link
            to={`/?pattern=${encodeURIComponent(p.key)}`}
            style={{ fontSize: 13, color: "var(--blue)" }}
          >
            이 패턴이 나온 글 목록 →
          </Link>
        </div>
      )}
    </div>
  );
}

const ANSWER = { proposed: "답 기다림", accepted: "맞다", rejected: "아니다" };

function AddPattern({ onAdded }: { onAdded: () => void }) {
  const [name, setName] = useState("");
  const [desc, setDesc] = useState("");
  const [error, setError] = useState("");
  return (
    <form
      style={{ marginTop: 16, display: "flex", gap: 8, flexWrap: "wrap", alignItems: "flex-start" }}
      onSubmit={async (e) => {
        e.preventDefault();
        try {
          await api.addPattern(name, desc);
          setName("");
          setDesc("");
          setError("");
          onAdded();
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "더하지 못했습니다");
        }
      }}
    >
      <input
        aria-label="패턴 이름"
        placeholder="이름 (예: 말 바꾸기)"
        value={name}
        maxLength={30}
        onChange={(e) => setName(e.target.value)}
        style={{
          height: 40,
          padding: "0 12px",
          borderRadius: 8,
          border: "1px solid var(--border-strong)",
        }}
      />
      <input
        aria-label="패턴 설명"
        placeholder="설명 (예: 같은 단어를 다른 뜻으로 씀)"
        value={desc}
        maxLength={200}
        onChange={(e) => setDesc(e.target.value)}
        style={{
          flex: "1 1 260px",
          height: 40,
          padding: "0 12px",
          borderRadius: 8,
          border: "1px solid var(--border-strong)",
        }}
      />
      <button className="btn" type="submit" disabled={!name.trim() || !desc.trim()}>
        더하기
      </button>
      {error && (
        <p role="alert" style={{ flexBasis: "100%", margin: 0, color: "var(--red)", fontSize: 13 }}>
          {error}
        </p>
      )}
      <p style={{ flexBasis: "100%", margin: 0, fontSize: 13, color: "var(--muted)" }}>
        더한 패턴은 다음 분석부터 AI 도 사용합니다.
      </p>
    </form>
  );
}
