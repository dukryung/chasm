package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/feedback"
)

type feedbackRun struct {
	ID       int64           `json:"id"`
	Status   string          `json:"status"`
	Error    string          `json:"error"`
	Result   json.RawMessage `json:"result"`
	Findings []struct {
		Pattern        string `json:"pattern"`
		QuoteUser      string `json:"quote_user"`
		QuoteSource    string `json:"quote_source"`
		SourceVerified *bool  `json:"source_verified"`
		Fix            struct {
			Method string `json:"method"`
			Drill  string `json:"drill"`
		} `json:"fix"`
	} `json:"findings"`
}

type feedbackState struct {
	A          *feedbackRun `json:"a"`
	B          *feedbackRun `json:"b"`
	Suggestion *struct {
		Category string `json:"category"`
		IsNew    bool   `json:"is_new"`
	} `json:"suggestion"`
}

func (a *app) textEntry() int64 {
	var out struct {
		ID int64 `json:"id"`
	}
	if code := a.do("POST", "/api/entries", map[string]any{"kind": "text", "title": "금리", "text": article}, &out); code != 201 {
		a.t.Fatalf("create %d", code)
	}
	a.fb.Wait() // category suggestion
	return out.ID
}

func (a *app) write(id int64, field, body string) {
	if code := a.do("PUT", fmt.Sprintf("/api/entries/%d/texts/%s", id, field), map[string]string{"body": body}, nil); code != 200 {
		a.t.Fatalf("save %s: %d", field, code)
	}
}

func (a *app) state(id int64) feedbackState {
	var st feedbackState
	if code := a.do("GET", fmt.Sprintf("/api/entries/%d/feedback", id), nil, &st); code != 200 {
		a.t.Fatalf("feedback %d", code)
	}
	return st
}

const (
	myIntent  = "중앙은행이 무능해서 금리 인하가 늘 늦는다는 비판이다."
	myPurpose = "연준이 늦었다는 근거를 더 모으려고 읽는다."
	myThought = "다시 읽으니 글은 기준을 밝히라고 요구한다. 그래도 이번 국면에서는 늦었다고 본다."
)

// answerA has one finding that quotes the user correctly and one that invents a quote.
func answerA(req ai.Request) (any, error) {
	return map[string]any{
		"author_intent": "인하 시점의 시차를 묻는다.",
		"author_quotes": []string{"이 글은 그 시차를 묻는다", "원문에 없는 문장입니다"},
		"reading": map[string]any{"match": "partial",
			"missed": []any{map[string]any{"point": "반대 시각", "source_quote": "실제 인하는 대부분 경기 둔화가 확인된 뒤에 온다"}},
			"added":  []any{map[string]any{"point": "판단을 덧붙임", "my_quote": "중앙은행이 무능해서"}}},
		"purpose": map[string]any{"fit": "partial", "valid": true, "reasoning": "r", "problem": "결론 선행", "suggestion": "s"},
		"findings": []any{
			map[string]any{"pattern": "confirmation", "field": "purpose", "my_quote": "근거를 더 모으려고",
				"source_quote": "물가는 영원히 오른다고 본다", "explanation": "e", "question": "q", "suggestion": "", "confidence": 0.8},
			map[string]any{"pattern": "overgeneralize", "field": "intent", "my_quote": "사용자가 쓰지 않은 문장",
				"source_quote": "", "explanation": "e", "question": "q", "suggestion": "", "confidence": 0.6},
		},
		"next_focus": "어떤 실수를 더 피하려는가?",
	}, nil
}

