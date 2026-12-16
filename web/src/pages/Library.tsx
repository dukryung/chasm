export function Library() {
  return (
    <>
      <div className="rise">
        <h1 style={{ margin: 0, fontSize: 32, fontWeight: 600, letterSpacing: "-0.03em" }}>
          라이브러리
        </h1>
        <p style={{ margin: "8px 0 0", color: "var(--muted)" }}>
          읽은 글마다 나의 해석·목적·생각과, AI 가 짚은 사고 패턴이 쌓입니다.
        </p>
      </div>
      <section
        className="card rise"
        style={{ marginTop: 32, padding: "64px 24px", textAlign: "center", animationDelay: ".1s" }}
      >
        <p style={{ margin: 0, fontSize: 18, fontWeight: 600 }}>아직 읽은 글이 없어요</p>
        <p style={{ margin: "8px 0 0", color: "var(--fg-2)", fontSize: 14 }}>
          글 넣기(링크·텍스트·PDF)는 다음 단계(M1)에서 열립니다.
        </p>
        <button className="btn btn-primary" style={{ marginTop: 24 }} disabled>
          새 글
        </button>
      </section>
    </>
  );
}

export function Patterns() {
  return (
    <div className="rise">
      <h1 style={{ margin: 0, fontSize: 32, fontWeight: 600, letterSpacing: "-0.03em" }}>
        사고 패턴
      </h1>
      <p style={{ margin: "8px 0 0", color: "var(--muted)" }}>
        인정한 지적이 쌓이면 여기에서 재발과 개선을 보여 줍니다 (M3).
      </p>
    </div>
  );
}
