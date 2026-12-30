package feedback

import (
	"strings"
	"time"
)

// Quote checks. The model is told to copy quotes verbatim; the server keeps only what it can
// find, so a feedback never pins on the user a sentence they did not write.

type sourceText struct {
	text      string
	checkable bool // false: no text to check against (a PDF whose text did not extract)
}

// verify returns nil when the source cannot be checked.
func (s sourceText) verify(quote string) *bool {
	if quote == "" || !s.checkable {
		return nil
	}
	return boolp(quoted(s.text, quote))
}

// inField reports whether quote is in the named field, or in any field when the name is unknown.
func inField(texts map[string]string, field, quote string) bool {
	if t, ok := texts[field]; ok && quoted(t, quote) {
		return true
	}
	for _, t := range texts {
		if quoted(t, quote) {
			return true
		}
	}
	return false
}

// fieldOf is the field quote is in: the named one if it is there, else the first in writing order.
func fieldOf(texts map[string]string, field, quote string) string {
	if quoted(texts[field], quote) {
		return field
	}
	for _, f := range []string{"purpose", "intent", "reflection"} {
		if quoted(texts[f], quote) {
			return f
		}
	}
	return ""
}

// checkFindings keeps findings whose my_quote is in the user's text and marks source quotes.
// A source quote the source does not contain is dropped from the finding (the finding stays).
func checkFindings(fs []Finding, texts map[string]string, src sourceText) ([]Finding, int) {
	out := []Finding{}
	dropped := 0
	for _, f := range fs {
		if !inField(texts, f.Field, f.MyQuote) {
			dropped++
			continue
		}
		f.SourceVerified = src.verify(f.SourceQuote)
		if f.SourceVerified != nil && !*f.SourceVerified {
			f.SourceQuote, f.SourceVerified = "", nil
		}
		out = append(out, f)
	}
	return out, dropped
}

func checkA(a *ResultA, texts map[string]string, src sourceText) int {
	dropped := 0
	if src.checkable {
		var q []string
		for _, s := range a.AuthorQuotes {
			if quoted(src.text, s) {
				q = append(q, s)
			} else {
				dropped++
			}
		}
		a.AuthorQuotes = q
	}
	if a.AuthorQuotes == nil {
		a.AuthorQuotes = []string{}
	}
	missed := []Point{}
	for _, p := range a.Reading.Missed {
		p.Verified = src.verify(p.SourceQuote)
		// A missed point needs its source quote, unless the source cannot be checked (PDF).
		if (p.Verified != nil && !*p.Verified) || (src.checkable && p.SourceQuote == "") {
			dropped++
			continue
		}
		missed = append(missed, p)
	}
	a.Reading.Missed = missed
	added := []Point{}
	for _, p := range a.Reading.Added {
		if !quoted(texts["intent"], p.MyQuote) && !quoted(texts["purpose"], p.MyQuote) {
			dropped++
			continue
		}
		p.Verified = boolp(true)
		added = append(added, p)
	}
	a.Reading.Added = added
	var n int
	a.Findings, n = checkFindings(a.Findings, texts, src)
	return dropped + n
}

func checkB(b *ResultB, texts map[string]string, src sourceText, past []pastEntry, today string) int {
	dropped := 0
	preds := []PredictionDraft{}
	for _, p := range b.Predictions {
		if !quoted(texts["reflection"], p.MyQuote) || strings.TrimSpace(p.Statement) == "" {
			dropped++
			continue
		}
		// A date that does not parse or is not after today is left for the user to set.
		if d, err := time.Parse("2006-01-02", p.DueDate); err != nil || d.Format("2006-01-02") <= today {
			p.DueDate = ""
		}
		switch p.Kind {
		case "prediction", "guess", "assumption":
		default:
			p.Kind = "prediction"
		}
		preds = append(preds, p)
	}
	b.Predictions = preds
	claims := []Claim{}
	for _, c := range b.Claims {
		if !quoted(texts["reflection"], c.MyQuote) {
			dropped++
			continue
		}
		c.Verified = boolp(true)
		claims = append(claims, c)
	}
	b.Claims = claims
	gaps := []Point{}
	for _, g := range b.Gaps {
		if !inField(texts, "reflection", g.MyQuote) {
			dropped++
			continue
		}
		g.Verified = boolp(true)
		gaps = append(gaps, g)
	}
	b.Gaps = gaps
	drift := []Drift{}
	for _, d := range b.Drift {
		if !quoted(texts["reflection"], d.MyQuote) || !quoted(texts[d.EarlierField], d.EarlierQuote) {
			dropped++
			continue
		}
		d.Verified = boolp(true)
		drift = append(drift, d)
	}
	b.Drift = drift
	byID := map[int64]pastEntry{}
	for _, p := range past {
		byID[p.ID] = p
	}
	conflicts := []PastConflict{}
	for _, c := range b.PastConflicts {
		p, ok := byID[c.EntryID]
		if !ok || !quoted(p.Reflection, c.EarlierQuote) || !inField(texts, "reflection", c.MyQuote) {
			dropped++
			continue
		}
		c.Title, c.Date = p.Title, p.Date
		conflicts = append(conflicts, c)
	}
	b.PastConflicts = conflicts
	steps := []FlowStep{}
	for _, st := range b.Unconscious {
		// The label (① ② ③) follows the text the quote is really in, not the AI's guess.
		st.Field = fieldOf(texts, st.Field, st.MyQuote)
		if st.Field == "" {
			dropped++
			continue
		}
		st.Verified = boolp(true)
		steps = append(steps, st)
	}
	b.Unconscious = steps
	var d1, d2 int
	b.Weaknesses, d1 = inAnyField(b.Weaknesses, texts)
	b.Strengths, d2 = inAnyField(b.Strengths, texts)
	if b.Practices == nil {
		b.Practices = []Practice{}
	}
	var n int
	b.Findings, n = checkFindings(b.Findings, texts, src)
	return dropped + d1 + d2 + n
}

// inAnyField keeps the points whose my_quote is in one of my three texts.
func inAnyField(ps []Point, texts map[string]string) ([]Point, int) {
	out := []Point{}
	dropped := 0
	for _, p := range ps {
		if !inField(texts, "purpose", p.MyQuote) && !inField(texts, "intent", p.MyQuote) &&
			!inField(texts, "reflection", p.MyQuote) {
			dropped++
			continue
		}
		p.Verified = boolp(true)
		out = append(out, p)
	}
	return out, dropped
}
