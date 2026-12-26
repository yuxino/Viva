package library

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func lockExclusive(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

// Rust's fs::canonicalize stores an extended path as the v2 workspace key.
func historyRoot(name string) string {
	if strings.HasPrefix(name, `\\?\`) {
		return name
	}
	if strings.HasPrefix(name, `\\`) {
		return `\\?\UNC\` + name[2:]
	}
	return `\\?\` + name
}
