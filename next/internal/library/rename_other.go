//go:build !darwin

package library

import (
	"io/fs"
	"os"
)

// Link never replaces a destination. On interruption a duplicate may remain,
// but no copy is unlinked unless both names still identify the original.
func renameNew(root *os.Root, from, to string, st fs.FileInfo) error {
	if err := root.Link(from, to); err != nil {
		return err
	}
	src, err := root.Lstat(from)
	dst, dstErr := root.Lstat(to)
	if err != nil || dstErr != nil || !os.SameFile(src, st) || !os.SameFile(dst, st) {
		return ErrConflict
	}
	return root.Remove(from)
}
