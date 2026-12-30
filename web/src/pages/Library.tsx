import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { api, type Category, type EntrySummary } from "../api";
import { PredictionsDue } from "../components/PredictionsDue";
import { CategoryPicker, KindBadge, shortDate, StepBoxes, stepFlags } from "../components/bits";

const COLS = "minmax(0, 3fr) 110px 180px 70px";

export function Library() {
  const [categories, setCategories] = useState<Category[]>([]);
  const [cat, setCat] = useState<number | null>(null);
  const [entries, setEntries] = useState<EntrySummary[] | null>(null);
  const [error, setError] = useState("");
  const [params, setParams] = useSearchParams();
  const pattern = params.get("pattern") ?? "";
  const [patternName, setPatternName] = useState("");

  useEffect(() => {
    if (!pattern) return;
    api
      .patterns()
      .then((ps) => setPatternName(ps.find((p) => p.key === pattern)?.name ?? pattern))
      .catch(() => setPatternName(pattern));
  }, [pattern]);
  useEffect(() => {
    api
      .categories()
      .then(setCategories)
      .catch(() => undefined);
  }, []);
  useEffect(() => {
    api
      .entries(cat ?? undefined, pattern || undefined)
      .then((es) => {
        setEntries(es);
        setError("");
      })
      .catch(() => setError("목록을 불러오지 못했습니다"));
  }, [cat, pattern]);

  return (
    <>
      <div
        className="rise"
        style={{
          display: "flex",
          alignItems: "flex-end",
          justifyContent: "space-between",
          gap: 16,
          flexWrap: "wrap",
        }}
      >
        <div>
          <h1 style={{ margin: 0, fontSize: 32, fontWeight: 600, letterSpacing: "-0.03em" }}>
            라이브러리
          </h1>
          <p style={{ margin: "8px 0 0", color: "var(--muted)" }}>
            읽은 글마다 나의 해석·목적·생각과, AI 가 짚은 사고 패턴이 쌓입니다.
          </p>
        </div>
        <Link to="/new" className="btn btn-primary">
          + 새 글
        </Link>
      </div>

      <PredictionsDue />

      {categories.length > 0 && (
        <div className="rise" style={{ marginTop: 28, animationDelay: ".05s" }}>
          <CategoryPicker categories={categories} value={cat} onChange={setCat} allowAll />
        </div>
      )}

      {pattern && (
        <div
          className="rise"
          style={{ marginTop: 16, display: "flex", gap: 10, alignItems: "center", fontSize: 14 }}
        >
          <span style={{ color: "var(--fg-2)" }}>
            사고 패턴 <strong style={{ color: "var(--fg)" }}>{patternName}</strong> 이 나온 글
          </span>
          <button className="btn" onClick={() => setParams({})}>
            거르기 해제
          </button>
        </div>
      )}

      {error && (
        <p role="alert" style={{ color: "var(--red)" }}>
          {error}
        </p>
      )}

      {entries && entries.length === 0 && (
        <section
          className="card rise"
          style={{
            marginTop: 24,
            padding: "64px 24px",
            textAlign: "center",
            animationDelay: ".1s",
          }}
        >
          <p style={{ margin: 0, fontSize: 18, fontWeight: 600 }}>
            {pattern
              ? "조건에 맞는 글이 없어요"
              : cat
                ? "이 카테고리에는 아직 글이 없어요"
                : "아직 읽은 글이 없어요"}
          </p>
          <p style={{ margin: "8px 0 0", color: "var(--fg-2)", fontSize: 14 }}>
            링크·텍스트·PDF 로 첫 글을 넣어 보세요.
          </p>
          <Link to="/new" className="btn btn-primary" style={{ marginTop: 24 }}>
            새 글
          </Link>
        </section>
      )}

      {entries && entries.length > 0 && (
        <section
          className="card rise"
          aria-label="글 목록"
          style={{
            marginTop: 20,
            overflowX: "auto",
            background: "transparent",
            animationDelay: ".1s",
          }}
        >
          <div style={{ minWidth: 620 }}>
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
              <span>글</span>
              <span>카테고리</span>
              <span>진행</span>
              <span>날짜</span>
            </div>
            {entries.map((e) => (
              <Link
                key={e.id}
                to={`/entries/${e.id}`}
                className="row"
                style={{
                  display: "grid",
                  gridTemplateColumns: COLS,
                  gap: 16,
                  alignItems: "center",
                  padding: "16px 20px",
                  borderBottom: "1px solid var(--border)",
                }}
              >
                <span style={{ minWidth: 0 }}>
                  <span
                    style={{
                      display: "block",
                      fontSize: 15,
                      fontWeight: 500,
                      whiteSpace: "nowrap",
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                    }}
                  >
                    {e.title}
                  </span>
                  <span
                    style={{
                      display: "flex",
                      gap: 8,
                      alignItems: "center",
                      marginTop: 4,
                      fontSize: 13,
                      color: "var(--muted)",
                    }}
                  >
                    <KindBadge kind={e.kind} />
                    {e.kind === "url"
                      ? e.site
                      : e.kind === "pdf"
                        ? `${e.pages ?? "?"}쪽`
                        : "붙여넣기"}
                  </span>
                </span>
                <span style={{ fontSize: 13, color: "var(--fg-2)" }}>{e.category ?? "—"}</span>
                <span style={{ display: "flex", gap: 8, alignItems: "center" }}>
                  <StepBoxes flags={stepFlags(e)} />
                  {e.to_review > 0 && (
                    <span
                      title={`답하지 않은 지적 ${e.to_review}개`}
                      aria-label={`답하지 않은 지적 ${e.to_review}개`}
                      style={{
                        fontFamily: "var(--mono)",
                        fontSize: 11,
                        padding: "1px 6px",
                        borderRadius: 999,
                        background: "var(--blue)",
                        color: "var(--bg)",
                      }}
                    >
                      {e.to_review}
                    </span>
                  )}
                </span>
                <span style={{ fontFamily: "var(--mono)", fontSize: 12, color: "var(--muted)" }}>
                  {shortDate(e.updated_at)}
                </span>
              </Link>
            ))}
          </div>
        </section>
      )}
    </>
  );
}
