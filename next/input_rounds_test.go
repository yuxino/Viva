package main

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

func TestInputRounds(t *testing.T) {
	for _, route := range []string{"older-match", "commit", "repeat", "keep"} {
		t.Run(route, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const disk = "\ufeff# 章\r\n\r\n**风**\n尾\r\n"
				a, doc := editorFixture(t, disk)
				a.showDocument(doc, 0)
				tt := recoveryTester(a)
				t.Cleanup(tt.Close)
				tab := a.current()
				st := tab.st
				file := filepath.Join(a.root, doc.Path)
				tick := func() { synctest.Wait(); tt.Frame() }
				click := func(label string) {
					t.Helper()
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
					tick()
				}
				save := func() { tt.Key(ui.Cmd, ui.KeyS); tick() }
				text := func(s string) string { return strings.Replace(doc.Text, "风", s, 1) }
				start := len("# 章\n\n**")
				round := func(word, commit string) {
					t.Helper()
					if word != "风" {
						st.Select(start, start)
						st.Insert(word)
						tick()
					}
					st.Buffer.EndGroup()
					st.Select(start+len(word), start)
					tick()
					if st.SelectedText() != word || st.Buffer.String() != text(word) {
						t.Fatal("selection before composition")
					}
					c := tt.TextInputState().Client
					c.SetMarkedText(nil, "yu", ui.TextInputRange{Start: 2, End: 2})
					tick()
					if !st.Composing() {
						t.Fatal("missing mark")
					}
					if commit != "" {
						c.ReplaceText(nil, commit)
					} else {
						c.SetMarkedText(nil, "", ui.TextInputRange{})
						c.UnmarkText()
					}
					tick()
					if st.Composing() || st.Buffer.String() != text(commit) {
						t.Fatal("round result")
					}
				}
				review := func(word string) {
					t.Helper()
					r := a.comparison.Peek()
					if r == nil || r.other.Text != text(word) || r.input == nil || r.input.format.Text != "" {
						t.Fatalf("review %q missing", word)
					}
					requireBytes(t, file, disk)
					h, err := a.lib.History(doc.Path)
					if err != nil || len(h) != 0 {
						t.Fatal("review wrote history")
					}
				}
				round("风", "")
				round("甲", "")
				want := "甲"
				switch route {
				case "commit":
					round("乙", "丙")
					save()
					review("甲")
				case "repeat":
					for i := 0; i < 8; i++ {
						round("甲", "")
					}
					if tab.input == nil || tab.input.earlier == nil || tab.input.earlier.earlier != nil {
						t.Fatal("repeated drafts should retain only two distinct snapshots")
					}
				default:
					round("乙", "")
				}
				if route != "commit" {
					st.Insert("风")
					tick()
					if st.Buffer.Modified() || st.Buffer.String() != doc.Text {
						t.Fatal("not back at disk")
					}
					click("Close Draft.md")
					if a.byPath(doc.Path) == nil {
						t.Fatal("silent close")
					}
					if route != "repeat" {
						review("乙")
						click("Back")
						save()
						review("乙")
						if route == "keep" {
							click("Keep current draft")
						} else {
							click("Restore as draft")
							if st.SelectedText() != "乙" || st.Buffer.String() != text("乙") {
								t.Fatal("newest draft")
							}
						}
						save()
					}
					review("甲")
				}
				click("Restore as draft")
				if st.SelectedText() != want || st.Selection().Anchor != start+len(want) || st.Selection().Head != start || !st.Focused() {
					t.Fatal("older selection")
				}
				if route == "commit" {
					save()
					review("风")
					click("Keep current draft")
				}
				save()
				if tab.dirty() || a.comparison.Peek() != nil {
					t.Fatal("unresolved duplicate")
				}
				expected := strings.Replace(disk, "风", want, 1)
				requireBytes(t, file, expected)
				h, err := a.lib.History(doc.Path)
				if err != nil || len(h) != 2 {
					t.Fatalf("history %v %v", h, err)
				}
				for i, raw := range []string{expected, disk} {
					d, err := a.lib.Restore(tab.doc, h[i].ID)
					if err != nil || d.EncodedText(d.Text) != raw {
						t.Fatal("history content")
					}
				}
				click("Close Draft.md")
				if a.byPath(doc.Path) != nil {
					t.Fatal("saved document still open")
				}
			})
		})
	}
}
