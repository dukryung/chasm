package api

import (
	"fmt"
	"strings"
	"testing"
)

// feedbackA runs feedback A on a new text entry (fakeCoach gives one confirmation finding).
func (a *app) entryWithA(category any) (entry, finding int64) {
	a.t.Helper()
	var out struct {
		ID int64 `json:"id"`
	}
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "title": "금리", "text": article, "category_id": category}, &out)
	a.fb.Wait()
	a.write(out.ID, "intent", myIntent)
	a.write(out.ID, "purpose", myPurpose)
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", out.ID), map[string]string{"stage": "A"}, nil); code != 202 {
		a.t.Fatalf("A: %d", code)
	}
	a.fb.Wait()
	st := a.state(out.ID)
	if st.A == nil || len(st.A.Findings) == 0 {
		a.t.Fatalf("no findings: %+v", st.A)
	}
	var fid struct {
		A struct {
			Findings []struct {
				ID int64 `json:"id"`
			} `json:"findings"`
		} `json:"a"`
	}
	a.do("GET", fmt.Sprintf("/api/entries/%d/feedback", out.ID), nil, &fid)
	return out.ID, fid.A.Findings[0].ID
}

type stat struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Accepted    int    `json:"accepted"`
	Rejected    int    `json:"rejected"`
	Proposed    int    `json:"proposed"`
	State       string `json:"state"`
	TopCategory string `json:"top_category"`
}

func (a *app) stats(query string) map[string]stat {
	var list []stat
	if code := a.do("GET", "/api/patterns"+query, nil, &list); code != 200 {
		a.t.Fatalf("patterns %d", code)
	}
	out := map[string]stat{}
	for _, s := range list {
		out[s.Key] = s
	}
	return out
}

func TestDecideFinding(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	_, fid := a.entryWithA(nil)
	path := fmt.Sprintf("/api/findings/%d", fid)
	if code := a.do("PATCH", path, map[string]string{"status": "maybe"}, nil); code != 400 {
		t.Errorf("bad status: %d", code)
	}
	if s := a.stats("")["confirmation"]; s.Proposed != 1 || s.State != "new" {
		t.Errorf("before: %+v", s)
	}
	a.do("PATCH", path, map[string]string{"status": "accepted"}, nil)
	if s := a.stats("")["confirmation"]; s.Accepted != 1 || s.Proposed != 0 || s.State != "tracking" {
		t.Errorf("accepted: %+v", s)
	}
	a.do("PATCH", path, map[string]string{"status": "rejected", "note": "반대 근거도 적었다"}, nil)
	if s := a.stats("")["confirmation"]; s.Rejected != 1 || s.Accepted != 0 {
		t.Errorf("rejected: %+v", s)
	}
	a.do("PATCH", path, map[string]string{"status": "proposed"}, nil)
	if s := a.stats("")["confirmation"]; s.Proposed != 1 || s.Rejected != 0 {
		t.Errorf("undo: %+v", s)
	}

	// Another user's finding is not there.
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	a.store.DB.Exec(`INSERT INTO sources(id, user_id, kind, title, text) VALUES (50, 2, 'text', 't', 'x')`)
	a.store.DB.Exec(`INSERT INTO entries(id, user_id, source_id) VALUES (50, 2, 50)`)
	a.store.DB.Exec(`INSERT INTO feedbacks(id, entry_id, stage, model, effort, request_json, response_json) VALUES (50, 50, 'A', '', '', '', '')`)
	a.store.DB.Exec(`INSERT INTO findings(id, entry_id, feedback_id, pattern_id, quote_user, explanation) VALUES (500, 50, 50, 1, 'q', 'e')`)
	if code := a.do("PATCH", "/api/findings/500", map[string]string{"status": "accepted"}, nil); code != 404 {
		t.Errorf("other user's finding: %d", code)
	}
	if s := a.stats("")["confirmation"]; s.Accepted != 0 {
		t.Errorf("other user's finding counted: %+v", s)
	}
}

