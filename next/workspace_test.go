package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yuxino/Viva/next/internal/library"
	"github.com/yuxino/Viva/next/internal/migrate"
)

func TestWorkspaceMapping(t *testing.T) {
	for _, c := range [][2]string{
		{"\\\\?\\C:\\Notes", "C:\\Notes"},
		{"\\\\?\\UNC\\Server\\Notes", "\\\\Server\\Notes"},
		{"C:\\Notes", "C:\\Notes"},
	} {
		if ordinaryWindowsPath(c[0]) != c[1] {
			t.Fatal(c[0])
		}
	}
	a := newSession(t.TempDir(), "zh-Hans")
	a.usePrefs(prefs{Locale: "en"})
	a.usePrefs(prefs{Locale: "system"})
	if a.locale.Peek() != "zh-Hans" {
		t.Fatal("old profile language leaked into system profile")
	}
}

func TestHistoryOnlyWorkspaceSelection(t *testing.T) {
	backup := t.TempDir()
	roots := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	for _, root := range roots[:2] {
		l, err := library.Open(root, backup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = l.Save(library.Document{Path: "雨夜.md", Text: "same\n"})
		if closeErr := l.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// A same-name copy and an empty history directory cannot identify the original.
	other := roots[2]
	if err := os.WriteFile(filepath.Join(other, "雨夜.md"), []byte("same\n"), 0600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(backup, "document-history-v1", library.WorkspaceHistoryKey(canonical)), 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := migrate.Inspect(backup)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.Workspace != "" || plan.Summary.Versions != 2 {
		t.Fatal(plan.Summary)
	}
	for i, root := range roots {
		if matchesWorkspace(root, plan) != (i < 2) {
			t.Errorf("wrong workspace decision for folder %d", i)
		}
	}
}

func TestWorkspaceWithSettings(t *testing.T) {
	chosen := t.TempDir()
	plan := &migrate.Plan{}
	if !matchesWorkspace(chosen, plan) {
		t.Fatal("settings alone need no history")
	}
	plan.Summary.Workspace = chosen
	plan.Summary.Versions = 1
	if !matchesWorkspace(chosen, plan) {
		t.Fatal("the last opened folder may have no history of its own")
	}
	if matchesWorkspace(t.TempDir(), plan) {
		t.Fatal("ignored the recorded workspace")
	}
}
