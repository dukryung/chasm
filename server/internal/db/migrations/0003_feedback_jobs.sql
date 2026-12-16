-- 피드백은 1~2분 걸리는 백그라운드 작업이다. 진행 상태와, 어떤 ①②③ 을 보고 만든 것인지 남긴다.
ALTER TABLE feedbacks ADD COLUMN status TEXT NOT NULL DEFAULT 'done'
  CHECK (status IN ('running','done','failed'));
ALTER TABLE feedbacks ADD COLUMN error TEXT;
ALTER TABLE feedbacks ADD COLUMN texts_json TEXT;      -- 피드백을 만들 때의 ①②③ 본문
ALTER TABLE feedbacks ADD COLUMN duration_ms INTEGER;
ALTER TABLE feedbacks ADD COLUMN cost_usd REAL;         -- API 환산 비용 (구독은 호출마다 청구되지 않음)
ALTER TABLE feedbacks ADD COLUMN finished_at TEXT;
CREATE INDEX feedbacks_entry ON feedbacks(entry_id, stage, id);

-- 지적이 나온 칸(intent/purpose/reflection), 사용자에게 던지는 질문,
-- 원문 인용을 원문에서 찾았는지 (PDF 는 추출 텍스트가 달라 못 찾을 수 있다: NULL = 확인 못 함)
ALTER TABLE findings ADD COLUMN field TEXT;
ALTER TABLE findings ADD COLUMN question TEXT;
ALTER TABLE findings ADD COLUMN source_verified INTEGER;

-- AI 카테고리 추천 (적용 전까지는 추천일 뿐)
ALTER TABLE entries ADD COLUMN suggested_category TEXT;
ALTER TABLE entries ADD COLUMN suggested_reason TEXT;
