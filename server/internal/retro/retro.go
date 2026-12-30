// Package retro is ③ 복기: some time after an entry's feedback, the user writes what they think now
// beside what they wrote then (①②, frozen as the first feedback saw them). An entry can be looked
// back on several times. The AI can give a feedback on a look-back: what changed and why (new
// evidence, or hindsight dressed as insight), what held up, what was missed then.
package retro

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/dukryung/chasm/server/internal/ai"
)

var (
	ErrNotFound = errors.New("찾을 수 없습니다")
	ErrInvalid  = errors.New("잘못된 입력입니다")
	ErrRunning  = errors.New("이미 복기 피드백을 만드는 중입니다")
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
	maxBody    = 20000 // runes
	// FirstAfter is how long after the first feedback the first look-back comes.
	FirstAfter = 90
)

type Service struct {
	DB  *sql.DB
	AI  ai.Runner
	Log *slog.Logger
	Now func() time.Time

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

// Start marks feedbacks left running by a stopped server as failed.
func (s *Service) Start(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	_, err := s.DB.ExecContext(ctx, `UPDATE retrospectives SET fb_status = 'failed',
		fb_error = '서버가 다시 시작되어 중단됐습니다. 다시 요청하세요' WHERE fb_status = 'running'`)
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

// Then is ①② as the first feedback saw them: what the look-back is held against.
type Then struct {
	Purpose    string `json:"purpose"`
	Reflection string `json:"reflection"`
	Intent     string `json:"intent,omitempty"` // entries written the old way
	Date       string `json:"date"`             // YYYY-MM-DD, when that feedback was made
	FeedbackID int64  `json:"feedback_id,omitempty"`
}

type Retro struct {
	ID        int64           `json:"id"`
	EntryID   int64           `json:"entry_id"`
	Body      string          `json:"body"`
	Then      Then            `json:"then"`
	FbStatus  string          `json:"fb_status"`
	Feedback  json.RawMessage `json:"feedback,omitempty"`
	FbError   string          `json:"fb_error,omitempty"`
	FbStale   bool            `json:"fb_stale"` // the body changed since the feedback was asked for
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	fbVersion int64
}

// State is the entry's ③: when the next look-back is due, what was written then, and the
// look-backs so far (oldest first).
type State struct {
	Due   *string `json:"due"`
	Today string  `json:"today"`
	// Ready: the entry has a finished feedback, so it can be looked back on.
	Ready bool    `json:"ready"`
	Then  *Then   `json:"then"`
	Items []Retro `json:"items"`
}

const columns = `r.id, r.entry_id, r.body, r.then_json, r.fb_status, r.fb_json, r.fb_error, r.fb_body, r.fb_version,
	r.created_at, r.updated_at FROM retrospectives r`

func scan(row interface{ Scan(...any) error }) (*Retro, error) {
	var r Retro
	var then, fbBody string
	var fb sql.NullString
	if err := row.Scan(&r.ID, &r.EntryID, &r.Body, &then, &r.FbStatus, &fb, &r.FbError, &fbBody, &r.fbVersion,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(then), &r.Then)
	if fb.Valid && fb.String != "" {
		r.Feedback = json.RawMessage(fb.String)
	}
	r.FbStale = r.FbStatus == "done" && fbBody != r.Body
	return &r, nil
}

func (s *Service) get(ctx context.Context, uid, id int64) (*Retro, error) {
	r, err := scan(s.DB.QueryRowContext(ctx, `SELECT `+columns+` WHERE r.id = ? AND r.user_id = ?`, id, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func (s *Service) entryDue(ctx context.Context, uid, entryID int64) (*string, error) {
	var due sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT retro_due FROM entries WHERE id = ? AND user_id = ?`, entryID, uid).Scan(&due)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	// NULL: not scheduled yet; "": the user chose no look-back (so a new feedback does not set one).
	if err != nil || !due.Valid || due.String == "" {
		return nil, err
	}
	return &due.String, nil
}

// then reads ①② as the entry's first finished feedback saw them; nil when there is none yet.
func (s *Service) then(ctx context.Context, uid, entryID int64) (*Then, error) {
	var id int64
	var texts, finished string
	err := s.DB.QueryRowContext(ctx, `SELECT f.id, f.texts_json, COALESCE(f.finished_at, f.created_at)
		FROM feedbacks f JOIN entries e ON e.id = f.entry_id
		WHERE f.entry_id = ? AND e.user_id = ? AND f.stage = 'B' AND f.status = 'done' AND f.texts_json IS NOT NULL
		ORDER BY f.id LIMIT 1`,
		entryID, uid).Scan(&id, &texts, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]string
	json.Unmarshal([]byte(texts), &m)
	t := &Then{Purpose: m["purpose"], Reflection: m["reflection"], Intent: m["intent"], FeedbackID: id}
	if ts, err := time.Parse(timeFormat, finished); err == nil {
		t.Date = ts.Local().Format(dateFormat)
	}
	return t, nil
}

func (s *Service) Get(ctx context.Context, uid, entryID int64) (*State, error) {
	due, err := s.entryDue(ctx, uid, entryID)
	if err != nil {
		return nil, err
	}
	then, err := s.then(ctx, uid, entryID)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+columns+` WHERE r.entry_id = ? AND r.user_id = ? ORDER BY r.id`,
		entryID, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	st := &State{Due: due, Today: s.today(), Ready: then != nil, Then: then, Items: []Retro{}}
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, err
		}
		st.Items = append(st.Items, *r)
	}
	return st, rows.Err()
}

// SetDue sets the next look-back (a date after today) or, with nil, none (kept as "": a later
// feedback does not schedule one again).
func (s *Service) SetDue(ctx context.Context, uid, entryID int64, due *string) error {
	if due != nil {
		d, err := time.Parse(dateFormat, *due)
		if err != nil || d.Format(dateFormat) <= s.today() {
			return ErrInvalid
		}
	}
	if then, err := s.then(ctx, uid, entryID); err != nil {
		return err
	} else if then == nil {
		if _, err := s.entryDue(ctx, uid, entryID); err != nil {
			return err
		}
		return rule("피드백을 받은 글만 복기 날짜를 정할 수 있어요")
	}
	v := ""
	if due != nil {
		v = *due
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE entries SET retro_due = ? WHERE id = ? AND user_id = ?`, v, entryID, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Create starts a look-back. Writing on or after the due date settles it (the user then picks the
// next one); writing early leaves the schedule as it is.
func (s *Service) Create(ctx context.Context, uid, entryID int64, body string) (*Retro, error) {
	if len([]rune(body)) > maxBody {
		return nil, ErrInvalid
	}
	if _, err := s.entryDue(ctx, uid, entryID); err != nil {
		return nil, err
	}
	then, err := s.then(ctx, uid, entryID)
	if err != nil {
		return nil, err
	}
	if then == nil {
		return nil, rule("피드백을 받은 글만 복기할 수 있어요")
	}
	thenJSON, _ := json.Marshal(then)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO retrospectives(user_id, entry_id, body, then_json, created_at, updated_at)
		VALUES (?,?,?,?,?,?)`, uid, entryID, body, string(thenJSON), s.stamp(), s.stamp())
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET retro_due = '' WHERE id = ? AND user_id = ? AND retro_due <> '' AND retro_due <= ?`,
		entryID, uid, s.today()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.get(ctx, uid, id)
}

// Update saves the body.
func (s *Service) Update(ctx context.Context, uid, id int64, body string) (*Retro, error) {
	if len([]rune(body)) > maxBody {
		return nil, ErrInvalid
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE retrospectives SET body = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		body, s.stamp(), id, uid)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.get(ctx, uid, id)
}

// DueEntry is an entry whose look-back has come.
type DueEntry struct {
	EntryID int64  `json:"entry_id"`
	Title   string `json:"title"`
	Due     string `json:"due"`
}

// Due lists the entries whose look-back date has come, oldest first.
func (s *Service) Due(ctx context.Context, uid int64) ([]DueEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, s.title, e.retro_due FROM entries e
		JOIN sources s ON s.id = e.source_id AND s.user_id = e.user_id
		WHERE e.user_id = ? AND e.retro_due IS NOT NULL AND e.retro_due <> '' AND e.retro_due <= ? ORDER BY e.retro_due, e.id`, uid, s.today())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DueEntry{}
	for rows.Next() {
		var d DueEntry
		if err := rows.Scan(&d.EntryID, &d.Title, &d.Due); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ScheduleFirst puts the first look-back FirstAfter days after today, unless one is set or the
// entry was already looked back on. The feedback calls it (in its transaction) when it finishes.
func ScheduleFirst(tx *sql.Tx, uid, entryID int64, today string) error {
	d, err := time.Parse(dateFormat, today)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE entries SET retro_due = ? WHERE id = ? AND user_id = ? AND retro_due IS NULL
		AND NOT EXISTS (SELECT 1 FROM retrospectives r WHERE r.entry_id = entries.id)`,
		d.AddDate(0, 0, FirstAfter).Format(dateFormat), entryID, uid)
	return err
}
