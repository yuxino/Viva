package migrate

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// ExportSettings extracts only the portable keys from a user-selected, offline
// WebKit backup. It never probes the current user's Library or app directories.
func ExportSettings(sourceDir string) ([]byte, error) {
	dir, err := directory(sourceDir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	values, err := exportedSettings(root)
	if err != nil {
		return nil, err
	}
	if _, err = parseSettings(values); err != nil {
		return nil, err
	}
	data, err := json.Marshal(values, json.Deterministic(true))
	if len(data) > settingsLimit {
		return nil, errors.New("Viva settings too large")
	}
	return data, err
}

func exportedSettings(root *os.Root) (map[string]string, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("use a viva-settings.json export on this system")
	}
	// SQLite may maintain WAL sidecars even for a read-only connection. Copy
	// the closed backup first and never pass the original path to the CLI.
	tmp, err := os.MkdirTemp("", "viva-webkit-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	for _, suffix := range []string{"", "-wal"} {
		file := sqliteFile + suffix
		body, err := read(root, file, 32<<20)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err = put(tmp, file, body); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// WebKit SQLiteStorageArea writes ItemTable values with bindBlob(String).
	// SQLiteStatement stores UTF-16 code units, including for CJK text.
	sql := "PRAGMA trusted_schema=OFF; PRAGMA query_only=ON; SELECT key,typeof(value) AS kind,hex(value) AS data FROM ItemTable WHERE key IN ('" + strings.Join(allowed, "','") + "') LIMIT 7;"
	cmd := exec.CommandContext(ctx, "/usr/bin/sqlite3", "-init", "/dev/null", "-safe", "-batch", "-bail", "-readonly", "-json", filepath.Join(tmp, sqliteFile), sql)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	const maxOutput = 4*settingsLimit + 8192
	out, err := io.ReadAll(io.LimitReader(pipe, maxOutput+1))
	if err != nil || len(out) > maxOutput {
		cancel()
	}
	if cmd.Wait() != nil || err != nil || len(out) > maxOutput {
		return nil, errors.New("could not read the selected WebKit backup")
	}
	var rows []struct {
		Key  string `json:"key"`
		Kind string `json:"kind"`
		Data string `json:"data"`
	}
	if err = json.Unmarshal(out, &rows, json.RejectUnknownMembers(true)); err != nil || len(rows) == 0 {
		return nil, errors.New("no Viva keys in the selected WebKit backup")
	}
	values := map[string]string{}
	for _, row := range rows {
		if _, dup := values[row.Key]; dup || !slices.Contains(allowed, row.Key) {
			return nil, errors.New("invalid WebKit keys")
		}
		raw, err := hex.DecodeString(row.Data)
		if err != nil {
			return nil, errors.New("invalid WebKit data")
		}
		switch row.Kind {
		case "blob":
			if len(raw)%2 != 0 {
				return nil, errors.New("invalid WebKit UTF-16 value")
			}
			units := make([]uint16, len(raw)/2)
			for i := range units {
				units[i] = binary.LittleEndian.Uint16(raw[i*2:])
			}
			runes := utf16.Decode(units)
			if !slices.Equal(utf16.Encode(runes), units) {
				return nil, errors.New("invalid WebKit surrogate pair")
			}
			values[row.Key] = string(runes)
		case "text":
			if !utf8.Valid(raw) {
				return nil, errors.New("invalid WebKit text")
			}
			values[row.Key] = string(raw)
		default:
			return nil, fmt.Errorf("unsupported WebKit value for %s", row.Key)
		}
	}
	return values, nil
}
