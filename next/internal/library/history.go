package library

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"
)

// HistoryKey is the v2 content-addressing format shared with the importer.
func HistoryKey(domain, value string) string {
	h := sha256.New()
	io.WriteString(h, "viva-history-v1\x00"+domain+"\x00")
	hashText(h, value)
	return hex.EncodeToString(h.Sum(nil))
}

// WorkspaceHistoryKey uses the same canonical directory as Open, including
// the extended Windows path used by Viva 2.
func WorkspaceHistoryKey(canonical string) string {
	return HistoryKey("workspace", historyRoot(canonical))
}

type Version struct {
	ID          string `json:"versionId"`
	CreatedAtMS int64  `json:"createdAtMs"`
	SizeBytes   int64  `json:"sizeBytes"`
}

const (
	historyDir      = "document-history-v1"
	maxVersions     = 100
	maxHistoryBytes = 256 << 20
	maxMetadata     = 4096
)

var ErrHistory = errors.New("invalid local history")

func validID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'f' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

func (l *Library) versionDirectory(name string, create bool) (*os.Root, error) {
	return openDir(l.state, historyDir+"/"+l.workspaceID+"/"+HistoryKey("document", name), create)
}

func metadata(dir *os.Root, id string) (Version, error) {
	if !validID(id) {
		return Version{}, ErrHistory
	}
	data, _, err := readFile(dir, id+".json", maxMetadata)
	if err != nil {
		return Version{}, err
	}
	// v2 Rust metadata has exactly three required fields. Never treat an
	// absent or null size as the legitimate zero-byte document case.
	var stored struct {
		ID          string `json:"versionId"`
		CreatedAtMS int64  `json:"createdAtMs"`
		SizeBytes   *int64 `json:"sizeBytes"`
	}
	if err := json.Unmarshal([]byte(data), &stored, json.RejectUnknownMembers(true)); err != nil || stored.SizeBytes == nil {
		return Version{}, ErrHistory
	}
	v := Version{stored.ID, stored.CreatedAtMS, *stored.SizeBytes}
	if v.ID != id || v.SizeBytes < 0 || v.SizeBytes > MaxDocumentBytes || v.CreatedAtMS <= 0 {
		return Version{}, ErrHistory
	}
	snap, err := dir.Lstat(id + ".snapshot")
	if err != nil || !snap.Mode().IsRegular() || snap.Size() != v.SizeBytes {
		return Version{}, ErrHistory
	}
	return v, nil
}

func boundedEntries(dir *os.Root, max int) ([]fs.DirEntry, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(max + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > max {
		return nil, ErrWorkspaceLimit
	}
	return entries, nil
}

func versions(dir *os.Root) ([]Version, error) {
	entries, err := boundedEntries(dir, 2000)
	if err != nil {
		return nil, err
	}
	var vs []Version
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name(), ".json"); ok && validID(id) && entry.Type().IsRegular() {
			if v, err := metadata(dir, id); err == nil {
				vs = append(vs, v)
			}
		}
	}
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].CreatedAtMS == vs[j].CreatedAtMS {
			return vs[i].ID < vs[j].ID
		}
		return vs[i].CreatedAtMS > vs[j].CreatedAtMS
	})
	return vs, nil
}

