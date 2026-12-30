// Package predict keeps the predictions, guesses and assumptions in ② so they can be scored later.
//
// The feedback drafts them from ② (feedback.savePredictions); the user fixes the wording, the
// criteria, the date to check and how sure they are, and confirms. From then on the prediction is
// frozen. On the date (or earlier, if it is settled), the user judges the outcome and, separately,
// whether the reasoning was sound: a right call for the wrong reasons was luck, and a wrong call
// on sound reasoning was bad luck. The AI can review the judgment from the evidence the user gives,
// against the claims and premises of the entry's feedback (a background job, like feedback).
package predict

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/source"
	"github.com/dukryung/chasm/server/internal/store"
)

var (
	ErrNotFound = errors.New("찾을 수 없습니다")
	ErrInvalid  = errors.New("잘못된 입력입니다")
	ErrRunning  = errors.New("이미 추론 평가를 만드는 중입니다")
	ErrClosed   = errors.New("서버가 멈추는 중입니다")
)

// ruleError is a refusal the user should read (409), not a fault.
type ruleError string

func (e ruleError) Error() string { return string(e) }

func rule(msg string) error { return ruleError(msg) }

// IsRule reports whether err is a refusal meant for the user.
func IsRule(err error) bool {
	var r ruleError
	return errors.As(err, &r)
}

const (
	timeFormat = "2006-01-02T15:04:05Z"
	dateFormat = "2006-01-02"
	maxText    = 2000 // runes per field the user writes
)

// Fetcher reads a web page for evidence given as a link (source.Fetcher).
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string) (*source.Article, error)
}

type Service struct {
	DB    *sql.DB
	Store *store.Store
	AI    ai.Runner
	Fetch Fetcher // nil: links in the evidence are passed on as they are
	Log   *slog.Logger
	Now   func() time.Time

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) stamp() string { return s.now().UTC().Format(timeFormat) }

// today is the user's date: the server runs on the user's own machine, so local time.
func (s *Service) today() string { return s.now().Format(dateFormat) }

// Start marks reviews left running by a stopped server as failed.
func (s *Service) Start(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	_, err := s.DB.ExecContext(ctx, `UPDATE predictions SET review_status = 'failed',
		review_error = '서버가 다시 시작되어 중단됐습니다. 다시 요청하세요' WHERE review_status = 'running'`)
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

// Prediction is one row, as the page shows it.
type Prediction struct {
	ID             int64           `json:"id"`
	EntryID        int64           `json:"entry_id"`
	FeedbackID     int64           `json:"-"`
	Version        int64           `json:"-"` // judge_version
	ReflectionThen string          `json:"-"`
	EntryTitle     string          `json:"entry_title,omitempty"`
	Kind           string          `json:"kind"`
	Quote          string          `json:"quote"`
	Statement      string          `json:"statement"`
	Criteria       string          `json:"criteria"`
	DueDate        string          `json:"due_date"`
	Confidence     *int            `json:"confidence"`
	Checkable      bool            `json:"checkable"`
	AINote         string          `json:"ai_note"`
	Status         string          `json:"status"`
	Outcome        string          `json:"outcome"`
	Reasoning      string          `json:"reasoning"`
	JudgeNote      string          `json:"judge_note"`
	Evidence       string          `json:"evidence"`
	ReviewStatus   string          `json:"review_status"`
	Review         json.RawMessage `json:"review,omitempty"`
	ReviewError    string          `json:"review_error,omitempty"`
	CreatedAt      string          `json:"created_at"`
	ConfirmedAt    string          `json:"confirmed_at,omitempty"`
	JudgedAt       string          `json:"judged_at,omitempty"`
}

const columns = `p.id, p.entry_id, COALESCE(p.feedback_id, 0), p.judge_version, p.reflection_then, s.title, p.kind, p.quote, p.statement, p.criteria, COALESCE(p.due_date, ''),
	p.confidence, p.checkable, p.ai_note, p.status, p.outcome, p.reasoning, p.judge_note, p.evidence,
	p.review_status, p.review_json, p.review_error, p.created_at, COALESCE(p.confirmed_at, ''), COALESCE(p.judged_at, '')
	FROM predictions p JOIN entries e ON e.id = p.entry_id AND e.user_id = p.user_id
	JOIN sources s ON s.id = e.source_id`

func scan(rows interface{ Scan(...any) error }) (*Prediction, error) {
	var p Prediction
	var conf sql.NullInt64
	var review sql.NullString
	if err := rows.Scan(&p.ID, &p.EntryID, &p.FeedbackID, &p.Version, &p.ReflectionThen, &p.EntryTitle, &p.Kind, &p.Quote, &p.Statement, &p.Criteria, &p.DueDate,
		&conf, &p.Checkable, &p.AINote, &p.Status, &p.Outcome, &p.Reasoning, &p.JudgeNote, &p.Evidence,
		&p.ReviewStatus, &review, &p.ReviewError, &p.CreatedAt, &p.ConfirmedAt, &p.JudgedAt); err != nil {
		return nil, err
	}
	if conf.Valid {
		c := int(conf.Int64)
		p.Confidence = &c
	}
	if review.Valid && review.String != "" {
		p.Review = json.RawMessage(review.String)
	}
	return &p, nil
}

func (s *Service) query(ctx context.Context, where string, args ...any) ([]Prediction, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+columns+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Prediction{}
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Service) get(ctx context.Context, uid, id int64) (*Prediction, error) {
	ps, err := s.query(ctx, `p.id = ? AND p.user_id = ?`, id, uid)
	if err != nil {
		return nil, err
	}
	if len(ps) == 0 {
		return nil, ErrNotFound
	}
	return &ps[0], nil
}

func (s *Service) ownEntry(ctx context.Context, uid, entryID int64) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id = ? AND user_id = ?`,
		entryID, uid).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// List is the entry's predictions, set-aside ones left out, in the order they were made.
func (s *Service) List(ctx context.Context, uid, entryID int64) ([]Prediction, error) {
	if err := s.ownEntry(ctx, uid, entryID); err != nil {
		return nil, err
	}
	return s.query(ctx, `p.entry_id = ? AND p.user_id = ? AND p.status <> 'dismissed' ORDER BY p.id`, entryID, uid)
}

// Overview is what the library shows: the confirmed predictions whose date has come, the next
// ones, and the drafts still waiting to be confirmed.
type Overview struct {
	Due      []Prediction `json:"due"`
	Upcoming []Prediction `json:"upcoming"`
	Drafts   int          `json:"drafts"`
	Judged   int          `json:"judged"`
}

func (s *Service) Overview(ctx context.Context, uid int64) (*Overview, error) {
	today := s.today()
	due, err := s.query(ctx, `p.user_id = ? AND p.status = 'open' AND p.due_date <= ? ORDER BY p.due_date, p.id`,
		uid, today)
	if err != nil {
		return nil, err
	}
	next, err := s.query(ctx, `p.user_id = ? AND p.status = 'open' AND p.due_date > ? ORDER BY p.due_date, p.id LIMIT 3`,
		uid, today)
	if err != nil {
		return nil, err
	}
	o := &Overview{Due: due, Upcoming: next}
	err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(status = 'draft'), 0), COALESCE(SUM(status = 'judged'), 0)
		FROM predictions WHERE user_id = ?`, uid).Scan(&o.Drafts, &o.Judged)
	return o, err
}

