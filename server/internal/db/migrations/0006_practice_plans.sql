-- 연습 계획: 지금까지 쌓인 사고 패턴(지적·답·반론·마지막 피드백)을 보고 AI 가 패턴마다 고치는 연습을 제시한다.
-- 글 하나가 아니라 사용자 전체에 대한 것이라 따로 둔다. 피드백처럼 1~2분 걸리는 백그라운드 작업이다.
CREATE TABLE practice_plans (
  id            INTEGER PRIMARY KEY,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  status        TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running','done','failed')),
  error         TEXT,
  model         TEXT NOT NULL DEFAULT '',
  effort        TEXT NOT NULL DEFAULT '',
  request_json  TEXT NOT NULL DEFAULT '',
  response_json TEXT NOT NULL DEFAULT '',
  findings      INTEGER NOT NULL DEFAULT 0, -- 계획을 만들 때 본 지적 수
  duration_ms   INTEGER,
  cost_usd      REAL,
  created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  finished_at   TEXT
);
CREATE INDEX practice_plans_user ON practice_plans(user_id, id);