// History validates metadata and file sizes. Restore also validates the entire
// snapshot before exposing text to the editor.
func (l *Library) History(name string) ([]Version, error) {
	if !documentPath(name) {
		return nil, ErrInvalidPath
	}
	dir, err := l.versionDirectory(name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return versions(dir)
}

func (l *Library) Restore(doc Document, id string) (Document, error) {
	if !documentPath(doc.Path) {
		return doc, ErrInvalidPath
	}
	dir, err := l.versionDirectory(doc.Path, false)
	if err != nil {
		return doc, err
	}
	defer dir.Close()
	v, err := metadata(dir, id)
	if err != nil {
		return doc, err
	}
	raw, _, err := readFile(dir, id+".snapshot", v.SizeBytes)
	if err != nil || int64(len(raw)) != v.SizeBytes || !validText(raw) || HistoryKey("content", raw) != id {
		return doc, ErrHistory
	}
	// Retain the editor's original revision. A later save must still detect
	// a conflicting external edit, even when history was open at the time.
	return doc.withRawText(raw), nil
}

func storeVersion(dir *os.Root, raw string, stamp int64) error {
	id := HistoryKey("content", raw)
	snapshot := id + ".snapshot"
	previous, _, err := readFile(dir, snapshot, MaxDocumentBytes)
	if errors.Is(err, fs.ErrNotExist) {
		if err = writeAtomic(dir, snapshot, raw, 0600, true, nil); err != nil {
			return err
		}
	} else if err != nil || previous != raw {
		return ErrHistory
	}
	v := Version{id, stamp, int64(len(raw))}
	meta, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = metadata(dir, id)
	create := errors.Is(err, fs.ErrNotExist)
	if err != nil && !create {
		return err
	}
	return writeAtomic(dir, id+".json", string(meta), 0600, create, nil)
}

func removeVersion(dir *os.Root, id string) error {
	if _, err := metadata(dir, id); err != nil {
		return err
	}
	if err := dir.Remove(id + ".json"); err != nil {
		return err
	}
	return dir.Remove(id + ".snapshot")
}

func (l *Library) record(name, old, current string, create bool) error {
	dir, err := l.versionDirectory(name, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	vs, err := versions(dir)
	if err != nil {
		return err
	}
	stamp := time.Now().UnixMilli()
	if len(vs) > 0 {
		stamp = max(stamp, vs[0].CreatedAtMS+1)
	}
	if !create && old != current {
		if err = storeVersion(dir, old, stamp); err != nil {
			return err
		}
		stamp++
	}
	if err = storeVersion(dir, current, stamp); err != nil {
		return err
	}
	vs, err = versions(dir)
	if err != nil {
		return err
	}
	for _, v := range vs[min(len(vs), maxVersions):] {
		if err = removeVersion(dir, v.ID); err != nil {
			return err
		}
	}
	return l.pruneHistory(maxHistoryBytes)
}

// Only recognize complete v2 version pairs. Never recursively remove a
// directory or remove unrecognized importer files while pruning.
func (l *Library) pruneHistory(limit int64) error {
	root, err := openChild(l.state, historyDir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	type stored struct {
		dir     string
		version Version
	}
	var all []stored
	var total int64
	budget := maxEntries
	var walk func(*os.Root, string, int) error
	walk = func(at *os.Root, rel string, depth int) error {
		if depth == 2 {
			entries, err := versions(at)
			if err != nil {
				return err
			}
			budget -= len(entries)
			if budget < 0 {
				return ErrWorkspaceLimit
			}
			for _, v := range entries {
				all = append(all, stored{rel, v})
				total += v.SizeBytes
			}
			return nil
		}
		entries, err := boundedEntries(at, budget)
		if err != nil {
			return err
		}
		budget -= len(entries)
		for _, item := range entries {
			if !item.IsDir() || !validID(item.Name()) {
				continue
			}
			child, err := openChild(at, item.Name(), false)
			if err != nil {
				return err
			}
			err = walk(child, rel+item.Name()+"/", depth+1)
			child.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err = walk(root, "", 0); err != nil {
		return err
	}
	if total <= limit {
		return nil
	}
	sort.Slice(all, func(i, j int) bool { return all[i].version.CreatedAtMS < all[j].version.CreatedAtMS })
	for _, item := range all {
		if total <= limit {
			break
		}
		dir, err := openDir(root, strings.TrimSuffix(item.dir, "/"), false)
		if err != nil {
			return err
		}
		err = removeVersion(dir, item.version.ID)
		dir.Close()
		if err != nil {
			return err
		}
		total -= item.version.SizeBytes
	}
	return nil
}
