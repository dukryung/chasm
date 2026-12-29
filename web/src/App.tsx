import { useCallback, useEffect, useState } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { api, ApiError } from "./api";
import { AppShell } from "./components/AppShell";
import { Login } from "./pages/Login";
import { EntryPage } from "./pages/EntryPage";
import { Library } from "./pages/Library";
import { Patterns } from "./pages/Patterns";
import { NewEntry } from "./pages/NewEntry";

type Auth = "checking" | "in" | "out";

export function App() {
  const [auth, setAuth] = useState<Auth>("checking");

  const check = useCallback(() => {
    api
      .me()
      .then(() => setAuth("in"))
      .catch(() => setAuth("out"));
  }, []);
  useEffect(check, [check]);

  async function logout() {
    await api.logout().catch(() => undefined);
    setAuth("out");
  }

  async function logoutAll() {
    if (!window.confirm("폰·노트북 등 이 계정으로 로그인한 모든 기기에서 로그아웃할까요?")) return;
    try {
      await api.logoutAll();
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) {
        // This device's session had already ended: log in again, then end the others.
        window.alert(
          "이 기기의 로그인이 이미 끝났어요. 다시 로그인한 뒤 「모든 기기에서 로그아웃」을 눌러 주세요.",
        );
        setAuth("out");
        return;
      }
      window.alert("모든 기기 로그아웃에 실패했어요. 잠시 뒤 다시 시도해 주세요.");
      return;
    }
    setAuth("out");
  }

  if (auth === "checking") return null;
  if (auth === "out") {
    return (
      <Routes>
        <Route path="*" element={<Login onLogin={() => setAuth("in")} />} />
      </Routes>
    );
  }
  return (
    <AppShell onLogout={logout} onLogoutAll={logoutAll}>
      <Routes>
        <Route path="/" element={<Library />} />
        <Route path="/new" element={<NewEntry />} />
        <Route path="/entries/:id" element={<EntryPage />} />
        <Route path="/patterns" element={<Patterns />} />
        <Route path="/login" element={<Navigate to="/" replace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </AppShell>
  );
}
