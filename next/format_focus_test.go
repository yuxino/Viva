package main

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

func TestRevertFormatEditing(t *testing.T) {
	for _, tc := range []struct{ action, mode string }{
		{"undo", "live"},
		{"type", "edit"},
		{"keyboard", "split"},
		{"composition", "live"},
		{"preview", "preview"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkRevertEditing(t, tc.action, tc.mode) })
		})
	}
}

func checkRevertEditing(t *testing.T, action, mode string) {
	const disk = "# 今\r\n\r\n**风**\n"
	const previous = "\ufeff# 旧\n\n**风**\r\n"
	const label = "Revert file format"
	a, tt := openEditor(t, disk)
	tab := a.current()
	st := tab.st
	file := filepath.Join(a.root, tab.doc.Path)
	history := replaceOnDisk(t, a, "history.md", previous)
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	tt.Type("序")
	a.compare(tab, history, true)
	tt.Frame()
	click("Restore as draft")
	if tab.formatDraft == nil || !st.Focused() {
		t.Fatal("expected an editable restored draft")
	}
	if mode != "live" {
		a.switchMode(mode)
		tt.Frame()
	}
	if mode != "preview" {
		start := len("# 旧\n\n**")
		st.Select(start+len("风"), start)
		tt.Frame()
		if st.SelectedText() != "风" {
			t.Fatal("wrong initial selection")
		}
	}
	sel := st.Selection()
	switch action {
	case "keyboard":
		if err := tt.Focus(label); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeySpace)
	case "composition":
		tt.Compose("yu", 2)
		click(label)
		if !st.Composing() || tab.formatDraft == nil || !st.Focused() {
			t.Fatal("format button interrupted composition or reverted prematurely")
		}
		tt.Type("雨")
		if st.Buffer.String() != "# 旧\n\n**雨**\n" || st.Composing() {
			t.Fatal("lost the composition or its selection")
		}
		click(label)
		tt.Key(ui.Cmd, ui.KeyZ)
	default:
		click(label)
	}
	requireBytes(t, file, disk)
	requireBytes(t, filepath.Join(a.root, "history.md"), previous)
	if tab.formatDraft != nil || st.Buffer.String() != history.Text {
		t.Fatal("expected restored text with the original file format")
	}
	active, disabled := tt.TextInputActive()
	if mode == "preview" {
		if active || a.mode.Peek() != "preview" {
			t.Fatal("unexpected text input in preview")
		}
		return
	}
	if !active || disabled || !st.Focused() || st.Selection() != sel {
		t.Errorf("after revert: focused=%t active=%t disabled=%t selection=%+v want=%+v", st.Focused(), active, disabled, st.Selection(), sel)
	}
	if action == "undo" {
		tt.Key(ui.Cmd, ui.KeyZ)
		if got := st.Buffer.String(); got != "序# 今\n\n**风**\n" {
			t.Fatalf("immediate undo got %q", got)
		}
		tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	} else {
		tt.Type("雨")
		if got := st.Buffer.String(); got != "# 旧\n\n**雨**\n" {
			t.Fatalf("immediate input got %q", got)
		}
		tt.Key(ui.Cmd, ui.KeyZ)
	}
	if st.Buffer.String() != history.Text {
		t.Fatal("lost the draft on undo/redo")
	}
	saveExact(t, a, "# 旧\r\n\r\n**风**\n")
	requireBytes(t, filepath.Join(a.root, "history.md"), previous)
}
