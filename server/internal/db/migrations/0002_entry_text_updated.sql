-- 자동 저장은 최근 버전(10분 안)을 고쳐 쓴다. 언제 마지막으로 고쳤는지 남긴다.
ALTER TABLE entry_texts ADD COLUMN updated_at TEXT;
UPDATE entry_texts SET updated_at = created_at;

-- 같은 글(본문 해시)을 사용자별로 빨리 찾는다.
CREATE INDEX sources_user_hash ON sources(user_id, sha256);
