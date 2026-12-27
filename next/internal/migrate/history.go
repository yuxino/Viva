package migrate

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yuxino/Viva/next/internal/library"
)

// Match Viva 2.0.10 src-tauri/src/history.rs. No untrusted filename is copied
// until the workspace, document, version and content have been validated.
const (
	maxVersions    = 50000
	maxBytes       = 256 << 20
	maxPerDocument = 100
	maxMetadata    = 4096
)

func isID(id string) bool {
	return len(id) == 64 && strings.Trim(id, "0123456789abcdef") == ""
}

func names(root *os.Root, dir string, limit int) ([]string, error) {
	info, err := root.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("history scope must be a real directory")
	}
	f, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if actual, err := f.Stat(); err != nil || !os.SameFile(info, actual) {
		return nil, errors.New("history folder changed during inspection")
	}
	files, err := f.ReadDir(limit + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(files) > limit {
		return nil, errors.New("too many entries in Viva history")
	}
	var result []string
	for _, entry := range files {
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, errors.New("linked history entries are not allowed")
		}
		name := entry.Name()
		if name == ".DS_Store" || (dir == historyDir && name == ".process.lock") {
			continue
		}
		result = append(result, name)
	}
	slices.Sort(result)
	return result, nil
}

// HasHistoryFor only resolves the directory selected by the user. A backup
// may cover several workspaces and contain empty directories after pruning.
func (p *Plan) HasHistoryFor(chosen string) bool {
	if !filepath.IsAbs(chosen) {
		return false
	}
	canonical, err := filepath.EvalSymlinks(chosen)
	return err == nil && slices.Contains(p.historyIDs, library.WorkspaceHistoryKey(canonical))
}

func (t *transfer) history() error {
	if _, err := t.root.Lstat(historyDir); os.IsNotExist(err) {
		return nil
	}
	workspaces, err := names(t.root, historyDir, maxVersions+2)
	if err != nil {
		return err
	}
	scopes := 0
	for _, ws := range workspaces {
		if !isID(ws) {
			return errors.New("invalid Viva history workspace")
		}
		dir := filepath.Join(historyDir, ws)
		docs, err := names(t.root, dir, maxVersions+1)
		if err != nil {
			return err
		}
		scopes += len(docs)
		if scopes > maxVersions {
			return errors.New("too many history scopes")
		}
		before := t.summary.Versions
		for _, doc := range docs {
			if !isID(doc) {
				return errors.New("invalid Viva history document")
			}
			if err = t.documentHistory(filepath.Join(dir, doc)); err != nil {
				return err
			}
		}
		if t.summary.Versions > before {
			t.historyIDs = append(t.historyIDs, ws)
		}
	}
	return nil
}

func (t *transfer) documentHistory(dir string) error {
	files, err := names(t.root, dir, 2*maxPerDocument+1)
	if err != nil {
		return err
	}
	if len(files)%2 != 0 {
		return errors.New("incomplete Viva history pair")
	}
	for i := 0; i < len(files); i += 2 {
		id := strings.TrimSuffix(files[i], ".json")
		if !isID(id) || files[i] != id+".json" || files[i+1] != id+".snapshot" {
			return errors.New("invalid Viva history pair")
		}
		metadata := filepath.Join(dir, files[i])
		snapshot := filepath.Join(dir, files[i+1])
		raw, err := read(t.root, metadata, maxMetadata)
		if err != nil {
			return err
		}
		// Rust requires sizeBytes even for an empty snapshot. Distinguish
		// that valid zero from an absent or null field.
		var v struct {
			ID          string `json:"versionId"`
			CreatedAtMS int64  `json:"createdAtMs"`
			SizeBytes   *int64 `json:"sizeBytes"`
		}
		if json.Unmarshal(raw, &v, json.RejectUnknownMembers(true)) != nil || v.ID != id ||
			v.SizeBytes == nil || *v.SizeBytes < 0 || *v.SizeBytes > library.MaxDocumentBytes || v.CreatedAtMS <= 0 {
			return fmt.Errorf("invalid Viva history metadata for %s", id)
		}
		size := *v.SizeBytes
		if t.summary.Versions >= maxVersions || t.summary.Bytes+size > maxBytes {
			return errors.New("Viva history exceeds the import limit")
		}
		body, err := read(t.root, snapshot, size)
		if err != nil {
			return err
		}
		if int64(len(body)) != size || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 || library.HistoryKey("content", string(body)) != id {
			return errors.New("Viva snapshot verification failed")
		}
		if err = t.record(snapshot, body); err != nil {
			return err
		}
		if err = t.record(metadata, raw); err != nil {
			return err
		}
		t.summary.Versions++
		t.summary.Bytes += size
	}
	return nil
}
