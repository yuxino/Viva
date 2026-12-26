package library

import (
	"errors"
	"io/fs"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// Finder stores tags separately from the document bytes. Transfer them only
// when replacing this exact document, never to a new copy or a history file.
func preserveFinderMetadata(dir *os.Root, name string, before fs.FileInfo, dst *os.File) error {
	src, err := dir.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || !os.SameFile(st, before) {
		return ErrConflict
	}
	defer runtime.KeepAlive(dst)
	for _, key := range []string{"com.apple.metadata:_kMDItemUserTags", "com.apple.FinderInfo", "com.apple.metadata:kMDItemFinderComment"} {
		size, err := unix.Fgetxattr(int(src.Fd()), key, nil)
		if errors.Is(err, unix.ENOATTR) || errors.Is(err, unix.ENOTSUP) {
			continue
		}
		if err != nil {
			return err
		}
		// Finder metadata should be small even on volumes with large xattrs.
		if size > 1<<20 {
			return unix.E2BIG
		}
		value := make([]byte, size)
		n, err := unix.Fgetxattr(int(src.Fd()), key, value)
		if err != nil {
			return err
		}
		if n != size {
			return ErrConflict
		}
		if err := unix.Fsetxattr(int(dst.Fd()), key, value, 0); err != nil {
			return err
		}
	}
	return nil
}
