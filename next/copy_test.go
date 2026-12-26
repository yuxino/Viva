package main

import (
	"path/filepath"
	"testing"
	"testing/synctest"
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
		if a.naming.Peek() != n || a.busy || tab.saving {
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
