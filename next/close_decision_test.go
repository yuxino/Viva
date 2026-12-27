package main

import (
	"path/filepath"
	"testing"
	"testing/synctest"
)

func TestCloseDecisionProtectsLaterText(t *testing.T) {
	for _, action := range []string{"discard", "save"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, d := editorFixture(t, "saved\r\n")
				a.showDocument(d, 0)
				tab := a.current()
				tab.st.Buffer.Set("draft\n")
				answer := a.closeDecision(tab, false)
				const newer = "draft\n刚刚输入的一行\n"
				tab.st.Buffer.Set(newer)
				if action == "save" {
					answer(1)
				} else {
					answer(2)
				}
				synctest.Wait()
				if !a.touch(tab) || !tab.modified() || tab.st.Buffer.String() != newer {
					t.Fatal("a late decision lost the new draft")
				}
				requireBytes(t, filepath.Join(a.root, d.Path), "saved\r\n")
				// A new decision on the current draft still takes effect.
				if action == "save" {
					a.closeDecision(tab, false)(1)
					synctest.Wait()
					requireBytes(t, filepath.Join(a.root, d.Path), "draft\r\n刚刚输入的一行\r\n")
				} else {
					a.closeDecision(tab, false)(2)
					requireBytes(t, filepath.Join(a.root, d.Path), "saved\r\n")
				}
				if a.touch(tab) {
					t.Fatal("a fresh decision should close the tab")
				}
			})
		})
	}
}

func TestCloseDecisionProtectsNewConflictsAndCopies(t *testing.T) {
	for _, change := range []string{"external edit", "pending copy", "format during quit"} {
		t.Run(change, func(t *testing.T) {
			a, d := editorFixture(t, "base\n")
			a.showDocument(d, 0)
			tab := a.current()
			tab.st.Buffer.Set("draft\n")
			a.quitting = change == "format during quit"
			answer := a.closeDecision(tab, a.quitting)
			switch change {
			case "external edit":
				a.reconcile(tab, replaceOnDisk(t, a, d.Path, "external\n"))
			case "pending copy":
				a.copyAs(tab)
			case "format during quit":
				old := replaceOnDisk(t, a, "Earlier.md", "\ufeffdraft\r\n")
				a.compare(tab, old, true)
				a.applyReview(a.comparison.Peek())
				if tab.formatDraft == nil {
					t.Fatal("expected a format-only change")
				}
			}
			answer(2)
			if a.quitting || !a.touch(tab) || !a.unsafe() || tab.st.Buffer.String() != "draft\n" {
				t.Fatal("discarded a draft after the document state changed")
			}
		})
	}
}
