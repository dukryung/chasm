package feedback

import (
	"encoding/json"
	"strings"
)

// Output shapes. Every field is required in the schema (structured output); "none" is an empty
// string or array. Quotes are copied verbatim from the text so the server can check them.

type Finding struct {
	Pattern     string  `json:"pattern"`
	Field       string  `json:"field"` // intent | purpose | reflection
	MyQuote     string  `json:"my_quote"`
	SourceQuote string  `json:"source_quote"`
	Explanation string  `json:"explanation"`
	Question    string  `json:"question"`
	Suggestion  string  `json:"suggestion"`
	Confidence  float64 `json:"confidence"`
	// How to fix this pattern so the reasoning gets more accurate and faster (B; "" in old answers).
	Fix Fix `json:"fix"`
	// Filled by the server.
	SourceVerified *bool `json:"source_verified,omitempty"`
}

// Fix is a remedy for one finding: a reasoning technique and a drill to do on this very text.
type Fix struct {
	Method string `json:"method"` // the technique: what to check or ask, in what order
	Drill  string `json:"drill"`  // do it now on this text: a concrete exercise with the user's own sentence
}

type Point struct {
	Point       string `json:"point"`
	SourceQuote string `json:"source_quote,omitempty"`
	MyQuote     string `json:"my_quote,omitempty"`
	Verified    *bool  `json:"verified,omitempty"` // server: the quote was found (nil = could not check)
}

type ResultA struct {
	AuthorIntent string   `json:"author_intent"`
	AuthorQuotes []string `json:"author_quotes"`
	Reading      struct {
		Match  string  `json:"match"` // close | partial | different
		Missed []Point `json:"missed"`
		Added  []Point `json:"added"`
	} `json:"reading"`
	Purpose struct {
		Fit        string `json:"fit"` // fit | partial | misfit
		Valid      bool   `json:"valid"`
		Reasoning  string `json:"reasoning"`
		Problem    string `json:"problem"`
		Suggestion string `json:"suggestion"`
	} `json:"purpose"`
	Findings  []Finding `json:"findings"`
	NextFocus string    `json:"next_focus"`
}

type Claim struct {
	Claim          string   `json:"claim"`
	MyQuote        string   `json:"my_quote"`
	Evidence       []string `json:"evidence"`
	HiddenPremises []string `json:"hidden_premises"`
	Verified       *bool    `json:"verified,omitempty"`
}

type Drift struct {
	Point        string `json:"point"`
	MyQuote      string `json:"my_quote"`
	EarlierField string `json:"earlier_field"` // intent | purpose
	EarlierQuote string `json:"earlier_quote"`
	Verified     *bool  `json:"verified,omitempty"`
}

type PastConflict struct {
	EntryID      int64  `json:"entry_id"`
	EarlierQuote string `json:"earlier_quote"`
	MyQuote      string `json:"my_quote"`
	Question     string `json:"question"`
	// Filled by the server.
	Title string `json:"title,omitempty"`
	Date  string `json:"date,omitempty"`
}

type ResultB struct {
	// Whether ① (the purpose set before reading) fits the text; the one feedback now judges it.
	// Old B answers, made after feedback A, have no purpose (fit "").
	Purpose       PurposeCheck   `json:"purpose"`
	Summary       string         `json:"summary"`
	Claims        []Claim        `json:"claims"`
	Gaps          []Point        `json:"gaps"`
	Drift         []Drift        `json:"drift"`
	PastConflicts []PastConflict `json:"past_conflicts"`
	Findings      []Finding      `json:"findings"`
	// The closing part: how my thinking ran without my noticing, what was missing, what to grow,
	// and practices for the next text.
	Unconscious []FlowStep `json:"unconscious"`
	Weaknesses  []Point    `json:"weaknesses"`
	Strengths   []Point    `json:"strengths"`
	Practices   []Practice `json:"practices"`
	// Predictions, guesses and assumptions in ② made checkable; saved as drafts for the user to
	// confirm (older answers have none).
	Predictions []PredictionDraft `json:"predictions"`
}

// PredictionDraft is one forecast or guess in ②, rewritten so it can be scored later.
type PredictionDraft struct {
	Kind      string `json:"kind"` // prediction | guess | assumption
	MyQuote   string `json:"my_quote"`
	Statement string `json:"statement"` // checkable: who/what, how much, by when
	Criteria  string `json:"criteria"`  // what to look at to call it right or wrong
	DueDate   string `json:"due_date"`  // YYYY-MM-DD, after today; "" if none fits
	Checkable bool   `json:"checkable"` // false: the user's sentence as written cannot be scored
	Note      string `json:"note"`      // how to make it checkable, or "" when it already is
}

