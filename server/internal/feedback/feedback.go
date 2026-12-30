// Package feedback runs the AI coach: the feedback (stage B, after ① my purpose and ② my thoughts —
// the field key is still "reflection"; old entries may also have feedback A and the author's intent) and the
// category suggestion. A run takes a minute or two, so it is a background job whose state lives
// in the feedbacks table; the page polls it.
package feedback

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/images"
	"github.com/dukryung/chasm/server/internal/retro"
	"github.com/dukryung/chasm/server/internal/review"
	"github.com/dukryung/chasm/server/internal/store"
)

var (
	ErrNotReady = errors.New("아직 피드백을 받을 수 없습니다")
	ErrRunning  = errors.New("이미 피드백을 만드는 중입니다")
	ErrClosed   = errors.New("서버가 멈추는 중입니다")
)

const timeFormat = "2006-01-02T15:04:05Z"

type Service struct {
	DB      *sql.DB
	Store   *store.Store
	AI      ai.Runner
	DataDir string
	Log     *slog.Logger
	// Review supplies the user's rebuttals (sent with each analysis) and recurrence counts.
	Review *review.Service

	mu     sync.Mutex // guards closed, wg.Add and the one-run-at-a-time check
	closed bool
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

// Start prepares the service: runs left "running" by a stopped server are marked failed.
func (s *Service) Start(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	_, err := s.DB.ExecContext(ctx, `UPDATE feedbacks SET status = 'failed',
		error = '서버가 다시 시작되어 중단됐습니다. 다시 요청하세요', finished_at = ? WHERE status = 'running'`, now())
	return err
}

// Wait blocks until the jobs started so far end (tests).
func (s *Service) Wait() { s.wg.Wait() }

// Close stops running jobs and waits for them to record the stop.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

func now() string { return time.Now().UTC().Format(timeFormat) }

func (s *Service) logWarn(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Warn(msg, args...)
	}
}

func (s *Service) background() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// ---- requesting ----

