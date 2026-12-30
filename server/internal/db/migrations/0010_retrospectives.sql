-- ③ 복기: 시간이 지난 뒤 그때의 ①② 를 옆에 두고 지금의 생각을 쓴다. 글마다 여러 번 쓸 수 있다.
-- retro_due 는 다음 복기 날짜(YYYY-MM-DD, 사용자 지역 날짜). 피드백을 처음 받으면 90일 뒤로 잡고,
-- 그날 복기를 쓰면 '' 로 비운다(사용자가 다음 날짜를 고름). 사용자가 30일·90일·1년 뒤나 안 함('')으로 바꿀 수 있다.
-- NULL 은 아직 잡지 않음: 피드백이 끝나면 그때만 90일 뒤로 잡는다.
ALTER TABLE entries ADD COLUMN retro_due TEXT;

-- 이미 피드백을 받은 글은 첫 피드백(①② 가 실린 것)을 받은 날(지역 날짜)로부터 90일 뒤.
UPDATE entries SET retro_due = (
  SELECT date(COALESCE(f.finished_at, f.created_at), 'localtime', '+90 days') FROM feedbacks f
  WHERE f.entry_id = entries.id AND f.stage = 'B' AND f.status = 'done' AND f.texts_json IS NOT NULL
  ORDER BY f.id LIMIT 1
) WHERE status = 'b_done';

CREATE TABLE retrospectives (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  entry_id    INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  body        TEXT NOT NULL DEFAULT '',
  then_json   TEXT NOT NULL,                   -- 그때의 ①② 와 날짜 (첫 피드백에 실린 글). 복기를 쓰는 동안 바뀌지 않는다
  fb_status   TEXT NOT NULL DEFAULT '' CHECK (fb_status IN ('','running','done','failed')),
  fb_json     TEXT,
  fb_error    TEXT NOT NULL DEFAULT '',
  fb_body     TEXT NOT NULL DEFAULT '',        -- 피드백을 요청할 때의 본문 (그 뒤 고쳤는지 알려고)
  fb_version  INTEGER NOT NULL DEFAULT 0,      -- 피드백을 요청할 때마다 1씩: 늦게 끝난 옛 요청이 덮어쓰지 않게
  created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX retrospectives_entry ON retrospectives(entry_id);
CREATE INDEX entries_retro_due ON entries(user_id, retro_due);
