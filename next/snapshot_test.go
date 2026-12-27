package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
)

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	const current = "今\r\n同\n同"
	const old = "旧\r\n同\n同"
	for _, kind := range []string{"insert", "delete", "same", "external", "before-reload", "different", "revert", "copy"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, want, prior := current, old, "序\r\n今\r\n同\n同"
				switch kind {
				case "external":
					start = "今\n同\n同"
				case "before-reload":
					start = old
				case "same":
					want = current
				case "delete":
					prior = "今同\n同"
				case "different", "revert":
					want = "\ufeff旧\n同\r同"
				}
				a, tt := openEditor(t, start)
				tab := a.current()
				b := tab.st.Buffer
				path := filepath.Join(a.root, tab.doc.Path)
				version := replaceOnDisk(t, a, "history.md", want)
				if kind == "before-reload" {
					a.reconcile(tab, replaceOnDisk(t, a, tab.doc.Path, current))
					tt.Frame()
				}
				if kind == "delete" {
					tt.Key(0, ui.KeyRight)
					tt.Key(0, ui.KeyDelete)
				} else {
					tt.Type("序")
					tt.Key(0, ui.KeyEnter)
				}
				if kind == "external" {
					a.reconcile(tab, replaceOnDisk(t, a, tab.doc.Path, current))
				}
				if got := tab.draft().EncodedText(b.String()); got != prior {
					t.Fatalf("draft before restore: %q", got)
				}
				if kind == "before-reload" {
					tt.Frame()
					if err := tt.Click("Before reload"); err != nil {
						t.Fatal(err)
					}
				} else {
					a.compare(tab, version, true)
				}
				tt.Frame()
				r := a.comparison.Peek()
				if r == nil || !r.historic || r.other.EncodedText(r.other.Text) != want {
					t.Fatal("wrong preview")
				}
				if err := tt.Click("Restore as draft"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				requireBytes(t, path, current)
				if got := tab.draft().EncodedText(b.String()); got != want {
					t.Fatalf("draft %q want %q", got, want)
				}
				if kind == "revert" {
					if err := tt.Click("Revert file format"); err != nil {
						t.Fatal(err)
					}
					saveExact(t, a, old)
					return
				}
				if kind == "copy" {
					a.copyAs(tab)
					n := a.naming.Peek()
					n.name.Set("copy.md")
					a.named(n)
					synctest.Wait()
					requireBytes(t, filepath.Join(a.root, "copy.md"), want)
					requireBytes(t, path, current)
					return
				}
				saveExact(t, a, want)
				if !b.Undo() {
					t.Fatal("lost previous draft")
				}
				if kind == "different" {
					if b.String() != "序\n今\n同\n同" {
						t.Fatal("missing previous text")
					}
					a.save(tab, nil)
					synctest.Wait()
				} else {
					saveExact(t, a, prior)
				}
				if !b.Redo() {
					t.Fatal("lost snapshot redo")
				}
				saveExact(t, a, want)
			})
		})
	}
}

// The text is already identical, but deleting the first repeated line and
// inserting it at the end shifted the live separators to LF/LF.
func TestSnapshotSameTextDifferentLiveFormat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const raw = "同\r\n同\n同"
		a, d := editorFixture(t, raw)
		a.showDocument(d, 0)
		tab := a.current()
		b := tab.st.Buffer
		b.Edit(editor.Edit{End: len("同\n")})
		b.Edit(editor.Edit{Start: b.Len(), End: b.Len(), Text: "\n同"})
		if b.String() != d.Text || tab.draft().SameFormat(d) {
			t.Fatal("need same text and changed live separators")
		}
		a.compare(tab, d, true)
		a.applyReview(a.comparison.Peek())
		saveExact(t, a, raw)
		b.Edit(editor.Edit{Start: b.Len(), End: b.Len(), Text: "!"})
		saveExact(t, a, raw+"!")
	})
}

func TestSnapshotHistoryFormats(t *testing.T) {
	for _, raw := range []string{"旧\r\n同\n同", "\ufeff旧\r\n同\n同", "旧\n同\r同", "\ufeff旧\r\n同\r\n同", "旧\n同\n同", "旧\r同\r同", "\ufeff", ""} {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, d := editorFixture(t, raw)
				current := replaceOnDisk(t, a, "current.md", "今\r\n同\n同")
				d.Text = current.Text
				d, err := a.lib.Save(d.WithFormat(current))
				if err != nil || d.HistoryWarning {
					t.Fatalf("seed: %v", err)
				}
				a.showDocument(d, 0)
				tab := a.current()
				b := tab.st.Buffer
				b.Edit(editor.Edit{Text: "序\n"})
				id := library.HistoryKey("content", raw)
				a.historical(id)
				synctest.Wait()
				r := a.comparison.Peek()
				if r == nil || r.other.EncodedText(r.other.Text) != raw {
					t.Fatal("preview disagrees with the stored bytes")
				}
				a.applyReview(r)
				requireBytes(t, filepath.Join(a.root, d.Path), "今\r\n同\n同")
				if err := a.rescue(); err != nil {
					t.Fatal(err)
				}
				requireBytes(t, onlyEntry(t, onlyEntry(t, a.recoveryRoot())), raw)
				saveExact(t, a, raw)
				if !b.Undo() || b.String() != "序\n今\n同\n同" {
					t.Fatal("prior edits are missing")
				}
				a.save(tab, nil)
				synctest.Wait()
				if !b.Redo() {
					t.Fatal("missing redo")
				}
				saveExact(t, a, raw)
				old, err := a.lib.Restore(tab.doc, id)
				if err != nil || old.EncodedText(old.Text) != raw {
					t.Fatalf("prior version changed: %v", err)
				}
			})
		})
	}
}
