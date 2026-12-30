/** Thin client for the Go server's JSON API (same origin; the session is an HttpOnly cookie). */

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

async function request<T>(
  method: Method,
  path: string,
  body?: unknown,
  keepalive = false,
): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    keepalive,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  return parse<T>(res);
}

async function parse<T>(res: Response): Promise<T> {
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new ApiError(res.status, data.error ?? `요청 실패 (${res.status})`);
  }
  return data as T;
}

export type Field = "intent" | "purpose" | "reflection";

export type Category = { id: number; name: string; entries: number };

export type EntrySummary = {
  id: number;
  title: string;
  kind: "url" | "text" | "pdf";
  site: string;
  pages?: number;
  category_id: number | null;
  category: string | null;
  status: "draft" | "a_done" | "b_done";
  filled: Field[];
  to_review: number;
  created_at: string;
  updated_at: string;
};

export type Text = { field: Field; body: string; version: number; updated_at: string };

export type Entry = EntrySummary & {
  url?: string;
  text: string;
  has_file: boolean;
  texts: Partial<Record<Field, Text>>;
};

export type Preview = {
  title: string;
  text: string;
  url: string;
  site: string;
  runes: number;
  existing_entry_id?: number;
};

type Created = { id: number; existing_entry_id: number };

// ---- feedback ----

export type StoredImage = {
  id: number;
  mime: string;
  width: number;
  height: number;
  bytes: number;
};

export type Stage = "A" | "B";

export type Point = { point: string; source_quote?: string; my_quote?: string; verified?: boolean };

export type ResultA = {
  author_intent: string;
  author_quotes: string[];
  reading: { match: "close" | "partial" | "different"; missed: Point[]; added: Point[] };
  purpose: {
    fit: "fit" | "partial" | "misfit";
    valid: boolean;
    reasoning: string;
    problem: string;
    suggestion: string;
  };
  next_focus: string;
};

export type ResultB = {
  /** ① checked against the text (feedbacks made while feedback A existed have none). */
  purpose?: ResultA["purpose"];
  summary: string;
  claims: { claim: string; my_quote: string; evidence: string[]; hidden_premises: string[] }[];
  gaps: Point[];
  drift: { point: string; my_quote: string; earlier_field: Field; earlier_quote: string }[];
  past_conflicts: {
    entry_id: number;
    earlier_quote: string;
    my_quote: string;
    question: string;
    title?: string;
    date?: string;
  }[];
  // The closing part (feedbacks made before it was added have none of these, only `practice`).
  unconscious?: { field: Field; my_quote: string; thought: string }[];
  weaknesses?: Point[];
  strengths?: Point[];
  practices?: { title: string; how: string; pattern: string }[];
  practice?: { text: string; pattern: string };
};

export type Finding = {
  id: number;
  pattern: string;
  pattern_name: string;
  field: Field;
  quote_user: string;
  quote_source: string;
  source_verified: boolean | null;
  explanation: string;
  question: string;
  suggestion: string;
  confidence: number;
  status: FindingStatus;
  note: string;
  recurrence?: { before: number; before_in_category: number; category?: string };
  /** How to fix it: a reasoning technique and a drill on this text (older findings have none). */
  fix?: { method: string; drill: string };
};

export type FindingStatus = "proposed" | "accepted" | "rejected";

export type DrillWhen = "before" | "reading" | "after" | "anytime";

export type PracticePlanResult = {
  overview: string;
  focus: string;
  patterns: {
    pattern: string;
    name: string;
    why: string;
    my_quote: string;
    drills: { title: string; how: string; when: DrillWhen }[];
    check_question: string;
  }[];
  routine: string[];
};

export type PracticePlan = {
  id: number;
  status: "running" | "done" | "failed";
  error?: string;
  findings: number;
  model?: string;
  effort?: string;
  duration_ms?: number;
  created_at: string;
  finished_at?: string;
  result?: PracticePlanResult;
};

// running: a new plan is being made; plan is then the last finished one, if any.
export type PlanState = { plan: PracticePlan | null; findings: number; running?: boolean };

export type PatternStat = {
  key: string;
  name: string;
  description: string;
  custom: boolean;
  accepted: number;
  rejected: number;
  proposed: number;
  entries: number;
  last_seen?: string;
  top_category?: string;
  top_category_count?: number;
  state: "tracking" | "new" | "disputed" | "";
};

export type PatternFinding = {
  id: number;
  entry_id: number;
  entry_title: string;
  category?: string;
  stage: Stage;
  field: Field;
  quote_user: string;
  explanation: string;
  status: FindingStatus;
  note?: string;
  created_at: string;
};

