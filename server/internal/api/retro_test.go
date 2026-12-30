package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dukryung/chasm/server/internal/ai"
)

type retroState struct {
	Due   *string `json:"due"`
	Today string  `json:"today"`
	Ready bool    `json:"ready"`
	Then  *struct {
		Purpose    string `json:"purpose"`
		Reflection string `json:"reflection"`
		Date       string `json:"date"`
	} `json:"then"`
	Items []retroRow `json:"items"`
}

type retroRow struct {
	ID       int64  `json:"id"`
	Body     string `json:"body"`
	FbStatus string `json:"fb_status"`
	FbStale  bool   `json:"fb_stale"`
	Feedback *struct {
		Changes []struct {
			Cause string `json:"cause"`
		} `json:"changes"`
		Held   []any `json:"held"`
		Missed []struct {
			SourceQuote string `json:"source_quote"`
		} `json:"missed"`
		Hindsight struct {
			Risk string `json:"risk"`
		} `json:"hindsight"`
	} `json:"feedback"`
}

const myRetro = "석 달이 지나 보니 연준은 결국 침체 확인 뒤에 인하했다. 그때 늦었다고 본 판단은 맞았지만 기준은 여전히 없었다."

var lastRetroPrompt string

func answerRetro(req ai.Request) (any, error) {
	lastRetroPrompt = req.Prompt
	return map[string]any{
		"summary": "판단은 유지됐고 기준이 생기지 않았다",
		"changes": []any{
			map[string]any{"point": "기준이 없음을 인정", "then_quote": "이번 국면에서는 늦었다고 본다",
				"now_quote": "기준은 여전히 없었다", "cause": "reframing", "comment": "c"},
			map[string]any{"point": "지어낸 변화", "then_quote": "", "now_quote": "사용자가 쓰지 않은 복기 문장",
				"cause": "hindsight", "comment": "c"},
		},
		"held":          []any{map[string]any{"point": "늦었다는 판단", "then_quote": "늦었다고 본다"}},
		"missed":        []any{map[string]any{"point": "원문의 시차", "source_quote": "원문에 없는 문장입니다"}},
		"hindsight":     map[string]any{"risk": "medium", "why": "결과를 보고 판단이 맞았다고 썼다"},
		"lesson":        "판단과 함께 기준을 적는다",
		"fix":           map[string]any{"method": "m", "drill": "d"},
		"next_question": "기준을 적었나?",
	}, nil
}

func (a *app) retroState(id int64) retroState {
	var st retroState
	if code := a.do("GET", fmt.Sprintf("/api/entries/%d/retro", id), nil, &st); code != 200 {
		a.t.Fatalf("retro state: %d", code)
	}
	return st
}

