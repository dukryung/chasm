import { useEffect, useState, type FormEvent } from "react";
import { MobiusLogo } from "../components/MobiusLogo";
import { api, ApiError } from "../api";

export function Login({ onLogin }: { onLogin: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [passwordSet, setPasswordSet] = useState<boolean | null>(null);

  useEffect(() => {
    api
      .health()
      .then((h) => setPasswordSet(h.password_set))
      .catch(() => setPasswordSet(null));
  }, []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.login(username, password);
      onLogin();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "서버에 연결할 수 없습니다");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div style={{ minHeight: "100vh", position: "relative", overflow: "hidden" }}>
      <div
        aria-hidden="true"
        style={{
          position: "absolute",
          inset: 0,
          backgroundImage:
            "linear-gradient(#ffffff0d 1px, transparent 1px), linear-gradient(90deg, #ffffff0d 1px, transparent 1px)",
          backgroundSize: "64px 64px",
          maskImage: "radial-gradient(ellipse 70% 60% at 50% 38%, #000 30%, transparent 75%)",
          WebkitMaskImage: "radial-gradient(ellipse 70% 60% at 50% 38%, #000 30%, transparent 75%)",
        }}
      />
      <main
        style={{
          position: "relative",
          maxWidth: 560,
          margin: "0 auto",
          padding: "96px 24px",
          textAlign: "center",
        }}
      >
        <div style={{ position: "relative", display: "flex", justifyContent: "center" }}>
          <div
            aria-hidden="true"
            style={{
              position: "absolute",
              left: "50%",
              top: "50%",
              width: 480,
              height: 240,
              borderRadius: "50%",
              background: "radial-gradient(closest-side, #7c3aed55, #2563eb33 55%, transparent)",
              filter: "blur(40px)",
              transform: "translate(-50%, -50%)", // also when the animation is off (reduced motion)
              animation: "glow 6s ease-in-out infinite",
            }}
          />
          <div
            role="img"
            aria-label="chasm 로고"
            // A little wider than the column: the logo keeps its full size on desktop and fits phones.
            style={{ position: "relative", flexShrink: 0, width: "min(520px, calc(100vw - 48px))" }}
          >
            <MobiusLogo size={520} variant="hero" />
          </div>
        </div>
        <h1
          className="rise"
          style={{
            margin: "40px 0 0",
            fontSize: 44,
            fontWeight: 700,
            letterSpacing: "-0.04em",
            animationDelay: ".9s",
          }}
        >
          chasm
        </h1>
        <p
          className="rise"
          style={{ margin: "12px 0 0", color: "var(--fg-2)", animationDelay: "1s" }}
        >
          읽고, 쓰고, 다시 생각하기.
        </p>

        {passwordSet === false ? (
          <div
            className="card rise"
            style={{ marginTop: 36, padding: 20, textAlign: "left", animationDelay: "1.1s" }}
          >
            <p style={{ margin: 0, fontWeight: 500 }}>먼저 아이디와 비밀번호를 정하세요</p>
            <p style={{ margin: "8px 0 0", fontSize: 14, color: "var(--fg-2)" }}>
              터미널의 <code style={{ fontFamily: "var(--mono)" }}>server/</code> 에서 실행한 뒤
              새로 고침하세요.
            </p>
            <pre
              style={{
                margin: "12px 0 0",
                padding: 12,
                borderRadius: 6,
                background: "var(--bg)",
                border: "1px solid var(--border)",
                fontFamily: "var(--mono)",
                fontSize: 13,
              }}
            >
              go run ./cmd/chasm set-password
            </pre>
          </div>
        ) : (
          <form
            onSubmit={submit}
            className="rise"
            aria-label="로그인"
            style={{
              margin: "36px auto 0",
              maxWidth: 360,
              display: "flex",
              flexDirection: "column",
              gap: 8,
              animationDelay: "1.1s",
            }}
          >
            <label htmlFor="username" style={HIDDEN}>
              아이디
            </label>
            <input
              id="username"
              type="text"
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              autoFocus
              placeholder="아이디"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              style={FIELD}
            />
            <label htmlFor="password" style={HIDDEN}>
              비밀번호
            </label>
            <input
              id="password"
              type="password"
              autoComplete="current-password"
              placeholder="비밀번호"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              style={FIELD}
            />
            <button
              className="btn btn-primary"
              style={{ height: 44, marginTop: 4 }}
              disabled={busy || !username.trim() || !password}
            >
              {busy ? "확인 중…" : "들어가기"}
            </button>
          </form>
        )}
        {error && (
          <p role="alert" style={{ margin: "14px 0 0", color: "var(--red)", fontSize: 14 }}>
            {error}
          </p>
        )}
      </main>
    </div>
  );
}

const HIDDEN = { position: "absolute", left: -9999 } as const;

const FIELD = {
  height: 44,
  padding: "0 14px",
  borderRadius: 6,
  border: "1px solid var(--border-strong)",
  fontSize: 15,
} as const;
