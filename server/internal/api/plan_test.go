package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dukryung/chasm/server/internal/ai"
)

type planState struct {
	Findings int  `json:"findings"`
	Running  bool `json:"running"`
	Plan     *struct {
		Status   string `json:"status"`
		Error    string `json:"error"`
		Findings int    `json:"findings"`
		Result   struct {
			Overview string `json:"overview"`
			Focus    string `json:"focus"`
			Patterns []struct {
				Pattern string `json:"pattern"`
				Name    string `json:"name"`
				MyQuote string `json:"my_quote"`
				Drills  []any  `json:"drills"`
			} `json:"patterns"`
			Routine []string `json:"routine"`
		} `json:"result"`
	} `json:"plan"`
}

func answerPlan(req ai.Request) (any, error) {
	drill := map[string]any{"title": "반대 근거 먼저", "how": "①을 쓴 뒤 반대 결론의 문장을 찾는다", "when": "before"}
	return map[string]any{
		"overview": "결론을 먼저 정하고 읽는다",
		"focus":    "not_a_pattern",
		"patterns": []any{
			map[string]any{"pattern": "confirmation", "why": "목적에 결론이 들어 있다", "my_quote": "근거를 더 모으려고",
				"drills": []any{drill}, "check_question": "반대 근거는?"},
			// Not shown to the AI, or already given: dropped.
			map[string]any{"pattern": "made_up", "why": "", "my_quote": "", "drills": []any{}, "check_question": ""},
			map[string]any{"pattern": "confirmation", "why": "중복", "my_quote": "", "drills": []any{}, "check_question": ""},
		},
		"routine": []string{"① 을 쓴 뒤 반대 결론을 하나 적는다"},
	}, nil
}

func TestPracticePlan(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	var st planState
	if a.do("GET", "/api/plan", nil, &st); st.Plan != nil || st.Findings != 0 {
		t.Fatalf("empty: %+v", st)
	}
	if code := a.do("POST", "/api/plan", map[string]any{}, nil); code != 409 {
		t.Errorf("plan with no findings: %d", code)
	}
	e, f := a.entryWithA(nil)
	a.do("PATCH", fmt.Sprintf("/api/findings/%d", f), map[string]any{"status": "accepted"}, nil)

	a.ai.Fn = answerPlan
	if code := a.do("POST", "/api/plan", map[string]any{}, nil); code != 202 {
		t.Fatalf("plan: %d", code)
	}
	a.plan.Wait()
	calls := a.ai.Calls()
	if p := calls[len(calls)-1].Prompt; !strings.Contains(p, "근거를 더 모으려고") || !strings.Contains(p, "[맞다]") {
		t.Errorf("plan prompt lacks the accepted finding:\n%s", p)
	}
	a.do("GET", "/api/plan", nil, &st)
	if st.Plan == nil || st.Plan.Status != "done" || st.Plan.Findings != 1 || st.Findings != 1 {
		t.Fatalf("plan: %+v", st.Plan)
	}
	r := st.Plan.Result
	if len(r.Patterns) != 1 || r.Patterns[0].Name != "확증 편향" || r.Patterns[0].MyQuote != "근거를 더 모으려고" ||
		len(r.Patterns[0].Drills) != 1 || r.Focus != "confirmation" || len(r.Routine) != 1 {
		t.Errorf("checked plan: %+v", r)
	}

	// While a new plan is made, the last one stays on screen.
	release := make(chan struct{})
	a.ai.Fn = func(ai.Request) (any, error) { <-release; return nil, errors.New("한도 초과") }
	a.do("POST", "/api/plan", map[string]any{}, nil)
	a.do("GET", "/api/plan", nil, &st)
	if !st.Running || st.Plan == nil || st.Plan.Status != "done" || len(st.Plan.Result.Patterns) != 1 {
		t.Errorf("while running: %+v", st)
	}
	if code := a.do("POST", "/api/plan", map[string]any{}, nil); code != 409 {
		t.Errorf("second run at once: %d", code)
	}
	// A failed retry keeps showing the last good plan, with the failure noted.
	close(release)
	a.plan.Wait()
	a.do("GET", "/api/plan", nil, &st)
	if st.Plan == nil || st.Plan.Status != "done" || !strings.Contains(st.Plan.Error, "한도 초과") ||
		len(st.Plan.Result.Patterns) != 1 {
		t.Errorf("after a failed retry: %+v", st.Plan)
	}

	// Deleting the entry takes its sentence out of the plan.
	if code := a.do("DELETE", fmt.Sprintf("/api/entries/%d", e), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	a.do("GET", "/api/plan", nil, &st)
	if st.Plan == nil || len(st.Plan.Result.Patterns) != 1 || st.Plan.Result.Patterns[0].MyQuote != "" {
		t.Errorf("deleted entry's sentence kept: %+v", st.Plan)
	}
}

func TestPracticePlanQuoteMustBeShown(t *testing.T) {
	a := newApp(t)
	a.ai.Fn = fakeCoach
	a.entryWithA(nil)
	a.ai.Fn = func(req ai.Request) (any, error) {
		out, _ := answerPlan(req)
		out.(map[string]any)["patterns"].([]any)[0].(map[string]any)["my_quote"] = "내가 쓰지 않은 문장입니다"
		return out, nil
	}
	a.do("POST", "/api/plan", map[string]any{}, nil)
	a.plan.Wait()
	var st planState
	a.do("GET", "/api/plan", nil, &st)
	if st.Plan == nil || len(st.Plan.Result.Patterns) != 1 || st.Plan.Result.Patterns[0].MyQuote != "" {
		t.Errorf("invented quote kept: %+v", st.Plan)
	}
}
