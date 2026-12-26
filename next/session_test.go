package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/yuxino/Viva/next/internal/library"
)

func requireBytes(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s: got %q, want %q (read error %v)", path, got, want, err)
	}
}

func replaceOnDisk(t *testing.T, a *session, path, text string) library.Document {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a.root, path), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := a.lib.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSessionDeletedThenRecreated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, d := editorFixture(t, "唯一副本\n")
		a.showDocument(d, 0)
		tab := a.current()
		file := filepath.Join(a.root, d.Path)
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		// One disk read at a time, no watcher, window or polling.
		a.checkDisk(tab)
		synctest.Wait()
		if !tab.missing || !a.unsafe() || tab.modified() {
			t.Fatal("a clean buffer whose file vanished must be protected")
		}
		disk := replaceOnDisk(t, a, d.Path, "新的同名文档\n")
		a.reconcile(tab, disk)
		if tab.missing || tab.pending == nil || tab.pending.Revision != disk.Revision ||
			tab.st.Buffer.String() != d.Text || !a.unsafe() {
			t.Fatal("recreating a file must preserve both versions and block closing")
		}
		if err := a.rescue(); err != nil {
			t.Fatal(err)
		}
		requireBytes(t, onlyEntry(t, onlyEntry(t, a.recoveryRoot())), d.Text)
		requireBytes(t, file, disk.Text)

		a.reconcile(tab, replaceOnDisk(t, a, d.Path, d.Text))
		if a.unsafe() || tab.pending != nil || tab.missing {
			t.Fatal("restoring the same contents should clear the conflict")
		}
	})
}

func TestSessionConflictCopy(t *testing.T) {
	a, tt := openEditor(t, "\ufeff原文\r\n")
	tab := a.current()
	tt.Type("草稿")
	d := tab.doc
	disk := replaceOnDisk(t, a, d.Path, "外部修改\n")
	a.reconcile(tab, disk)
	tt.Frame()
	if err := tt.Click("Review changes"); err != nil {
		t.Fatal(err)
	}
	stale := a.comparison.Peek()
	if stale == nil || stale.historic || stale.other.Revision != disk.Revision {
		t.Fatal("review did not open the conflicting disk version")
	}
	latest := replaceOnDisk(t, a, d.Path, "再次修改\n")
	a.reconcile(tab, latest)
	a.applyReview(stale)
	if a.naming.Peek() != nil || a.comparison.Peek() != nil || !a.unsafe() {
		t.Fatal("stale confirmation accepted after another external write")
	}
	a.save(tab, nil)
	tt.Frame()
	if err := tt.Click("Keep both…"); err != nil {
		t.Fatal(err)
	}
	n := a.naming.Peek()
	if n == nil || n.op != "copy" || n.tab != tab || n.lib != a.lib || n.name.Peek() == d.Path {
		t.Fatal("keeping both versions must prompt for a separate file")
	}
	// Exercise the create-only write without starting the native window's
	// parallel rescan and disk check in a windowless test.
	copy := tab.draft().CopyAs(n.name.Peek(), tab.st.Buffer.String())
	if _, err := a.lib.Save(copy); err != nil {
		t.Fatal(err)
	}
	copy.Text = "overwrite"
	if _, err := a.lib.Save(copy); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected copy collision, got %v", err)
	}
	requireBytes(t, filepath.Join(a.root, copy.Path), "\ufeff草稿原文\r\n")
	requireBytes(t, filepath.Join(a.root, d.Path), latest.Text)
}

func TestSessionRestoreFormatOnly(t *testing.T) {
	const old = "\ufeff甲\r\n乙\n丙\r"
	const current = "甲\n乙\n丙\n"
	a, d := editorFixture(t, old)
	// Record the original through a real save. Another editor then changes
	// only the byte representation relative to the snapshot.
	d.Text = "intermediate"
	if _, err := a.lib.Save(d); err != nil {
		t.Fatal(err)
	}
	d = replaceOnDisk(t, a, d.Path, current)
	a.showDocument(d, 0)
	tab := a.current()
	snapshot, err := a.lib.Restore(d, library.HistoryKey("content", old))
	if err != nil {
		t.Fatal(err)
	}
	a.compare(tab, snapshot, true)
	review := a.comparison.Peek()
	if review == nil || !review.historic {
		t.Fatal("format-only history entry did not open for review")
	}
	a.applyReview(review)
	if tab.st.Buffer.Modified() || !tab.modified() || !a.unsafe() || !tab.draft().SameFormat(snapshot) {
		t.Fatal("format-only restore must be a dirty draft even with unchanged text")
	}
	file := filepath.Join(a.root, d.Path)
	if err := a.rescue(); err != nil {
		t.Fatal(err)
	}
	requireBytes(t, onlyEntry(t, onlyEntry(t, a.recoveryRoot())), old)
	requireBytes(t, file, current)
	draft := tab.draft()
	draft.Text = tab.st.Buffer.String()
	if _, err := a.lib.Save(draft); err != nil {
		t.Fatal(err)
	}
	requireBytes(t, file, old)
}

