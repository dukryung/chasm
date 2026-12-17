-- 지적 검토(M3). 같은 단계 피드백을 다시 받으면 예전 지적이 남으므로, 집계는 "살아 있는 지적"만 센다:
-- 1) 글·단계마다 가장 최근 피드백의 지적 전부
-- 2) 그보다 예전 피드백에서 답한 지적은, 최근 피드백에 같은 패턴이 없을 때만, 그 패턴의 가장 최근 답 하나
-- 다시 받을 때 같은 패턴의 예전 답은 새 지적으로 옮겨지므로(feedback.finish), 한 글에서 같은 답이 두 번 세이지 않는다.
CREATE VIEW live_findings AS
  SELECT f.* FROM findings f JOIN feedbacks fb ON fb.id = f.feedback_id
  WHERE f.feedback_id = (SELECT MAX(l.id) FROM feedbacks l
      WHERE l.entry_id = fb.entry_id AND l.stage = fb.stage AND l.status = 'done')
    OR (f.status <> 'proposed'
      AND f.id = (SELECT MAX(o.id) FROM findings o JOIN feedbacks ob ON ob.id = o.feedback_id
        WHERE o.entry_id = f.entry_id AND ob.stage = fb.stage AND o.pattern_id = f.pattern_id AND o.status <> 'proposed')
      AND NOT EXISTS (SELECT 1 FROM findings n
        WHERE n.entry_id = f.entry_id AND n.pattern_id = f.pattern_id
        AND n.feedback_id = (SELECT MAX(l.id) FROM feedbacks l
          WHERE l.entry_id = fb.entry_id AND l.stage = fb.stage AND l.status = 'done')));

CREATE INDEX findings_pattern ON findings(pattern_id, status);
CREATE INDEX findings_feedback ON findings(feedback_id);