// Input is what the user writes; nil fields are left as they are.
type Input struct {
	Kind       *string `json:"kind"`
	Statement  *string `json:"statement"`
	Criteria   *string `json:"criteria"`
	DueDate    *string `json:"due_date"`
	Confidence *int    `json:"confidence"`
}

func clean(s string) string { return strings.TrimSpace(s) }

func tooLong(s string) bool { return len([]rune(s)) > maxText }

func (in *Input) check() error {
	if in.Kind != nil {
		switch *in.Kind {
		case "prediction", "guess", "assumption":
		default:
			return ErrInvalid
		}
	}
	for _, f := range []*string{in.Statement, in.Criteria} {
		if f != nil {
			*f = clean(*f)
			if tooLong(*f) {
				return ErrInvalid
			}
		}
	}
	if in.DueDate != nil && *in.DueDate != "" {
		if _, err := time.Parse(dateFormat, *in.DueDate); err != nil {
			return ErrInvalid
		}
	}
	if in.Confidence != nil && (*in.Confidence < 0 || *in.Confidence > 100) {
		return ErrInvalid
	}
	return nil
}

// Add makes a draft the user writes themselves (a prediction the feedback did not pick up).
func (s *Service) Add(ctx context.Context, uid, entryID int64, in Input) (*Prediction, error) {
	if err := s.ownEntry(ctx, uid, entryID); err != nil {
		return nil, err
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	if in.Statement == nil || *in.Statement == "" {
		return nil, ErrInvalid
	}
	kind, criteria, due := "prediction", "", ""
	if in.Kind != nil {
		kind = *in.Kind
	}
	if in.Criteria != nil {
		criteria = *in.Criteria
	}
	if in.DueDate != nil {
		due = *in.DueDate
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO predictions(user_id, entry_id, kind, statement, criteria, due_date,
		confidence, status, created_at, updated_at) VALUES (?,?,?,?,?,?,?,'draft',?,?)`,
		uid, entryID, kind, *in.Statement, criteria, nullable(due), in.Confidence, s.stamp(), s.stamp())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.get(ctx, uid, id)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Edit changes a draft. A confirmed prediction is frozen: that is the point of writing it down.
func (s *Service) Edit(ctx context.Context, uid, id int64, in Input) (*Prediction, error) {
	p, err := s.get(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	if p.Status != "draft" {
		return nil, rule("확정한 예측은 고칠 수 없어요. 나중에 채점하려고 고정해 둔 것이니까요")
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	if in.Statement != nil && *in.Statement == "" {
		return nil, ErrInvalid
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE predictions SET kind = COALESCE(?, kind), statement = COALESCE(?, statement),
		criteria = COALESCE(?, criteria), due_date = CASE WHEN ? THEN ? ELSE due_date END,
		confidence = CASE WHEN ? THEN ? ELSE confidence END, edited = 1, updated_at = ?
		WHERE id = ? AND user_id = ? AND status = 'draft'`,
		in.Kind, in.Statement, in.Criteria, in.DueDate != nil, nullable(deref(in.DueDate)),
		in.Confidence != nil, in.Confidence, s.stamp(), id, uid)
	if err != nil {
		return nil, err
	}
	return s.get(ctx, uid, id)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Confirm freezes a draft: it needs the sentence, the criteria, a date after today and how sure.
func (s *Service) Confirm(ctx context.Context, uid, id int64) (*Prediction, error) {
	p, err := s.get(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	if p.Status != "draft" {
		return nil, rule("이미 확정했거나 뺀 예측입니다")
	}
	switch {
	case p.Statement == "" || p.Criteria == "":
		return nil, rule("문장과 판정 기준을 채워야 확정할 수 있어요")
	case p.DueDate == "" || p.DueDate <= s.today():
		return nil, rule("확인일은 오늘보다 뒤여야 해요")
	case p.Confidence == nil:
		return nil, rule("얼마나 확신하는지(%)를 정해야 확정할 수 있어요")
	}
	// ② as it is now is what the prediction was made from: the review reads this, not a later ②.
	if _, err := s.DB.ExecContext(ctx, `UPDATE predictions SET status = 'open', confirmed_at = ?, updated_at = ?,
		reflection_then = COALESCE((SELECT t.body FROM entry_texts t WHERE t.entry_id = predictions.entry_id
			AND t.field = 'reflection' ORDER BY t.version DESC LIMIT 1), '')
		WHERE id = ? AND user_id = ? AND status = 'draft'`, s.stamp(), s.stamp(), id, uid); err != nil {
		return nil, err
	}
	return s.get(ctx, uid, id)
}

// Dismiss sets a draft or an unjudged prediction aside (it no longer shows or counts).
func (s *Service) Dismiss(ctx context.Context, uid, id int64) error {
	p, err := s.get(ctx, uid, id)
	if err != nil {
		return err
	}
	if p.Status != "draft" && p.Status != "open" {
		return rule("판정한 예측은 뺄 수 없어요")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE predictions SET status = 'dismissed', updated_at = ?
		WHERE id = ? AND user_id = ? AND status IN ('draft','open')`, s.stamp(), id, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return rule("판정한 예측은 뺄 수 없어요")
	}
	return nil
}

// Judgment is the user's verdict: the outcome, and separately whether the reasoning held.
type Judgment struct {
	Outcome   string `json:"outcome"`   // right | partial | wrong | unknown
	Reasoning string `json:"reasoning"` // sound | flawed | "" (not sure yet)
	Note      string `json:"note"`
	Evidence  string `json:"evidence"` // what happened: text, numbers, links
}

// Judge records (or changes) the verdict. It can come before the date when the question is settled
// early. Changing it drops an AI review made from the old one.
func (s *Service) Judge(ctx context.Context, uid, id int64, j Judgment) (*Prediction, error) {
	switch j.Outcome {
	case "right", "partial", "wrong", "unknown":
	default:
		return nil, ErrInvalid
	}
	switch j.Reasoning {
	case "", "sound", "flawed":
	default:
		return nil, ErrInvalid
	}
	j.Note, j.Evidence = clean(j.Note), clean(j.Evidence)
	if tooLong(j.Note) || len([]rune(j.Evidence)) > 4*maxText {
		return nil, ErrInvalid
	}
	p, err := s.get(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	if p.Status != "open" && p.Status != "judged" {
		return nil, rule("확정한 예측만 판정할 수 있어요")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.DB.ExecContext(ctx, `UPDATE predictions SET status = 'judged', outcome = ?, reasoning = ?, judge_note = ?,
		evidence = ?, judged_at = ?, updated_at = ?, review_status = '', review_json = NULL, review_error = '',
		judge_version = judge_version + 1
		WHERE id = ? AND user_id = ? AND status IN ('open','judged') AND review_status <> 'running'`,
		j.Outcome, j.Reasoning, j.Note, j.Evidence, s.stamp(), s.stamp(), id, uid)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrRunning
	}
	return s.get(ctx, uid, id)
}