func TestSessionReviewFormatConflict(t *testing.T) {
	const old = "\ufeffalpha\r\n"
	const base = "alpha\n"
	const external = "alpha\r"
	a, tt := openEditor(t, base)
	tab := a.current()
	path := filepath.Join(a.root, tab.doc.Path)
	history := replaceOnDisk(t, a, "Earlier.md", old)
	a.compare(tab, history, true)
	tt.Frame()
	if err := tt.Click("Restore as draft"); err != nil {
		t.Fatal(err)
	}
	disk := replaceOnDisk(t, a, tab.doc.Path, external)
	a.reconcile(tab, disk)
	if tab.pending == nil || tab.pending.Revision != disk.Revision || tab.doc.Revision == disk.Revision {
		t.Fatal("competing changes to the file format must not advance the saved revision")
	}
	a.save(tab, nil)
	tt.Frame()
	if !tt.HasText("UTF-8  /  UTF-8 BOM") || !tt.HasText("Line 1   CR  /  CRLF") {
		t.Fatalf("format changes missing from review: %q", tt.Texts())
	}
	requireBytes(t, path, external)
	if err := tt.Click("Revert file format"); err != nil {
		t.Fatal(err)
	}
	if tab.doc.Revision != disk.Revision || a.comparison.Peek() != nil || a.unsafe() {
		t.Fatal("reverting only the format must accept the on-disk representation")
	}
	requireBytes(t, path, external)
}

func TestSessionExternalFormatConvergence(t *testing.T) {
	const old = "\ufeffalpha\r\n"
	for _, draft := range []string{"alpha\n", "local edit\n"} {
		t.Run(strings.TrimSpace(draft), func(t *testing.T) {
			a, d := editorFixture(t, "alpha\n")
			a.showDocument(d, 0)
			tab := a.current()
			history := replaceOnDisk(t, a, "Earlier.md", old)
			a.compare(tab, history, true)
			a.applyReview(a.comparison.Peek())
			tab.st.Buffer.Set(draft)
			disk := replaceOnDisk(t, a, d.Path, old)
			a.reconcile(tab, disk)
			if tab.formatDraft != nil || tab.pending != nil || tab.doc != disk || tab.st.Buffer.String() != draft || tab.modified() != (draft != d.Text) {
				t.Fatal("accepting an identical format must leave only unsaved text changes")
			}
		})
	}
}

func onlyEntry(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one entry in %s, got %v, %v", dir, entries, err)
	}
	return filepath.Join(dir, entries[0].Name())
}

func TestSessionShutdownRescue(t *testing.T) {
	a, d := editorFixture(t, "已保存\n")
	a.showDocument(d, 0)
	tab := a.current()
	if err := a.rescue(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.recoveryRoot()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a clean session should not create a recovery folder: %v", err)
	}
	tab.st.Buffer.Set("草稿一\n")
	a.showDocument(replaceOnDisk(t, a, "Clean.md", "无修改"), 0)
	if err := a.rescue(); err != nil {
		t.Fatal(err)
	}
	first := onlyEntry(t, onlyEntry(t, a.recoveryRoot()))
	tab.st.Buffer.Set("草稿二\n")
	if err := a.rescue(); err != nil {
		t.Fatal(err)
	}
	dirs, err := os.ReadDir(a.recoveryRoot())
	if err != nil || len(dirs) != 2 {
		t.Fatalf("expected two independent recoveries, got %v, %v", dirs, err)
	}
	for _, dir := range dirs {
		path := onlyEntry(t, filepath.Join(a.recoveryRoot(), dir.Name()))
		if path != first {
			requireBytes(t, path, "草稿二\n")
		}
	}
	requireBytes(t, first, "草稿一\n")
	requireBytes(t, filepath.Join(a.root, d.Path), d.Text)
	requireBytes(t, filepath.Join(a.root, "Clean.md"), "无修改")
	if !tab.modified() || tab.st.Buffer.String() != "草稿二\n" {
		t.Fatal("rescue mutated the draft or marked it saved")
	}
}

func TestSessionRescueLongFilename(t *testing.T) {
	a, _ := editorFixture(t, "")
	path := strings.Repeat("a", 252) + ".md"
	a.showDocument(replaceOnDisk(t, a, path, "saved"), 0)
	a.current().st.Buffer.Set("未保存")
	if err := a.rescue(); err != nil {
		t.Fatal(err)
	}
	recovered := onlyEntry(t, onlyEntry(t, a.recoveryRoot()))
	if filepath.Ext(recovered) != ".md" {
		t.Fatal("rescue file must remain accessible as Markdown")
	}
	requireBytes(t, recovered, "未保存")
}

func TestSessionRejectLinkedRescueFolder(t *testing.T) {
	a, d := editorFixture(t, "外部文档")
	a.showDocument(d, 0)
	a.current().st.Buffer.Set("私有草稿")
	if err := os.Symlink(a.root, a.recoveryRoot()); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}
	if err := a.rescue(); err == nil {
		t.Error("rescue accepted a symlink to the workspace")
	}
	requireBytes(t, onlyEntry(t, a.root), d.Text)
}

func TestSessionPersistsDeferredTabs(t *testing.T) {
	a, d := editorFixture(t, "已打开")
	a.showDocument(d, 0)
	const later, offline = "稍后.md", "Offline.md"
	a.deferred = []string{later, offline}
	a.persist()
	p := loadPrefs(a.home)
	if p.Root != a.root || p.Active != d.Path || !slices.Equal(p.Tabs, []string{d.Path, later, offline}) {
		t.Fatalf("deferred tab paths lost on restart: %+v", p)
	}
	a.showDocument(replaceOnDisk(t, a, later, "已载入"), 0)
	p = loadPrefs(a.home)
	if p.Active != later || !slices.Equal(p.Tabs, []string{d.Path, later, offline}) {
		t.Fatalf("opening a deferred tab changed or duplicated the remaining paths: %+v", p)
	}
	a.closeTab(a.current())
	p = loadPrefs(a.home)
	if p.Active != d.Path || !slices.Equal(p.Tabs, []string{d.Path, offline}) {
		t.Fatalf("closing a tab lost offline paths or reopened a closed tab: %+v", p)
	}
}
