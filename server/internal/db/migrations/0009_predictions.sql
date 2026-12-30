-- 예측·추측을 나중에 채점할 수 있게 쓰는 순간에 고정해 둔다.
-- 피드백이 ② 에서 뽑아 draft 로 넣고, 사용자가 문장·판정 기준·확인일·확신(%)을 고쳐 확정(open)한다.
-- 확인일이 되면 결과(맞음/일부/틀림/판단 불가)와 추론(타당/문제)을 따로 판정하고, AI 에게 추론 평가를 받을 수 있다.
CREATE TABLE predictions (
  id            INTEGER PRIMARY KEY,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  entry_id      INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  feedback_id   INTEGER REFERENCES feedbacks(id) ON DELETE SET NULL,
  kind          TEXT NOT NULL DEFAULT 'prediction' CHECK (kind IN ('prediction','guess','assumption')),
  quote         TEXT NOT NULL DEFAULT '',          -- ② 에서 이 예측이 쓰인 구절 (직접 추가하면 빈 문자열)
  statement     TEXT NOT NULL,                     -- 확인할 수 있게 바꾼 문장
  criteria      TEXT NOT NULL DEFAULT '',          -- 무엇을 보면 맞았다고 하는지
  due_date      TEXT,                              -- YYYY-MM-DD, 확인일
  confidence    INTEGER CHECK (confidence BETWEEN 0 AND 100),
  checkable     INTEGER NOT NULL DEFAULT 1,        -- AI 가 본 대로 채점할 수 있는 문장인지
  ai_note       TEXT NOT NULL DEFAULT '',          -- 채점할 수 있게 고치는 요령 등
  edited        INTEGER NOT NULL DEFAULT 0,        -- 사용자가 초안을 고쳤으면 1 (피드백을 다시 받아도 남김)
  reflection_then TEXT NOT NULL DEFAULT '',        -- 확정할 때의 ② (나중에 고쳐도 추론 평가는 이것으로)
  status        TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','open','judged','dismissed')),
  outcome       TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('','right','partial','wrong','unknown')),
  reasoning     TEXT NOT NULL DEFAULT '' CHECK (reasoning IN ('','sound','flawed')),
  judge_note    TEXT NOT NULL DEFAULT '',
  judge_version INTEGER NOT NULL DEFAULT 0,        -- 판정할 때마다 1씩: 추론 평가가 어느 판정에 대한 것인지
  evidence      TEXT NOT NULL DEFAULT '',
  review_status TEXT NOT NULL DEFAULT '' CHECK (review_status IN ('','running','done','failed')),
  review_json   TEXT,
  review_error  TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  confirmed_at  TEXT,
  judged_at     TEXT,
  updated_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX predictions_entry ON predictions(entry_id);
CREATE INDEX predictions_due ON predictions(user_id, status, due_date);
