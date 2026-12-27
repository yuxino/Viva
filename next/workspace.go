package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yuxino/Viva/next/internal/migrate"
)

// A backup supplies a hint only. Never probe a different network share from
// the path in an untrusted settings file or use it instead of the user's pick.
func matchesWorkspace(chosen string, plan *migrate.Plan) bool {
	recorded := plan.Summary.Workspace
	if recorded == "" {
		return plan.Summary.Versions == 0 || plan.HasHistoryFor(chosen)
	}
	if runtime.GOOS == "windows" {
		chosen = ordinaryWindowsPath(chosen)
		recorded = ordinaryWindowsPath(recorded)
	}
	chosen, recorded = filepath.Clean(chosen), filepath.Clean(recorded)
	if chosen == recorded {
		return true
	}
	if runtime.GOOS != "windows" || !strings.EqualFold(chosen, recorded) {
		return false
	}
	a, e1 := os.Stat(chosen)
	b, e2 := os.Stat(recorded)
	return e1 == nil && e2 == nil && os.SameFile(a, b)
}
func ordinaryWindowsPath(name string) string {
	const extended = "\\\\?\\"
	if strings.HasPrefix(name, extended+"UNC\\") {
		return "\\\\" + name[len(extended+"UNC\\"):]
	}
	return strings.TrimPrefix(name, extended)
}