export type Feedback<R> = {
  id: number;
  stage: Stage;
  status: "running" | "done" | "failed";
  error?: string;
  model?: string;
  effort?: string;
  created_at: string;
  finished_at?: string;
  duration_ms?: number;
  input_tokens?: number;
  output_tokens?: number;
  result?: R;
  findings: Finding[];
  texts: Partial<Record<Field, string>>;
};

export type FeedbackState = {
  a: Feedback<ResultA> | null;
  b: Feedback<ResultB> | null;
  suggestion: { category: string; reason: string; is_new: boolean } | null;
};

export type PredictionKind = "prediction" | "guess" | "assumption";
export type Outcome = "right" | "partial" | "wrong" | "unknown";
export type Reasoning = "sound" | "flawed";

/** The AI's look back at a judged prediction. */
export type PredictionReview = {
  outcome: Outcome;
  outcome_reason: string;
  reasoning: Reasoning;
  reasoning_reason: string;
  verdict: string;
  premises: { premise: string; held: "held" | "failed" | "unclear"; why: string }[];
  lesson: string;
  fix: { method: string; drill: string };
};

/** A prediction, guess or assumption in ②, frozen on confirming and judged later. */
export type Prediction = {
  id: number;
  entry_id: number;
  entry_title?: string;
  kind: PredictionKind;
  quote: string;
  statement: string;
  criteria: string;
  due_date: string;
  confidence: number | null;
  checkable: boolean;
  ai_note: string;
  status: "draft" | "open" | "judged" | "dismissed";
  outcome: Outcome | "";
  reasoning: Reasoning | "";
  judge_note: string;
  evidence: string;
  review_status: "" | "running" | "done" | "failed";
  review?: PredictionReview;
  review_error?: string;
  created_at: string;
  confirmed_at?: string;
  judged_at?: string;
};

export type PredictionInput = Partial<
  Pick<Prediction, "kind" | "statement" | "criteria" | "due_date"> & { confidence: number }
>;

export type Judgment = {
  outcome: Outcome;
  reasoning: Reasoning | "";
  note: string;
  evidence: string;
};

export type PredictionOverview = {
  due: Prediction[];
  upcoming: Prediction[];
  drafts: number;
  judged: number;
};

/** ①② as the entry's first feedback saw them: what a look-back is held against. */
export type RetroThen = {
  purpose: string;
  reflection: string;
  intent?: string;
  date: string;
};

export type RetroCause = "new_evidence" | "hindsight" | "reframing" | "unclear";

/** The AI's feedback on a look-back. */
export type RetroFeedback = {
  summary: string;
  changes: {
    point: string;
    then_quote: string;
    now_quote: string;
    cause: RetroCause;
    comment: string;
  }[];
  held: { point: string; then_quote: string }[];
  missed: { point: string; source_quote: string }[];
  hindsight: { risk: "low" | "medium" | "high"; why: string };
  lesson: string;
  fix: { method: string; drill: string };
  next_question: string;
};

export type Retro = {
  id: number;
  entry_id: number;
  body: string;
  then: RetroThen;
  fb_status: "" | "running" | "done" | "failed";
  feedback?: RetroFeedback;
  fb_error?: string;
  fb_stale: boolean;
  created_at: string;
  updated_at: string;
};

export type RetroState = {
  due: string | null;
  today: string;
  ready: boolean;
  then: RetroThen | null;
  items: Retro[];
};

export type RetroDue = { entry_id: number; title: string; due: string };