// answerB has one finding that quotes the user correctly and one that invents a quote.
func answerB(req ai.Request) (any, error) {
	return map[string]any{
		"purpose": map[string]any{"fit": "partial", "valid": true, "reasoning": "r", "problem": "결론 선행", "suggestion": "s"},
		"summary": "요약",
		"claims":  []any{map[string]any{"claim": "늦었다", "my_quote": "이번 국면에서는 늦었다고 본다", "evidence": []string{}, "hidden_premises": []string{"물가가 다시 오르지 않는다"}}},
		"gaps":    []any{},
		"drift":   []any{},
		"past_conflicts": []any{map[string]any{"entry_id": 999, "earlier_quote": "x", "my_quote": "이번 국면에서는",
			"question": "?"}},
		"findings": []any{
			map[string]any{"pattern": "confirmation", "field": "purpose", "my_quote": "근거를 더 모으려고",
				"source_quote": "물가는 영원히 오른다고 본다", "explanation": "e", "question": "q", "suggestion": "", "confidence": 0.8,
				"fix": map[string]any{"method": "반대 문장을 먼저 찾는다", "drill": "①을 반대 결론으로 다시 써 본다"}},
			map[string]any{"pattern": "overgeneralize", "field": "reflection", "my_quote": "사용자가 쓰지 않은 문장",
				"source_quote": "", "explanation": "e", "question": "q", "suggestion": "", "confidence": 0.6,
				"fix": map[string]any{"method": "m", "drill": "d"}},
		},
		"unconscious": []any{
			map[string]any{"field": "purpose", "my_quote": "늦었다는 근거를 더 모으려고", "thought": "결론을 정하고 읽기 시작함"},
			map[string]any{"field": "intent", "my_quote": "그래도 이번 국면에서는", "thought": "처음 결론으로 돌아감"},
			map[string]any{"field": "intent", "my_quote": "사용자가 쓰지 않은 문장", "thought": "지어낸 단계"},
		},
		"weaknesses": []any{map[string]any{"point": "기준을 밝히지 않음", "my_quote": "늦었다고 본다"},
			map[string]any{"point": "지어낸 인용", "my_quote": "없는 문장입니다"}},
		"strengths": []any{map[string]any{"point": "다시 읽고 고침", "my_quote": "다시 읽으니"}},
		"practices": []any{map[string]any{"title": "반대 근거 먼저", "how": "①을 쓴 뒤 반대 근거를 하나 찾는다",
			"pattern": "confirmation"}},
		"predictions": []any{
			map[string]any{"kind": "prediction", "my_quote": "이번 국면에서는 늦었다고 본다",
				"statement": "2027년 말까지 연준이 경기 침체를 공식 확인한 뒤에야 첫 인하를 한다",
				"criteria":  "NBER 침체 판정일과 첫 인하일 비교", "due_date": "2099-12-31", "checkable": false,
				"note": "'늦었다'의 기준을 정해야 채점할 수 있다"},
			map[string]any{"kind": "guess", "my_quote": "사용자가 쓰지 않은 예측", "statement": "s", "criteria": "c",
				"due_date": "2099-01-01", "checkable": true, "note": ""},
			map[string]any{"kind": "assumption", "my_quote": "글은 기준을 밝히라고 요구한다",
				"statement": "글이 판단 기준을 요구한다", "criteria": "원문 확인", "due_date": "2001-01-01",
				"checkable": true, "note": ""},
		},
	}, nil
}

func fakeCoach(req ai.Request) (any, error) {
	switch {
	case strings.Contains(string(req.Schema), "author_intent"):
		return answerA(req)
	case strings.Contains(string(req.Schema), "past_conflicts"):
		return answerB(req)
	case strings.Contains(string(req.Schema), "next_question"):
		return answerRetro(req)
	case strings.Contains(string(req.Schema), "premises"):
		return answerReview(req)
	default:
		return map[string]any{"category": "경제", "is_new": true, "reason": "금리 이야기"}, nil
	}
}

