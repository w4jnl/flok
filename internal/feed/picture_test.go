package feed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func picture(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				m.SetRGBA(x, y, color.RGBA{uint8(x * y), uint8(x ^ y), uint8(y), 255}) // the right half stays transparent
			}
		}
	}
	return m
}

func TestSentImages(t *testing.T) {
	line := func(result string) []byte {
		return []byte(`{"type":"user","uuid":"u1","timestamp":"2027-01-01T10:00:00Z","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]},"toolUseResult":` + result + `}`)
	}
	it, ok := Parse(line(`{"caption":" Two pages ","attachments":[{"path":"/x/a.png","size":3,"isImage":true},{"path":"/x/notes.md","isImage":false},{"path":"rel.png","isImage":true},{"path":"/x/b.JPG","isImage":true},{"path":"/x/c.svg","isImage":true}]}`))
	if !ok || it.Kind != KindImages || it.Text != "Two pages" || len(it.Images) != 2 || it.Images[0].Name != "a.png" || it.Images[1].Name != "b.JPG" {
		t.Errorf("sent: %+v %v", it, ok)
	}
	if it, ok := Parse(line(`{"attachments":[{"path":"/x/a.png","isImage":true}]}`)); !ok || it.Text != "Sent 1 image" {
		t.Errorf("without a caption: %+v %v", it, ok)
	}
	for _, r := range []string{`"text with \"attachments\""`, `{"attachments":[{"path":"/x/notes.md","isImage":false}]}`, `{"attachments":"no"}`, `[1]`, `null`} {
		if it, ok := Parse(line(r)); ok {
			t.Errorf("%s: %+v", r, it)
		}
	}
	if got := Line("SendUserFile", map[string]any{"files": []any{"/x/a.png"}}); got != "Sent a.png" {
		t.Error(got)
	}
	if got := Line("SendUserFile", map[string]any{"files": []any{"/x/a.png", "/x/b.png"}}); got != "Sent 2 files" {
		t.Error(got)
	}
}

func TestFindItem(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	text := func(id, parent string) string {
		return fmt.Sprintf(`{"type":"assistant","uuid":%q,"parentUuid":%q,"timestamp":"2027-01-01T10:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}`+"\n", id, parent, id)
	}
	if err := os.WriteFile(p, []byte(text("a", "")+text("b", "a")+strings.Repeat(text("z", "b"), (turnWindow+1<<20)/len(text("z", "b")))+text("c", "b")), 0o600); err != nil {
		t.Fatal(err)
	}
	src := SourceFor("claude")
	for _, id := range []string{"a", "b", "c"} {
		if it, err := src.Item(context.Background(), p, id); err != nil || it.Text != id {
			t.Errorf("%s: %+v %v", id, it, err)
		}
	}
	for _, id := range []string{"", "assistant"} {
		if _, err := src.Item(context.Background(), p, id); !errors.Is(err, ErrGone) {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestReadImage(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) Image {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return Image{Name: name, Path: p, size: int64(len(data)), at: time.Now()}
	}
	encoded := func(w, h int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, picture(w, h)); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	icon := encoded(40, 30)
	if p, err := write("icon.png", icon).Read(true); err != nil || p.Mime != "image/png" || !bytes.Equal(p.Data, icon) {
		t.Errorf("a small one goes as it is: %v", err)
	}
	page := write("page.png", encoded(1000, 6000))
	for small, most := range map[bool]int{true: smallPixels, false: largePixels} {
		p, err := page.Read(small)
		if err != nil || p.Mime != "image/jpeg" {
			t.Fatalf("small %v: %s %v", small, p.Mime, err)
		}
		m, err := jpeg.Decode(bytes.NewReader(p.Data))
		if err != nil {
			t.Fatal(err)
		}
		b := m.Bounds()
		if n := b.Dx() * b.Dy(); n > most || n < most*9/10 || b.Dy()/b.Dx() < 5 || b.Dy()/b.Dx() > 6 {
			t.Errorf("small %v: %v", small, b)
		}
		if r, g, bl, _ := m.At(b.Dx()-3, b.Dy()/2).RGBA(); min(r, g, bl) < 0xF000 {
			t.Errorf("transparent is not white: %x %x %x", r, g, bl)
		}
	}
	// a photo keeps the word on which way up it is
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, picture(3000, 2000), nil); err != nil {
		t.Fatal(err)
	}
	seg := append([]byte{0xFF, 0xE1, 0, 12}, "Exif\x00\x00turn"...)
	if p, err := write("photo.jpg", withExif(photo.Bytes(), seg)).Read(false); err != nil || !bytes.Equal(exif(p.Data), seg) {
		t.Errorf("exif: %v", err)
	} else if _, err := jpeg.Decode(bytes.NewReader(p.Data)); err != nil {
		t.Error(err)
	}
	webp := append([]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), make([]byte, 20)...)
	if p, err := write("a.webp", webp).Read(true); err != nil || p.Mime != "image/webp" {
		t.Errorf("webp: %+v %v", p.Mime, err)
	}
	if _, err := write("key.png", []byte("-----BEGIN KEY-----")).Read(false); err == nil {
		t.Error("a file that only calls itself a picture is handed out")
	}
	changed := write("icon2.png", icon)
	write("icon2.png", encoded(41, 30))
	if _, err := changed.Read(true); !errors.Is(err, ErrImageGone) {
		t.Errorf("changed: %v", err)
	}
	later := write("icon3.png", icon)
	later.at = time.Now().Add(-time.Hour)
	if _, err := later.Read(true); !errors.Is(err, ErrImageGone) {
		t.Errorf("rewritten with the same size: %v", err)
	}
	if _, err := (Image{Path: filepath.Join(dir, "none.png")}).Read(true); !errors.Is(err, ErrImageGone) {
		t.Errorf("missing: %v", err)
	}
	if _, err := (Image{Path: dir}).Read(true); !errors.Is(err, ErrImageGone) {
		t.Errorf("a folder: %v", err)
	}
}
