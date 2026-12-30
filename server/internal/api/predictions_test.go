package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dukryung/chasm/server/internal/ai"
)

type predictionRow struct {
	ID           int64          `json:"id"`
	Kind         string         `json:"kind"`
	Quote        string         `json:"quote"`
	Statement    string         `json:"statement"`
	DueDate      string         `json:"due_date"`
	Confidence   *int           `json:"confidence"`
	Checkable    bool           `json:"checkable"`
	AINote       string         `json:"ai_note"`
	Status       string         `json:"status"`
	Outcome      string         `json:"outcome"`
	Reasoning    string         `json:"reasoning"`
	ReviewStatus string         `json:"review_status"`
	Review       map[string]any `json:"review"`
	EntryTitle   string         `json:"entry_title"`
}

var lastReviewPrompt string

func answerReview(req ai.Request) (any, error) {
	lastReviewPrompt = req.Prompt
	return map[string]any{
		"outcome": "right", "outcome_reason": "자료상 맞음", "reasoning": "flawed",
		"reasoning_reason": "근거가 약했다", "verdict": "운(맞음·문제)",
		"premises": []any{map[string]any{"premise": "물가가 다시 오르지 않는다", "held": "held", "why": "w"}},
		"lesson":   "기준을 먼저 정한다", "fix": map[string]any{"method": "m", "drill": "d"},
	}, nil
}

func (a *app) predictions(entry int64) []predictionRow {
	var ps []predictionRow
	if code := a.do("GET", fmt.Sprintf("/api/entries/%d/predictions", entry), nil, &ps); code != 200 {
		a.t.Fatalf("list: %d", code)
	}
	return ps
}

func TestPredictionFlow(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	id := a.textEntry()
	a.write(id, "purpose", myPurpose)
	a.write(id, "reflection", myThought)
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", id), map[string]string{"stage": "B"}, nil); code != 202 {
		t.Fatalf("B: %d", code)
	}
	a.fb.Wait()

	// The feedback drafts the predictions in ②: the invented quote is dropped, a date that is not
	// after today is left blank.
	ps := a.predictions(id)
	if len(ps) != 2 || ps[0].Status != "draft" || ps[0].Checkable || ps[0].AINote == "" || ps[0].DueDate != "2099-12-31" {
		t.Fatalf("drafts: %+v", ps)
	}
	if ps[1].Kind != "assumption" || ps[1].DueDate != "" {
		t.Fatalf("past date kept: %+v", ps[1])
	}
	p := ps[0].ID
	path := fmt.Sprintf("/api/predictions/%d", p)

	// Confirming needs a date after today and how sure.
	if code := a.do("POST", path+"/confirm", map[string]any{}, nil); code != 409 {
		t.Fatalf("confirm without confidence: %d", code)
	}
	if code := a.do("PATCH", path, map[string]any{"confidence": 120}, nil); code != 400 {
		t.Fatalf("confidence 120: %d", code)
	}
	var row predictionRow
	if code := a.do("PATCH", path, map[string]any{"confidence": 70, "statement": "고친 문장"}, &row); code != 200 ||
		*row.Confidence != 70 || row.Statement != "고친 문장" || row.DueDate != "2099-12-31" {
		t.Fatalf("edit: %d %+v", code, row)
	}
	// Judging before confirming is refused.
	if code := a.do("POST", path+"/judge", map[string]any{"outcome": "right"}, nil); code != 409 {
		t.Fatalf("judge a draft: %d", code)
	}
	if code := a.do("POST", path+"/confirm", map[string]any{}, &row); code != 200 || row.Status != "open" {
		t.Fatalf("confirm: %d %+v", code, row)
	}
	// Once confirmed it is frozen.
	if code := a.do("PATCH", path, map[string]any{"statement": "나중에 바꾼 문장"}, nil); code != 409 {
		t.Fatalf("edit after confirm: %d", code)
	}

	// ② changes after confirming: the review must still read ② as it was.
	a.write(id, "reflection", myThought+" 나중에 덧붙인 생각.")
	// A draft the user touched survives a new feedback.
	edited := ps[1].ID
	if code := a.do("PATCH", fmt.Sprintf("/api/predictions/%d", edited), map[string]any{"confidence": 40}, nil); code != 200 {
		t.Fatalf("edit second draft: %d", code)
	}
	// Feedback again: the confirmed one stays and is not offered twice; the edited draft stays.
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", id), map[string]string{"stage": "B"}, nil); code != 202 {
		t.Fatalf("B again: %d", code)
	}
	a.fb.Wait()
	ps = a.predictions(id)
	if len(ps) != 2 || ps[0].ID != p || ps[0].Status != "open" || ps[1].ID != edited || ps[1].Status != "draft" {
		t.Fatalf("after second feedback: %+v", ps)
	}
	if code := a.do("POST", fmt.Sprintf("/api/predictions/%d/dismiss", ps[1].ID), map[string]any{}, nil); code != 200 {
		t.Fatalf("dismiss: %d", code)
	}

	// Not due yet: it shows among the upcoming ones.
	var ov struct {
		Due      []predictionRow `json:"due"`
		Upcoming []predictionRow `json:"upcoming"`
		Drafts   int             `json:"drafts"`
	}
	a.do("GET", "/api/predictions", nil, &ov)
	if len(ov.Due) != 0 || len(ov.Upcoming) != 1 || ov.Upcoming[0].EntryTitle == "" || ov.Drafts != 0 {
		t.Fatalf("overview: %+v", ov)
	}

	// Review before judging is refused; judge, then review.
	if code := a.do("POST", path+"/review", map[string]any{}, nil); code != 409 {
		t.Fatalf("review before judging: %d", code)
	}
	if code := a.do("POST", path+"/judge", map[string]any{"outcome": "maybe"}, nil); code != 400 {
		t.Fatalf("bad outcome: %d", code)
	}
	if code := a.do("POST", path+"/judge", map[string]any{"outcome": "right", "reasoning": "sound",
		"evidence": "2027년 3월에 침체 판정, 5월에 첫 인하"}, &row); code != 200 || row.Status != "judged" {
		t.Fatalf("judge: %d %+v", code, row)
	}
	if code := a.do("POST", path+"/review", map[string]any{}, nil); code != 202 {
		t.Fatalf("review: %d", code)
	}
	a.pred.Wait()
	ps = a.predictions(id)
	if len(ps) != 1 || ps[0].ReviewStatus != "done" || ps[0].Review["verdict"] != "운(맞음·문제)" {
		t.Fatalf("review: %+v", ps)
	}
	// The review sees the entry, the claims and premises of its feedback, and the evidence.
	for _, want := range []string{"이번 국면에서는 늦었다고 본다", "물가가 다시 오르지 않는다", "2027년 3월에 침체 판정", "70%"} {
		if !strings.Contains(lastReviewPrompt, want) {
			t.Errorf("review prompt lacks %q", want)
		}
	}
	if strings.Contains(lastReviewPrompt, "나중에 덧붙인 생각") {
		t.Error("review read ② as it is now, not as it was when confirmed")
	}
	// A judged prediction cannot be set aside.
	if code := a.do("POST", path+"/dismiss", map[string]any{}, nil); code != 409 {
		t.Errorf("dismiss judged: %d", code)
	}
	// Judging again drops the old review.
	a.do("POST", path+"/judge", map[string]any{"outcome": "wrong", "reasoning": "flawed", "evidence": "다시 봄"}, &row)
	if row.ReviewStatus != "" || row.Review != nil || row.Outcome != "wrong" {
		t.Fatalf("rejudge: %+v", row)
	}
}

