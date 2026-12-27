package main

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

func TestUndoAfterSingleLineSave(t *testing.T) {
	for _, tc := range []struct{ name, raw, one string }{
		{"CRLF", "甲\r\n乙", "甲乙"},
		{"BOM+CRLF", "\ufeff甲\r\n乙\r\n", "\ufeff甲乙"},
		{"CR", "甲\r乙", "甲乙"},
		{"mixed", "甲\r\n乙\n末", "甲乙"},
		{"LF", "甲\n乙", "甲乙"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, tt := openEditor(t, tc.raw)
				tab := a.current()
				file := filepath.Join(a.root, tab.doc.Path)
				original := tab.st.Buffer.String()
				tab.st.Buffer.Set("甲乙")
				a.save(tab, nil)
				synctest.Wait()
				requireBytes(t, file, tc.one)
				tt.Key(ui.Cmd, ui.KeyZ)
				if tab.st.Buffer.String() != original || !tab.modified() {
					t.Fatal("undo did not restore the original text")
				}
				a.save(tab, nil)
				synctest.Wait()
				requireBytes(t, file, tc.raw)
			})
		})
	}
}

func TestSaveUserFEFFTwice(t *testing.T) {
	for _, tc := range []struct{ name, raw, prefix, eol string }{
		{"plain", "正文\r\n", "", "\r\n"},
		{"existing BOM", "\ufeff正文\r\n", "\ufeff", "\r\n"},
		{"LF", "正文\n", "", "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, d := editorFixture(t, tc.raw)
				a.showDocument(d, 0)
				tab := a.current()
				file := filepath.Join(a.root, d.Path)
				for _, text := range []string{"\ufeff正文", "\ufeff正文二", "\ufeff\ufeff正文三", "正文四"} {
					tab.st.Buffer.Set(text + "\n")
					a.save(tab, nil)
					synctest.Wait()
					requireBytes(t, file, tc.prefix+text+tc.eol)
					if tab.doc.Text != tab.st.Buffer.String() || tab.modified() {
						t.Error("saved document and buffer disagree")
					}
				}
			})
		})
	}
}

func TestMixedBreakUndoAcrossSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const original = "\ufeff甲\r\n乙\n丙\r"
		a, tt := openEditor(t, original)
		tab := a.current()
		file := filepath.Join(a.root, tab.doc.Path)
		tt.Key(0, ui.KeyRight)
		tt.Key(0, ui.KeyDelete)
		a.save(tab, nil)
		synctest.Wait()
		requireBytes(t, file, "\ufeff甲乙\n丙\r")
		tt.Key(ui.Cmd, ui.KeyZ)
		a.save(tab, nil)
		synctest.Wait()
		requireBytes(t, file, original)
		tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
		a.save(tab, nil)
		synctest.Wait()
		requireBytes(t, file, "\ufeff甲乙\n丙\r")
	})
}

func TestHeadingAfterRemovingPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, tt := openEditor(t, "x\ufeff# Note")
		tab := a.current()
		file := filepath.Join(a.root, tab.doc.Path)
		tt.Key(0, ui.KeyDelete)
		a.save(tab, nil)
		synctest.Wait()
		requireBytes(t, file, "\ufeff# Note")
		tt.Key(0, ui.KeyEnd)
		tt.Type("!")
		a.save(tab, nil)
		synctest.Wait()
		requireBytes(t, file, "\ufeff# Note!")
		reopened, err := a.lib.Read(tab.doc.Path)
		if err != nil || reopened.Text != "# Note!" || tab.doc.Text != tab.st.Buffer.String() {
			t.Fatal("the editor must retain the typed character without adding a second BOM on disk")
		}
	})
}

func TestSingleLineCopyOfMixedFileOpensSavedContents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const original = "\ufeff甲\r\n乙\n末"
		a, d := editorFixture(t, original)
		a.showDocument(d, 0)
		tab := a.current()
		tab.st.Buffer.Set("单行")
		a.copyAs(tab)
		n := a.naming.Peek()
		n.name.Set("copy.md")
		a.named(n)
		synctest.Wait()
		requireBytes(t, filepath.Join(a.root, d.Path), original)
		requireBytes(t, filepath.Join(a.root, "copy.md"), "\ufeff单行")
		if got := a.current().st.Buffer.String(); got != "单行" {
			t.Fatalf("wrong reopened copy: %q", got)
		}
	})
}

func TestMixedFormatChangesKeepUndo(t *testing.T) {
	const mixed = "甲\r\n乙\n丙\r"
	const want = "\ufeff" + mixed
	for _, source := range []string{"bom", "disk", "history", "history-before-save", "dirty", "redo"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				initial := "甲\n乙\n丙\n"
				if source == "bom" {
					initial = mixed
				}
				a, tt := openEditor(t, initial)
				tab := a.current()
				path := filepath.Join(a.root, tab.doc.Path)
				prefix := ""
				switch source {
				case "history", "history-before-save":
					a.compare(tab, replaceOnDisk(t, a, "old.md", want), true)
					a.applyReview(a.comparison.Peek())
					if source == "history" {
						a.save(tab, nil)
						synctest.Wait()
					}
				default:
					if source == "dirty" || source == "redo" {
						tt.Type("草")
						if source == "redo" {
							tt.Key(ui.Cmd, ui.KeyZ)
						}
						prefix = "草"
					}
					a.reconcile(tab, replaceOnDisk(t, a, tab.doc.Path, want))
					if source == "redo" {
						tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
					}
				}
				if tab.st.Buffer.String() != prefix+"甲\n乙\n丙\n" {
					t.Fatal("lost text or redo when adopting format")
				}
				tt.Key(0, ui.KeyRight)
				tt.Key(0, ui.KeyDelete)
				a.save(tab, nil)
				synctest.Wait()
				requireBytes(t, path, "\ufeff"+prefix+"甲乙\n丙\r")
				// A save after changing the tail must not reassign the
				// first line's break from the pre-join template.
				tt.Key(0, ui.KeyEnd)
				tt.Type("!")
				a.save(tab, nil)
				synctest.Wait()
				requireBytes(t, path, "\ufeff"+prefix+"甲乙!\n丙\r")
				tt.Key(ui.Cmd, ui.KeyZ)
				tt.Key(ui.Cmd, ui.KeyZ)
				a.save(tab, nil)
				synctest.Wait()
				requireBytes(t, path, "\ufeff"+prefix+mixed)
				if prefix != "" {
					tt.Key(ui.Cmd, ui.KeyZ)
					a.save(tab, nil)
					synctest.Wait()
					requireBytes(t, path, want)
				}
			})
		})
	}
}
