package library

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Recreate the exact v2 Rust bytes independently of Go's serializer and keys.
func legacyVersion(t *testing.T, root, state, name, raw string, created int) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(root)
	check(t, err)
	if runtime.GOOS == "windows" {
		root = historyRoot(root)
	}
	domainHash := func(domain, s string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte("viva-history-v1\x00"+domain+"\x00"+s)))
	}
	dir := filepath.Join(state, "document-history-v1", domainHash("workspace", root), domainHash("document", name))
	check(t, os.MkdirAll(dir, 0700))
	id := domainHash("content", raw)
	write(t, filepath.Join(dir, id+".snapshot"), raw)
	data := fmt.Sprintf(`{"versionId":"%s","createdAtMs":%d,"sizeBytes":%d}`, id, created, len(raw))
	write(t, filepath.Join(dir, id+".json"), data)
	return dir, id
}

func TestLegacyHistoryAndDraftRestore(t *testing.T) {
	l, root, state := workspace(t)
	const name = "散文.md"
	file := filepath.Join(root, name)
	write(t, file, "today")
	_, id := legacyVersion(t, root, state, name, bom+"昨天\r\n", 125)
	vs, err := l.History(name)
	check(t, err)
	if len(vs) != 1 || vs[0].ID != id || vs[0].CreatedAtMS != 125 || vs[0].SizeBytes != 11 {
		t.Fatalf("old history unreadable: %v", vs)
	}
	doc, err := l.Read(name)
	check(t, err)
	restore, err := l.Restore(doc, id)
	check(t, err)
	if doc.Revision != restore.Revision || restore.Text != "昨天\n" || fileContents(t, file) != "today" {
		t.Fatal("restore must be a draft")
	}
	write(t, file, "changed outside")
	if _, err = l.Save(restore); !errors.Is(err, ErrConflict) {
		t.Fatalf("lost revision guard after restore: %v", err)
	}
	if fileContents(t, file) != "changed outside" {
		t.Fatal("lost external changes")
	}
}

func TestRestoreHistoricalFormat(t *testing.T) {
	for _, tc := range []struct{ name, current, historical string }{
		{"CRLF", "甲\n乙\n", "甲\r\n乙\r\n"},
		{"BOM", "甲\n", bom + "甲\n"},
		{"LF", bom + "甲\r\n", "甲\n"},
		{"empty", bom, ""},
		{"mixed", "today", bom + "甲\r\n乙\n丙\r末"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, root, state := workspace(t)
			const name = "历史.md"
			file := filepath.Join(root, name)
			write(t, file, tc.current)
			_, id := legacyVersion(t, root, state, name, tc.historical, 125)
			current, err := l.Read(name)
			check(t, err)
			old, err := l.Restore(current, id)
			check(t, err)
			if fileContents(t, file) != tc.current || old.Revision != current.Revision {
				t.Fatal("history must be staged as a draft")
			}
			if old.SameFormat(current) {
				t.Fatal("missed a historical format change")
			}
			saved, err := l.Save(old)
			check(t, err)
			if got := fileContents(t, file); got != tc.historical {
				t.Fatalf("saved %q, want exact snapshot %q", got, tc.historical)
			}
			if !saved.SameFormat(old) || saved.Revision == current.Revision {
				t.Fatal("saved revision did not reflect restored format")
			}
			// A format-only restore must also retain the pre-save bytes in history.
			back, err := l.Restore(saved, HistoryKey("content", tc.current))
			check(t, err)
			if back.Text != current.Text || !back.SameFormat(current) {
				t.Fatal("original format not available for recovery")
			}
		})
	}
}

func TestRestoreFormatOnEditedDraft(t *testing.T) {
	l, root, state := workspace(t)
	const name = "notes.md"
	file := filepath.Join(root, name)
	write(t, file, "disk\n")
	_, id := legacyVersion(t, root, state, name, bom+"one\r\ntwo\nthree\r\nlast", 125)
	current, err := l.Read(name)
	check(t, err)
	old, err := l.Restore(current, id)
	check(t, err)
	draft := current.WithFormat(old)
	if draft.Path != current.Path || draft.Revision != current.Revision || draft.Text != current.Text {
		t.Fatal("applying format must preserve the current document identity and text")
	}
	draft.Text = "one\ninsert\ntwo\nthree\nlast"
	_, err = l.Save(draft.CopyAs("copy.md", draft.Text))
	check(t, err)
	if fileContents(t, file) != "disk\n" {
		t.Fatal("copy overwrote source")
	}
	if got := fileContents(t, filepath.Join(root, "copy.md")); got != bom+"one\r\ninsert\r\ntwo\nthree\r\nlast" {
		t.Fatalf("copy of edited history changed untouched separators: %q", got)
	}
	_, err = l.Save(draft.WithFormat(current))
	check(t, err)
	if got := fileContents(t, file); got != draft.Text {
		t.Fatalf("reverting staged format changed draft: %q", got)
	}
}