func TestRetroFlow(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	id := a.textEntry()
	today := time.Now().Format("2006-01-02")

	// Not ready before a feedback.
	if st := a.retroState(id); st.Ready || st.Due != nil {
		t.Fatalf("before feedback: %+v", st)
	}
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/retros", id), map[string]any{"body": "x"}, nil); code != 409 {
		t.Fatalf("retro before feedback: %d", code)
	}

	a.write(id, "purpose", myPurpose)
	a.write(id, "reflection", myThought)
	feedback := func() {
		if code := a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", id), map[string]string{"stage": "B"}, nil); code != 202 {
			t.Fatalf("B: %d", code)
		}
		a.fb.Wait()
	}
	feedback()

	// The first look-back is 90 days after the feedback, held against ①② as it saw them.
	st := a.retroState(id)
	want := time.Now().AddDate(0, 0, 90).Format("2006-01-02")
	if !st.Ready || st.Due == nil || *st.Due != want || st.Then == nil || st.Then.Reflection != myThought ||
		st.Then.Date != today {
		t.Fatalf("after feedback: %+v due=%v", st, st.Due)
	}
	// ② changes and a new feedback comes: "then" stays the first one, and the schedule stays.
	a.write(id, "reflection", myThought+" 덧붙임.")
	feedback()
	if st := a.retroState(id); st.Then.Reflection != myThought || *st.Due != want {
		t.Fatalf("then moved: %+v", st)
	}

	// The schedule: a date after today, or none (and none survives a new feedback).
	due := fmt.Sprintf("/api/entries/%d/retro/due", id)
	if code := a.do("PUT", due, map[string]any{"due": today}, nil); code != 400 {
		t.Fatalf("due today: %d", code)
	}
	if code := a.do("PUT", due, map[string]any{"due": nil}, nil); code != 200 {
		t.Fatalf("no look-back: %d", code)
	}
	feedback()
	if st := a.retroState(id); st.Due != nil {
		t.Fatalf("none came back: %v", *st.Due)
	}

	// The date comes: the library lists it; writing the look-back settles it.
	a.store.DB.Exec(`UPDATE entries SET retro_due = ? WHERE id = ?`, today, id)
	var dues []struct {
		EntryID int64  `json:"entry_id"`
		Title   string `json:"title"`
	}
	a.do("GET", "/api/retros/due", nil, &dues)
	if len(dues) != 1 || dues[0].EntryID != id || dues[0].Title == "" {
		t.Fatalf("due list: %+v", dues)
	}
	var r retroRow
	if code := a.do("POST", fmt.Sprintf("/api/entries/%d/retros", id), map[string]any{"body": ""}, &r); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if code := a.do("POST", fmt.Sprintf("/api/retros/%d/feedback", r.ID), map[string]any{}, nil); code != 409 {
		t.Fatalf("feedback on an empty look-back: %d", code)
	}
	if code := a.do("PATCH", fmt.Sprintf("/api/retros/%d", r.ID), map[string]any{"body": myRetro}, &r); code != 200 || r.Body != myRetro {
		t.Fatalf("update: %d %+v", code, r)
	}
	a.do("GET", "/api/retros/due", nil, &dues)
	if st := a.retroState(id); st.Due != nil || len(dues) != 0 || len(st.Items) != 1 {
		t.Fatalf("not settled: %+v %+v", st, dues)
	}

	// The feedback: quotes that are not the user's are dropped; it sees then, now and the gap.
	if code := a.do("POST", fmt.Sprintf("/api/retros/%d/feedback", r.ID), map[string]any{}, nil); code != 202 {
		t.Fatalf("feedback: %d", code)
	}
	a.retro.Wait()
	st = a.retroState(id)
	got := st.Items[0]
	if got.FbStatus != "done" || got.Feedback == nil || len(got.Feedback.Changes) != 1 ||
		got.Feedback.Changes[0].Cause != "reframing" || len(got.Feedback.Held) != 1 ||
		got.Feedback.Missed[0].SourceQuote != "" || got.Feedback.Hindsight.Risk != "medium" || got.FbStale {
		t.Fatalf("retro feedback: %+v", got)
	}
	for _, w := range []string{myThought, myRetro, `days_since="0"`, "물가가 다시 오르지 않는다"} {
		if !strings.Contains(lastRetroPrompt, w) {
			t.Errorf("prompt lacks %q", w)
		}
	}
	if strings.Contains(lastRetroPrompt, "덧붙임") {
		t.Error("prompt used ② as it is now")
	}
	// Editing after the feedback marks it stale.
	a.do("PATCH", fmt.Sprintf("/api/retros/%d", r.ID), map[string]any{"body": myRetro + " 더."}, &r)
	if !r.FbStale {
		t.Error("edited look-back not marked stale")
	}
}

func TestRetrosAreTheUsers(t *testing.T) {
	a := newApp(t)
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	a.store.DB.Exec(`INSERT INTO sources(id, user_id, kind, title, text) VALUES (50, 2, 'text', 't', 'x')`)
	a.store.DB.Exec(`INSERT INTO entries(id, user_id, source_id, retro_due) VALUES (50, 2, 50, '2000-01-01')`)
	a.store.DB.Exec(`INSERT INTO retrospectives(id, user_id, entry_id, body, then_json) VALUES (9, 2, 50, 'b', '{}')`)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/entries/50/retro"}, {"PUT", "/api/entries/50/retro/due"}, {"POST", "/api/entries/50/retros"},
		{"PATCH", "/api/retros/9"}, {"POST", "/api/retros/9/feedback"},
	} {
		if code := a.do(c.method, c.path, map[string]any{"body": "x", "due": "2099-01-01"}, nil); code != 404 {
			t.Errorf("%s %s: %d", c.method, c.path, code)
		}
	}
	var dues []any
	a.do("GET", "/api/retros/due", nil, &dues)
	if len(dues) != 0 {
		t.Errorf("other user's due entries listed: %v", dues)
	}
}

// A feedback made before ①② were kept with it (texts_json NULL) is not what a look-back is held
// against: the entry is not ready rather than broken, and its date cannot be set.
func TestRetroOfAnOldFeedback(t *testing.T) {
	a := newApp(t)
	id := a.textEntry()
	if _, err := a.store.DB.Exec(`INSERT INTO feedbacks(entry_id, stage, model, effort, request_json, response_json, status)
		VALUES (?, 'B', 'm', 'e', '{}', '{}', 'done')`, id); err != nil {
		t.Fatal(err)
	}
	if st := a.retroState(id); st.Ready {
		t.Fatalf("old feedback made it ready: %+v", st)
	}
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/retro/due", id), map[string]any{"due": "2099-01-01"}, nil); code != 409 {
		t.Fatalf("due without a feedback: %d", code)
	}
}
