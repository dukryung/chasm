-- 지적 검토(M3). 피드백을 다시 받으면 예전 지적이 남으므로, 집계는 "살아 있는 지적"만 센다:
-- 사용자가 답한 지적(맞다/아니다)과, 아직 답하지 않았다면 그 단계의 가장 최근 피드백에 나온 지적.
CREATE VIEW live_findings AS
  SELECT f.* FROM findings f
  WHERE f.status <> 'proposed'
     OR f.feedback_id IN (SELECT MAX(id) FROM feedbacks WHERE status = 'done' GROUP BY entry_id, stage);

CREATE INDEX findings_pattern ON findings(pattern_id, status);
CREATE INDEX findings_feedback ON findings(feedback_id);