func TestFeedbackFlow(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	id := a.textEntry()
	path := fmt.Sprintf("/api/entries/%d/feedback", id)

	st := a.state(id)
	if st.Suggestion == nil || st.Suggestion.Category != "경제" || !st.Suggestion.IsNew {
		t.Fatalf("suggestion: %+v", st.Suggestion)
	}
	var e struct {
		Status string `json:"status"`
	}
	a.write(id, "purpose", myPurpose)
	if code := a.do("POST", path, map[string]string{"stage": "B"}, nil); code != 409 {
		t.Errorf("feedback before ③: %d", code)
	}
	a.write(id, "reflection", myThought)
	// ② and feedback A are gone: A is refused, the one feedback needs only ① and ③.
	if code := a.do("POST", path, map[string]string{"stage": "A"}, nil); code != 409 {
		t.Errorf("A: %d", code)
	}
	if code := a.do("POST", path, map[string]string{"stage": "B"}, nil); code != 202 {
		t.Fatalf("B: %d", code)
	}
	a.fb.Wait()
	st = a.state(id)
	if st.B == nil || st.B.Status != "done" {
		t.Fatalf("B: %+v", st.B)
	}
	var b struct {
		PastConflicts []any `json:"past_conflicts"`
		Claims        []any `json:"claims"`
		Unconscious   []struct {
			Field string `json:"field"`
		} `json:"unconscious"`
		Weaknesses []any `json:"weaknesses"`
		Strengths  []any `json:"strengths"`
		Practices  []struct {
			Title string `json:"title"`
		} `json:"practices"`
	}
	json.Unmarshal(st.B.Result, &b)
	if len(b.PastConflicts) != 0 || len(b.Claims) != 1 {
		t.Errorf("B checks: %+v", b)
	}
	// Steps and points whose quote is not in my texts are dropped; the order of the steps stays.
	if len(b.Unconscious) != 2 || b.Unconscious[0].Field != "purpose" || b.Unconscious[1].Field != "reflection" ||
		len(b.Weaknesses) != 1 || len(b.Strengths) != 1 || len(b.Practices) != 1 || b.Practices[0].Title != "반대 근거 먼저" {
		t.Errorf("closing part: %+v", b)
	}
	// The invented quote is dropped; the kept finding carries how to fix it.
	if len(st.B.Findings) != 1 || st.B.Findings[0].Pattern != "confirmation" ||
		st.B.Findings[0].Fix.Method != "반대 문장을 먼저 찾는다" || st.B.Findings[0].Fix.Drill == "" {
		t.Fatalf("findings: %+v", st.B.Findings)
	}
	if f := st.B.Findings[0]; f.QuoteSource != "" || f.SourceVerified != nil {
		t.Errorf("source quote not in the text was kept: %+v", f)
	}
	var pc struct {
		Purpose struct {
			Fit string `json:"fit"`
		} `json:"purpose"`
	}
	json.Unmarshal(st.B.Result, &pc)
	if pc.Purpose.Fit != "partial" {
		t.Errorf("purpose check: %+v", pc)
	}
	// No ② and no A: the prompt does not carry them.
	calls := a.ai.Calls()
	if last := calls[len(calls)-1]; strings.Contains(last.Prompt, "<my_intent>") || strings.Contains(last.Prompt, "<feedback_a_summary>") {
		t.Errorf("prompt still has ② or A")
	}
	a.do("GET", fmt.Sprintf("/api/entries/%d", id), nil, &e)
	if e.Status != "b_done" {
		t.Errorf("entry status %q", e.Status)
	}

	// Choosing a category by hand settles the suggestion.
	var cat struct {
		ID int64 `json:"id"`
	}
	a.do("POST", "/api/categories", map[string]string{"name": "경제"}, &cat)
	a.do("PATCH", fmt.Sprintf("/api/entries/%d", id), map[string]any{"category_id": cat.ID}, nil)
	if st := a.state(id); st.Suggestion != nil {
		t.Errorf("suggestion still shown: %+v", st.Suggestion)
	}
}

func TestFeedbackFailureIsRecorded(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = func(req ai.Request) (any, error) { return nil, errors.New("한도 초과") }
	id := a.textEntry()
	a.write(id, "reflection", myThought)
	a.write(id, "purpose", myPurpose)
	a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", id), map[string]string{"stage": "B"}, nil)
	a.fb.Wait()
	st := a.state(id)
	if st.B == nil || st.B.Status != "failed" || !strings.Contains(st.B.Error, "한도 초과") {
		t.Fatalf("A: %+v", st.B)
	}
	if st.Suggestion != nil {
		t.Errorf("failed suggestion stored")
	}
}

func TestOneFeedbackRunAtATime(t *testing.T) {
	a := newApp(t)
	release := make(chan struct{})
	a.ai.Fn = func(req ai.Request) (any, error) {
		if strings.Contains(string(req.Schema), "past_conflicts") {
			<-release
		}
		return fakeCoach(req)
	}
	id := a.textEntry()
	a.write(id, "reflection", myThought)
	a.write(id, "purpose", myPurpose)
	path := fmt.Sprintf("/api/entries/%d/feedback", id)
	if code := a.do("POST", path, map[string]string{"stage": "B"}, nil); code != 202 {
		t.Fatalf("first: %d", code)
	}
	if code := a.do("POST", path, map[string]string{"stage": "B"}, nil); code != 409 {
		t.Errorf("second while running: %d", code)
	}
	if st := a.state(id); st.B == nil || st.B.Status != "running" {
		t.Errorf("state while running: %+v", st.B)
	}
	close(release)
	a.fb.Wait()
}

func TestOtherUsersFeedbackIsInvisible(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	a.store.DB.Exec(`INSERT INTO users(id, password_hash) VALUES (2, 'x')`)
	a.store.DB.Exec(`INSERT INTO sources(id, user_id, kind, title, text) VALUES (50, 2, 'text', 't', 'x')`)
	a.store.DB.Exec(`INSERT INTO entries(id, user_id, source_id) VALUES (50, 2, 50)`)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/entries/50/feedback"}, {"POST", "/api/entries/50/feedback"},
	} {
		if code := a.do(c.method, c.path, map[string]string{"stage": "B"}, nil); code != 404 {
			t.Errorf("%s %s: %d", c.method, c.path, code)
		}
	}
}

