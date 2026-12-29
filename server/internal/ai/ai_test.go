package ai

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeClaude writes a script that prints out and records its arguments and stdin.
func fakeClaude(t *testing.T, out string) (bin, argsFile string) {
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	bin = filepath.Join(dir, "claude")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\ncat >> " + argsFile + "\nls >> " + argsFile + "\ncat <<'JSON'\n" + out + "\nJSON\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile
}

func TestCLIStructuredOutput(t *testing.T) {
	bin, argsFile := fakeClaude(t, `{"type":"result","subtype":"success","is_error":false,"result":"{}",
		"structured_output":{"ok":true},"total_cost_usd":0.01,"duration_ms":1200,
		"usage":{"input_tokens":3,"cache_creation_input_tokens":100,"cache_read_input_tokens":50,"output_tokens":20},
		"modelUsage":{"claude-opus-5-5":{}}}`)
	pdf := filepath.Join(t.TempDir(), "x.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.4"), 0o600)
	res, err := NewCLI(bin, "opus", "high", 1).Run(context.Background(), Request{System: "sys", Prompt: "본문",
		Schema: []byte(`{"type":"object"}`), PDF: pdf})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Output) != `{"ok":true}` || res.Model != "claude-opus-5-5" || res.InputTokens != 103 || res.CacheRead != 50 {
		t.Errorf("result: %+v %s", res, res.Output)
	}
	args, _ := os.ReadFile(argsFile)
	for _, want := range []string{"--json-schema", "--setting-sources", "--no-session-persistence", "Read(./source.pdf)", "dontAsk", "본문", "source.pdf"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("missing %q in:\n%s", want, args)
		}
	}
}

func TestCLIRefusalAndErrors(t *testing.T) {
	bin, _ := fakeClaude(t, `{"type":"result","subtype":"success","stop_reason":"refusal","result":""}`)
	if _, err := NewCLI(bin, "", "", 1).Run(context.Background(), Request{Schema: []byte(`{}`)}); !errors.Is(err, ErrRefused) {
		t.Errorf("refusal: %v", err)
	}
	bin, _ = fakeClaude(t, `{"type":"result","subtype":"error_max_turns","is_error":true,"result":"too long"}`)
	if _, err := NewCLI(bin, "", "", 1).Run(context.Background(), Request{Schema: []byte(`{}`)}); err == nil || !strings.Contains(err.Error(), "error_max_turns") {
		t.Errorf("error: %v", err)
	}
	bin, _ = fakeClaude(t, `not json`)
	if _, err := NewCLI(bin, "", "", 1).Run(context.Background(), Request{Schema: []byte(`{}`)}); err == nil {
		t.Errorf("garbage accepted")
	}
}

// On cancel the whole process group goes, including children holding stdout.
func TestCLICancelKillsChildren(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	os.WriteFile(bin, []byte("#!/bin/sh\nsleep 60 &\nsleep 60\n"), 0o700)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := NewCLI(bin, "", "", 1).Run(ctx, Request{Schema: []byte(`{}`)}); err == nil {
		t.Fatal("no error")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s: a child kept the pipe open", took)
	}
}

func TestCLIImages(t *testing.T) {
	ok := `{"type":"result","subtype":"success","is_error":false,"structured_output":{"ok":true}}`
	bin, argsFile := fakeClaude(t, ok)
	pic := filepath.Join(t.TempDir(), "abc.png")
	os.WriteFile(pic, []byte("png"), 0o600)
	if _, err := NewCLI(bin, "opus", "high", 1).Run(context.Background(), Request{Prompt: "p", Schema: []byte(`{}`),
		Images: map[string]string{"img-7.png": pic}}); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	// Allowed, and copied into the work folder (listed by ls).
	if !strings.Contains(string(args), "Read(./img-7.png)") || !strings.HasSuffix(strings.TrimSpace(strings.Split(string(args), "JSON")[0]), "img-7.png") {
		t.Errorf("image not given:\n%s", args)
	}
	for _, bad := range []string{"../x.png", "-r.png", "a/b.png", "source.pdf", "x.svg"} {
		if _, err := NewCLI(bin, "opus", "high", 1).Run(context.Background(), Request{Prompt: "p", Schema: []byte(`{}`),
			Images: map[string]string{bad: pic}}); err == nil {
			t.Errorf("accepted name %q", bad)
		}
	}
}
