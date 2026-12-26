package library

import (
	"bytes"
	"encoding/base64"
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestFinderTagsSurviveSave(t *testing.T) {
	lib, root, _ := workspace(t)
	doc, err := lib.Save(Document{Path: "tag.md", Text: "first"})
	check(t, err)
	file := filepath.Join(root, doc.Path)
	// Binary property list for a single test tag, Draft.
	tags, err := base64.StdEncoding.DecodeString("YnBsaXN0MDChAVdEcmFmdAo2CAoAAAAAAAABAQAAAAAAAAACAAAAAAAAAAAAAAAAAAAAEg==")
	check(t, err)
	const key = "com.apple.metadata:_kMDItemUserTags"
	check(t, unix.Setxattr(file, key, tags, 0))
	doc.Text = "second"
	saved, err := lib.Save(doc)
	check(t, err)
	got := make([]byte, len(tags))
	n, err := unix.Getxattr(file, key, got)
	if err != nil || !bytes.Equal(tags, got[:n]) || fileContents(t, file) != "second" {
		t.Fatalf("Finder tags after replacement: %d bytes, %v", n, err)
	}
	copy, err := lib.Save(saved.CopyAs("separate.md", "copy"))
	check(t, err)
	if _, err = unix.Getxattr(filepath.Join(root, copy.Path), key, nil); !errors.Is(err, unix.ENOATTR) {
		t.Fatalf("private tags transferred to independent copy: %v", err)
	}
}
