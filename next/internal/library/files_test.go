package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func workspace(t testing.TB) (*Library, string, string) {
	t.Helper()
	root, state := t.TempDir(), t.TempDir()
	lib, err := Open(root, state)
	check(t, err)
	t.Cleanup(func() { check(t, lib.Close()) })
	return lib, root, state
}
func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fileContents(t testing.TB, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	check(t, err)
	return string(data)
}
func write(t testing.TB, file, text string) {
	t.Helper()
	check(t, os.WriteFile(file, []byte(text), 0640))
}

func TestTextRoundTrip(t *testing.T) {
	for _, tc := range []struct{ label, raw, text, edited, want string }{
		{"中文", bom + "# 日记\r\n雨\r\n", "# 日记\n雨\n", "# 日记\n晴 ❄️\n", bom + "# 日记\r\n晴 ❄️\r\n"},
		{"mixed", "a\nβ\r\n🌙\r末", "a\nβ\n🌙\n末", "1\n2\n3\n4", "1\n2\r\n3\r4"},
		{"prepend CRLF", "a\r\nb", "a\nb", "new\na\nb", "new\r\na\r\nb"},
		{"CRLF", "a\r\nb", "a\nb", "a\nb\nc\n", "a\r\nb\r\nc\r\n"},
		{"BOM-only", bom, "", "a", bom + "a"},
		{"empty", "", "", "🌕", "🌕"},
		{"no-final-LF", "å", "å", "å\n", "å\n"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			lib, root, _ := workspace(t)
			name := "你好 world.markdown"
			file := filepath.Join(root, name)
			write(t, file, tc.raw)
			// Windows may defer loading the file ID from a path-based Stat
			// until SameFile. Capture it from the open handle before replacement.
			original, err := os.Open(file)
			check(t, err)
			before, err := original.Stat()
			check(t, original.Close())
			check(t, err)
			doc, err := lib.Read(name)
			check(t, err)
			if doc.Text != tc.text || doc.Path != name || doc.Revision == "" {
				t.Fatalf("unexpected read: %#v", doc)
			}
			saved, err := lib.Save(doc)
			check(t, err)
			if saved != doc || fileContents(t, file) != tc.raw {
				t.Fatal("unchanged save mutated bytes")
			}
			doc.Text = tc.edited
			saved, err = lib.Save(doc)
			check(t, err)
			if saved.HistoryWarning || saved.Revision == doc.Revision || saved.Text != tc.edited || fileContents(t, file) != tc.want {
				t.Fatalf("incorrect write %#v %q", saved, fileContents(t, file))
			}
			after, err := os.Stat(file)
			check(t, err)
			if os.SameFile(before, after) {
				t.Fatal("save modified the original file in place")
			}
			if before.Mode() != after.Mode() {
				t.Fatalf("mode changed from %v to %v", before.Mode(), after.Mode())
			}
			reopened, err := lib.Read(name)
			check(t, err)
			if saved != reopened {
				t.Fatal("saved revision did not survive reopen")
			}
			names, err := os.ReadDir(root)
			check(t, err)
			if len(names) != 1 {
				t.Fatalf("temporary file leaked into workspace: %v", names)
			}
		})
	}
}

func TestCopyAsPreservesSourceFormat(t *testing.T) {
	lib, root, _ := workspace(t)
	file := filepath.Join(root, "original.md")
	write(t, file, bom+"第一行\r\n第二行\r\n")
	doc, err := lib.Read("original.md")
	check(t, err)
	// Save a copy must still work after the original changed externally.
	write(t, file, "external\n")
	copyDraft := doc.CopyAs("copy.md", doc.Text+"末尾\n")
	saved, err := lib.Save(copyDraft)
	check(t, err)
	if got := fileContents(t, filepath.Join(root, "copy.md")); got != bom+"第一行\r\n第二行\r\n末尾\r\n" {
		t.Fatalf("wrong copy format %q", got)
	}
	if got := fileContents(t, file); got != "external\n" {
		t.Fatalf("source overwritten %q", got)
	}
	if saved.Revision == "" || saved.Revision == doc.Revision {
		t.Fatal("expected an independent revision for the copy")
	}
	if _, err := lib.Save(copyDraft); !errors.Is(err, ErrConflict) {
		t.Fatalf("reused copy draft must not overwrite the destination: %v", err)
	}
}

