// Package review is M3: the user's answers to findings (맞다 / 아니다 + 반론), the pattern
// dictionary and how patterns pile up across entries and categories.
// Every query is scoped by user_id through entries (findings carry no user_id of their own).
package review

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/dukryung/chasm/server/internal/store"
)

type Service struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s *Service) now() string {
	t := time.Now()
	if s.Now != nil {
		t = s.Now()
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// ---- answering ----

const maxNote = 2000

// Decide records the user's answer to a finding: accepted, rejected (with a rebuttal), or
// proposed again (undo).
func (s *Service) Decide(ctx context.Context, uid, findingID int64, status, note string) error {
	note = strings.TrimSpace(note)
	switch status {
	case "accepted", "proposed", "rejected":
	default:
		return store.ErrInvalid
	}
	if len([]rune(note)) > maxNote {
		return store.ErrInvalid
	}
	var decided any
	if status != "proposed" {
		decided = s.now()
	}
	// An empty note keeps the earlier one: undoing an answer must not lose a written rebuttal
	// (only rejected findings are sent to the AI).
	res, err := s.DB.ExecContext(ctx, `UPDATE findings SET status = ?, user_note = COALESCE(?, user_note), decided_at = ?
		WHERE id = ? AND entry_id IN (SELECT id FROM entries WHERE user_id = ?)`,
		status, nullIfEmpty(note), decided, findingID, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- rebuttals for the next analysis ----

type Rebuttal struct {
	Pattern     string
	PatternName string
	Quote       string
	Explanation string
	Note        string
}

// Rebuttals are the user's most recent rejections with a reason, newest first: the AI is shown
// them so it does not repeat the same misreading.
func (s *Service) Rebuttals(ctx context.Context, uid int64, limit int) ([]Rebuttal, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.key, p.name, f.quote_user, f.explanation, f.user_note
		FROM live_findings f JOIN entries e ON e.id = f.entry_id JOIN patterns p ON p.id = f.pattern_id
		WHERE e.user_id = ? AND f.status = 'rejected' AND COALESCE(f.user_note, '') <> ''
		ORDER BY f.decided_at DESC, f.id DESC LIMIT ?`, uid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rebuttal
	for rows.Next() {
		var r Rebuttal
		if err := rows.Scan(&r.Pattern, &r.PatternName, &r.Quote, &r.Explanation, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- recurrence ----

// Recurrence counts the earlier entries (created before this one) where the user accepted a
// finding of the same pattern: overall and within this entry's category.
type Recurrence struct {
	Before           int    `json:"before"`
	BeforeInCategory int    `json:"before_in_category"`
	Category         string `json:"category,omitempty"`
}

func (s *Service) Recurrence(ctx context.Context, uid, entryID int64, pattern string) (*Recurrence, error) {
	var r Recurrence
	var cat sql.NullString
	err := s.DB.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(DISTINCT o.id) FROM entries o JOIN live_findings f ON f.entry_id = o.id
				JOIN patterns p ON p.id = f.pattern_id
				WHERE o.user_id = e.user_id AND (o.created_at < e.created_at OR (o.created_at = e.created_at AND o.id < e.id))
				AND f.status = 'accepted' AND p.key = ?),
			(SELECT COUNT(DISTINCT o.id) FROM entries o JOIN live_findings f ON f.entry_id = o.id
				JOIN patterns p ON p.id = f.pattern_id
				WHERE o.user_id = e.user_id AND (o.created_at < e.created_at OR (o.created_at = e.created_at AND o.id < e.id))
				AND f.status = 'accepted' AND p.key = ? AND e.category_id IS NOT NULL AND o.category_id = e.category_id),
			c.name
		FROM entries e LEFT JOIN categories c ON c.id = e.category_id AND c.user_id = e.user_id
		WHERE e.id = ? AND e.user_id = ?`, pattern, pattern, entryID, uid).Scan(&r.Before, &r.BeforeInCategory, &cat)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	r.Category = cat.String
	return &r, err
}

// ---- dictionary and stats ----

type PatternStat struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Custom      bool   `json:"custom"`
	Accepted    int    `json:"accepted"`
	Rejected    int    `json:"rejected"`
	Proposed    int    `json:"proposed"`
	Entries     int    `json:"entries"` // entries with an accepted finding of this pattern
	LastSeen    string `json:"last_seen,omitempty"`
	// Where it was accepted most: category name and count (empty: no category or none accepted).
	TopCategory      string `json:"top_category,omitempty"`
	TopCategoryCount int    `json:"top_category_count,omitempty"`
	// State: "tracking" (accepted), "new" (only unanswered), "disputed" (rebutted at least twice and
	// more often than accepted: the AI may be misreading), "" (never found).
	State string `json:"state"`
}

// Stats lists every pattern of the dictionary with its counts, most accepted first.
// categoryID > 0 limits the counts to entries of that category, -1 to entries without one.
func (s *Service) Stats(ctx context.Context, uid, categoryID int64) ([]PatternStat, error) {
	catCond, args := categoryCond(categoryID)
	q := fmt.Sprintf(`
		WITH f AS (
			SELECT lf.pattern_id, lf.status, lf.entry_id, e.category_id, fb.created_at
			FROM live_findings lf JOIN entries e ON e.id = lf.entry_id JOIN feedbacks fb ON fb.id = lf.feedback_id
			WHERE e.user_id = ?%s
		)
		SELECT p.key, p.name, p.description, p.user_id IS NOT NULL,
			COALESCE(SUM(f.status = 'accepted'), 0), COALESCE(SUM(f.status = 'rejected'), 0),
			COALESCE(SUM(f.status = 'proposed'), 0),
			COUNT(DISTINCT CASE WHEN f.status = 'accepted' THEN f.entry_id END),
			COALESCE(MAX(f.created_at), '')
		FROM patterns p LEFT JOIN f ON f.pattern_id = p.id
		WHERE p.user_id IS NULL OR p.user_id = ?
		GROUP BY p.id ORDER BY 5 DESC, 7 DESC, 6 DESC, p.id`, catCond)
	rows, err := s.DB.QueryContext(ctx, q, append(append([]any{uid}, args...), uid)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PatternStat{}
	for rows.Next() {
		var p PatternStat
		if err := rows.Scan(&p.Key, &p.Name, &p.Description, &p.Custom, &p.Accepted, &p.Rejected, &p.Proposed,
			&p.Entries, &p.LastSeen); err != nil {
			return nil, err
		}
		switch {
		case p.Rejected >= 2 && p.Rejected > p.Accepted:
			p.State = "disputed"
		case p.Accepted > 0:
			p.State = "tracking"
		case p.Proposed > 0:
			p.State = "new"
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// Top category per pattern (accepted findings).
	top, err := s.DB.QueryContext(ctx, fmt.Sprintf(`SELECT p.key, c.name, COUNT(DISTINCT e.id) n
		FROM live_findings f JOIN entries e ON e.id = f.entry_id JOIN patterns p ON p.id = f.pattern_id
		JOIN categories c ON c.id = e.category_id AND c.user_id = e.user_id
		WHERE e.user_id = ? AND f.status = 'accepted' AND (p.user_id IS NULL OR p.user_id = e.user_id)%s
		GROUP BY p.key, c.id ORDER BY n DESC, c.name`, catCond), append([]any{uid}, args...)...)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	idx := map[string]int{}
	for i, p := range out {
		idx[p.Key] = i
	}
	for top.Next() {
		var key, name string
		var n int
		if err := top.Scan(&key, &name, &n); err != nil {
			return nil, err
		}
		if i, ok := idx[key]; ok && out[i].TopCategory == "" {
			out[i].TopCategory, out[i].TopCategoryCount = name, n
		}
	}
	return out, top.Err()
}

func categoryCond(categoryID int64) (string, []any) {
	switch {
	case categoryID > 0:
		return " AND e.category_id = ?", []any{categoryID}
	case categoryID == -1:
		return " AND e.category_id IS NULL", nil
	}
	return "", nil
}

type FindingItem struct {
	ID          int64  `json:"id"`
	EntryID     int64  `json:"entry_id"`
	EntryTitle  string `json:"entry_title"`
	Category    string `json:"category,omitempty"`
	Stage       string `json:"stage"`
	Field       string `json:"field"`
	QuoteUser   string `json:"quote_user"`
	Explanation string `json:"explanation"`
	Status      string `json:"status"`
	Note        string `json:"note,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// Findings lists the live findings of one pattern, newest first.
func (s *Service) Findings(ctx context.Context, uid int64, pattern string, categoryID int64) ([]FindingItem, error) {
	catCond, args := categoryCond(categoryID)
	rows, err := s.DB.QueryContext(ctx, fmt.Sprintf(`SELECT f.id, e.id, src.title, COALESCE(c.name, ''), fb.stage,
			COALESCE(f.field, ''), f.quote_user, f.explanation, f.status, COALESCE(f.user_note, ''), fb.created_at
		FROM live_findings f JOIN entries e ON e.id = f.entry_id
		JOIN feedbacks fb ON fb.id = f.feedback_id
		JOIN sources src ON src.id = e.source_id AND src.user_id = e.user_id
		JOIN patterns p ON p.id = f.pattern_id
		LEFT JOIN categories c ON c.id = e.category_id AND c.user_id = e.user_id
		WHERE e.user_id = ? AND p.key = ? AND (p.user_id IS NULL OR p.user_id = e.user_id)%s
		ORDER BY fb.created_at DESC, f.id DESC LIMIT 100`, catCond), append([]any{uid, pattern}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FindingItem{}
	for rows.Next() {
		var f FindingItem
		if err := rows.Scan(&f.ID, &f.EntryID, &f.EntryTitle, &f.Category, &f.Stage, &f.Field, &f.QuoteUser,
			&f.Explanation, &f.Status, &f.Note, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// AddPattern adds the user's own pattern to the dictionary; the AI sees it from the next analysis.
func (s *Service) AddPattern(ctx context.Context, uid int64, name, description string) (*PatternStat, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if strings.ContainsAny(name+description, "<>\r\n\t") || strings.ContainsFunc(name+description, unicode.IsControl) {
		return nil, store.ErrInvalid
	}
	if name == "" || len([]rune(name)) > 30 || description == "" || len([]rune(description)) > 200 {
		return nil, store.ErrInvalid
	}
	var dup int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM patterns WHERE (user_id IS NULL OR user_id = ?) AND name = ?`,
		uid, name).Scan(&dup); err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, ErrDuplicatePattern
	}
	key := fmt.Sprintf("custom_%d", time.Now().UnixNano())
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO patterns(user_id, key, name, description) VALUES (?, ?, ?, ?)`,
		uid, key, name, description); err != nil {
		return nil, err
	}
	return &PatternStat{Key: key, Name: name, Description: description, Custom: true}, nil
}

var ErrDuplicatePattern = errors.New("같은 이름의 패턴이 있습니다")
