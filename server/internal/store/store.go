// Package store reads and writes a user's categories, sources and entries.
// Every query is scoped by user_id: a row of another user behaves as if it did not exist.
package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dukryung/chasm/server/internal/source"
)

var (
	ErrNotFound  = errors.New("찾을 수 없습니다")
	ErrDuplicate = errors.New("같은 이름의 카테고리가 있습니다")
	ErrInvalid   = errors.New("잘못된 값입니다")
)

const (
	timeFormat = "2006-01-02T15:04:05Z"
	// Autosaves within this window rewrite the latest version instead of adding one.
	VersionWindow = 10 * time.Minute
)

// Fields of an entry the user writes, in order.
var Fields = []string{"intent", "purpose", "reflection"}

func validField(f string) bool { return slices.Contains(Fields, f) }

type Store struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// ---- categories ----

type Category struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Entries int    `json:"entries"`
}

func (s *Store) Categories(ctx context.Context, uid int64) ([]Category, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, c.name, COUNT(e.id) FROM categories c
		LEFT JOIN entries e ON e.category_id = c.id AND e.user_id = c.user_id
		WHERE c.user_id = ? GROUP BY c.id ORDER BY c.name`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Entries); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > 40 {
		return "", ErrInvalid
	}
	return name, nil
}

func (s *Store) CreateCategory(ctx context.Context, uid int64, name string) (*Category, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO categories(user_id, name) VALUES (?, ?)`, uid, name)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Category{ID: id, Name: name}, nil
}

func (s *Store) RenameCategory(ctx context.Context, uid, id int64, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE categories SET name = ? WHERE id = ? AND user_id = ?`, name, id, uid)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrDuplicate
		}
		return err
	}
	return affected(res)
}

// DeleteCategory removes the category; its entries stay, without a category.
func (s *Store) DeleteCategory(ctx context.Context, uid, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM categories WHERE id = ? AND user_id = ?`, id, uid)
	if err != nil {
		return err
	}
	return affected(res)
}

