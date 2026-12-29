-- 원문과 ①②③ 에 들어가는 이미지. 글 안에서는 `![설명](img:<id>)` 한 줄로 가리킨다.
-- 파일은 내용 해시로 data/images/ 에 한 번만 두고, 행은 사용자마다 둔다 (올린 사람만 볼 수 있다).
CREATE TABLE images (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  sha256     TEXT NOT NULL,
  mime       TEXT NOT NULL CHECK (mime IN ('image/png','image/jpeg','image/gif','image/webp')),
  width      INTEGER NOT NULL,
  height     INTEGER NOT NULL,
  bytes      INTEGER NOT NULL,
  file_path  TEXT NOT NULL,
  source_url TEXT,                -- 웹에서 가져왔으면 그 주소
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE UNIQUE INDEX images_user_hash ON images(user_id, sha256);

-- 사용자가 원문을 고친 때. 고친 원문은 reextract 가 덮어쓰지 않고, 새 글이 재사용하지 않는다.
ALTER TABLE sources ADD COLUMN edited_at TEXT;