// Request starts feedback A or B for an entry and returns the new feedback id.
func (s *Service) Request(ctx context.Context, uid, entryID int64, stage string) (int64, error) {
	if stage != "A" && stage != "B" {
		return 0, store.ErrInvalid
	}
	e, err := s.Store.Entry(ctx, uid, entryID)
	if err != nil {
		return 0, err
	}
	if stage == "A" {
		// ② and feedback A were folded into the one feedback (B); old A answers stay readable.
		return 0, fmt.Errorf("%w: 피드백 A 는 더 이상 받지 않습니다. ② 나의 생각을 쓰고 피드백을 받으세요", ErrNotReady)
	}
	texts := map[string]string{}
	for _, f := range store.Fields {
		texts[f] = strings.TrimSpace(e.Texts[f].Body)
	}
	if texts["purpose"] == "" || texts["reflection"] == "" {
		return 0, fmt.Errorf("%w: ① 나의 목적과 ② 나의 생각을 먼저 써 주세요", ErrNotReady)
	}
	// An entry written the old way may have ② and a feedback A: they still go in as context.
	var aSummary string
	if a, err := s.latest(ctx, uid, entryID, "A", true); err != nil {
		return 0, err
	} else if a != nil {
		aSummary = summarizeA(a.Result)
	}

	// One run per entry and stage at a time.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	var running int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feedbacks f JOIN entries e ON e.id = f.entry_id
		WHERE f.entry_id = ? AND e.user_id = ? AND f.stage = ? AND f.status = 'running'`,
		entryID, uid, stage).Scan(&running); err != nil {
		return 0, err
	}
	if running > 0 {
		return 0, ErrRunning
	}
	patterns, err := s.patterns(ctx, uid)
	if err != nil {
		return 0, err
	}
	m := material{Title: e.Title, Kind: e.Kind, URL: e.URL, Text: e.Text, HasPDF: e.Kind == "pdf" && e.FilePath != ""}
	if s.Review != nil {
		if m.Rebuttals, err = s.Review.Rebuttals(ctx, uid, rebuttalLimit); err != nil {
			return 0, err
		}
	}
	var req ai.Request
	var past []pastEntry
	if stage == "A" {
		req = ai.Request{System: system(patterns), Prompt: promptA(m, texts["intent"], texts["purpose"]), Schema: schemaA(keys(patterns))}
	} else {
		if past, err = s.pastEntries(ctx, uid, e); err != nil {
			return 0, err
		}
		req = ai.Request{System: system(patterns),
			Prompt: promptB(m, texts["intent"], texts["purpose"], texts["reflection"], aSummary, past, today()),
			Schema: schemaB(keys(patterns))}
	}
	if m.HasPDF {
		req.PDF = filepath.Join(s.DataDir, e.FilePath)
	}
	// Pictures in the source and in ①②③: the model looks at them too.
	imgs := &images.Service{DB: s.DB, DataDir: s.DataDir}
	files, note, err := imgs.ForAI(ctx, uid, m.Text, texts["purpose"], texts["intent"], texts["reflection"])
	if err != nil {
		return 0, err
	}
	req.Images, req.Prompt = files, note+req.Prompt
	textsJSON, _ := json.Marshal(texts)
	reqJSON, _ := json.Marshal(map[string]any{"system": req.System, "prompt": req.Prompt, "pdf": e.FilePath})
	res, err := s.DB.ExecContext(ctx, `INSERT INTO feedbacks(entry_id, stage, model, effort, request_json, response_json,
		status, texts_json, created_at) VALUES (?, ?, '', '', ?, '', 'running', ?, ?)`,
		entryID, stage, string(reqJSON), string(textsJSON), now())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()

	job := job{id: id, uid: uid, entry: e, stage: stage, texts: texts, patterns: patterns, past: past, req: req,
		today: today()}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(job)
	}()
	return id, nil
}

type job struct {
	id       int64
	uid      int64
	entry    *store.Entry
	stage    string
	texts    map[string]string
	patterns []pattern
	past     []pastEntry
	req      ai.Request
	today    string // YYYY-MM-DD in local time, when the feedback was asked for
}

// today is the user's date (the server runs on the user's own machine, so local time).
func today() string { return time.Now().Format("2006-01-02") }

func (s *Service) run(j job) {
	ctx := s.background()
	started := time.Now()
	res, err := s.AI.Run(ctx, j.req)
	if err == nil {
		err = s.finish(j, res, time.Since(started))
	}
	if err != nil {
		msg := err.Error()
		if ctx.Err() != nil {
			msg = "서버가 멈춰 중단됐습니다. 다시 요청하세요"
		}
		s.logWarn("피드백 실패", "feedback", j.id, "stage", j.stage, "err", err)
		// A fresh context: the service context may be the reason this failed.
		if _, err := s.DB.Exec(`UPDATE feedbacks SET status = 'failed', error = ?, finished_at = ?,
			duration_ms = ? WHERE id = ?`, msg, now(), time.Since(started).Milliseconds(), j.id); err != nil {
			s.logWarn("피드백 상태를 저장하지 못했습니다", "feedback", j.id, "err", err)
		}
	}
}

// finish checks the answer's quotes, then stores it with its findings in one transaction.
func (s *Service) finish(j job, res *ai.Result, took time.Duration) error {
	src := sourceText{text: j.entry.Text, checkable: j.entry.Text != ""}
	var out any
	var findings []Finding
	var dropped int
	switch j.stage {
	case "A":
		var a ResultA
		if err := json.Unmarshal(res.Output, &a); err != nil {
			return fmt.Errorf("AI 응답 형식이 맞지 않습니다: %w", err)
		}
		dropped = checkA(&a, j.texts, src)
		findings, out = a.Findings, a
	case "B":
		var b ResultB
		if err := json.Unmarshal(res.Output, &b); err != nil {
			return fmt.Errorf("AI 응답 형식이 맞지 않습니다: %w", err)
		}
		dropped = checkB(&b, j.texts, src, j.past, j.today)
		findings, out = b.Findings, b
	}
	if dropped > 0 {
		s.logWarn("인용을 찾지 못한 항목을 뺐습니다", "feedback", j.id, "dropped", dropped)
	}
	body, err := json.Marshal(out)
	if err != nil {
		return err
	}
	ids := map[string]int64{}
	for _, p := range j.patterns {
		ids[p.Key] = p.ID
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE feedbacks SET status = 'done', model = ?, effort = ?, response_json = ?,
		input_tokens = ?, output_tokens = ?, cache_read_tokens = ?, cost_usd = ?, duration_ms = ?, finished_at = ?
		WHERE id = ?`, res.Model, res.Effort, string(body), res.InputTokens, res.OutputTokens, res.CacheRead,
		res.CostUSD, took.Milliseconds(), now(), j.id); err != nil {
		return err
	}
	for _, f := range findings {
		pid, ok := ids[f.Pattern]
		if !ok {
			continue
		}
		var verified any
		if f.SourceVerified != nil {
			verified = *f.SourceVerified
		}
		res, err := tx.Exec(`INSERT INTO findings(entry_id, feedback_id, pattern_id, quote_user, quote_source,
			explanation, suggestion, confidence, field, question, source_verified, fix_method, fix_drill)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			j.entry.ID, j.id, pid, f.MyQuote, nullIfEmpty(f.SourceQuote), f.Explanation, nullIfEmpty(f.Suggestion),
			f.Confidence, f.Field, nullIfEmpty(f.Question), verified, f.Fix.Method, f.Fix.Drill)
		if err != nil {
			return err
		}
		// The same pattern on the same sentence as the previous feedback of this stage: the user's
		// answer to it (if any; an undone answer stays undone) moves to the new finding, so it is not
		// asked or counted twice. A different sentence is a new finding to answer.
		fid, _ := res.LastInsertId()
		const prev = `FROM findings o JOIN feedbacks ob ON ob.id = o.feedback_id
			WHERE o.entry_id = ? AND ob.stage = ? AND o.pattern_id = ? AND o.quote_user = ? AND o.feedback_id <> ?
			ORDER BY o.id DESC LIMIT 1`
		if _, err := tx.Exec(`UPDATE findings SET (status, user_note, decided_at) = (SELECT o.status, o.user_note, o.decided_at `+prev+`)
			WHERE id = ? AND (SELECT o.status `+prev+`) <> 'proposed'`,
			j.entry.ID, j.stage, pid, f.MyQuote, j.id, fid, j.entry.ID, j.stage, pid, f.MyQuote, j.id); err != nil {
			return err
		}
	}
	if b, ok := out.(ResultB); ok {
		if err := savePredictions(tx, j, b.Predictions); err != nil {
			return err
		}
	}
	if j.stage == "B" {
		if err := retro.ScheduleFirst(tx, j.uid, j.entry.ID, j.today); err != nil {
			return err
		}
	}
	status := "a_done"
	if j.stage == "B" {
		status = "b_done"
	}
	// Feedback A again after B keeps the entry at b_done.
	if _, err := tx.Exec(`UPDATE entries SET status = ? WHERE id = ? AND user_id = ? AND
		(status = 'draft' OR ? = 'b_done')`, status, j.entry.ID, j.uid, status); err != nil {
		return err
	}
	return tx.Commit()
}

// savePredictions replaces the entry's untouched drafts with the ones from this feedback. Drafts
// the user edited, and confirmed or judged ones, stay; the same sentence is not offered again.
func savePredictions(tx *sql.Tx, j job, ps []PredictionDraft) error {
	if _, err := tx.Exec(`DELETE FROM predictions WHERE entry_id = ? AND user_id = ? AND status = 'draft' AND edited = 0`,
		j.entry.ID, j.uid); err != nil {
		return err
	}
	for _, p := range ps {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM predictions WHERE entry_id = ? AND user_id = ? AND quote = ?`,
			j.entry.ID, j.uid, p.MyQuote).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO predictions(user_id, entry_id, feedback_id, kind, quote, statement, criteria,
			due_date, checkable, ai_note, status, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,'draft',?,?)`,
			j.uid, j.entry.ID, j.id, p.Kind, p.MyQuote, p.Statement, p.Criteria, nullIfEmpty(p.DueDate),
			p.Checkable, p.Note, now(), now()); err != nil {
			return err
		}
	}
	return nil
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// ---- reading ----

type FindingRow struct {
	ID             int64   `json:"id"`
	Pattern        string  `json:"pattern"`
	PatternName    string  `json:"pattern_name"`
	Field          string  `json:"field"`
	QuoteUser      string  `json:"quote_user"`
	QuoteSource    string  `json:"quote_source"`
	SourceVerified *bool   `json:"source_verified"`
	Explanation    string  `json:"explanation"`
	Question       string  `json:"question"`
	Suggestion     string  `json:"suggestion"`
	Confidence     float64 `json:"confidence"`
	Status         string  `json:"status"`
	Note           string  `json:"note"` // the user's rebuttal
	Fix            Fix     `json:"fix"`  // how to fix it (empty for findings before fixes were asked)
	// Earlier entries where the user accepted this pattern.
	Recurrence *review.Recurrence `json:"recurrence,omitempty"`
}

type Feedback struct {
	ID           int64             `json:"id"`
	Stage        string            `json:"stage"`
	Status       string            `json:"status"`
	Error        string            `json:"error,omitempty"`
	Model        string            `json:"model,omitempty"`
	Effort       string            `json:"effort,omitempty"`
	CreatedAt    string            `json:"created_at"`
	FinishedAt   string            `json:"finished_at,omitempty"`
	DurationMS   int64             `json:"duration_ms,omitempty"`
	CostUSD      float64           `json:"cost_usd,omitempty"`
	InputTokens  int               `json:"input_tokens,omitempty"`
	OutputTokens int               `json:"output_tokens,omitempty"`
	Result       json.RawMessage   `json:"result,omitempty"`
	Findings     []FindingRow      `json:"findings"`
	Texts        map[string]string `json:"texts"` // ①②③ the feedback was made from
}

// State is what the entry page shows: the latest A and B, and the category suggestion.
type State struct {
	A          *Feedback   `json:"a"`
	B          *Feedback   `json:"b"`
	Suggestion *Suggestion `json:"suggestion"`
}

type Suggestion struct {
	Category string `json:"category"`
	Reason   string `json:"reason"`
	IsNew    bool   `json:"is_new"`
}

func (s *Service) Get(ctx context.Context, uid, entryID int64) (*State, error) {
	if _, err := s.Store.Entry(ctx, uid, entryID); err != nil {
		return nil, err
	}
	var st State
	var err error
	if st.A, err = s.latest(ctx, uid, entryID, "A", false); err != nil {
		return nil, err
	}
	if st.B, err = s.latest(ctx, uid, entryID, "B", false); err != nil {
		return nil, err
	}
	var cat, reason sql.NullString
	if err := s.DB.QueryRowContext(ctx, `SELECT suggested_category, suggested_reason FROM entries
		WHERE id = ? AND user_id = ? AND category_id IS NULL`,
		entryID, uid).Scan(&cat, &reason); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if cat.Valid && cat.String != "" {
		var exists int
		s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM categories WHERE user_id = ? AND name = ?`, uid, cat.String).Scan(&exists)
		st.Suggestion = &Suggestion{Category: cat.String, Reason: reason.String, IsNew: exists == 0}
	}
	return &st, nil
}

