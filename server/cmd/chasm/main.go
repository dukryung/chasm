// Command chasm runs the chasm server.
//
//	chasm serve          API + built web app on CHASM_ADDR (default 127.0.0.1:8080)
//	chasm set-password   set the login ID and password (password asked twice, no echo)
//	chasm reextract      extract the text (and pictures) of every stored PDF again; sources the
//	                     user edited are kept as they are
//
// Settings come from the environment: CHASM_ADDR, CHASM_DATA (default data: database and
// uploaded PDFs), CHASM_DB (default $CHASM_DATA/chasm.db),
// CHASM_WEB_DIR (default ../web/dist when it exists), CHASM_HOSTS (comma-separated host names to
// answer to besides 127.0.0.1, localhost and ::1), CHASM_PDFTOTEXT (default pdftotext; "off" uses
// only the built-in parser), CHASM_PDFIMAGES and CHASM_PDFTOPPM (poppler's tools for the pictures
// of a PDF; "off" turns each off).
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/dukryung/chasm/server/internal/ai"
	"github.com/dukryung/chasm/server/internal/api"
	"github.com/dukryung/chasm/server/internal/auth"
	"github.com/dukryung/chasm/server/internal/db"
	"github.com/dukryung/chasm/server/internal/feedback"
	"github.com/dukryung/chasm/server/internal/images"
	"github.com/dukryung/chasm/server/internal/plan"
	"github.com/dukryung/chasm/server/internal/predict"
	"github.com/dukryung/chasm/server/internal/retro"
	"github.com/dukryung/chasm/server/internal/review"
	"github.com/dukryung/chasm/server/internal/source"
	storepkg "github.com/dukryung/chasm/server/internal/store"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "set-password":
		err = setPassword()
	case "reextract":
		err = reextract()
	default:
		err = fmt.Errorf("알 수 없는 명령 %q (serve | set-password | reextract)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "chasm:", err)
		os.Exit(1)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func dataDir() string { return env("CHASM_DATA", "data") }

func init() {
	// poppler tools: a path or name each, or "off".
	for env, bin := range map[string]*string{"CHASM_PDFTOTEXT": &source.PDFToText,
		"CHASM_PDFIMAGES": &source.PDFImages, "CHASM_PDFTOPPM": &source.PDFToPPM} {
		if v := os.Getenv(env); v == "off" {
			*bin = ""
		} else if v != "" {
			*bin = v
		}
	}
}

// reextract extracts the text of every stored PDF again and keeps it when it changed. The file
// and its hash stay the same; only the text shown beside the entry is replaced. Each row belongs
// to its own user (sources.user_id); this maintenance pass goes over all of them.
func reextract() error {
	ctx := context.Background()
	store, closeDB, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	rows, err := store.DB.QueryContext(ctx, `SELECT id, user_id, title, file_path, COALESCE(text, '')
		FROM sources WHERE kind = 'pdf' AND file_path IS NOT NULL AND edited_at IS NULL`)
	if err != nil {
		return err
	}
	type src struct {
		id, uid           int64
		title, path, text string
	}
	var all []src
	for rows.Next() {
		var s src
		if err := rows.Scan(&s.id, &s.uid, &s.title, &s.path, &s.text); err != nil {
			rows.Close()
			return err
		}
		all = append(all, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	changed := 0
	imgs := &images.Service{DB: store.DB, DataDir: dataDir()}
	for _, s := range all {
		data, err := os.ReadFile(filepath.Join(dataDir(), s.path))
		if err != nil {
			fmt.Printf("건너뜀 %q: 파일을 읽지 못함 (%v)\n", s.title, err)
			continue
		}
		a, err := source.PDF(data, filepath.Base(s.path))
		if err != nil {
			fmt.Printf("건너뜀 %q: %v\n", s.title, err)
			continue
		}
		text, err := imgs.PlacePDF(ctx, s.uid, data, a)
		if err != nil {
			fmt.Printf("건너뜀 %q: 그림을 다 꺼내지 못함 (%v)\n", s.title, err)
			continue
		}
		if images.LosesPictures(s.text, text) {
			// e.g. poppler is not on PATH here: the pictures placed at upload would be lost.
			fmt.Printf("건너뜀 %q: 다시 뽑으면 그림이 줄어듦 (pdfimages·pdftotext 가 PATH 에 있는지 확인)\n", s.title)
			continue
		}
		a.Text = text
		if a.Text == s.text || a.Text == "" {
			continue
		}
		// Only a row nobody touched since it was read: the server may be running and the user may
		// have edited this source meanwhile.
		res, err := store.DB.ExecContext(ctx, `UPDATE sources SET text = ? WHERE id = ? AND user_id = ?
			AND edited_at IS NULL AND COALESCE(text, '') = ?`, a.Text, s.id, s.uid, s.text)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			fmt.Printf("건너뜀 %q: 그사이 원문이 바뀜\n", s.title)
			continue
		}
		changed++
		fmt.Printf("다시 뽑음 %q: %d자 → %d자\n", s.title, len([]rune(s.text)), a.Runes)
	}
	fmt.Printf("PDF %d개 중 %d개의 글자를 새로 뽑았습니다.\n", len(all), changed)
	return nil
}

func openDB(ctx context.Context) (*auth.Store, func(), error) {
	path := env("CHASM_DB", filepath.Join(dataDir(), "chasm.db"))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	conn, err := db.Open(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	return &auth.Store{DB: conn}, func() { conn.Close() }, nil
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	store, closeDB, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	addr := env("CHASM_ADDR", "127.0.0.1:8080")
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "127.0.0.1" && host != "localhost" && host != "::1" {
		log.Warn("로컬이 아닌 주소에서 엽니다. 공개 전 점검(PLAN 6장 보안)을 마쳤는지 확인하세요", "addr", addr)
	}
	webDir := env("CHASM_WEB_DIR", "")
	if webDir == "" {
		if st, err := os.Stat(filepath.Join("..", "web", "dist")); err == nil && st.IsDir() {
			webDir = filepath.Join("..", "web", "dist")
		}
	}
	if has, err := store.HasUser(ctx); err == nil && !has {
		log.Warn("계정이 없습니다. 먼저 `go run ./cmd/chasm set-password` 로 아이디와 비밀번호를 정하세요")
	}

	entries := &storepkg.Store{DB: store.DB}
	// The AI coach runs on the owner's Claude login through the Claude Code CLI.
	bin := env("CHASM_CLAUDE", "claude")
	if _, err := exec.LookPath(bin); err != nil {
		log.Warn("claude 명령을 찾지 못했습니다. 피드백을 받으려면 Claude Code 를 설치하고 로그인하세요", "bin", bin)
	}
	rv := &review.Service{DB: store.DB}
	fb := &feedback.Service{DB: store.DB, Store: entries, DataDir: dataDir(), Log: log, Review: rv,
		AI: ai.NewCLI(bin, env("CHASM_AI_MODEL", "opus"), env("CHASM_AI_EFFORT", "high"), 2)}
	if err := fb.Start(ctx); err != nil {
		return err
	}
	defer fb.Close() // runs before closeDB: running jobs record that they stopped
	pl := &plan.Service{DB: store.DB, AI: fb.AI, Review: rv, Log: log}
	if err := pl.Start(ctx); err != nil {
		return err
	}
	defer pl.Close()
	pr := &predict.Service{DB: store.DB, Store: entries, AI: fb.AI, Fetch: &source.Fetcher{}, Log: log}
	if err := pr.Start(ctx); err != nil {
		return err
	}
	defer pr.Close()
	rt := &retro.Service{DB: store.DB, AI: fb.AI, Log: log}
	if err := rt.Start(ctx); err != nil {
		return err
	}
	defer rt.Close()

	s := &api.Server{Auth: store, Store: entries, Fetcher: &source.Fetcher{}, Feedback: fb, Review: rv, Plan: pl, Predict: pr, Retro: rt,
		Images:  &images.Service{DB: store.DB, DataDir: dataDir(), Fetcher: &source.Fetcher{}},
		DataDir: dataDir(), WebDir: webDir, Log: log}
	if h := os.Getenv("CHASM_HOSTS"); h != "" {
		s.AllowedHosts = strings.Split(h, ",")
		// The session cookie is Secure on these names: plain http to them cannot keep a login.
		log.Info("CHASM_HOSTS 의 주소는 HTTPS 로 들어온다고 봅니다 (로그인 쿠키 Secure)", "hosts", h)
	}
	srv := &http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("chasm 시작", "addr", "http://"+addr, "web", webDir)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	// Let requests in flight finish before the deferred closeDB runs.
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		log.Warn("요청이 10초 안에 끝나지 않아 연결을 끊습니다", "err", err)
		srv.Close()
	}
	log.Info("chasm 종료")
	return nil
}

func setPassword() error {
	ctx := context.Background()
	store, closeDB, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	fmt.Fprint(os.Stderr, "아이디 (영문 소문자·숫자·._-, 3~32자): ")
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	username, err := auth.NormalizeUsername(line)
	if err != nil {
		return err
	}
	plan, ids, err := store.PlanFor(ctx, username)
	if err != nil {
		return err
	}
	switch plan {
	case auth.PlanChange:
		fmt.Fprintf(os.Stderr, "계정 %s 의 비밀번호를 바꿉니다.\n", username)
	case auth.PlanAdopt:
		fmt.Fprintf(os.Stderr, "기존 계정에 아이디 %s 를 붙입니다 (쓰던 데이터는 그대로).\n", username)
	case auth.PlanCreate:
		if len(ids) > 0 {
			fmt.Fprintf(os.Stderr, "아이디 %s 는 없습니다 (있는 아이디: %s).\n새 계정을 만들까요? [y/N] ",
				username, strings.Join(ids, ", "))
			ans, _ := stdin.ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
				return errors.New("그만뒀습니다. 아무것도 바꾸지 않았습니다")
			}
		}
	}
	first, err := readSecret("새 비밀번호 (8자 이상): ")
	if err != nil {
		return err
	}
	again, err := readSecret("한 번 더: ")
	if err != nil {
		return err
	}
	if first != again {
		return errors.New("두 비밀번호가 다릅니다")
	}
	if err := store.SetPassword(ctx, username, first); err != nil {
		return err
	}
	switch plan {
	case auth.PlanCreate:
		fmt.Printf("계정 %s 를 만들었습니다.\n", username)
	default:
		fmt.Printf("계정 %s 의 비밀번호를 정했습니다. 이 계정의 기존 로그인은 모두 끝났습니다.\n", username)
	}
	return nil
}

var stdin = bufio.NewReader(os.Stdin)

// readSecret reads without echo on a terminal, or a plain line from a pipe.
func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
