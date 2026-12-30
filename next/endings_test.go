package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
)

func saveExact(t *testing.T, a *session, raw string) {
	t.Helper()
	tab := a.current()
	a.save(tab, nil)
	synctest.Wait()
	if tab.dirty() {
		t.Fatal("expected clean saved tab")
	}
	requireBytes(t, filepath.Join(a.root, tab.doc.Path), raw)
}

func TestMappedStructuralEdits(t *testing.T) {
	// Repeated lines make a text diff ambiguous. Only the actual edit
	// positions identify which original separator survived.
	const lf = "a\na\na\na\n"
	const mixed = "a\r\na\na\ra\r\n"
	for _, c := range []struct {
		name  string
		edits []editor.Edit
		want  string
	}{
		{"insert-first", []editor.Edit{{Start: 0, End: 0, Text: "序\n"}}, "序\r\na\r\na\na\ra\r\n"},
		{"insert-middle", []editor.Edit{{Start: 4, End: 4, Text: "序\n"}}, "a\r\na\n序\ra\ra\r\n"},
		{"delete-first", []editor.Edit{{Start: 1, End: 2}}, "aa\na\ra\r\n"},
		{"delete-middle", []editor.Edit{{Start: 3, End: 4}}, "a\r\naa\ra\r\n"},
		{"delete-end", []editor.Edit{{Start: 7, End: 8}}, "a\r\na\na\ra"},
		{"equal-count", []editor.Edit{{Start: 1, End: 2}, {Start: 6, End: 6, Text: "序\n"}}, "aa\na\r序\r\na\r\n"},
		{"multiple", []editor.Edit{{Start: 1, End: 2}, {Start: 5, End: 6}}, "aa\naa\r\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, d := editorFixture(t, lf)
				a.showDocument(d, 0)
				tab := a.current()
				b := tab.st.Buffer
				b.Edit(c.edits...)
				a.reconcile(tab, replaceOnDisk(t, a, d.Path, mixed))
				saveExact(t, a, c.want)
				at := strings.IndexByte(b.String(), '\n')
				b.Edit(editor.Edit{Start: at, End: at + 1})
				first := strings.IndexAny(c.want, "\r\n")
				last := first + 1
				if strings.HasPrefix(c.want[first:], "\r\n") {
					last++
				}
				saveExact(t, a, c.want[:first]+c.want[last:])
				if !b.Undo() {
					t.Fatal("lost second step")
				}
				saveExact(t, a, c.want)
				if !b.Undo() {
					t.Fatal("lost first step")
				}
				saveExact(t, a, mixed)
				if !b.Redo() {
					t.Fatal("lost redo")
				}
				saveExact(t, a, c.want)
			})
		})
	}
}

func TestMappedHistoryAndConflict(t *testing.T) {
	const lf = "甲\n乙\n丙\n"
	const mixed = "\ufeff甲\r\n乙\n丙\r"
	const inserted = "\ufeff序\r\n甲\r\n乙\n丙\r"
	for _, kind := range []string{"draft", "disk", "both", "conflict"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, d := editorFixture(t, lf)
				a.showDocument(d, 0)
				tab := a.current()
				b := tab.st.Buffer
				if kind != "disk" {
					a.compare(tab, replaceOnDisk(t, a, "old.md", mixed), true)
					a.applyReview(a.comparison.Peek())
				}
				b.Edit(editor.Edit{Text: "序\n"})
				if kind == "both" || kind == "disk" {
					a.reconcile(tab, replaceOnDisk(t, a, d.Path, mixed))
				}
				if kind == "conflict" {
					a.reconcile(tab, replaceOnDisk(t, a, d.Path, "外部\r\n"))
					a.save(tab, nil)
					a.applyReview(a.comparison.Peek())
					n := a.naming.Peek()
					n.name.Set("copy.md")
					// Run the save completion on the UI loop, then drain the disk
					// check and rescan it starts before inspecting either tab.
					tt := recoveryTester(a)
					t.Cleanup(tt.Close)
					a.named(n)
					synctest.Wait()
					tt.Frame()
					synctest.Wait()
					tt.Frame()
					if current := a.current(); current == nil || current.doc.Path != "copy.md" || !slices.Contains(a.list, "copy.md") {
						t.Fatal("copy was not opened and indexed")
					}
					if tab.pending != nil || tab.st.Buffer.String() != "外部\n" {
						t.Fatal("source tab did not reload the external change")
					}
					requireBytes(t, filepath.Join(a.root, "copy.md"), inserted)
					requireBytes(t, filepath.Join(a.root, d.Path), "外部\r\n")
					return
				}
				saveExact(t, a, inserted)
				at := len("序\n甲")
				b.Edit(editor.Edit{Start: at, End: at + 1})
				saveExact(t, a, "\ufeff序\r\n甲乙\n丙\r")
				b.Undo()
				saveExact(t, a, inserted)
				b.Undo()
				saveExact(t, a, mixed)
			})
		})
	}
}

// The reference editor opened the mixed source before the edits. The live
// editor learns those separators later. It must emit the same bytes.
func TestMappedBreakPositions(t *testing.T) {
	const plain = "a\na\na\na\n"
	for _, x := range []string{"\n", "\r", "\r\n"} {
		for _, y := range []string{"\n", "\r", "\r\n"} {
			for _, z := range []string{"\n", "\r", "\r\n"} {
				raw := "a" + x + "a" + y + "a" + z + "a\n"
				var base library.Document
				base.Text = plain
				base = base.WithLineEndings(raw)
				if !base.MixedEndings() {
					continue
				}
				for insert := 0; insert <= 4; insert++ {
					for remove := 0; remove < 5; remove++ {
						local, ref := editor.NewBuffer(plain), editor.NewBuffer(raw)
						var h breakHistory
						local.OnEdit(h.record)
						check := func(stage string) {
							t.Helper()
							var w strings.Builder
							_, _ = ref.Snapshot().WriteTo(&w)
							d := mappedEndings(base, base, h.edits)
							if got := d.EncodedText(local.String()); got != w.String() {
								t.Fatalf("%s insert %d remove %d raw %q got %q want %q", stage, insert, remove, raw, got, w.String())
							}
						}
						for _, b := range []*editor.Buffer{local, ref} {
							i := b.Snapshot().LineStart(insert)
							b.Edit(editor.Edit{Start: i, End: i, Text: "a\n"})
						}
						check("insert")
						for _, b := range []*editor.Buffer{local, ref} {
							i := b.Snapshot().LineEnd(remove)
							b.Edit(editor.Edit{Start: i, End: i + 1})
						}
						check("join")
						local.Undo()
						ref.Undo()
						check("undo")
						local.Redo()
						ref.Redo()
						check("redo")
					}
				}
			}
		}
	}
}