// latest returns the newest feedback of a stage (only finished ones if doneOnly), or nil.
// Callers have checked that the entry belongs to the user.
func (s *Service) latest(ctx context.Context, uid, entryID int64, stage string, doneOnly bool) (*Feedback, error) {
	q := `SELECT f.id, f.stage, f.status, COALESCE(f.error, ''), f.model, f.effort, f.created_at, COALESCE(f.finished_at, ''),
		COALESCE(f.duration_ms, 0), COALESCE(f.cost_usd, 0), f.input_tokens, f.output_tokens, f.response_json,
		COALESCE(f.texts_json, '{}')
		FROM feedbacks f JOIN entries e ON e.id = f.entry_id WHERE f.entry_id = ? AND e.user_id = ? AND f.stage = ?`
	if doneOnly {
		q += ` AND f.status = 'done'`
	}
	q += ` ORDER BY f.id DESC LIMIT 1`
	var f Feedback
	var result, texts string
	err := s.DB.QueryRowContext(ctx, q, entryID, uid, stage).Scan(&f.ID, &f.Stage, &f.Status, &f.Error, &f.Model, &f.Effort,
		&f.CreatedAt, &f.FinishedAt, &f.DurationMS, &f.CostUSD, &f.InputTokens, &f.OutputTokens, &result, &texts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if result != "" {
		f.Result = json.RawMessage(result)
	}
	json.Unmarshal([]byte(texts), &f.Texts)
	f.Findings = []FindingRow{}
	rows, err := s.DB.QueryContext(ctx, `SELECT f.id, p.key, p.name, COALESCE(f.field, ''), f.quote_user,
		COALESCE(f.quote_source, ''), f.source_verified, f.explanation, COALESCE(f.question, ''), COALESCE(f.suggestion, ''),
		COALESCE(f.confidence, 0), f.status, COALESCE(f.user_note, ''), f.fix_method, f.fix_drill
		FROM findings f JOIN patterns p ON p.id = f.pattern_id JOIN entries e ON e.id = f.entry_id
		WHERE f.feedback_id = ? AND e.user_id = ? ORDER BY f.id`, f.ID, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r FindingRow
		var verified sql.NullBool
		if err := rows.Scan(&r.ID, &r.Pattern, &r.PatternName, &r.Field, &r.QuoteUser, &r.QuoteSource, &verified,
			&r.Explanation, &r.Question, &r.Suggestion, &r.Confidence, &r.Status, &r.Note, &r.Fix.Method, &r.Fix.Drill); err != nil {
			return nil, err
		}
		if verified.Valid {
			r.SourceVerified = boolp(verified.Bool)
		}
		f.Findings = append(f.Findings, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if s.Review != nil {
		for i := range f.Findings {
			if f.Findings[i].Recurrence, err = s.Review.Recurrence(ctx, uid, entryID, f.Findings[i].Pattern); err != nil {
				return nil, err
			}
		}
	}
	return &f, nil
}

// ---- inputs ----

func (s *Service) patterns(ctx context.Context, uid int64) ([]pattern, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, key, name, description FROM patterns
		WHERE user_id IS NULL OR user_id = ? ORDER BY id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pattern
	for rows.Next() {
		var p pattern
		if err := rows.Scan(&p.ID, &p.Key, &p.Name, &p.Description); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func keys(ps []pattern) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Key
	}
	return out
}

// pastEntries are the user's latest other entries in the same category with ③ written: feedback B
// looks for contradictions with them. Without a category, the latest entries of any category.
const pastLimit, pastRunes = 5, 1500

// rebuttalLimit is how many recent rebuttals each analysis is shown.
const rebuttalLimit = 8

func (s *Service) pastEntries(ctx context.Context, uid int64, e *store.Entry) ([]pastEntry, error) {
	q := `SELECT e.id, s.title, e.created_at, t.body FROM entries e
		JOIN sources s ON s.id = e.source_id AND s.user_id = e.user_id
		JOIN entry_texts t ON t.entry_id = e.id AND t.field = 'reflection'
			AND t.version = (SELECT MAX(version) FROM entry_texts WHERE entry_id = e.id AND field = 'reflection')
		WHERE e.user_id = ? AND e.id <> ? AND t.body <> ''`
	args := []any{uid, e.ID}
	if e.CategoryID != nil {
		q += ` AND e.category_id = ?`
		args = append(args, *e.CategoryID)
	}
	q += ` ORDER BY e.updated_at DESC LIMIT ?`
	args = append(args, pastLimit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pastEntry
	for rows.Next() {
		var p pastEntry
		if err := rows.Scan(&p.ID, &p.Title, &p.Date, &p.Reflection); err != nil {
			return nil, err
		}
		if len(p.Date) >= 10 {
			p.Date = p.Date[:10]
		}
		if r := []rune(p.Reflection); len(r) > pastRunes {
			p.Reflection = string(r[:pastRunes]) + "…"
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// summarizeA is what feedback B is told about feedback A.
func summarizeA(raw json.RawMessage) string {
	var a ResultA
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "글의 의도(AI): %s\n예전에 쓴 화자의 의도와 글의 일치: %s\n①(나의 목적)의 적합성: %s", a.AuthorIntent, a.Reading.Match, a.Purpose.Fit)
	if a.Purpose.Problem != "" {
		fmt.Fprintf(&b, " — %s", a.Purpose.Problem)
	}
	for _, f := range a.Findings {
		fmt.Fprintf(&b, "\n지적: %s — %s", f.Pattern, f.Explanation)
	}
	if a.NextFocus != "" {
		fmt.Fprintf(&b, "\n생각을 정리하기 전에 볼 질문: %s", a.NextFocus)
	}
	return b.String()
}

// ---- category suggestion ----

// SuggestCategory asks for a category in the background and stores it on the entry. Failures
// are only logged: the suggestion is a convenience.
func (s *Service) SuggestCategory(uid, entryID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := s.background()
		e, err := s.Store.Entry(ctx, uid, entryID)
		if err != nil {
			return
		}
		cats, err := s.Store.Categories(ctx, uid)
		if err != nil {
			return
		}
		names := make([]string, len(cats))
		for i, c := range cats {
			names[i] = c.Name
		}
		excerpt := []rune(e.Text)
		if len(excerpt) > 1500 {
			excerpt = excerpt[:1500]
		}
		res, err := s.AI.Run(ctx, ai.Request{System: systemCategory, Prompt: promptCategory(e.Title, string(excerpt), names),
			Schema: schemaCategory, Effort: "low"})
		if err != nil {
			s.logWarn("카테고리 추천 실패", "entry", entryID, "err", err)
			return
		}
		var c CategorySuggestion
		if json.Unmarshal(res.Output, &c) != nil || strings.TrimSpace(c.Category) == "" {
			return
		}
		name := strings.TrimSpace(c.Category)
		if r := []rune(name); len(r) > 40 {
			name = string(r[:40])
		}
		// A category chosen meanwhile wins over a late suggestion.
		if _, err := s.DB.Exec(`UPDATE entries SET suggested_category = ?, suggested_reason = ?
			WHERE id = ? AND user_id = ? AND category_id IS NULL`,
			name, c.Reason, entryID, uid); err != nil {
			s.logWarn("카테고리 추천을 저장하지 못했습니다", "entry", entryID, "err", err)
		}
	}()
}

// DismissSuggestion forgets the suggestion (applied or declined).
func (s *Service) DismissSuggestion(ctx context.Context, uid, entryID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE entries SET suggested_category = NULL, suggested_reason = NULL
		WHERE id = ? AND user_id = ?`, entryID, uid)
	return err
}
