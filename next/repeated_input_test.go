package main

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

// A checkpoint restored by Undo must survive Redo, but must not hide
// a new unsaved selection when typing branches off the restored text.
func TestRepeatedInputRecovery(t *testing.T) {
	for _, route := range []string{"close", "save", "commit", "redo", "second-redo", "composed-insertion", "second-unmark", "insert-close", "insert-commit", "insert-redo", "insert-replace", "manual-close", "manual-roundtrip", "manual-compose",
		"unmark-type", "unmark-insert", "unmark-backspace", "unmark-compose", "unmark-unchanged", "mark-clear", "mark-update-clear",
	} {
		t.Run(route, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const disk = "\ufeff# 章\r\n\r\n**风**\n尾\r\n"
				a, doc := editorFixture(t, disk)
				a.showDocument(doc, 0)
				tt := recoveryTester(a)
				t.Cleanup(tt.Close)
				tab := a.current()
				st := tab.st
				file := filepath.Join(a.root, tab.doc.Path)
				tick := func() { synctest.Wait(); tt.Frame() }
				click := func(label string) {
					t.Helper()
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
					tick()
				}
				undo := func() { tt.Key(ui.Cmd, ui.KeyZ); tick() }
				redo := func() { tt.Key(ui.Cmd|ui.Shift, ui.KeyZ); tick() }
				save := func() { tt.Key(ui.Cmd, ui.KeyS); tick() }
				client := tt.TextInputState().Client
				mark := func() {
					client.SetMarkedText(nil, "yu", ui.TextInputRange{Start: 2, End: 2})
					tick()
					if !st.Composing() {
						t.Fatal("missing mark")
					}
				}
				cancel := func() { client.SetMarkedText(nil, "", ui.TextInputRange{}); tick(); client.UnmarkText(); tick() }
				end := len("# 章\n\n**风")
				st.Select(end, end-len("风"))
				tick()
				first := st.Selection()
				unmark := strings.HasPrefix(route, "unmark-")
				if route != "unmark-unchanged" {
					mark()
				}
				if unmark || route == "mark-clear" || route == "mark-update-clear" {
					client.SetMarkedText(nil, "风", ui.TextInputRange{Start: 1, End: 1})
					tick()
					if !st.Composing() || st.Buffer.String() != doc.Text {
						t.Fatal("original text still marked")
					}
					if route == "mark-update-clear" {
						mark()
					}
				}
				if unmark {
					client.UnmarkText()
					if st.Composing() || st.Buffer.String() != doc.Text || st.Buffer.Modified() || !tab.draft().SameFormat(doc) {
						t.Fatal("unmark changed draft")
					}
				} else {
					cancel()
				}
				if route == "mark-clear" || route == "mark-update-clear" {
					save()
					requireBytes(t, file, disk)
					r := a.comparison.Peek()
					if r == nil || r.other.Text != doc.Text {
						t.Fatal("temporary match lost protection")
					}
					click("Restore as draft")
					if st.Selection() != first || st.SelectedText() != "风" || st.Buffer.Modified() {
						t.Fatal("temporary match restore")
					}
					requireBytes(t, file, disk)
					return
				}
				manual := strings.HasPrefix(route, "manual-")
				if manual {
					if route == "manual-compose" {
						mark()
						client.ReplaceText(nil, "风")
					} else {
						tt.Type("风")
					}
					tick()
					st.Buffer.EndGroup()
					if st.Buffer.String() != doc.Text || st.Buffer.Modified() || st.Buffer.CanRedo() || !tab.draft().SameFormat(doc) {
						t.Fatal("manual restoration")
					}
					if route == "manual-roundtrip" {
						undo()
						undo()
						if st.Selection() != first || st.SelectedText() != "风" || !st.Buffer.CanRedo() {
							t.Fatal("original selection")
						}
						redo()
						save()
						requireBytes(t, file, disk)
						r := a.comparison.Peek()
						if r == nil || r.other.Text != doc.Text {
							t.Fatal("original redo lost protection")
						}
						click("Back")
						if !st.Focused() || a.comparison.Peek() != nil {
							t.Fatal("return to editor")
						}
						client = tt.TextInputState().Client
						redo()
						if st.Buffer.String() != doc.Text || st.Buffer.Modified() || st.Buffer.CanRedo() {
							t.Fatal("redo restoration")
						}
					}
				} else if !unmark {
					undo()
					if st.Selection() != first || st.SelectedText() != "风" || st.Buffer.Modified() || !st.Buffer.CanRedo() {
						t.Fatal("first undo")
					}
				}
				if route == "redo" {
					redo()
					save()
					requireBytes(t, file, disk)
					r := a.comparison.Peek()
					if r == nil || r.other.Text != tab.doc.Text {
						t.Fatal("first redo lost protection")
					}
					click("Restore as draft")
					if st.SelectedText() != "风" || st.Selection() != first || st.Buffer.Modified() {
						t.Fatal("first restore")
					}
					requireBytes(t, file, disk)
					return
				}
				const added = "新句"
				st.Select(end, end)
				tick()
				if route == "composed-insertion" || route == "unmark-compose" {
					mark()
					client.ReplaceText(nil, added)
				} else if route == "unmark-backspace" {
					tt.Key(0, ui.KeyBackspace)
					tick()
					if st.Composing() || st.Buffer.String() != strings.Replace(doc.Text, "风", "", 1) {
						t.Fatal("backspace did not remove original text")
					}
					st.Insert("风" + added)
				} else if route == "insert-replace" {
					st.Select(end, end-len("风"))
					st.Insert("风" + added)
				} else if strings.HasPrefix(route, "insert-") || route == "unmark-insert" || route == "unmark-unchanged" {
					st.Insert(added)
				} else {
					tt.Type(added)
				}
				tick()
				st.Buffer.EndGroup()
				st.Select(end+len(added), end)
				tick()
				before, second := st.Buffer.String(), st.Selection()
				if st.SelectedText() != added || !st.Buffer.Modified() {
					t.Fatal("second draft")
				}
				mark()
				want := added
				switch route {
				case "commit", "insert-commit":
					client.ReplaceText(nil, "雨")
					tick()
					want = "雨"
				case "second-unmark":
					client.UnmarkText()
					tick()
				default:
					cancel()
				}
				if route == "second-redo" || route == "insert-redo" {
					undo()
					if st.Buffer.String() != before || st.Selection() != second {
						t.Fatal("second undo")
					}
					redo()
				}
				requireBytes(t, file, disk)
				if manual || unmark || route == "close" || route == "composed-insertion" || route == "insert-close" {
					if st.Buffer.Modified() || st.Buffer.String() != tab.doc.Text {
						t.Fatal("expected disk match")
					}
					t.Logf("disk match before close dirty=%t undo=%t", tab.dirty(), st.Buffer.CanUndo())
					click("Close Draft.md")
					if a.byPath(tab.doc.Path) == nil {
						d, err := a.lib.Read(tab.doc.Path)
						if err != nil {
							t.Fatal(err)
						}
						a.showDocument(d, 0)
						tick()
						undo()
						h, err := a.lib.History(d.Path)
						if err != nil {
							t.Fatal(err)
						}
						t.Fatalf("silent close: after reopen %q undo=%t history=%d", a.current().st.Buffer.String(), a.current().st.Buffer.CanUndo(), len(h))
					}
				} else {
					save()
				}
				if route != "commit" && route != "insert-commit" {
					requireBytes(t, file, disk)
					h, err := a.lib.History(tab.doc.Path)
					if err != nil || len(h) != 0 {
						t.Fatalf("before review history=%v err=%v", h, err)
					}
					r := a.comparison.Peek()
					if r == nil {
						t.Fatal("second review missing")
					}
					if r.other.Text != before {
						t.Fatalf("wrong checkpoint %q want %q", r.other.Text, before)
					}
					click("Restore as draft")
					if st.Buffer.String() != before || st.Selection() != second || st.SelectedText() != added || !st.Focused() {
						t.Fatalf("second restore=%q selection=%v", st.Buffer.String(), st.Selection())
					}
					requireBytes(t, file, disk)
					save()
				}
				saved := strings.Replace(disk, "风", "风"+want, 1)
				requireBytes(t, file, saved)
				if tab.dirty() || a.comparison.Peek() != nil {
					t.Fatal("save did not finish")
				}
				h, err := a.lib.History(tab.doc.Path)
				if err != nil || len(h) != 2 {
					t.Fatalf("history=%v err=%v", h, err)
				}
				for i, raw := range []string{saved, disk} {
					d, err := a.lib.Restore(tab.doc, h[i].ID)
					if err != nil || d.EncodedText(d.Text) != raw {
						t.Fatal("history mismatch")
					}
				}
				if route == "commit" || route == "insert-commit" {
					undo()
					if st.Buffer.String() != before || st.Selection() != second {
						t.Fatal("undo commit")
					}
					redo()
					if tab.dirty() {
						t.Fatal("redo commit")
					}
				}
				click("Close Draft.md")
				if a.byPath(tab.doc.Path) != nil {
					t.Fatal("close after save")
				}
				d, err := a.lib.Read(tab.doc.Path)
				if err != nil {
					t.Fatal(err)
				}
				a.showDocument(d, 0)
				tick()
				if a.current().st.Buffer.String() != d.Text || d.EncodedText(d.Text) != saved {
					t.Fatal("reopen mismatch")
				}
			})
		})
	}
}