// ownCategory checks that a category id (if any) belongs to the user.
func (s *Store) ownCategory(ctx context.Context, q querier, uid int64, id *int64) error {
	if id == nil {
		return nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM categories WHERE id = ? AND user_id = ?`, *id, uid).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- entries ----

type NewEntry struct {
	Kind       string // url | text | pdf
	Article    *source.Article
	FilePath   string // pdf only: where the file was saved
	CategoryID *int64
}

type EntrySummary struct {
	ID         int64    `json:"id"`
	Title      string   `json:"title"`
	Kind       string   `json:"kind"`
	Site       string   `json:"site"`
	Pages      int      `json:"pages,omitempty"`
	CategoryID *int64   `json:"category_id"`
	Category   *string  `json:"category"`
	Status     string   `json:"status"`
	Filled     []string `json:"filled"`    // fields with text
	ToReview   int      `json:"to_review"` // findings not answered yet
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// FindByHash returns the user's newest entry for the same source content, if any.
func (s *Store) FindByHash(ctx context.Context, uid int64, hash string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT e.id FROM entries e JOIN sources s ON s.id = e.source_id
		WHERE e.user_id = ? AND s.user_id = ? AND s.sha256 = ? ORDER BY e.id DESC LIMIT 1`, uid, uid, hash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// ReusableSource is the source CreateEntry would reuse for this article (0 when it would make a new
// one): same hash, kind and address, not edited by the user.
func (s *Store) ReusableSource(ctx context.Context, uid int64, kind string, a *source.Article) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM sources WHERE user_id = ? AND sha256 = ? AND kind = ?
		AND COALESCE(url, '') = ? AND edited_at IS NULL ORDER BY id LIMIT 1`, uid, a.Hash, kind, a.URL).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// CreateEntry stores the source (reusing an identical one) and a new entry reading it.
func (s *Store) CreateEntry(ctx context.Context, uid int64, n NewEntry) (int64, error) {
	if n.Kind != "url" && n.Kind != "text" && n.Kind != "pdf" {
		return 0, ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := s.ownCategory(ctx, tx, uid, n.CategoryID); err != nil {
		return 0, err
	}
	a := n.Article
	var sourceID int64
	// Reuse an identical source; a link must also have the same address (mirrors and shared error
	// templates can extract to the same text).
	// A source the user edited belongs to its entries only.
	err = tx.QueryRowContext(ctx, `SELECT id FROM sources WHERE user_id = ? AND sha256 = ? AND kind = ?
		AND COALESCE(url, '') = ? AND edited_at IS NULL ORDER BY id LIMIT 1`, uid, a.Hash, n.Kind, a.URL).Scan(&sourceID)
	if errors.Is(err, sql.ErrNoRows) {
		var fetched any
		if n.Kind == "url" {
			fetched = s.now().Format(timeFormat)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO sources(user_id, kind, url, title, text, file_path, pages, sha256, fetched_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, uid, n.Kind, nullIfEmpty(a.URL), a.Title, a.Text,
			nullIfEmpty(n.FilePath), nullIfZero(a.Pages), a.Hash, fetched)
		if err != nil {
			return 0, err
		}
		sourceID, _ = res.LastInsertId()
	} else if err != nil {
		return 0, err
	}
	now := s.now().Format(timeFormat)
	res, err := tx.ExecContext(ctx, `INSERT INTO entries(user_id, source_id, category_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, uid, sourceID, n.CategoryID, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, tx.Commit()
}

// Entries lists the user's entries, newest first; categoryID 0 = all, -1 = without category;
// pattern, if set, keeps entries with a live finding of that pattern that was not rebutted.
func (s *Store) Entries(ctx context.Context, uid, categoryID int64, pattern string) ([]EntrySummary, error) {
	q := `SELECT e.id, s.title, s.kind, COALESCE(s.url, ''), COALESCE(s.pages, 0), e.category_id, c.name, e.status,
			e.created_at, e.updated_at,
			(SELECT GROUP_CONCAT(DISTINCT t.field) FROM entry_texts t WHERE t.entry_id = e.id AND t.body <> ''),
			(SELECT COUNT(*) FROM live_findings f WHERE f.entry_id = e.id AND f.status = 'proposed')
		FROM entries e JOIN sources s ON s.id = e.source_id AND s.user_id = e.user_id
		LEFT JOIN categories c ON c.id = e.category_id AND c.user_id = e.user_id
		WHERE e.user_id = ?`
	args := []any{uid}
	switch {
	case categoryID > 0:
		q += ` AND e.category_id = ?`
		args = append(args, categoryID)
	case categoryID == -1:
		q += ` AND e.category_id IS NULL`
	}
	if pattern != "" {
		q += ` AND EXISTS (SELECT 1 FROM live_findings f JOIN patterns p ON p.id = f.pattern_id
			WHERE f.entry_id = e.id AND f.status <> 'rejected' AND p.key = ? AND (p.user_id IS NULL OR p.user_id = e.user_id))`
		args = append(args, pattern)
	}
	q += ` ORDER BY e.updated_at DESC, e.id DESC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EntrySummary{}
	for rows.Next() {
		var e EntrySummary
		var u string
		var filled sql.NullString
		if err := rows.Scan(&e.ID, &e.Title, &e.Kind, &u, &e.Pages, &e.CategoryID, &e.Category, &e.Status,
			&e.CreatedAt, &e.UpdatedAt, &filled, &e.ToReview); err != nil {
			return nil, err
		}
		e.Site = siteOf(u)
		e.Filled = splitFilled(filled.String)
		out = append(out, e)
	}
	return out, rows.Err()
}

type Text struct {
	Field     string `json:"field"`
	Body      string `json:"body"`
	Version   int    `json:"version"`
	UpdatedAt string `json:"updated_at"`
}

type Entry struct {
	EntrySummary
	URL      string          `json:"url,omitempty"`
	Text     string          `json:"text"`
	HasFile  bool            `json:"has_file"`
	Texts    map[string]Text `json:"texts"`
	FilePath string          `json:"-"`
}

func (s *Store) Entry(ctx context.Context, uid, id int64) (*Entry, error) {
	var e Entry
	var u, file sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT e.id, s.title, s.kind, s.url, COALESCE(s.pages, 0), e.category_id, c.name,
			e.status, e.created_at, e.updated_at, COALESCE(s.text, ''), s.file_path
		FROM entries e JOIN sources s ON s.id = e.source_id AND s.user_id = e.user_id
		LEFT JOIN categories c ON c.id = e.category_id AND c.user_id = e.user_id
		WHERE e.id = ? AND e.user_id = ?`, id, uid).Scan(&e.ID, &e.Title, &e.Kind, &u, &e.Pages, &e.CategoryID,
		&e.Category, &e.Status, &e.CreatedAt, &e.UpdatedAt, &e.Text, &file)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.URL, e.Site, e.FilePath, e.HasFile = u.String, siteOf(u.String), file.String, file.String != ""
	e.Texts = map[string]Text{}
	rows, err := s.DB.QueryContext(ctx, `SELECT t.field, t.body, t.version, COALESCE(t.updated_at, t.created_at)
		FROM entry_texts t WHERE t.entry_id = ? AND t.version = (
			SELECT MAX(version) FROM entry_texts WHERE entry_id = t.entry_id AND field = t.field)`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Text
		if err := rows.Scan(&t.Field, &t.Body, &t.Version, &t.UpdatedAt); err != nil {
			return nil, err
		}
		if t.Body != "" {
			e.Filled = append(e.Filled, t.Field)
		}
		e.Texts[t.Field] = t
	}
	if e.Filled == nil {
		e.Filled = []string{}
	}
	return &e, rows.Err()
}

// SaveText autosaves a field. Within VersionWindow of the latest version it rewrites it;
// otherwise it adds a version, so earlier thinking stays readable.
func (s *Store) SaveText(ctx context.Context, uid, entryID int64, field, body string) (*Text, error) {
	if !validField(field) || len(body) > 100_000 {
		return nil, ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id = ? AND user_id = ?`, entryID, uid).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	now := s.now()
	stamp := now.Format(timeFormat)
	var id int64
	var version int
	var created, prev string
	err = tx.QueryRowContext(ctx, `SELECT id, version, created_at, body FROM entry_texts
		WHERE entry_id = ? AND field = ? ORDER BY version DESC LIMIT 1`, entryID, field).Scan(&id, &version, &created, &prev)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		version = 1
		_, err = tx.ExecContext(ctx, `INSERT INTO entry_texts(entry_id, field, body, version, created_at, updated_at)
			VALUES (?, ?, ?, 1, ?, ?)`, entryID, field, body, stamp, stamp)
	case err != nil:
		return nil, err
	case prev == body:
		return &Text{Field: field, Body: body, Version: version, UpdatedAt: stamp}, tx.Commit()
	default:
		t, perr := time.Parse(timeFormat, created)
		if perr == nil && now.Sub(t) < VersionWindow {
			_, err = tx.ExecContext(ctx, `UPDATE entry_texts SET body = ?, updated_at = ? WHERE id = ?`, body, stamp, id)
		} else {
			version++
			_, err = tx.ExecContext(ctx, `INSERT INTO entry_texts(entry_id, field, body, version, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?)`, entryID, field, body, version, stamp, stamp)
		}
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET updated_at = ? WHERE id = ?`, stamp, entryID); err != nil {
		return nil, err
	}
	return &Text{Field: field, Body: body, Version: version, UpdatedAt: stamp}, tx.Commit()
}

// Versions lists every version of a field, newest first.
func (s *Store) Versions(ctx context.Context, uid, entryID int64, field string) ([]Text, error) {
	if !validField(field) {
		return nil, ErrInvalid
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT t.field, t.body, t.version, COALESCE(t.updated_at, t.created_at)
		FROM entry_texts t JOIN entries e ON e.id = t.entry_id
		WHERE t.entry_id = ? AND e.user_id = ? AND t.field = ? ORDER BY t.version DESC`, entryID, uid, field)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Text{}
	for rows.Next() {
		var t Text
		if err := rows.Scan(&t.Field, &t.Body, &t.Version, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetCategory moves an entry to a category (nil = none).
func (s *Store) SetCategory(ctx context.Context, uid, entryID int64, categoryID *int64) error {
	if err := s.ownCategory(ctx, s.DB, uid, categoryID); err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE entries SET category_id = ? WHERE id = ? AND user_id = ?`, categoryID, entryID, uid)
	if err != nil {
		return err
	}
	return affected(res)
}

// DeleteEntry removes an entry and returns the PDF path to delete when no other entry uses it.
func (s *Store) DeleteEntry(ctx context.Context, uid, id int64) (orphanFile string, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var sourceID int64
	var file sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT e.source_id, s.file_path FROM entries e JOIN sources s ON s.id = e.source_id
		WHERE e.id = ? AND e.user_id = ?`, id, uid).Scan(&sourceID, &file)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE id = ?`, id); err != nil {
		return "", err
	}
	var others int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE source_id = ?`, sourceID).Scan(&others); err != nil {
		return "", err
	}
	if others == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, sourceID); err != nil {
			return "", err
		}
		// PDFs are stored once per content for everyone: the file goes only when no source of
		// any user points at it.
		if file.Valid {
			var users int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sources WHERE file_path = ?`, file.String).Scan(&users); err != nil {
				return "", err
			}
			if users == 0 {
				orphanFile = file.String
			}
		}
	}
	return orphanFile, tx.Commit()
}

