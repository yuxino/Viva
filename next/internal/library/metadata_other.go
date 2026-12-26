//go:build !darwin

package library

import (
	"io/fs"
	"os"
)

func preserveFinderMetadata(*os.Root, string, fs.FileInfo, *os.File) error { return nil }
