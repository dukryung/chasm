-- 지적 검토(M3). 같은 단계 피드백을 다시 받으면 예전 지적이 남으므로, 집계는 "살아 있는 지적"만 센다:
-- 1) 글·단계마다 가장 최근 피드백의 지적 전부
-- 2) 그보다 예전 피드백에서 답한 지적은, 최근 피드백에 같은 패턴·같은 문장의 지적이 없을 때만
--    (있으면 그 답은 새 지적으로 옮겨졌다: feedback.finish). 같은 문장에 여러 번 답했으면 가장 최근 것 하나.
CREATE VIEW live_findings AS
  SELECT f.* FROM findings f JOIN feedbacks fb ON fb.id = f.feedback_id
  WHERE f.feedback_id = (SELECT MAX(l.id) FROM feedbacks l
      WHERE l.entry_id = fb.entry_id AND l.stage = fb.stage AND l.status = 'done')
    OR (f.status <> 'proposed'
      AND f.id = (SELECT MAX(o.id) FROM findings o JOIN feedbacks ob ON ob.id = o.feedback_id
        WHERE o.entry_id = f.entry_id AND ob.stage = fb.stage AND o.pattern_id = f.pattern_id
        AND o.quote_user = f.quote_user)
      AND NOT EXISTS (SELECT 1 FROM findings n
        WHERE n.entry_id = f.entry_id AND n.pattern_id = f.pattern_id AND n.quote_user = f.quote_user
        AND n.feedback_id = (SELECT MAX(l.id) FROM feedbacks l
          WHERE l.entry_id = fb.entry_id AND l.stage = fb.stage AND l.status = 'done')));

CREATE INDEX findings_pattern ON findings(pattern_id, status);
CREATE INDEX findings_feedback ON findings(feedback_id);
