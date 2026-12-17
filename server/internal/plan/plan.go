// Package plan makes the practice plan: from every thinking pattern found in the user's entries
// so far (findings, the user's answers and rebuttals, and the closing feedbacks), the AI proposes
// how to practise each one away. Like feedback it is a background job of a minute or two.
package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/review"
)

var (
	ErrNotReady = errors.New("아직 짚힌 사고 패턴이 없습니다. 글을 쓰고 피드백을 받은 뒤에 연습 계획을 받을 수 있어요")
	ErrRunning  = errors.New("이미 연습 계획을 만드는 중입니다")
	ErrClosed   = errors.New("서버가 멈추는 중입니다")
)

const (
	timeFormat      = "2006-01-02T15:04:05Z"
	examplesPerKind = 3 // findings shown to the AI per pattern
	recentClosings  = 5 // latest closing feedbacks (feedback B) shown to the AI
	rebuttalLimit   = 8
)

type Service struct {
	DB     *sql.DB
	AI     ai.Runner
	Review *review.Service
	Log    *slog.Logger

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func now() string { return time.Now().UTC().Format(timeFormat) }

// Start marks plans left running by a stopped server as failed.
func (s *Service) Start(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	_, err := s.DB.ExecContext(ctx, `UPDATE practice_plans SET status = 'failed',
		error = '서버가 다시 시작되어 중단됐습니다. 다시 요청하세요', finished_at = ? WHERE status = 'running'`, now())
	return err
}

// Wait blocks until the jobs started so far end (tests).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

func (s *Service) background() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// ---- output ----

type Drill struct {
	Title string `json:"title"`
	How   string `json:"how"`
	When  string `json:"when"` // before | reading | after | anytime
}

type PatternPlan struct {
	Pattern       string  `json:"pattern"`
	Name          string  `json:"name"` // filled by the server from the dictionary
	Why           string  `json:"why"`
	MyQuote       string  `json:"my_quote"` // one of my sentences where it showed; "" if none fits
	Drills        []Drill `json:"drills"`
	CheckQuestion string  `json:"check_question"`
}

type Result struct {
	Overview string        `json:"overview"`
	Focus    string        `json:"focus"` // the pattern to work on first
	Patterns []PatternPlan `json:"patterns"`
	Routine  []string      `json:"routine"`
}

type Plan struct {
	ID         int64           `json:"id"`
	Status     string          `json:"status"`
	Error      string          `json:"error,omitempty"`
	Findings   int             `json:"findings"`
	Model      string          `json:"model,omitempty"`
	Effort     string          `json:"effort,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	CreatedAt  string          `json:"created_at"`
	FinishedAt string          `json:"finished_at,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
}

// State is what the page needs: the latest plan, and how many findings there are to plan from
// (and how many have appeared since the latest plan, so the page can suggest a new one).
type State struct {
	Plan     *Plan `json:"plan"`
	Findings int   `json:"findings"`
	// Running: a new plan is being made; Plan is then the last finished one (or the running one).
	Running bool `json:"running"`
}

// ---- material ----

type patternInfo struct {
	Key, Name, Description       string
	Accepted, Rejected, Proposed int
	Entries                      int
	State                        string
	Examples                     []example
}

type example struct {
	Quote, Explanation, Status, Note, Title string
}

type closing struct {
	Title       string
	Unconscious []string
	Weaknesses  []string
	Practices   []string
}

type material struct {
	patterns  []patternInfo
	rebuttals []review.Rebuttal
	closings  []closing
	findings  int
}

func (s *Service) gather(ctx context.Context, uid int64) (*material, error) {
	stats, err := s.Review.Stats(ctx, uid, 0)
	if err != nil {
		return nil, err
	}
	m := &material{}
	for _, st := range stats {
		if st.Accepted+st.Proposed == 0 {
			continue
		}
		p := patternInfo{Key: st.Key, Name: st.Name, Description: st.Description, Accepted: st.Accepted,
			Rejected: st.Rejected, Proposed: st.Proposed, Entries: st.Entries, State: st.State}
		m.findings += st.Accepted + st.Proposed
		// Accepted ones first: those the user agrees with are the surest evidence.
		rows, err := s.DB.QueryContext(ctx, `SELECT f.quote_user, f.explanation, f.status, COALESCE(f.user_note, ''), src.title
			FROM live_findings f JOIN entries e ON e.id = f.entry_id
			JOIN sources src ON src.id = e.source_id AND src.user_id = e.user_id
			JOIN patterns p ON p.id = f.pattern_id
			JOIN feedbacks fb ON fb.id = f.feedback_id
			WHERE e.user_id = ? AND p.key = ? AND (p.user_id IS NULL OR p.user_id = e.user_id) AND f.status <> 'rejected'
			ORDER BY f.status = 'accepted' DESC, fb.created_at DESC, f.id DESC LIMIT ?`, uid, st.Key, examplesPerKind)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var e example
			if err := rows.Scan(&e.Quote, &e.Explanation, &e.Status, &e.Note, &e.Title); err != nil {
				rows.Close()
				return nil, err
			}
			p.Examples = append(p.Examples, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		m.patterns = append(m.patterns, p)
	}
	if m.rebuttals, err = s.Review.Rebuttals(ctx, uid, rebuttalLimit); err != nil {
		return nil, err
	}
	// The latest closing feedback of each entry, newest entries first.
	rows, err := s.DB.QueryContext(ctx, `SELECT src.title, fb.response_json
		FROM feedbacks fb JOIN entries e ON e.id = fb.entry_id
		JOIN sources src ON src.id = e.source_id AND src.user_id = e.user_id
		WHERE e.user_id = ? AND fb.stage = 'B' AND fb.status = 'done'
		AND fb.id = (SELECT MAX(l.id) FROM feedbacks l WHERE l.entry_id = fb.entry_id AND l.stage = 'B' AND l.status = 'done')
		ORDER BY fb.id DESC LIMIT ?`, uid, recentClosings)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var title, raw string
		if err := rows.Scan(&title, &raw); err != nil {
			return nil, err
		}
		var b struct {
			Unconscious []struct {
				Thought string `json:"thought"`
			} `json:"unconscious"`
			Weaknesses []struct {
				Point string `json:"point"`
			} `json:"weaknesses"`
			Practices []struct {
				Title string `json:"title"`
			} `json:"practices"`
			Practice struct {
				Text string `json:"text"`
			} `json:"practice"`
		}
		if json.Unmarshal([]byte(raw), &b) != nil {
			continue
		}
		c := closing{Title: title}
		for _, u := range b.Unconscious {
			c.Unconscious = append(c.Unconscious, u.Thought)
		}
		for _, w := range b.Weaknesses {
			c.Weaknesses = append(c.Weaknesses, w.Point)
		}
		for _, p := range b.Practices {
			c.Practices = append(c.Practices, p.Title)
		}
		if b.Practice.Text != "" {
			c.Practices = append(c.Practices, b.Practice.Text)
		}
		if len(c.Unconscious)+len(c.Weaknesses)+len(c.Practices) > 0 {
			m.closings = append(m.closings, c)
		}
	}
	return m, rows.Err()
}

// ---- requesting ----

// Request starts a new practice plan and returns its id.
func (s *Service) Request(ctx context.Context, uid int64) (int64, error) {
	m, err := s.gather(ctx, uid)
	if err != nil {
		return 0, err
	}
	if len(m.patterns) == 0 {
		return 0, ErrNotReady
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	var running int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM practice_plans WHERE user_id = ? AND status = 'running'`,
		uid).Scan(&running); err != nil {
		return 0, err
	}
	if running > 0 {
		return 0, ErrRunning
	}
	keys := make([]string, len(m.patterns))
	for i, p := range m.patterns {
		keys[i] = p.Key
	}
	req := ai.Request{System: systemPrompt, Prompt: prompt(m), Schema: schema(keys)}
	// Only what was asked, not the prompt: the prompt quotes entries, which the user may delete later.
	reqJSON, _ := json.Marshal(map[string]any{"patterns": keys, "findings": m.findings})
	res, err := s.DB.ExecContext(ctx, `INSERT INTO practice_plans(user_id, status, request_json, findings, created_at)
		VALUES (?, 'running', ?, ?, ?)`, uid, string(reqJSON), m.findings, now())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(id, m, req)
	}()
	return id, nil
}

func (s *Service) run(id int64, m *material, req ai.Request) {
	ctx := s.background()
	started := time.Now()
	res, err := s.AI.Run(ctx, req)
	if err == nil {
		err = s.finish(id, m, res, time.Since(started))
	}
	if err != nil {
		msg := err.Error()
		if ctx.Err() != nil {
			msg = "서버가 멈춰 중단됐습니다. 다시 요청하세요"
		}
		if s.Log != nil {
			s.Log.Warn("연습 계획 실패", "plan", id, "err", err)
		}
		if _, err := s.DB.Exec(`UPDATE practice_plans SET status = 'failed', error = ?, finished_at = ?, duration_ms = ?
			WHERE id = ?`, msg, now(), time.Since(started).Milliseconds(), id); err != nil && s.Log != nil {
			s.Log.Warn("연습 계획 상태를 저장하지 못했습니다", "plan", id, "err", err)
		}
	}
}

func (s *Service) finish(id int64, m *material, res *ai.Result, took time.Duration) error {
	var r Result
	if err := json.Unmarshal(res.Output, &r); err != nil {
		return fmt.Errorf("AI 응답 형식이 맞지 않습니다: %w", err)
	}
	check(&r, m)
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`UPDATE practice_plans SET status = 'done', model = ?, effort = ?, response_json = ?,
		cost_usd = ?, duration_ms = ?, finished_at = ? WHERE id = ?`,
		res.Model, res.Effort, string(body), res.CostUSD, took.Milliseconds(), now(), id)
	return err
}

// check keeps the plan to the patterns it was given (one entry each, names from the dictionary)
// and blanks a quote that is not one of the user's sentences it was shown.
func check(r *Result, m *material) {
	byKey := map[string]patternInfo{}
	for _, p := range m.patterns {
		byKey[p.Key] = p
	}
	seen := map[string]bool{}
	out := []PatternPlan{}
	for _, pp := range r.Patterns {
		info, ok := byKey[pp.Pattern]
		if !ok || seen[pp.Pattern] {
			continue
		}
		seen[pp.Pattern] = true
		pp.Name = info.Name
		if !shownQuote(info.Examples, pp.MyQuote) {
			pp.MyQuote = ""
		}
		if pp.Drills == nil {
			pp.Drills = []Drill{}
		}
		out = append(out, pp)
	}
	r.Patterns = out
	if !seen[r.Focus] {
		r.Focus = ""
		if len(out) > 0 {
			r.Focus = out[0].Pattern
		}
	}
	if r.Routine == nil {
		r.Routine = []string{}
	}
}

func shownQuote(examples []example, quote string) bool {
	q := squash(quote)
	if len([]rune(q)) < 4 {
		return false
	}
	for _, e := range examples {
		if strings.Contains(squash(e.Quote), q) {
			return true
		}
	}
	return false
}

// squash keeps letters and digits only, lower-cased, like the feedback quote checks.
func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- reading ----

// Get returns the user's latest plan and the number of findings there are to plan from.
func (s *Service) Get(ctx context.Context, uid int64) (*State, error) {
	st := &State{}
	stats, err := s.Review.Stats(ctx, uid, 0)
	if err != nil {
		return nil, err
	}
	for _, p := range stats {
		st.Findings += p.Accepted + p.Proposed
	}
	var p Plan
	var errText, model, effort, result, finished sql.NullString
	var dur sql.NullInt64
	err = s.DB.QueryRowContext(ctx, `SELECT id, status, error, findings, model, effort, duration_ms, created_at,
		finished_at, response_json FROM practice_plans WHERE user_id = ? ORDER BY id DESC LIMIT 1`, uid).Scan(
		&p.ID, &p.Status, &errText, &p.Findings, &model, &effort, &dur, &p.CreatedAt, &finished, &result)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return st, nil
	case err != nil:
		return nil, err
	}
	p.Error, p.Model, p.Effort, p.FinishedAt = errText.String, model.String, effort.String, finished.String
	p.DurationMS = dur.Int64
	if result.String != "" {
		p.Result = json.RawMessage(result.String)
	}
	// A retry, running or failed, does not hide the last good plan: show that one, with the
	// failure noted.
	if p.Status != "done" {
		st.Running = p.Status == "running"
		good, err := s.lastDone(ctx, uid)
		if err != nil {
			return nil, err
		}
		if good != nil {
			good.Error = p.Error
			p = *good
		}
	}
	if p.Status == "done" {
		if p.Result, err = s.dropGoneQuotes(ctx, uid, p.Result); err != nil {
			return nil, err
		}
	}
	st.Plan = &p
	return st, nil
}

// dropGoneQuotes blanks quotes of entries deleted since the plan was made: a plan keeps no
// sentence the user has removed.
func (s *Service) dropGoneQuotes(ctx context.Context, uid int64, raw json.RawMessage) (json.RawMessage, error) {
	var r Result
	if json.Unmarshal(raw, &r) != nil {
		return raw, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT f.quote_user FROM live_findings f JOIN entries e ON e.id = f.entry_id
		WHERE e.user_id = ?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var have []example
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return nil, err
		}
		have = append(have, example{Quote: q})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	changed := false
	for i, p := range r.Patterns {
		if p.MyQuote != "" && !shownQuote(have, p.MyQuote) {
			r.Patterns[i].MyQuote, changed = "", true
		}
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(r)
}

func (s *Service) lastDone(ctx context.Context, uid int64) (*Plan, error) {
	var p Plan
	var model, effort, finished sql.NullString
	var dur sql.NullInt64
	var result string
	err := s.DB.QueryRowContext(ctx, `SELECT id, status, findings, model, effort, duration_ms, created_at, finished_at,
		response_json FROM practice_plans WHERE user_id = ? AND status = 'done' ORDER BY id DESC LIMIT 1`, uid).Scan(
		&p.ID, &p.Status, &p.Findings, &model, &effort, &dur, &p.CreatedAt, &finished, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Model, p.Effort, p.FinishedAt, p.DurationMS = model.String, effort.String, finished.String, dur.Int64
	p.Result = json.RawMessage(result)
	return &p, nil
}
