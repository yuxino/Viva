package main

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

func TestJumpCannotInterruptComposition(t *testing.T) {
	for _, route := range []string{"outline", "open tab", "late search result"} {
		t.Run(route, func(t *testing.T) {
			a, doc := editorFixture(t, "第一段\n\n# 标题")
			other := replaceOnDisk(t, a, "B.md", "第二篇\n\n# 乙")
			if route == "open tab" {
				a.showDocument(other, 0)
			}
			a.showDocument(doc, 0)
			tt := ui.NewTester(a.view, 1280, 800)
			t.Cleanup(tt.Close)
			tab := a.current()
			st := tab.st
			tt.Compose("ni", 2)
			at := st.Selection()
			switch route {
			case "outline":
				a.chooseRow(item{Path: doc.Path, Line: 3})
			case "open tab":
				a.chooseRow(item{Path: other.Path, Line: 3})
			case "late search result":
				// The read began before typing. Its callback runs during composition.
				a.deferred = []string{other.Path}
				a.showDocument(other, 3)
				if a.byPath(other.Path) != nil || len(a.deferred) != 1 || a.deferred[0] != other.Path {
					t.Error("a rejected navigation must leave the tab list and deferred file intact")
				}
			}
			tt.Frame()
			if a.current() != tab || !st.Composing() || !st.Focused() || st.Selection() != at {
				t.Errorf("navigation interrupted composition at %+v, now %+v", at, st.Selection())
			}
			tt.Type("你")
			if got := st.Buffer.String(); got != "你"+doc.Text {
				t.Fatalf("commit left preedit text or moved to a different line: %q", got)
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			if got := st.Buffer.String(); got != doc.Text {
				t.Fatalf("undo left %q", got)
			}
			a.chooseRow(item{Path: doc.Path, Line: 3})
			tt.Frame()
			if st.Cursor() != len("第一段\n\n") {
				t.Fatal("outline should navigate after the composition ends")
			}
		})
	}
}

func TestSaveEndsTypingGroup(t *testing.T) {
	// The virtual clock keeps both insertions inside the editor's typing timeout.
	for _, route := range []string{"save", "matching external edit"} {
		t.Run(route, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, tt := openEditor(t, "")
				buf := a.current().st.Buffer
				tt.Type("甲")
				if route == "save" {
					a.save(a.current(), nil)
					synctest.Wait()
				} else {
					a.reconcile(a.current(), replaceOnDisk(t, a, "Draft.md", "甲"))
				}
				file := filepath.Join(a.root, "Draft.md")
				requireBytes(t, file, "甲")
				tt.Type("乙")
				tt.Key(ui.Cmd, ui.KeyZ)
				if got := buf.String(); got != "甲" || buf.Modified() {
					t.Fatalf("undo crossed the save point: %q, modified=%t", got, buf.Modified())
				}
				tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
				if got := buf.String(); got != "甲乙" || !buf.Modified() {
					t.Fatalf("redo got %q, modified=%t", got, buf.Modified())
				}
				requireBytes(t, file, "甲")
			})
		})
	}
}

func TestSidebarShortcutsPreserveEditorSelection(t *testing.T) {
	for _, tc := range []struct {
		key     ui.Key
		section string
	}{{ui.KeyL, "outline"}, {ui.KeyH, "history"}} {
		t.Run(tc.section, func(t *testing.T) {
			a, doc := editorFixture(t, "雨后，雨后\n# 章节\n雨后")
			a.showDocument(doc, 0)
			tab := a.current()
			st := tab.st
			// Mount the real editor and window shortcuts without running history
			// I/O on a tester that has no native event loop for posting results.
			a.selected.Set(nil)
			tt := ui.NewTester(func() {
				a.write(tab, true)
				a.commands()
			}, 1280, 800)
			t.Cleanup(tt.Close)
			tt.Key(ui.Shift, ui.KeyRight)
			tt.Key(ui.Shift, ui.KeyRight)
			before := st.Selection()
			tt.Key(ui.Cmd|ui.Shift, tc.key)
			tt.Frame()
			if a.section.Peek() != tc.section || len(st.Selections()) != 1 || st.Selection() != before || !st.Focused() {
				t.Errorf("section=%s selections=%+v focused=%t", a.section.Peek(), st.Selections(), st.Focused())
			}
			tt.Compose("qing", 4)
			tt.Type("晴")
			if got := st.Buffer.String(); got != "晴，雨后\n# 章节\n雨后" {
				t.Fatalf("typing must replace only the original selection, got %q", got)
			}
		})
	}
}