func TestConflictsAndCreate(t *testing.T) {
	lib, root, _ := workspace(t)
	file := filepath.Join(root, "draft.md")
	doc, err := lib.Save(Document{Path: "draft.md", Text: "one"})
	check(t, err)
	if doc.HistoryWarning {
		t.Fatal("new file history missing")
	}
	_, err = lib.Save(Document{Path: "draft.md", Text: "two"})
	if !errors.Is(err, ErrConflict) || !errors.Is(err, fs.ErrExist) {
		t.Fatalf("create clobber: %v", err)
	}
	before, err := os.Stat(file)
	check(t, err)
	write(t, file, "two")
	check(t, os.Chtimes(file, before.ModTime(), before.ModTime()))
	doc.Text = "modified"
	failed, err := lib.Save(doc)
	if failed != doc || !errors.Is(err, ErrConflict) || fileContents(t, file) != "two" {
		t.Fatal("overwrote external edit or dropped draft")
	}
	if _, err := lib.Rename(doc, "renamed.md"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale rename: %v", err)
	}
	check(t, os.Remove(file))
	if _, err := lib.Save(doc); !errors.Is(err, ErrConflict) {
		t.Fatalf("deleted file was not a conflict: %v", err)
	}
	if _, err = os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("silently recreated deleted file")
	}
}

func TestReadOnlyAndInvalidContent(t *testing.T) {
	lib, root, _ := workspace(t)
	file := filepath.Join(root, "memo.md")
	for _, raw := range []string{"\xff", "a\x00b"} {
		write(t, file, raw)
		if _, err := lib.Read("memo.md"); !errors.Is(err, ErrEncoding) {
			t.Fatal(err)
		}
		if _, err := lib.Save(Document{Path: "copy.md", Text: raw}); !errors.Is(err, ErrEncoding) {
			t.Fatal(err)
		}
	}
	write(t, file, "memo")
	doc, err := lib.Read("memo.md")
	check(t, err)
	check(t, os.Chmod(file, 0400))
	defer os.Chmod(file, 0600)
	doc.Text = "new"
	if _, err = lib.Save(doc); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("readonly: %v", err)
	}
	if fileContents(t, file) != "memo" {
		t.Fatal("modified readonly file")
	}
}

