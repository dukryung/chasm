import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, type PredictionOverview, type RetroDue } from "../api";
import { dday, KIND } from "./Predictions";

/**
 * On the library, what to look back on: entries whose ③ 복기 has come, the confirmed predictions
 * whose date has come (to judge), the next ones, and how many drafts still wait to be confirmed.
 * Shows nothing until there is something to show.
 */
export function PredictionsDue() {
  const [o, setO] = useState<PredictionOverview | null>(null);
  const [retros, setRetros] = useState<RetroDue[]>([]);
  useEffect(() => {
    api
      .predictionOverview()
      .then(setO)
      .catch(() => setO(null));
    api
      .dueRetros()
      .then(setRetros)
      .catch(() => setRetros([]));
  }, []);
  const none = !o || (o.due.length === 0 && o.upcoming.length === 0 && o.drafts === 0);
  if (none && retros.length === 0) return null;

  return (
    <section
      className="card rise"
      aria-label="돌아볼 것"
      style={{ marginTop: 28, padding: "18px 20px", animationDelay: ".05s" }}
    >
      {retros.length > 0 && (
        <div style={{ marginBottom: o && !none ? 16 : 0 }}>
          <div style={{ fontSize: 15, fontWeight: 600 }}>
            복기할 때가 된 글 <span style={{ color: "var(--orange)" }}>{retros.length}</span>
          </div>
          <ul style={{ margin: "10px 0 0", padding: 0, listStyle: "none" }}>
            {retros.map((r) => (
              <li key={r.entry_id} style={{ marginTop: 8 }}>
                <Link
                  to={`/entries/${r.entry_id}#retro`}
                  style={{ display: "flex", gap: 10, alignItems: "baseline", fontSize: 14 }}
                >
                  <span style={{ color: "var(--orange)", fontSize: 12, whiteSpace: "nowrap" }}>
                    {dday(r.due)}
                  </span>
                  <span style={{ color: "var(--fg)" }}>{r.title}</span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}
      {!o || none ? null : o.due.length > 0 ? (
        <>
          <div style={{ fontSize: 15, fontWeight: 600 }}>
            확인할 때가 된 예측 <span style={{ color: "var(--orange)" }}>{o.due.length}</span>
          </div>
          <ul style={{ margin: "10px 0 0", padding: 0, listStyle: "none" }}>
            {o.due.map((p) => (
              <li key={p.id} style={{ marginTop: 8 }}>
                <Link
                  to={`/entries/${p.entry_id}#predictions`}
                  style={{ display: "flex", gap: 10, alignItems: "baseline", fontSize: 14 }}
                >
                  <span style={{ color: "var(--orange)", fontSize: 12, whiteSpace: "nowrap" }}>
                    {dday(p.due_date)}
                  </span>
                  <span style={{ color: "var(--fg)" }}>{p.statement}</span>
                  <span style={{ color: "var(--muted)", fontSize: 12, whiteSpace: "nowrap" }}>
                    {KIND[p.kind]} · {p.entry_title}
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        </>
      ) : (
        o.upcoming.length > 0 && (
          <div style={{ fontSize: 14, color: "var(--fg-2)" }}>
            다음 확인:{" "}
            <Link
              to={`/entries/${o.upcoming[0].entry_id}#predictions`}
              style={{ color: "var(--fg)" }}
            >
              {o.upcoming[0].statement}
            </Link>{" "}
            <span style={{ color: "var(--muted)" }}>
              ({o.upcoming[0].due_date} · {dday(o.upcoming[0].due_date)})
            </span>
          </div>
        )
      )}
      {o && o.drafts > 0 && (
        <div style={{ marginTop: 8, fontSize: 13, color: "var(--muted)" }}>
          확정하지 않은 예측이 {o.drafts}개 있어요. 글의 「나중에 채점할 예측」에서 확정하세요.
        </div>
      )}
    </section>
  );
}
