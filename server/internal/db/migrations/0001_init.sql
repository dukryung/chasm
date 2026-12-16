-- chasm 초기 스키마 (docs/PLAN.md 6장 「데이터 모델」). 시각은 UTC ISO-8601 문자열.

CREATE TABLE users (
  id            INTEGER PRIMARY KEY,
  email         TEXT UNIQUE,                 -- 처음엔 NULL (비밀번호 하나로 로그인)
  password_hash TEXT NOT NULL,
  created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE sessions (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,           -- sha256(쿠키 토큰). 토큰 자체는 저장하지 않는다
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE categories (
  id      INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name    TEXT NOT NULL,
  UNIQUE (user_id, name)
);

CREATE TABLE sources (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('url','text','pdf')),
  url        TEXT,
  title      TEXT NOT NULL DEFAULT '',
  text       TEXT,
  file_path  TEXT,
  pages      INTEGER,
  sha256     TEXT,
  fetched_at TEXT,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE entries (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  source_id   INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
  category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL,
  status      TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','a_done','b_done')),
  created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX entries_user ON entries(user_id, created_at);

-- ①②③ 은 고칠 때마다 새 버전 줄을 쌓는다.
CREATE TABLE entry_texts (
  id         INTEGER PRIMARY KEY,
  entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  field      TEXT NOT NULL CHECK (field IN ('intent','purpose','reflection')),
  body       TEXT NOT NULL,
  version    INTEGER NOT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  UNIQUE (entry_id, field, version)
);

CREATE TABLE feedbacks (
  id                INTEGER PRIMARY KEY,
  entry_id          INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  stage             TEXT NOT NULL CHECK (stage IN ('A','B')),
  model             TEXT NOT NULL,
  effort            TEXT NOT NULL,
  request_json      TEXT NOT NULL,
  response_json     TEXT NOT NULL,
  input_tokens      INTEGER NOT NULL DEFAULT 0,
  output_tokens     INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

-- user_id 가 NULL 이면 모두가 쓰는 기본 패턴.
CREATE TABLE patterns (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER REFERENCES users(id) ON DELETE CASCADE,
  key         TEXT NOT NULL,
  name        TEXT NOT NULL,
  description TEXT NOT NULL,
  created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE UNIQUE INDEX patterns_key ON patterns(COALESCE(user_id, 0), key);

CREATE TABLE findings (
  id           INTEGER PRIMARY KEY,
  entry_id     INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  feedback_id  INTEGER NOT NULL REFERENCES feedbacks(id) ON DELETE CASCADE,
  pattern_id   INTEGER NOT NULL REFERENCES patterns(id),
  quote_user   TEXT NOT NULL,
  quote_source TEXT,
  explanation  TEXT NOT NULL,
  suggestion   TEXT,
  confidence   REAL,
  status       TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed','accepted','rejected')),
  user_note    TEXT,
  decided_at   TEXT
);
CREATE INDEX findings_entry ON findings(entry_id);

CREATE TABLE practices (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pattern_id INTEGER REFERENCES patterns(id),
  text       TEXT NOT NULL,
  status     TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','done')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

INSERT INTO patterns (user_id, key, name, description) VALUES
  (NULL, 'confirmation',        '확증 편향',       '내 생각에 맞는 근거만 고르고 반대 근거를 지움'),
  (NULL, 'overgeneralize',      '과잉 일반화',     '사례 하나로 "항상", "모두"를 말함'),
  (NULL, 'black_white',         '흑백 사고',       '중간 선택지를 지우고 둘 중 하나로 봄'),
  (NULL, 'purpose_projection',  '목적 투사',       '내가 원하는 결론을 글의 의도로 읽음'),
  (NULL, 'conclusion_first',    '결론 선행',       '결론을 정하고 근거를 끼워 맞춤'),
  (NULL, 'strawman',            '허수아비',         '상대 주장을 약하게 바꿔 놓고 반박함'),
  (NULL, 'authority',           '권위 의존',       '누가 말했는지로 맞고 틀림을 정함'),
  (NULL, 'causal_confusion',    '인과 혼동',       '함께 일어난 것을 원인과 결과로 봄'),
  (NULL, 'emotional',           '감정적 추론',     '느낌을 사실의 근거로 씀'),
  (NULL, 'anchoring',           '앵커링',           '처음 본 숫자·인상에 판단이 묶임'),
  (NULL, 'hidden_premise',      '숨은 전제',       '검증하지 않은 전제 위에 주장을 세움'),
  (NULL, 'ignore_alternatives', '대안 무시',       '다른 설명이나 선택지를 살피지 않음'),
  (NULL, 'moving_goalposts',    '기준 바꾸기',     '반박되면 주장의 기준을 바꿈'),
  (NULL, 'vague_claim',         '모호한 주장',     '확인할 수 없을 만큼 흐릿하게 말함'),
  (NULL, 'inefficient_path',    '비효율적 경로',   '결론에 닿기까지 불필요하게 돌아감');