func TestHistoryTamperAndLinks(t *testing.T) {
	l, root, state := workspace(t)
	const name = "history.mdx"
	write(t, filepath.Join(root, name), "today")
	doc, err := l.Read(name)
	check(t, err)
	dir, id := legacyVersion(t, root, state, name, "prior", 1)
	snap := filepath.Join(dir, id+".snapshot")
	write(t, snap, "other")
	for _, bad := range []string{id, "../" + id, strings.ToUpper(id), "short"} {
		got, err := l.Restore(doc, bad)
		if !errors.Is(err, ErrHistory) || got != doc {
			t.Fatalf("bad history accepted: %s, %v", bad, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	check(t, os.Remove(snap))
	write(t, filepath.Join(dir, "other.txt"), "prior")
	check(t, os.Symlink("other.txt", snap))
	if _, err = l.Restore(doc, id); !errors.Is(err, ErrHistory) {
		t.Fatalf("followed snapshot symlink: %v", err)
	}
	list, err := l.History(name)
	check(t, err)
	if len(list) != 0 {
		t.Fatal("untrusted history visible")
	}
}

func TestHistoryDeduplicationAndLimits(t *testing.T) {
	l, root, state := workspace(t)
	const name = "memo.md"
	write(t, filepath.Join(root, name), "previous")
	for i := range 99 {
		legacyVersion(t, root, state, name, fmt.Sprintf("v%03d", i), i+1)
	}
	doc, err := l.Read(name)
	check(t, err)
	doc.Text = "next"
	doc, err = l.Save(doc)
	check(t, err)
	if doc.HistoryWarning {
		t.Fatal("unexpected history warning")
	}
	vs, err := l.History(name)
	check(t, err)
	if len(vs) != 100 || vs[0].ID != HistoryKey("content", "next") || vs[1].ID != HistoryKey("content", "previous") || vs[99].CreatedAtMS != 2 {
		t.Fatalf("limit or order incorrect: %d", len(vs))
	}
	doc, err = l.Restore(doc, vs[1].ID)
	check(t, err)
	doc, err = l.Save(doc)
	check(t, err)
	vs, err = l.History(name)
	check(t, err)
	if doc.HistoryWarning || len(vs) != 100 || vs[0].ID != HistoryKey("content", "previous") {
		t.Fatalf("failed deduplication %v", doc)
	}
	check(t, l.pruneHistory(12))
	vs, err = l.History(name)
	check(t, err)
	if len(vs) != 2 || vs[0].SizeBytes+vs[1].SizeBytes != 12 {
		t.Fatalf("global limit not respected: %v", vs)
	}
}

func TestHistoryFailureKeepsSavedDocument(t *testing.T) {
	l, root, state := workspace(t)
	write(t, filepath.Join(state, historyDir), "not a directory")
	doc, err := l.Save(Document{Path: "draft.md", Text: "safe"})
	check(t, err)
	if !doc.HistoryWarning || doc.Revision == "" || fileContents(t, filepath.Join(root, "draft.md")) != "safe" {
		t.Fatalf("wrong write outcome: %#v", doc)
	}
}

func TestRejectDuplicateAndMissingHistoryMetadata(t *testing.T) {
	l, root, state := workspace(t)
	const name = "empty.md"
	dir, id := legacyVersion(t, root, state, name, "", 12)
	for _, fields := range []string{`"sizeBytes":2,"sizeBytes":0`, `"SizeBytes":0`, `"sizeBytes":null`, `"createdAtMs":13`} {
		write(t, filepath.Join(dir, id+".json"), fmt.Sprintf(`{"versionId":"%s","createdAtMs":12,%s}`, id, fields))
		if _, err := l.Restore(Document{Path: name}, id); !errors.Is(err, ErrHistory) {
			t.Errorf("invalid history metadata accepted: %s", fields)
		}
	}
}