// FlowStep is one link in the chain of thoughts that ran unnoticed, in the order they ran.
type FlowStep struct {
	Field    string `json:"field"` // purpose | intent | reflection
	MyQuote  string `json:"my_quote"`
	Thought  string `json:"thought"` // what was going on underneath
	Verified *bool  `json:"verified,omitempty"`
}

type Practice struct {
	Title   string `json:"title"`
	How     string `json:"how"`     // when and how to do it, concretely
	Pattern string `json:"pattern"` // the thinking pattern it works on, or ""
}

type PurposeCheck struct {
	Fit        string `json:"fit"` // fit | partial | misfit
	Valid      bool   `json:"valid"`
	Reasoning  string `json:"reasoning"`
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
}

type CategorySuggestion struct {
	Category string `json:"category"`
	IsNew    bool   `json:"is_new"`
	Reason   string `json:"reason"`
}

// ---- JSON Schemas ----

func obj(props map[string]any) map[string]any {
	req := make([]string, 0, len(props))
	for k := range props {
		req = append(req, k)
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

func arr(item any, max int) map[string]any {
	return map[string]any{"type": "array", "items": item, "maxItems": max}
}

func enum(vals ...string) map[string]any { return map[string]any{"type": "string", "enum": vals} }

var str = map[string]any{"type": "string"}

func findingSchema(patterns, fields []string, withFix bool) map[string]any {
	props := map[string]any{
		"pattern":      enum(patterns...),
		"field":        enum(fields...),
		"my_quote":     str,
		"source_quote": str,
		"explanation":  str,
		"question":     str,
		"suggestion":   str,
		"confidence":   map[string]any{"type": "number", "minimum": 0, "maximum": 1},
	}
	if withFix {
		props["fix"] = obj(map[string]any{"method": str, "drill": str})
	}
	return obj(props)
}

var purposeSchema = obj(map[string]any{
	"fit":        enum("fit", "partial", "misfit"),
	"valid":      map[string]any{"type": "boolean"},
	"reasoning":  str,
	"problem":    str,
	"suggestion": str,
})

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func schemaA(patterns []string) json.RawMessage {
	return mustJSON(obj(map[string]any{
		"author_intent": str,
		"author_quotes": arr(str, 3),
		"reading": obj(map[string]any{
			"match":  enum("close", "partial", "different"),
			"missed": arr(obj(map[string]any{"point": str, "source_quote": str}), 4),
			"added":  arr(obj(map[string]any{"point": str, "my_quote": str}), 4),
		}),
		"purpose":    purposeSchema,
		"findings":   arr(findingSchema(patterns, []string{"intent", "purpose"}, false), 4),
		"next_focus": str,
	}))
}

func schemaB(patterns []string) json.RawMessage {
	return mustJSON(obj(map[string]any{
		"purpose": purposeSchema,
		"summary": str,
		"claims": arr(obj(map[string]any{
			"claim": str, "my_quote": str, "evidence": arr(str, 5), "hidden_premises": arr(str, 4),
		}), 4),
		"gaps": arr(obj(map[string]any{"point": str, "my_quote": str}), 4),
		"drift": arr(obj(map[string]any{
			"point": str, "my_quote": str, "earlier_field": enum("intent", "purpose"), "earlier_quote": str,
		}), 3),
		"past_conflicts": arr(obj(map[string]any{
			"entry_id": map[string]any{"type": "integer"}, "earlier_quote": str, "my_quote": str, "question": str,
		}), 3),
		"findings": arr(findingSchema(patterns, []string{"reflection", "intent", "purpose"}, true), 4),
		"unconscious": arr(obj(map[string]any{
			"field": enum("purpose", "intent", "reflection"), "my_quote": str, "thought": str,
		}), 5),
		"weaknesses": arr(obj(map[string]any{"point": str, "my_quote": str}), 3),
		"strengths":  arr(obj(map[string]any{"point": str, "my_quote": str}), 3),
		"practices": arr(obj(map[string]any{
			"title": str, "how": str, "pattern": enum(append([]string{""}, patterns...)...),
		}), 3),
		"predictions": arr(obj(map[string]any{
			"kind": enum("prediction", "guess", "assumption"), "my_quote": str, "statement": str,
			"criteria": str, "due_date": str, "checkable": map[string]any{"type": "boolean"}, "note": str,
		}), 5),
	}))
}

var schemaCategory = mustJSON(obj(map[string]any{
	"category": str, "is_new": map[string]any{"type": "boolean"}, "reason": str,
}))

// ---- quote checks ----

// squash keeps letters and digits only, so line breaks, spacing and quote marks do not matter.
func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' || strings.ContainsRune("\"'“”‘’「」『』.,…·-–—()[]!?:;", r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// quoted reports whether quote appears in text. Very short quotes do not count as evidence.
func quoted(text, quote string) bool {
	q := squash(quote)
	return len([]rune(q)) >= 4 && strings.Contains(squash(text), q)
}

func boolp(b bool) *bool { return &b }