func TestRebuttalReachesNextAnalysis(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	_, fid := a.entryWithA(nil)
	a.do("PATCH", fmt.Sprintf("/api/findings/%d", fid), map[string]string{"status": "rejected", "note": "반대 근거를 일부러 찾아 읽었다"}, nil)
	a.entryWithA(nil)
	calls := a.ai.Calls()
	var last string
	for _, c := range calls {
		if strings.Contains(string(c.Schema), "author_intent") {
			last = c.Prompt
		}
	}
	if !strings.Contains(last, "<my_rebuttals>") || !strings.Contains(last, "반대 근거를 일부러 찾아 읽었다") {
		t.Errorf("rebuttal missing from prompt:\n%s", last)
	}
}

func TestRecurrenceAndCategoryStats(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	var cat struct {
		ID int64 `json:"id"`
	}
	a.do("POST", "/api/categories", map[string]string{"name": "경제"}, &cat)
	_, f1 := a.entryWithA(cat.ID)
	a.do("PATCH", fmt.Sprintf("/api/findings/%d", f1), map[string]string{"status": "accepted"}, nil)

	e2, _ := a.entryWithA(cat.ID)
	var st struct {
		A struct {
			Findings []struct {
				Recurrence struct {
					Before           int    `json:"before"`
					BeforeInCategory int    `json:"before_in_category"`
					Category         string `json:"category"`
				} `json:"recurrence"`
			} `json:"findings"`
		} `json:"a"`
	}
	a.do("GET", fmt.Sprintf("/api/entries/%d/feedback", e2), nil, &st)
	if r := st.A.Findings[0].Recurrence; r.Before != 1 || r.BeforeInCategory != 1 || r.Category != "경제" {
		t.Errorf("recurrence: %+v", r)
	}
	if s := a.stats("")["confirmation"]; s.TopCategory != "경제" {
		t.Errorf("top category: %+v", s)
	}
	if s := a.stats("?category=none")["confirmation"]; s.Accepted != 0 || s.Proposed != 0 {
		t.Errorf("no-category filter: %+v", s)
	}

	// Feedback A again: the unanswered finding of e2 is replaced, not counted twice.
	a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", e2), map[string]string{"stage": "A"}, nil)
	a.fb.Wait()
	if s := a.stats("")["confirmation"]; s.Proposed != 1 || s.Accepted != 1 {
		t.Errorf("after rerun: %+v", s)
	}

	// Library: filter by pattern, count of findings to review.
	var list []struct {
		ID       int64 `json:"id"`
		ToReview int   `json:"to_review"`
	}
	a.do("GET", "/api/entries?pattern=confirmation", nil, &list)
	if len(list) != 2 {
		t.Fatalf("pattern filter: %+v", list)
	}
	for _, e := range list {
		if want := map[bool]int{true: 1, false: 0}[e.ID == e2]; e.ToReview != want {
			t.Errorf("entry %d to_review %d", e.ID, e.ToReview)
		}
	}
	a.do("GET", "/api/entries?pattern=strawman", nil, &list)
	if len(list) != 0 {
		t.Errorf("strawman: %+v", list)
	}
	var items []struct {
		EntryID int64  `json:"entry_id"`
		Status  string `json:"status"`
	}
	a.do("GET", "/api/patterns/confirmation/findings", nil, &items)
	if len(items) != 2 {
		t.Errorf("pattern findings: %+v", items)
	}
}

func TestCustomPattern(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	var p struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if code := a.do("POST", "/api/patterns", map[string]string{"name": "말 바꾸기", "description": "같은 단어를 다른 뜻으로 씀"}, &p); code != 201 {
		t.Fatalf("add: %d", code)
	}
	if code := a.do("POST", "/api/patterns", map[string]string{"name": "말 바꾸기", "description": "x"}, nil); code != 409 {
		t.Errorf("duplicate: %d", code)
	}
	if code := a.do("POST", "/api/patterns", map[string]string{"name": "", "description": "x"}, nil); code != 400 {
		t.Errorf("empty: %d", code)
	}
	if _, ok := a.stats("")[p.Key]; !ok {
		t.Errorf("not in dictionary")
	}
	a.entryWithA(nil)
	calls := a.ai.Calls()
	if sys := calls[len(calls)-1].System; !strings.Contains(sys, "말 바꾸기") || !strings.Contains(string(calls[len(calls)-1].Schema), p.Key) {
		t.Errorf("custom pattern not given to the AI")
	}
}