func TestPredictionsAreTheUsers(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	id := a.textEntry()
	var row predictionRow
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/predictions", id), map[string]any{"statement": "직접 쓴 예측",
		"criteria": "c", "due_date": "2099-01-01", "confidence": 60}, &row); code != 201 || row.Status != "draft" {
		t.Fatalf("add: %d %+v", code, row)
	}
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/predictions", id), map[string]any{"statement": " "}, nil); code != 400 {
		t.Fatalf("empty statement: %d", code)
	}
	// Another user's entry and prediction are invisible (404), whatever is asked.
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	a.store.DB.Exec(`INSERT INTO sources(id, user_id, kind, title, text) VALUES (50, 2, 'text', 't', 'x')`)
	a.store.DB.Exec(`INSERT INTO entries(id, user_id, source_id) VALUES (50, 2, 50)`)
	a.store.DB.Exec(`INSERT INTO predictions(id, user_id, entry_id, statement, criteria, due_date, confidence, status)
		VALUES (77, 2, 50, 's', 'c', '2099-01-01', 50, 'draft')`)
	if code := a.do("GET", "/api/entries/50/predictions", nil, nil); code != 404 {
		t.Fatalf("other user's list: %d", code)
	}
	if code := a.do("POST", "/api/entries/50/predictions", map[string]any{"statement": "x"}, nil); code != 404 {
		t.Fatalf("add to other user's entry: %d", code)
	}
	for _, p := range []string{"/confirm", "/dismiss", "/judge", "/review"} {
		if code := a.do("POST", "/api/predictions/77"+p, map[string]any{"outcome": "right"}, nil); code != 404 {
			t.Errorf("other user %s: %d", p, code)
		}
	}
	if code := a.do("PATCH", "/api/predictions/77", map[string]any{"statement": "x"}, nil); code != 404 {
		t.Errorf("other user edit: %d", code)
	}
	var ov struct {
		Drafts int `json:"drafts"`
	}
	a.do("GET", "/api/predictions", nil, &ov)
	if ov.Drafts != 1 {
		t.Errorf("drafts counted across users: %d", ov.Drafts)
	}
}

// A judgment that changes while the review runs: the review is thrown away, and the prediction
// is not left locked as "running".
func TestReviewOfAChangedJudgment(t *testing.T) {
	a := newApp(t)
	id := a.textEntry()
	a.store.DB.Exec(`INSERT INTO predictions(id, user_id, entry_id, statement, criteria, due_date, confidence, status,
		outcome, evidence, judged_at) VALUES (5, 1, ?, 's', 'c', '2099-01-01', 50, 'judged', 'right', '근거', '2026-12-30T00:00:00Z')`, id)
	a.ai.Fn = func(req ai.Request) (any, error) {
		a.store.DB.Exec(`UPDATE predictions SET judge_version = judge_version + 1 WHERE id = 5`)
		return answerReview(req)
	}
	if code := a.do("POST", "/api/predictions/5/review", map[string]any{}, nil); code != 202 {
		t.Fatalf("review: %d", code)
	}
	a.pred.Wait()
	ps := a.predictions(id)
	if len(ps) != 1 || ps[0].ReviewStatus != "failed" || ps[0].Review != nil {
		t.Fatalf("stale review: %+v", ps)
	}
	// And it can be asked again.
	a.ai.Fn = answerReview
	if code := a.do("POST", "/api/predictions/5/review", map[string]any{}, nil); code != 202 {
		t.Fatalf("review again: %d", code)
	}
	a.pred.Wait()
	if ps := a.predictions(id); ps[0].ReviewStatus != "done" {
		t.Fatalf("second review: %+v", ps[0])
	}
}
