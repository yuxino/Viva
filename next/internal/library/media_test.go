package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPicturesAndPaste(t *testing.T) {
	l, root, _ := workspace(t)
	check(t, l.CreateFolder("日记"))
	const doc = "日记/open.md"
	picture := image.NewRGBA(image.Rect(0, 0, 3, 2))
	var p, j, g bytes.Buffer
	check(t, png.Encode(&p, picture))
	check(t, jpeg.Encode(&j, picture, nil))
	check(t, gif.Encode(&g, picture, nil))
	for file, data := range map[string][]byte{"晴 天.png": p.Bytes(), "sun.jpg": j.Bytes(), "sun.gif": g.Bytes()} {
		check(t, os.WriteFile(filepath.Join(root, file), data, 0600))
		got, err := l.ReadImage(doc, "../"+strings.ReplaceAll(file, " ", "%20"))
		check(t, err)
		if !bytes.Equal(got, data) {
			t.Fatal("unexpected image")
		}
	}
	rel, err := l.PasteImage(doc, p.Bytes())
	check(t, err)
	if !strings.HasPrefix(rel, "assets/viva-") || !strings.HasSuffix(rel, ".png") {
		t.Fatal(rel)
	}
	reused, err := l.PasteImage(doc, p.Bytes())
	check(t, err)
	if reused != rel {
		t.Fatal("pasted duplicate")
	}
	data, err := l.ReadImage(doc, rel)
	check(t, err)
	if !bytes.Equal(data, p.Bytes()) {
		t.Fatal("changed PNG")
	}
	write(t, filepath.Join(root, "日记", rel), "external")
	if _, err = l.PasteImage(doc, p.Bytes()); !errors.Is(err, ErrConflict) {
		t.Fatalf("overwrote image: %v", err)
	}
	for _, src := range []string{"", "https://site/image.png", "//cdn/image.png", "file:///tmp/image.png", "../../outside.png", "..%2F..%2Fescape.png", "data:image/png;base64,test", "C:\\temp\\file.png", "%2fetc/escape.png", "../sun.jpg?proxy=1", "../node_modules/a.jpg"} {
		if _, err := l.ReadImage(doc, src); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("invalid path %q: %v", src, err)
		}
	}
	if runtime.GOOS != "windows" {
		check(t, os.Symlink("日记/assets", filepath.Join(root, "assets")))
		if _, err := l.PasteImage("root.md", p.Bytes()); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("symlinked assets: %v", err)
		}
	}
}

func TestImageLimits(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 3, 2))
	var p, g bytes.Buffer
	check(t, png.Encode(&p, im))
	check(t, gif.Encode(&g, im, nil))
	if err := validateImage(p.Bytes(), ".jpeg"); !errors.Is(err, ErrImage) {
		t.Fatal("extension mismatch")
	}
	pngBytes := p.Bytes()
	animated := append([]byte{}, pngBytes[:33]...)
	animated = append(animated, 0, 0, 0, 0, 'a', 'c', 'T', 'L', 0, 0, 0, 0)
	animated = append(animated, pngBytes[33:]...)
	if err := validateImage(animated, ".png"); !errors.Is(err, ErrImage) {
		t.Fatal("animated PNG accepted")
	}
	if err := validateImage(g.Bytes()[:g.Len()-1], ".gif"); !errors.Is(err, ErrImage) {
		t.Fatal("truncated GIF")
	}
	bad := append([]byte{}, g.Bytes()...)
	binary.LittleEndian.PutUint16(bad[6:], 65535)
	if err := validateImage(bad, ".gif"); !errors.Is(err, ErrImage) {
		t.Fatal("oversized GIF")
	}
}
