package main

import "testing"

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
	if matchesWorkspace("/chosen", "/different") {
		t.Fatal("accepted a different folder")
	}
	a := newSession(t.TempDir(), "zh-Hans")
	a.usePrefs(prefs{Locale: "en"})
	a.usePrefs(prefs{Locale: "system"})
	if a.locale.Peek() != "zh-Hans" {
		t.Fatal("old profile language leaked into system profile")
	}
}
