package library

import (
	"io/fs"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

func renameNew(root *os.Root, from, to string, st fs.FileInfo) error {
	src, err := openDir(root, path.Dir(from), false)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := openDir(root, path.Dir(to), false)
	if err != nil {
		return err
	}
	defer dst.Close()
	a, err := src.Open(".")
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := dst.Open(".")
	if err != nil {
		return err
	}
	defer b.Close()
	latest, err := src.Lstat(path.Base(from))
	if err != nil || !os.SameFile(latest, st) {
		return ErrConflict
	}
	return unix.RenameatxNp(int(a.Fd()), path.Base(from), int(b.Fd()), path.Base(to), unix.RENAME_EXCL)
}
