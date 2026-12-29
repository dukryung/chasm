import { useCallback, useEffect, useState } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { api } from "./api";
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
    } catch {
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
