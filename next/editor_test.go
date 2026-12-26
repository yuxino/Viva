package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yuxino/Viva/next/internal/library"
)

// Use the app's document and window paths without a platform window, watcher,
// or access to the user's workspace. MyGo testers must run serially.
func editorFixture(t testing.TB, text string) (*session, library.Document) {
	t.Helper()
	a := newSession(t.TempDir(), "en")
	root := t.TempDir()
	const name = "Draft.md"
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Open(root, a.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lib.Close(); err != nil {
			t.Error(err)
		}
	})
	files, folders, err := lib.Scan()
	if err != nil {
		t.Fatal(err)
	}
	a.attach(root, a.home, lib, files, folders)
	d, err := lib.Read(name)
	if err != nil {
		t.Fatal(err)
	}
	return a, d
}

func openEditor(t testing.TB, text string) (*session, *ui.Tester) {
	t.Helper()
	a, d := editorFixture(t, text)
	a.showDocument(d, 0)
	tt := ui.NewTester(a.view, 1280, 800)
	t.Cleanup(tt.Close)
	if active, disabled := tt.TextInputActive(); !active || disabled || !a.current().st.Focused() {
		t.Fatal("editor did not focus with IME enabled")
	}
	return a, tt
}

func TestVivaSequentialTyping(t *testing.T) {
	a, tt := openEditor(t, "")
	st := a.current().st
	want := ""
	for _, s := range []string{"#", " ", "V", "i", "v", "a", " ", "中", "文", "📝"} {
		tt.Type(s)
		want += s
		if got := st.Buffer.String(); got != want {
			t.Fatalf("after typing %q got %q, want %q", s, got, want)
		}
	}
	tt.Key(0, ui.KeyEnter)
	tt.Type("第二行")
	if got := st.Buffer.String(); got != want+"\n第二行" || !st.Buffer.Modified() {
		t.Fatalf("unexpected draft %q, modified=%t", got, st.Buffer.Modified())
	}
}

func TestVivaChineseIME(t *testing.T) {
	a, tt := openEditor(t, "")
	st := a.current().st
	tt.Type("前言：")
	tt.Compose("ni", 2)
	tt.Compose("nihao", 5)
	if caret, ok := tt.TextCaret(); !ok || caret.H <= 0 || !st.Composing() {
		t.Fatalf("missing IME composition or caret %+v", caret)
	}
	tt.Key(0, ui.KeyEnter) // Consumed by the IME, must not insert a newline.
	tt.Key(ui.Cmd, ui.Key2)
	if !st.Composing() || a.mode.Peek() != "live" {
		t.Fatal("command interrupted active composition")
	}
	tt.Type("你好")
	tt.Compose("quxiao", 6)
	tt.Compose("", 0)
	tt.Type("。")
	if got := st.Buffer.String(); got != "前言：你好。" || st.Composing() {
		t.Fatalf("after commit and cancel got %q, composing=%t", got, st.Composing())
	}
}

func TestVivaEmptyListRoundTrip(t *testing.T) {
	for _, tc := range []struct{ name, stored, typed string }{
		{"bullet", "- ", ""},
		{"ordered", "1. ", ""},
		{"task", "- [ ] ", ""},
		{"nested", "# 草稿\n\n- \n  - \n\n> \n\n* \n", ""},
		{"unsaved", "", "- "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := openEditor(t, tc.stored)
			buf := a.current().st.Buffer
			if tc.typed != "" {
				tt.Type(tc.typed)
			}
			version := buf.Version()
			for _, mode := range []struct{ button, value string }{
				{"Source", "edit"}, {"Split", "split"}, {"Read", "preview"}, {"Write", "live"},
			} {
				if err := tt.Click(mode.button); err != nil {
					t.Fatal(err)
				}
				if got := a.mode.Peek(); got != mode.value {
					t.Fatalf("clicked %s, got mode %q", mode.button, got)
				}
				if got := a.current().st.Buffer; got != buf || got.String() != tc.stored+tc.typed ||
					got.Version() != version || got.Modified() != (tc.typed != "") {
					t.Fatalf("%s changed draft %q, modified=%t", mode.button, got.String(), got.Modified())
				}
			}
			stored, err := a.lib.Read(a.current().doc.Path)
			if err != nil || stored.Text != tc.stored {
				t.Fatalf("on-disk document changed to %q, err=%v", stored.Text, err)
			}
		})
	}
}

const longDraftBytes = 9 << 19 // 4.5 MiB

func longDraft() string {
	const head = "# 长文开头\n\n"
	const paragraph = "午后的街道慢慢静下来。A quiet street, a notebook, and the sound of rain. **改稿**时记得保留第一版。\n"
	const tail = "\n这是结尾"
	n := longDraftBytes - len(head) - len(tail)
	return head + strings.Repeat(paragraph, n/len(paragraph)) + strings.Repeat("x", n%len(paragraph)) + tail
}

var editorPoint = ui.Point{X: 800, Y: 400}

func TestVivaLongDraft(t *testing.T) {
	text := longDraft()
	a, tt := openEditor(t, text)
	st := a.current().st
	buf := st.Buffer
	if first, last := st.VisibleLines(); first != 0 || last <= first || buf.Len() != longDraftBytes || buf.String() != text {
		t.Fatalf("first frame shows lines %d–%d, loaded %d bytes", first, last, buf.Len())
	}
	tt.Key(0, ui.KeyPageDown)
	if first, _ := st.VisibleLines(); first <= 0 {
		t.Fatalf("Page Down did not advance the viewport, scroll=%v", st.ScrollY())
	}
	before := st.ScrollY()
	tt.Scroll(editorPoint, 0, 120)
	if st.ScrollY() <= before {
		t.Fatalf("scroll did not advance the viewport from %v", before)
	}
	st.Select(buf.Len(), buf.Len())
	tt.Frame()
	if _, last := st.VisibleLines(); last != buf.LineCount()-1 {
		t.Fatalf("last visible line %d, want %d", last, buf.LineCount()-1)
	}
	tt.Type("。")
	if buf.Len() != len(text)+len("。") || buf.Line(buf.LineCount()-1) != "这是结尾。" {
		t.Fatal("could not edit the end of the document")
	}
	tt.Key(0, ui.KeyBackspace)
	if buf.String() != text {
		t.Fatal("typing and backspacing at EOF changed the source")
	}
}
