// Package migrate inspects an explicitly selected Viva 2.x backup. It never
// discovers the installed app, opens a workspace, or edits the source profile.
package migrate

import (
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	historyDir  = "document-history-v1"
	receiptFile = "viva-migration.json"
)

// Summary describes the backup at import time, not the current live workspace.
// Workspace and RecentWorkspaces are hints that require explicit user selection.
type Summary struct {
	Workspace, ActiveDocument, Language, Theme, ViewMode string
	OpenDocuments                                        []string
	RecentWorkspaces                                     []RecentWorkspace
	SidebarVisible                                       bool
	SidebarWidth, SplitPosition                          float64
	Versions                                             int
	Bytes                                                int64
	HasCustomBackground                                  bool
}

type Plan struct {
	Summary    Summary
	source     string
	info       os.FileInfo
	digest     string
	historyIDs []string
}

type receipt struct {
	Format   int
	Digest   string
	Versions int
	Bytes    int64
}

func directory(name string) (string, error) {
	if name == "" {
		return "", errors.New("select a directory")
	}
	p, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("select a real directory")
	}
	return filepath.EvalSymlinks(p)
}

// Inspect performs the same validation as Apply, without creating a profile.
func Inspect(sourceDir string) (*Plan, error) {
	src, err := directory(sourceDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return nil, err
	}
	return scan(src, "", info)
}

// Apply revalidates the entire selection against the reviewed plan and publishes
// one fresh directory. A stale preview, error, or collision cannot replace an
// existing profile. The destination's parent must already exist.
func (p *Plan) Apply(destination string) error {
	if p == nil || p.source == "" || p.digest == "" {
		return errors.New("missing Viva import plan")
	}
	parent, err := directory(filepath.Dir(destination))
	if err != nil {
		return err
	}
	name := filepath.Base(destination)
	if name == "." || !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\:") {
		return errors.New("invalid profile name")
	}
	dest := filepath.Join(parent, name)
	if _, err := os.Lstat(dest); err == nil {
		return fs.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	// Compare actual directory identities, including case-insensitive volumes.
	src, err := os.Lstat(p.source)
	if err != nil || !os.SameFile(src, p.info) {
		return errors.New("backup folder changed after preview")
	}
	for here := parent; ; here = filepath.Dir(here) {
		info, err := os.Stat(here)
		if err != nil {
			return err
		}
		if os.SameFile(src, info) {
			return errors.New("select a profile outside the backup")
		}
		if here == filepath.Dir(here) {
			break
		}
	}
	stage, err := os.MkdirTemp(parent, ".viva-import-")
	if err != nil {
		return err
	}
	defer func() {
		if stage != "" {
			os.RemoveAll(stage)
		}
	}()
	verified, err := scan(p.source, stage, p.info)
	if err != nil {
		return err
	}
	if verified.digest != p.digest {
		return errors.New("Viva backup changed after preview. Inspect it again.")
	}
	r := receipt{Format: 1, Digest: verified.digest, Versions: verified.Summary.Versions, Bytes: verified.Summary.Bytes}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err = put(stage, receiptFile, data); err != nil {
		return err
	}
	if err := publish(stage, dest); err != nil {
		return err
	}
	stage = ""
	return nil
}

// Load reads only the imported session and receipt. History remains in the
// library's native format and is verified when accessed by that library.
func Load(destination string) (Summary, error) {
	var empty Summary
	dir, err := directory(destination)
	if err != nil {
		return empty, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	raw, err := read(root, receiptFile, 4096)
	if err != nil {
		return empty, err
	}
	var r receipt
	if json.Unmarshal(raw, &r, json.RejectUnknownMembers(true)) != nil || r.Format != 1 || !isID(r.Digest) || r.Versions < 0 || r.Versions > maxVersions || r.Bytes < 0 || r.Bytes > maxBytes {
		return empty, errors.New("invalid Viva import receipt")
	}
	values, err := readSettings(root)
	if err != nil {
		return empty, err
	}
	s, err := parseSettings(values)
	if err != nil {
		return empty, err
	}
	s.Versions, s.Bytes = r.Versions, r.Bytes
	return s, nil
}

type transfer struct {
	root       *os.Root
	stage      string
	h          hash.Hash
	summary    Summary
	historyIDs []string
}

func scan(src, stage string, info os.FileInfo) (*Plan, error) {
	root, err := os.OpenRoot(src)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if got, err := root.Stat("."); err != nil || !os.SameFile(got, info) {
		return nil, errors.New("backup folder changed")
	}
	values, err := settingsFromBackup(root)
	if err != nil {
		return nil, err
	}
	s, err := parseSettings(values)
	if err != nil {
		return nil, err
	}
	t := transfer{root: root, stage: stage, h: sha256.New(), summary: s}
	data, err := json.Marshal(values, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	if len(data) > settingsLimit {
		return nil, errors.New("Viva settings too large")
	}
	if err = t.record(settingsFile, data); err != nil {
		return nil, err
	}
	if err = t.history(); err != nil {
		return nil, err
	}
	if len(values) == 0 && t.summary.Versions == 0 {
		return nil, errors.New("no Viva settings or history in this folder")
	}
	return &Plan{Summary: t.summary, historyIDs: t.historyIDs, source: src, info: info, digest: fmt.Sprintf("%x", t.h.Sum(nil))}, nil
}

func (t *transfer) record(name string, data []byte) error {
	fmt.Fprintf(t.h, "%s\x00%x\n", name, sha256.Sum256(data))
	if t.stage != "" {
		return put(t.stage, name, data)
	}
	return nil
}

func put(stage, name string, data []byte) error {
	dest := filepath.Join(stage, name)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func read(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("not a bounded regular file: %s", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errors.New("backup file changed during read")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, errors.New("incomplete or oversized backup file")
	}
	return data, nil
}

func readSettings(root *os.Root) (map[string]string, error) {
	raw, err := read(root, settingsFile, settingsLimit)
	if err != nil {
		return nil, err
	}
	var values map[string]string
	if err = json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, errors.New("invalid viva-settings.json")
	}
	return values, nil
}

func settingsFromBackup(root *os.Root) (map[string]string, error) {
	_, jsonErr := root.Lstat(settingsFile)
	_, dbErr := root.Lstat(sqliteFile)
	if jsonErr != nil && !os.IsNotExist(jsonErr) {
		return nil, jsonErr
	}
	if dbErr != nil && !os.IsNotExist(dbErr) {
		return nil, dbErr
	}
	switch {
	case dbErr == nil && jsonErr == nil:
		return nil, errors.New("choose a single Viva settings export")
	case jsonErr == nil:
		return readSettings(root)
	case dbErr == nil:
		return exportedSettings(root)
	default:
		return map[string]string{}, nil
	}
}
