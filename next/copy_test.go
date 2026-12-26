package main

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

func TestKeepBothCopiesReviewedDraft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, d := editorFixture(t, "\ufeffbase\r\nsecond\n")
		a.showDocument(d, 0)
		tab := a.current()
		tab.st.Buffer.Set("draft\nsecond\n")
		a.reconcile(tab, replaceOnDisk(t, a, d.Path, "conflict\n"))
		a.reviewDisk(tab)
		a.applyReview(a.comparison.Peek())
		n := a.naming.Peek()
		if n == nil {
			t.Fatal("Keep both did not open the name dialog")
		}
		// The first write makes the editor clean. The second reloads it
		// while the user is still choosing a destination for the draft.
		for _, raw := range []string{"draft\nsecond\n", "latest\n"} {
			replaceOnDisk(t, a, d.Path, raw)
			a.checkDisk(tab)
			synctest.Wait()
		}
		if tab.st.Buffer.String() != "latest\n" || a.naming.Peek() != n {
			t.Fatal("expected a reload with the dialog still open")
		}
		if a.mayQuit() || !a.blocked() || !a.unsafe() {
			t.Fatal("the last remaining draft could be lost on quit or workspace switch")
		}
		a.closeTab(tab)
		if !a.touch(tab) || a.naming.Peek() != n {
			t.Fatal("closing the source tab orphaned the draft")
		}
		if err := a.rescue(); err != nil {
			t.Fatal(err)
		}
		requireBytes(t, onlyEntry(t, onlyEntry(t, a.recoveryRoot())), "\ufeffdraft\r\nsecond\n")
		n.name.Set("reviewed.md")
		a.named(n)
		synctest.Wait()
		requireBytes(t, filepath.Join(a.root, "reviewed.md"), "\ufeffdraft\r\nsecond\n")
		requireBytes(t, filepath.Join(a.root, d.Path), "latest\n")
		if a.current().doc.Path != "reviewed.md" || a.unsafe() {
			t.Fatal("copy not opened cleanly")
		}
	})
}

func TestCopyNeedsExplicitDismissal(t *testing.T) {
	a, tt := openEditor(t, "first\n")
	tab := a.current()
	a.copyAs(tab)
	tt.Frame()
	n := a.naming.Peek()
	a.reconcile(tab, replaceOnDisk(t, a, tab.doc.Path, "second\n"))
	tt.Frame()
	if tab.dirty() || tab.st.Buffer.String() != "second\n" {
		t.Fatal("test requires a clean, reloaded source tab")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.ClickAt(ui.Point{X: 5, Y: 5})
	tt.Frame()
	if n == nil || a.naming.Peek() != n || !a.unsafe() {
		t.Fatal("implicit dismissal lost the pending copy")
	}
	if err := tt.Click("Discard copy"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.naming.Peek() != nil || a.unsafe() || !a.mayQuit() {
		t.Fatal("explicit discard left a stale quit guard")
	}
	requireBytes(t, filepath.Join(a.root, tab.doc.Path), "second\n")
}

func TestCopyKeepsNewerLocalEdits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, d := editorFixture(t, "base\n")
		a.showDocument(d, 0)
		tab := a.current()
		tab.st.Buffer.Set("first draft\n")
		a.reconcile(tab, replaceOnDisk(t, a, d.Path, "other editor\n"))
		a.copyAs(tab)
		n := a.naming.Peek()
		n.name.Set("copy.md")
		tab.st.Buffer.Set("newer draft\n")
		if err := a.rescue(); err != nil {
			t.Fatal(err)
		}
		dir := onlyEntry(t, a.recoveryRoot())
		requireBytes(t, filepath.Join(dir, "001-Draft.md"), "newer draft\n")
		requireBytes(t, filepath.Join(dir, "002-copy-Draft.md"), "first draft\n")
		a.named(n)
		synctest.Wait()
		requireBytes(t, filepath.Join(a.root, "copy.md"), "first draft\n")
		requireBytes(t, filepath.Join(a.root, d.Path), "other editor\n")
		if !a.touch(tab) || tab.pending == nil || tab.st.Buffer.String() != "newer draft\n" || !a.unsafe() {
			t.Fatal("copy cleared newer edits")
		}
	})
}

func TestSaveCopyRetriesSameSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const original = "\ufefforiginal\r\n"
		a, d := editorFixture(t, original)
		a.showDocument(d, 0)
		tab := a.current()
		a.copyAs(tab)
		n := a.naming.Peek()
		n.name.Set("exists.md")
		replaceOnDisk(t, a, "exists.md", "occupied")
		a.reconcile(tab, replaceOnDisk(t, a, d.Path, "external\n"))
		a.named(n)
		synctest.Wait()
		requireBytes(t, filepath.Join(a.root, "exists.md"), "occupied")
		if a.naming.Peek() != n || a.busy || tab.saving || a.mayQuit() {
			t.Fatal("collision abandoned the snapshot or left the tab busy")
		}
		n.name.Set("retry.md")
		a.named(n)
		synctest.Wait()
		requireBytes(t, filepath.Join(a.root, "retry.md"), original)
		requireBytes(t, filepath.Join(a.root, d.Path), "external\n")
		n.name.Set("stale.md")
		a.named(n)
		synctest.Wait()
		if a.byPath("stale.md") != nil {
			t.Fatal("already completed dialog accepted again")
		}
	})
}

func TestCopyRescueDeduplicatesUnchangedDraft(t *testing.T) {
	a, d := editorFixture(t, "original\n")
	a.showDocument(d, 0)
	tab := a.current()
	tab.st.Buffer.Set("unique\n")
	a.copyAs(tab)
	if err := a.rescue(); err != nil {
		t.Fatal(err)
	}
	requireBytes(t, onlyEntry(t, onlyEntry(t, a.recoveryRoot())), "unique\n")
	a.cancelName(a.naming.Peek())
	if !a.unsafe() || tab.st.Buffer.String() != "unique\n" {
		t.Fatal("discarding a copy must leave unsaved tab edits intact")
	}
}
