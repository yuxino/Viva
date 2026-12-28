package main

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

// Marshal asynchronous saves onto the tester's UI loop, just as
// Window.Update does in the application. The tester drains Post on Frame.
func recoveryTester(a *session) *ui.Tester {
	return ui.NewTester(func() {
		if a.postToView == nil {
			a.postToView = ui.Current().Post
		}
		a.view()
	}, 1280, 800)
}

func TestInputRecovery(t *testing.T) {
	for _, route := range []string{
		"tester-empty", "clear-unmark", "unmark-click", "literal-click", "replace-empty",
		"clear-commit", "clear-explicit", "disk-match-close", "disk-match-roundtrip", "undo-save", "switch-undo",
		"switch-review", "discard-recovery", "normal-commit", "second-composition",
		"redo-review", "later-edit", "review-copy", "narrow", "typed-commit",
	} {
		t.Run(route, func(t *testing.T) { checkInputRecovery(t, route, nil) })
	}
}
func checkInputRecovery(t *testing.T, route string, cancel func(*ui.Tester)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		const phrase = "刚写的未存句"
		diskMatch := route == "disk-match-close" || route == "disk-match-roundtrip"
		disk := "\ufeff# 章\r\n\r\n**风**\n尾\r\n"
		if diskMatch {
			disk = strings.Replace(disk, "风", "", 1)
		}
		a, doc := editorFixture(t, disk)
		const other = "B\r\n"
		a.showDocument(replaceOnDisk(t, a, "B.md", other), 0)
		a.showDocument(doc, 0)
		tt := recoveryTester(a)
		t.Cleanup(tt.Close)
		tab := a.current()
		st := tab.st
		file := filepath.Join(a.root, doc.Path)
		tick := func() { synctest.Wait(); tt.Frame() }
		click := func(name string) {
			t.Helper()
			if err := tt.Click(name); err != nil {
				t.Fatal(err)
			}
			tick()
		}
		key := func(mod ui.Modifiers, k ui.Key) { t.Helper(); tt.Key(mod, k); tick() }
		start := len("# 章\n\n**")
		end := start + len("风")
		if diskMatch {
			end = start
		}
		st.Select(end, start)
		tt.Type(phrase)
		st.Buffer.EndGroup()
		st.Select(start+len(phrase), start)
		tick()
		before, sel := st.Buffer.String(), st.Selection()
		if !st.Buffer.Modified() || st.SelectedText() != phrase {
			t.Fatal("fixture")
		}
		c := tt.TextInputState().Client
		mark := func() { c.SetMarkedText(nil, "yu", ui.TextInputRange{Start: 2, End: 2}); tick() }
		if route == "tester-empty" {
			tt.Compose("yu", 2)
			tt.Compose("", 0)
		} else {
			mark()
			switch route {
			case "unmark-click":
				c.UnmarkText()
			case "literal-click":
				c.ReplaceText(nil, "yu")
			case "replace-empty":
				c.ReplaceText(nil, "")
			case "typed-commit":
				tt.Type("雨")
			case "normal-commit":
				c.ReplaceText(nil, "雨")
			default:
				c.SetMarkedText(nil, "", ui.TextInputRange{})
				tick()
				switch route {
				case "clear-cancel":
					cancel(tt)
				case "clear-commit":
					c.ReplaceText(nil, "雨")
				case "clear-explicit":
					r := c.Selection().Range
					c.ReplaceText(&r, "雨")
				case "second-composition":
					mark()
					c.ReplaceText(nil, "鱼")
				default:
					c.UnmarkText()
				}
			}
		}
		tick()
		requireBytes(t, file, disk)
		if st.Composing() {
			t.Fatal("fixture still composing")
		}
		if strings.HasPrefix(route, "switch-") {
			click("B.md")
			if a.current() == tab {
				t.Fatal("switch")
			}
			click("• Draft.md")
			if a.current() != tab || !st.Focused() {
				t.Fatal("return")
			}
		}
		if route == "undo-save" || route == "switch-undo" || route == "redo-review" {
			key(ui.Cmd, ui.KeyZ)
			if st.Buffer.String() != before || st.Selection() != sel {
				t.Fatal("undo did not restore prior selection")
			}
			if route == "redo-review" {
				key(ui.Cmd|ui.Shift, ui.KeyZ)
			}
		}
		if route == "later-edit" {
			st.Select(st.Buffer.Len(), st.Buffer.Len())
			tt.Type("后来又写了几句")
			tick()
		}
		if route == "narrow" {
			tt.Resize(900, 600)
			tick()
		}
		if route == "disk-match-roundtrip" {
			key(ui.Cmd, ui.KeyZ)
			if st.Buffer.String() != before || st.Selection() != sel {
				t.Fatal("undo composition")
			}
			key(ui.Cmd, ui.KeyZ)
			if st.Buffer.String() != doc.Text || st.Buffer.Modified() {
				t.Fatal("undo initial text")
			}
			key(ui.Cmd|ui.Shift, ui.KeyZ)
			if st.Buffer.String() != before || !st.Buffer.CanRedo() {
				t.Fatal("redo initial text")
			}
			key(ui.Cmd|ui.Shift, ui.KeyZ)
		}
		beforeSave := st.Buffer.String()
		if diskMatch {
			if st.Buffer.Modified() || st.Buffer.String() != doc.Text {
				t.Fatal("fixture not clean")
			}
			t.Logf("disk match, dirty=%t canUndo=%t", tab.dirty(), st.Buffer.CanUndo())
			click("Close Draft.md")
			if a.byPath(doc.Path) == nil {
				d, err := a.lib.Read(doc.Path)
				if err != nil {
					t.Fatal(err)
				}
				a.showDocument(d, 0)
				tick()
				key(ui.Cmd, ui.KeyZ)
				h, err := a.lib.History(doc.Path)
				if err != nil {
					t.Fatal(err)
				}
				t.Fatalf("silent close: reopened=%q undo=%t history=%d", a.current().st.Buffer.String(), a.current().st.Buffer.CanUndo(), len(h))
			}
		} else if route == "review-copy" {
			key(ui.Cmd|ui.Shift, ui.KeyS)
			if a.naming.Peek() != nil {
				t.Fatal("unreviewed copy dialog")
			}
		} else if route == "unmark-click" || route == "literal-click" {
			click("Save")
		} else {
			key(ui.Cmd, ui.KeyS)
		}
		expected := phrase
		switch route {
		case "normal-commit", "typed-commit":
			expected = "雨"
		case "literal-click":
			expected = "yu"
		case "replace-empty":
			expected = ""
		case "undo-save", "switch-undo":
		default:
			requireBytes(t, file, disk)
			h, err := a.lib.History(doc.Path)
			if err != nil || len(h) != 0 {
				t.Fatalf("unexpected history %v %v", h, err)
			}
			r := a.comparison.Peek()
			if r == nil || r.other.Text != before || st.Buffer.String() != beforeSave {
				t.Fatal("review missing or draft changed")
			}
			if route == "narrow" {
				for _, action := range []string{"Keep current draft", "Back", "Restore as draft"} {
					r, ok := tt.Find(action)
					if !ok || r.X < 0 || r.X+r.W > 900 || r.Y < 0 || r.Y+r.H > 600 {
						t.Errorf("clipped %s: %v", action, r)
					}
				}
			}
			if route == "switch-review" {
				click("Back")
				if a.comparison.Peek() != nil || !st.Focused() {
					t.Fatal("back")
				}
				key(ui.Cmd, ui.KeyS)
			}
			if route == "discard-recovery" || route == "clear-commit" || route == "clear-explicit" {
				click("Keep current draft")
				expected = ""
				if route != "discard-recovery" {
					expected = "雨"
				}
				if st.Buffer.String() != beforeSave {
					t.Fatal("current changed")
				}
			} else {
				click("Restore as draft")
				if st.Buffer.String() != before || st.Selection() != sel || st.SelectedText() != phrase {
					t.Fatalf("selection not restored %q %v", st.Buffer.String(), st.Selection())
				}
			}
			if route == "later-edit" {
				key(ui.Cmd, ui.KeyZ)
				if st.Buffer.String() != beforeSave {
					t.Fatalf("undo restore lost later edits %q", st.Buffer.String())
				}
				key(ui.Cmd|ui.Shift, ui.KeyZ)
				if st.Buffer.String() != before {
					t.Fatal("redo restore")
				}
			}
			if a.comparison.Peek() != nil || !st.Focused() {
				t.Fatal("review not closed")
			}
			requireBytes(t, file, disk)
			key(ui.Cmd, ui.KeyS)
		}
		want := "\ufeff# 章\r\n\r\n**" + expected + "**\n尾\r\n"
		requireBytes(t, file, want)
		requireBytes(t, filepath.Join(a.root, "B.md"), other)
		if tab.dirty() {
			t.Fatal("still dirty")
		}
		h, err := a.lib.History(doc.Path)
		if err != nil || len(h) != 2 {
			t.Fatalf("history %v %v", h, err)
		}
		for i, raw := range []string{want, disk} {
			d, e := a.lib.Restore(tab.doc, h[i].ID)
			if e != nil || d.EncodedText(d.Text) != raw {
				t.Fatal("wrong history")
			}
		}
		if route == "normal-commit" || route == "replace-empty" {
			key(ui.Cmd, ui.KeyZ)
			if st.Buffer.String() != before || st.Selection() != sel {
				t.Fatal("normal undo")
			}
			key(ui.Cmd|ui.Shift, ui.KeyZ)
			if tab.dirty() {
				t.Fatal("normal redo")
			}
		}
		click("Close Draft.md")
		if a.byPath(doc.Path) != nil {
			t.Fatal("close after save")
		}
		d, err := a.lib.Read(doc.Path)
		if err != nil {
			t.Fatal(err)
		}
		a.showDocument(d, 0)
		tick()
		if a.current().st.Buffer.String() != d.Text || a.current().dirty() {
			t.Fatal("reopen")
		}
		requireBytes(t, file, want)
	})
}
