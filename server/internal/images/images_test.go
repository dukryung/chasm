package images

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/dukryung/chasm/server/internal/db"
)

func TestTokenAndRefs(t *testing.T) {
	tok := Token(12, " 금리 [추이]\n그림 ")
	if tok != "![금리  추이  그림](img:12)" {
		t.Errorf("token %q", tok)
	}
	text := "첫 문단\n\n" + tok + "\n\n문장 안의 ![x](img:3) 는 그림이 아니다\n\n![](img:4)"
	refs := Refs(text)
	if len(refs) != 2 || refs[0].ID != 12 || refs[1].ID != 4 {
		t.Errorf("refs %+v", refs)
	}
	if s := Strip(text); !strings.Contains(s, "[이미지: 금리  추이  그림]") || !strings.HasSuffix(s, "[이미지]") {
		t.Errorf("strip %q", s)
	}
}

func TestForAI(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Exec(`INSERT INTO users(id, password_hash) VALUES (1, 'x'), (2, 'y')`)
	s := &Service{DB: conn, DataDir: t.TempDir()}
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 10, 10)))
	mine, err := s.Save(ctx, 1, b.Bytes(), "")
	if err != nil {
		t.Fatal(err)
	}
	theirs, _ := s.Save(ctx, 2, b.Bytes(), "")
	files, note, err := s.ForAI(ctx, 1, Token(mine.ID, "a"), Token(theirs.ID, "b")+"\n"+Token(mine.ID, "again"))
	if err != nil || len(files) != 1 || !strings.Contains(note, "./img-") {
		t.Errorf("files %v note %q err %v", files, note, err)
	}
	if files, note, _ := s.ForAI(ctx, 1, "그림 없음"); files != nil || note != "" {
		t.Errorf("no pictures: %v %q", files, note)
	}
}

func TestLosesPictures(t *testing.T) {
	old := "글\n\n" + Token(1, "a") + "\n\n" + Token(2, "b")
	if !LosesPictures(old, "글") || !LosesPictures(old, "글\n\n"+Token(1, "a")) {
		t.Error("dropped pictures not noticed")
	}
	if LosesPictures(old, "새 글\n\n"+Token(2, "b")+"\n\n"+Token(1, "x")+"\n\n"+Token(3, "")) || LosesPictures("글", "글") {
		t.Error("kept pictures reported as lost")
	}
}