export const api = {
  health: () => request<{ ok: boolean; password_set: boolean }>("GET", "/api/health"),
  me: () => request<{ user_id: number }>("GET", "/api/me"),
  login: (username: string, password: string) =>
    request<{ ok: true }>("POST", "/api/login", { username, password }),
  logout: () => request<{ ok: true }>("POST", "/api/logout", {}),
  logoutAll: () => request<{ ok: true }>("POST", "/api/logout-all", {}),
  predictions: (entryId: number) =>
    request<Prediction[]>("GET", `/api/entries/${entryId}/predictions`),
  addPrediction: (entryId: number, input: PredictionInput) =>
    request<Prediction>("POST", `/api/entries/${entryId}/predictions`, input),
  predictionOverview: () => request<PredictionOverview>("GET", "/api/predictions"),
  editPrediction: (id: number, input: PredictionInput) =>
    request<Prediction>("PATCH", `/api/predictions/${id}`, input),
  confirmPrediction: (id: number) =>
    request<Prediction>("POST", `/api/predictions/${id}/confirm`, {}),
  dismissPrediction: (id: number) =>
    request<{ ok: true }>("POST", `/api/predictions/${id}/dismiss`, {}),
  judgePrediction: (id: number, j: Judgment) =>
    request<Prediction>("POST", `/api/predictions/${id}/judge`, j),
  retro: (entryId: number) => request<RetroState>("GET", `/api/entries/${entryId}/retro`),
  setRetroDue: (entryId: number, due: string | null) =>
    request<{ ok: true }>("PUT", `/api/entries/${entryId}/retro/due`, { due }),
  createRetro: (entryId: number, body: string) =>
    request<Retro>("POST", `/api/entries/${entryId}/retros`, { body }),
  /** keepalive: the request survives the tab closing (body must be under ~64KB). */
  updateRetro: (id: number, body: string, keepalive = false) =>
    request<Retro>("PATCH", `/api/retros/${id}`, { body }, keepalive),
  retroFeedback: (id: number) => request<{ ok: true }>("POST", `/api/retros/${id}/feedback`, {}),
  dueRetros: () => request<RetroDue[]>("GET", "/api/retros/due"),
  reviewPrediction: (id: number) =>
    request<{ ok: true }>("POST", `/api/predictions/${id}/review`, {}),

  categories: () => request<Category[]>("GET", "/api/categories"),
  createCategory: (name: string) => request<Category>("POST", "/api/categories", { name }),

  entries: (category?: number, pattern?: string) => {
    const q = new URLSearchParams();
    if (category) q.set("category", String(category));
    if (pattern) q.set("pattern", pattern);
    const s = q.toString();
    return request<EntrySummary[]>("GET", s ? `/api/entries?${s}` : "/api/entries");
  },
  entry: (id: number) => request<Entry>("GET", `/api/entries/${id}`),
  fetchPreview: (url: string) => request<Preview>("POST", "/api/fetch", { url }),
  createFromURL: (url: string, category_id: number | null) =>
    request<Created>("POST", "/api/entries", { kind: "url", url, category_id }),
  createFromText: (title: string, text: string, category_id: number | null) =>
    request<Created>("POST", "/api/entries", { kind: "text", title, text, category_id }),
  createFromPDF: async (file: File, category_id: number | null) => {
    const form = new FormData();
    form.append("file", file);
    if (category_id) form.append("category_id", String(category_id));
    const res = await fetch("/api/entries/pdf", {
      method: "POST",
      body: form,
      credentials: "same-origin",
    });
    return parse<Created>(res);
  },
  setCategory: (id: number, category_id: number | null) =>
    request<{ ok: true }>("PATCH", `/api/entries/${id}`, { category_id }),
  deleteEntry: (id: number) => request<{ ok: true }>("DELETE", `/api/entries/${id}`),
  /** keepalive: the request survives the tab closing (body must be under ~64KB). */
  saveText: (id: number, field: Field, body: string, keepalive = false) =>
    request<Text>("PUT", `/api/entries/${id}/texts/${field}`, { body }, keepalive),
  versions: (id: number, field: Field) =>
    request<Text[]>("GET", `/api/entries/${id}/texts/${field}/versions`),

  feedback: (id: number) => request<FeedbackState>("GET", `/api/entries/${id}/feedback`),
  requestFeedback: (id: number, stage: Stage) =>
    request<{ id: number }>("POST", `/api/entries/${id}/feedback`, { stage }),
  dismissSuggestion: (id: number) =>
    request<{ ok: true }>("DELETE", `/api/entries/${id}/suggestion`),

  decideFinding: (id: number, status: FindingStatus, note = "") =>
    request<{ ok: true }>("PATCH", `/api/findings/${id}`, { status, note }),
  patterns: (category?: number) =>
    request<PatternStat[]>(
      "GET",
      category ? `/api/patterns?category=${category}` : "/api/patterns",
    ),
  plan: () => request<PlanState>("GET", "/api/plan"),
  requestPlan: () => request<{ id: number }>("POST", "/api/plan", {}),
  patternFindings: (key: string, category?: number) =>
    request<PatternFinding[]>(
      "GET",
      `/api/patterns/${encodeURIComponent(key)}/findings${category ? `?category=${category}` : ""}`,
    ),
  /** A picture file (chosen, dropped or pasted) stored for the user. */
  uploadImage: async (file: Blob) => {
    const form = new FormData();
    form.append("file", file, "image");
    const res = await fetch("/api/images", {
      method: "POST",
      body: form,
      credentials: "same-origin",
    });
    return parse<StoredImage>(res);
  },
  /** A picture that came with pasted web content: its address or a data: URL. */
  fetchImage: (url: string) => request<StoredImage>("POST", "/api/images/fetch", { url }),
  /** A page of the entry's PDF as a picture (for charts drawn as vectors). */
  pageImage: (id: number, page: number) =>
    request<StoredImage>("POST", `/api/entries/${id}/page-image`, { page }),
  updateSource: (id: number, text: string) =>
    request<{ ok: true }>("PUT", `/api/entries/${id}/source`, { text }),
  addPattern: (name: string, description: string) =>
    request<PatternStat>("POST", "/api/patterns", { name, description }),
};
