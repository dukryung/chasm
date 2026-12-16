package feedback

import "testing"

func TestQuoted(t *testing.T) {
	text := "중앙은행은 물가가 목표에 닿기 전부터\n움직여야 한다고 말하지만, “실제 인하는” 늦다."
	for q, want := range map[string]bool{
		"물가가 목표에 닿기 전부터 움직여야": true, // line break in the text
		"\"실제 인하는\" 늦다":       true, // different quote marks
		"물가가 목표에 닿은 뒤":        false,
		"물가":                  false, // too short to count
	} {
		if got := quoted(text, q); got != want {
			t.Errorf("%q: %v", q, got)
		}
	}
}

func TestUncheckableSourceKeepsQuote(t *testing.T) {
	fs, dropped := checkFindings([]Finding{{Field: "intent", MyQuote: "내가 쓴 문장입니다", SourceQuote: "PDF 의 문장"}},
		map[string]string{"intent": "내가 쓴 문장입니다."}, sourceText{})
	if dropped != 0 || len(fs) != 1 || fs[0].SourceQuote == "" || fs[0].SourceVerified != nil {
		t.Errorf("%+v %d", fs, dropped)
	}
}

func TestMissedPointNeedsSourceQuote(t *testing.T) {
	a := &ResultA{}
	a.Reading.Missed = []Point{{Point: "인용 없음"}, {Point: "인용 있음", SourceQuote: "원문에 있는 문장입니다"}}
	checkA(a, map[string]string{}, sourceText{text: "원문에 있는 문장입니다.", checkable: true})
	if len(a.Reading.Missed) != 1 || a.Reading.Missed[0].Point != "인용 있음" {
		t.Errorf("checkable source: %+v", a.Reading.Missed)
	}
	b := &ResultA{}
	b.Reading.Missed = []Point{{Point: "PDF"}}
	checkA(b, map[string]string{}, sourceText{})
	if len(b.Reading.Missed) != 1 {
		t.Errorf("uncheckable source dropped the point")
	}
}
