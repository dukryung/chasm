import type { ReactNode } from "react";
import { NavLink, Link } from "react-router-dom";
import { MobiusLogo } from "./MobiusLogo";

const navStyle = ({ isActive }: { isActive: boolean }) => ({
  color: isActive ? "var(--fg)" : "var(--muted)",
  fontWeight: isActive ? 500 : 400,
});

export function AppShell({
  children,
  onLogout,
  onLogoutAll,
}: {
  children: ReactNode;
  onLogout: () => void;
  onLogoutAll?: () => void;
}) {
  return (
    <div style={{ minHeight: "100vh" }}>
      <header style={{ borderBottom: "1px solid var(--border)" }}>
        <div
          style={{
            maxWidth: 1200,
            margin: "0 auto",
            padding: "0 24px",
            height: 64,
            display: "flex",
            alignItems: "center",
            gap: 32,
          }}
        >
          <Link
            to="/"
            style={{
              display: "flex",
              alignItems: "center",
              gap: 10,
              fontWeight: 600,
              fontSize: 17,
              letterSpacing: "-0.02em",
            }}
          >
            <MobiusLogo size={40} />
            chasm
          </Link>
          <nav style={{ display: "flex", gap: 24, fontSize: 14 }}>
            <NavLink to="/" end style={navStyle}>
              라이브러리
            </NavLink>
            <NavLink to="/patterns" style={navStyle}>
              사고 패턴
            </NavLink>
          </nav>
          <div style={{ flex: 1 }} />
          {onLogoutAll && (
            <button
              type="button"
              onClick={onLogoutAll}
              title="이 계정으로 로그인한 모든 기기의 세션을 끝냅니다"
              style={{
                background: "none",
                border: 0,
                padding: 0,
                fontSize: 13,
                color: "var(--muted)",
                cursor: "pointer",
                textDecoration: "underline",
                textUnderlineOffset: 3,
              }}
            >
              모든 기기에서 로그아웃
            </button>
          )}
          <button className="btn" style={{ height: 34 }} onClick={onLogout}>
            로그아웃
          </button>
        </div>
      </header>
      <main style={{ maxWidth: 1200, margin: "0 auto", padding: "40px 24px 64px" }}>
        {children}
      </main>
    </div>
  );
}