func TestRestartMarksRunningFailed(t *testing.T) {
	a := newApp(t)
	id := a.textEntry()
	a.store.DB.Exec(`INSERT INTO feedbacks(entry_id, stage, model, effort, request_json, response_json, status)
		VALUES (?, 'A', '', '', '{}', '', 'running')`, id)
	if err := a.fb.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := a.state(id); st.A == nil || st.A.Status != "failed" || !strings.Contains(st.A.Error, "다시 시작") {
		t.Fatalf("%+v", st.A)
	}
}

func TestCloseStopsRunningFeedback(t *testing.T) {
	a := newApp(t)
	started := make(chan struct{})
	a.ai.FnCtx = func(ctx context.Context, req ai.Request) (any, error) {
		if strings.Contains(string(req.Schema), "past_conflicts") {
			close(started)
			<-ctx.Done() // like the CLI: killed when the service stops
			return nil, ctx.Err()
		}
		return fakeCoach(req)
	}
	id := a.textEntry()
	a.write(id, "reflection", myThought)
	a.write(id, "purpose", myPurpose)
	a.do("POST", fmt.Sprintf("/api/entries/%d/feedback", id), map[string]string{"stage": "B"}, nil)
	<-started
	a.fb.Close()
	if st := a.state(id); st.B == nil || st.B.Status != "failed" || !strings.Contains(st.B.Error, "멈춰") {
		t.Fatalf("%+v", st.B)
	}
	if _, err := a.fb.Request(context.Background(), 1, id, "B"); !errors.Is(err, feedback.ErrClosed) {
		t.Errorf("request after close: %v", err)
	}
}

func TestLateSuggestionDoesNotOverrideChosenCategory(t *testing.T) {
	a := newApp(t)
	release := make(chan struct{})
	a.ai.Fn = func(req ai.Request) (any, error) {
		<-release
		return fakeCoach(req)
	}
	var out struct {
		ID int64 `json:"id"`
	}
	a.do("POST", "/api/entries", map[string]any{"kind": "text", "title": "금리", "text": article}, &out)
	var cat struct {
		ID int64 `json:"id"`
	}
	a.do("POST", "/api/categories", map[string]string{"name": "직접 고름"}, &cat)
	a.do("PATCH", fmt.Sprintf("/api/entries/%d", out.ID), map[string]any{"category_id": cat.ID}, nil)
	close(release)
	a.fb.Wait()
	var stored sql.NullString
	a.store.DB.QueryRow(`SELECT suggested_category FROM entries WHERE id = ?`, out.ID).Scan(&stored)
	if stored.Valid {
		t.Errorf("late suggestion stored: %q", stored.String)
	}
}

func TestPastConflictWithEarlierEntry(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	old := a.textEntry()
	a.write(old, "reflection", "기대가 고정되기 전에 서두르면 신뢰를 잃는다.")
	id := a.textEntry()
	a.write(id, "reflection", myThought)
	a.write(id, "purpose", myPurpose)
	a.write(id, "reflection", myThought)
	a.ai.Fn = func(req ai.Request) (any, error) {
		v, err := fakeCoach(req)
		if m, ok := v.(map[string]any); ok && m["past_conflicts"] != nil {
			m["past_conflicts"] = []any{map[string]any{"entry_id": old, "earlier_quote": "서두르면 신뢰를 잃는다",
				"my_quote": "이번 국면에서는 늦었다고 본다", "question": "생각이 바뀐 건가요?"}}
		}
		return v, err
	}
	path := fmt.Sprintf("/api/entries/%d/feedback", id)
	a.do("POST", path, map[string]string{"stage": "B"}, nil)
	a.fb.Wait()
	a.do("POST", path, map[string]string{"stage": "B"}, nil)
	a.fb.Wait()
	var b struct {
		PastConflicts []struct {
			EntryID int64  `json:"entry_id"`
			Title   string `json:"title"`
		} `json:"past_conflicts"`
	}
	json.Unmarshal(a.state(id).B.Result, &b)
	if len(b.PastConflicts) != 1 || b.PastConflicts[0].EntryID != old || b.PastConflicts[0].Title != "금리" {
		t.Errorf("%+v", b.PastConflicts)
	}
}
