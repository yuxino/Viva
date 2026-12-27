package migrate

import "golang.org/x/sys/unix"

func publish(stage, destination string) error {
	return unix.RenamexNp(stage, destination, unix.RENAME_EXCL)
}