func TestWriterSerialization(t *testing.T) {
	lib, root, state := workspace(t)
	doc, err := lib.Save(Document{Path: "shared.md", Text: "start"})
	check(t, err)
	other, err := Open(root, state)
	check(t, err)
	defer other.Close()
	errs := make(chan error, 2)
	start := make(chan struct{})
	for i, l := range []*Library{lib, other} {
		go func() {
			<-start
			next := doc
			next.Text = fmt.Sprintf("change %d", i)
			got, err := l.Save(next)
			if err == nil && got.HistoryWarning {
				err = ErrHistory
			}
			errs <- err
		}()
	}
	close(start)
	var successes, conflicts int
	for range 2 {
		err = <-errs
		if err == nil {
			successes++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("expected a single winner, saved=%d, conflict=%d", successes, conflicts)
	}
}

func TestUnsafePaths(t *testing.T) {
	lib, root, _ := workspace(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.md"), "external")
	write(t, filepath.Join(root, "safe.md"), "inside")
	for _, name := range []string{"", "/tmp/x.md", "../x.md", "a/../x.md", "a//b.md", "./x.md", "a/", ".hidden/x.md", ".dot.md", "BUILD/foo.md", "a/.git/x.md", "x.png", "x\\hi.md", "x:hi.md", "a/./b.md", "d\x00.md"} {
		if _, err := lib.Read(name); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("read %q: %v", name, err)
		}
		if _, err := lib.Save(Document{Path: name, Text: "no"}); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("write %q: %v", name, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	for name, target := range map[string]string{"folder": outside, "inside.md": "safe.md", "external.md": filepath.Join(outside, "secret.md")} {
		check(t, os.Symlink(target, filepath.Join(root, name)))
	}
	for _, name := range []string{"folder/secret.md", "inside.md", "external.md"} {
		if _, err := lib.Read(name); err == nil {
			t.Fatalf("followed symlink %s", name)
		}
		if _, err := lib.Save(Document{Path: name, Text: "no"}); err == nil {
			t.Fatalf("wrote symlink %s", name)
		}
	}
	list, err := lib.List()
	check(t, err)
	if !slices.Equal(list, []string{"safe.md"}) || fileContents(t, filepath.Join(outside, "secret.md")) != "external" {
		t.Fatalf("untrusted list %v", list)
	}
}

func TestReplacedParentFailsBeforeCommit(t *testing.T) {
	lib, root, _ := workspace(t)
	check(t, lib.CreateFolder("notes"))
	parent, err := lib.directory("notes")
	check(t, err)
	defer parent.Close()
	name := "notes/entry.md"
	check(t, os.Rename(filepath.Join(root, "notes"), filepath.Join(root, "moved")))
	check(t, lib.CreateFolder("notes"))
	err = writeAtomic(parent, "entry.md", "data", 0600, true, func() error { return lib.checkParent(parent, name) })
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v", err)
	}
	for _, d := range []string{"notes", "moved"} {
		entries, err := os.ReadDir(filepath.Join(root, d))
		check(t, err)
		if len(entries) != 0 {
			t.Fatalf("leaked entry after replacement: %v", entries)
		}
	}
}

func TestListSearchAndRename(t *testing.T) {
	lib, root, _ := workspace(t)
	check(t, lib.CreateFolder("随笔"))
	check(t, lib.CreateFolder("随笔/草稿"))
	if err := lib.CreateFolder("../test"); !errors.Is(err, ErrInvalidPath) {
		t.Fatal(err)
	}
	for _, name := range []string{"abc.txt", "de.mdx", "eg.MARKDOWN", "other.doc", ".hidden.md"} {
		write(t, filepath.Join(root, name), "other")
	}
	check(t, os.Mkdir(filepath.Join(root, "node_modules"), 0700))
	write(t, filepath.Join(root, "node_modules", "a.md"), "Hello")
	doc, err := lib.Save(Document{Path: "随笔/今天.md", Text: "👋 你好\n🧊 我在Hello！ HeLLo\n[.*]"})
	check(t, err)
	paths, err := lib.List()
	check(t, err)
	if !slices.Equal(paths, []string{"abc.txt", "de.mdx", "eg.MARKDOWN", "随笔/今天.md"}) {
		t.Fatal(paths)
	}
	folders, err := lib.Folders()
	check(t, err)
	if !slices.Equal(folders, []string{"随笔", "随笔/草稿"}) {
		t.Fatal(folders)
	}
	results, err := lib.Search(t.Context(), "hello")
	check(t, err)
	want := []Match{{doc.Path, 2, 5, "🧊 我在Hello！ HeLLo"}, {doc.Path, 2, 12, "🧊 我在Hello！ HeLLo"}}
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("search %#v", results)
	}
	found, err := lib.Search(t.Context(), ".*")
	check(t, err)
	if len(found) != 1 || found[0].Column != 2 {
		t.Fatal(found)
	}
	found, err = lib.Search(t.Context(), "你好")
	check(t, err)
	if len(found) != 1 || found[0].Column != 3 {
		t.Fatal(found)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = lib.Search(ctx, "hello"); !errors.Is(err, context.Canceled) {
		t.Fatalf("not cancelled: %v", err)
	}
	if _, err = lib.Rename(doc, "abc.txt"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("clobber: %v", err)
	}
	doc.Text = "• edited draft"
	moved, err := lib.Rename(doc, "随笔/草稿/明天.md")
	check(t, err)
	if moved.HistoryWarning || moved.Text != doc.Text || moved.Revision == doc.Revision {
		t.Fatal(moved)
	}
	old, err := lib.History(doc.Path)
	check(t, err)
	newList, err := lib.History(moved.Path)
	check(t, err)
	if len(old) != 0 || len(newList) != 1 {
		t.Fatalf("lost rename history: %v %v", old, newList)
	}
	if _, err = lib.Read(doc.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	read, err := lib.Read(moved.Path)
	check(t, err)
	if read.Text == moved.Text {
		t.Fatal("rename saved the draft")
	}
	_, err = lib.Save(moved)
	check(t, err)
	if fileContents(t, filepath.Join(root, moved.Path)) != doc.Text {
		t.Fatal("unable to save draft after rename")
	}
}

func TestLargeDocument(t *testing.T) {
	lib, root, _ := workspace(t)
	raw := longText()
	file := filepath.Join(root, "long.md")
	write(t, file, raw)
	doc, err := lib.Read("long.md")
	check(t, err)
	if doc.Text != raw {
		t.Fatal("truncated input")
	}
	found, err := lib.Search(t.Context(), "终章")
	check(t, err)
	if len(found) != 1 || found[0].Line != strings.Count(raw, "\n")+1 || !utf8.ValidString(found[0].Text) {
		t.Fatalf("tail inaccessible: %v", found)
	}
	doc.Text += " 🌕"
	saved, err := lib.Save(doc)
	check(t, err)
	if saved.HistoryWarning || !bytes.Equal([]byte(doc.Text), []byte(fileContents(t, file))) {
		t.Fatal("truncated save")
	}
	saved.Text = strings.Repeat("a", MaxDocumentBytes+1)
	if _, err = lib.Save(saved); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	check(t, os.Truncate(file, MaxDocumentBytes+1))
	if _, err = lib.Read("long.md"); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestSearchHonorsResultLimit(t *testing.T) {
	l, root, _ := workspace(t)
	write(t, filepath.Join(root, "fox.md"), strings.Repeat("🦊", maxResults+1))
	matches, err := l.Search(t.Context(), "🦊")
	if len(matches) != maxResults || !errors.Is(err, ErrWorkspaceLimit) || matches[maxResults-1].Column != maxResults {
		t.Fatalf("partial search must report its limit, got %d matches and %v", len(matches), err)
	}
}

func TestPreserveUneditedMixedEndingSuffix(t *testing.T) {
	l, root, _ := workspace(t)
	file := filepath.Join(root, "mixed.md")
	write(t, file, "one\r\ntwo\nthree\r\nlast")
	document, err := l.Read("mixed.md")
	check(t, err)
	document.Text = "one\ninsert\ntwo\nthree\nlast"
	_, err = l.Save(document)
	check(t, err)
	if s := fileContents(t, file); s != "one\r\ninsert\r\ntwo\nthree\r\nlast" {
		t.Fatalf("unaltered lines changed: %q", s)
	}
}

func TestEditingMixedEndingsCannotLoseBlankLines(t *testing.T) {
	input := "A\rB\nC"
	text := "A\n\nC"
	if got := normalize(encode(text, input)); got != text {
		t.Fatalf("mixed CR + LF lost a blank line: %q", got)
	}
}

func TestMixedLineEndingInvariants(t *testing.T) {
	var inputs []string
	for _, a := range []string{"\n", "\r", "\r\n"} {
		for _, b := range []string{"\n", "\r", "\r\n"} {
			for _, c := range []string{"\n", "\r", "\r\n"} {
				inputs = append(inputs, "甲"+a+"乙"+b+"丙"+c+"末")
			}
		}
	}
	for _, original := range inputs {
		a := Document{}.withRawText(original)
		b := Document{}.withRawText(strings.ReplaceAll(original, "乙", "edited"))
		if !a.SameFormat(b) || a.SameFormat(Document{}.withRawText(bom+original)) {
			t.Fatalf("format comparison failed for %q", original)
		}
		if got := encode(a.Text, a.format); got != original {
			t.Fatalf("template changed bytes %q -> %q", original, got)
		}
		if got := encode(normalize(original), original); got != original {
			t.Fatalf("no-op changed bytes %q -> %q", original, got)
		}
		for _, text := range []string{"\n甲\n乙\n丙\n末", "甲\n\n丙\n末", "甲\n\n\n末", "\n\n\n\n", "乙\n丙\n末", "\n末", "末\n\n\n", "甲\n乙", "\n乙\n", "\n\n\n\n\n末", "甲\n乙\n丙\n末\n"} {
			if got := normalize(encode(text, original)); got != text {
				t.Fatalf("%q -> %q lost input: %q", original, text, got)
			}
		}
	}
}
