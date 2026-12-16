/** Thin client for the Go server's JSON API (same origin; the session is an HttpOnly cookie). */

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

async function request<T>(method: "GET" | "POST", path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: method === "GET" ? undefined : { "Content-Type": "application/json" },
    body: method === "GET" ? undefined : JSON.stringify(body ?? {}),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new ApiError(res.status, data.error ?? `요청 실패 (${res.status})`);
  }
  return data as T;
}

export const api = {
  health: () => request<{ ok: boolean; password_set: boolean }>("GET", "/api/health"),
  me: () => request<{ user_id: number }>("GET", "/api/me"),
  login: (password: string) => request<{ ok: true }>("POST", "/api/login", { password }),
  logout: () => request<{ ok: true }>("POST", "/api/logout"),
};