// FileInUse reports whether any source (of any user) points at a stored file.
func (s *Store) FileInUse(ctx context.Context, rel string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sources WHERE file_path = ?`, rel).Scan(&n)
	return n > 0, err
}

func affected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullIfZero(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func siteOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	host, _, _ := strings.Cut(u, "/")
	return strings.TrimPrefix(host, "www.")
}

func splitFilled(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// MaxSourceRunes bounds an edited source text.
const MaxSourceRunes = 1_000_000

// UpdateSource replaces the source text shown beside an entry (the user edits it like a post,
// adding pictures). The file and the hash used to find the same source again stay as they were.
// When other entries read the same source, this entry gets its own copy first, so only it changes.
func (s *Store) UpdateSource(ctx context.Context, uid, entryID int64, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || utf8.RuneCountInString(text) > MaxSourceRunes || !utf8.ValidString(text) {
		return ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sourceID int64
	err = tx.QueryRowContext(ctx, `SELECT source_id FROM entries WHERE id = ? AND user_id = ?`, entryID, uid).Scan(&sourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var readers int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE source_id = ? AND user_id = ?`,
		sourceID, uid).Scan(&readers); err != nil {
		return err
	}
	now := s.now().Format(timeFormat)
	if readers > 1 {
		res, err := tx.ExecContext(ctx, `INSERT INTO sources(user_id, kind, url, title, text, file_path, pages, sha256,
			fetched_at, created_at) SELECT user_id, kind, url, title, text, file_path, pages, sha256, fetched_at, created_at
			FROM sources WHERE id = ? AND user_id = ?`, sourceID, uid)
		if err != nil {
			return err
		}
		sourceID, _ = res.LastInsertId()
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET source_id = ? WHERE id = ? AND user_id = ?`,
			sourceID, entryID, uid); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sources SET text = ?, edited_at = ? WHERE id = ? AND user_id = ?`,
		text, now, sourceID, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET updated_at = ? WHERE id = ? AND user_id = ?`,
		now, entryID, uid); err != nil {
		return err
	}
	return tx.Commit()
}
