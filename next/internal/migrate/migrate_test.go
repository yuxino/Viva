package migrate

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/yuxino/Viva/next/internal/library"
)

func write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func encoded(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func preferences(t *testing.T, ws string) map[string]string {
	return map[string]string{
		"viva.session.v2": encoded(t, map[string]any{
			"lastWorkspacePath":  ws,
			"openDocuments":      []string{"notes.md", "日记/🌱.md"},
			"activeDocumentPath": "日记/🌱.md",
			"recentWorkspaces":   []map[string]any{{"path": ws, "name": "日记", "lastOpenedAt": 1700000000000}},
			"viewMode":           "split", "sidebarVisible": false,
		}),
		"viva.theme": "dark", "viva.language": "zh-Hans", "viva.sidebarWidth": "242.25", "viva.splitPosition": "43.5",
		"viva.background.settings.v1": `{"version":1,"source":"custom","blur":8,"opacity":0.17,"fit":"cover","position":"center","customImage":{"id":"custom-1","name":"背景.jpg","mediaType":"image/webp","width":1600,"height":900,"bytes":4419,"updatedAt":1700000000011}}`,
	}
}

// Construct the on-disk fixture independently of library.HistoryKey and
// library.Version, using the Rust producer's exact domain string and JSON keys.
func legacy(t *testing.T, backup, ws, file, body string) string {
	t.Helper()
	hash := func(scope, text string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte("viva-history-v1\x00"+scope+"\x00"+text)))
	}
	id := hash("content", body)
	dir := filepath.Join(backup, "document-history-v1", hash("workspace", ws), hash("document", file))
	base := filepath.Join(dir, id)
	write(t, base+".snapshot", body)
	write(t, base+".json", fmt.Sprintf(`{"versionId":"%s","createdAtMs":1700000000123,"sizeBytes":%d}`, id, len(body)))
	return base
}

func TestPreviewImportLoadRestoreAndSwitchBack(t *testing.T) {
	tmp := t.TempDir()
	backup := filepath.Join(tmp, "Viva Backup")
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && !strings.HasPrefix(ws, `\\?\`) {
		ws = `\\?\` + ws
	}
	const path = "日记/🌱.md"
	const current = "当前\n"
	const archived = "过去 🌱\r\n"
	write(t, filepath.Join(ws, path), current)
	base := legacy(t, backup, ws, path, archived)
	old := encoded(t, preferences(t, ws))
	write(t, filepath.Join(backup, settingsFile), old)
	write(t, filepath.Join(backup, historyDir, ".process.lock"), "do not copy")
	write(t, filepath.Join(backup, "unrelated.txt"), "private")
	dest := filepath.Join(tmp, "new")
	plan, err := Inspect(backup)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.Summary
	if p.Workspace != ws || p.ActiveDocument != path || !reflect.DeepEqual(p.OpenDocuments, []string{"notes.md", path}) ||
		p.ViewMode != "split" || p.SidebarVisible || p.SidebarWidth != 242.25 || p.SplitPosition != 43.5 || p.Theme != "dark" || p.Language != "zh-Hans" ||
		!p.HasCustomBackground || len(p.RecentWorkspaces) != 1 || p.Versions != 1 || p.Bytes != int64(len(archived)) {
		t.Fatalf("preview mismatch: %+v", p)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("preview created destination")
	}
	if err := plan.Apply(dest); err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(dest); !errors.Is(err, fs.ErrExist) {
		t.Errorf("collision: %v", err)
	}
	got, err := Load(dest)
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("profile: %+v %v", got, err)
	}
	for _, skip := range []string{"unrelated.txt", historyDir + "/.process.lock"} {
		if _, err := os.Stat(filepath.Join(dest, skip)); !os.IsNotExist(err) {
			t.Fatalf("copied %s", skip)
		}
	}
	lib, err := library.Open(ws, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	doc, err := lib.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	versions, err := lib.History(path)
	if err != nil || len(versions) != 1 || versions[0].CreatedAtMS != 1700000000123 || versions[0].ID != filepath.Base(base) {
		t.Fatalf("history mismatch: %+v %v", versions, err)
	}
	draft, err := lib.Restore(doc, versions[0].ID)
	if err != nil || draft.Text != "过去 🌱\n" || draft.Revision != doc.Revision {
		t.Fatalf("draft mismatch: %+v %v", draft, err)
	}
	if content(t, filepath.Join(ws, path)) != current || content(t, base+".snapshot") != archived || content(t, filepath.Join(backup, settingsFile)) != old {
		t.Fatal("original changed")
	}
	fresh, err := library.Open(ws, filepath.Join(tmp, "other"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if versions, err := fresh.History(path); err != nil || len(versions) != 0 {
		t.Fatal("profile switch leaked history")
	}
}

func TestStalePreviewRefusesImport(t *testing.T) {
	for _, mutation := range []string{"settings", "history", "directory", "metadata"} {
		t.Run(mutation, func(t *testing.T) {
			tmp := t.TempDir()
			src := filepath.Join(tmp, "source")
			base := legacy(t, src, "/notes", "example.md", "first")
			write(t, filepath.Join(src, settingsFile), `{"viva.theme":"dark"}`)
			p, err := Inspect(src)
			if err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "settings":
				write(t, filepath.Join(src, settingsFile), `{"viva.theme":"light"}`)
			case "history":
				legacy(t, src, "/notes", "example.md", "second")
			case "directory":
				if err = os.Rename(src, src+".old"); err != nil {
					t.Fatal(err)
				}
				legacy(t, src, "/notes", "example.md", "first")
				write(t, filepath.Join(src, settingsFile), `{"viva.theme":"dark"}`)
			case "metadata":
				write(t, base+".json", strings.Replace(content(t, base+".json"), "0123", "0124", 1))
			}
			dest := filepath.Join(tmp, "new")
			if err := p.Apply(dest); err == nil {
				t.Fatal("accepted a stale preview")
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("partial import")
			}
			stages, _ := filepath.Glob(filepath.Join(tmp, ".viva-import-*"))
			if len(stages) != 0 {
				t.Fatal("staging data left over")
			}
		})
	}
}

func TestRejectsInvalidHistory(t *testing.T) {
	for _, fault := range []string{"digest", "metadata", "utf8", "missing", "symlink", "directory link", "metadata mismatch", "oversize", "opaque"} {
		t.Run(fault, func(t *testing.T) {
			src := t.TempDir()
			body := "test"
			if fault == "utf8" {
				body = "\xff"
			}
			base := legacy(t, src, "/notes", "example.md", body)
			switch fault {
			case "digest":
				write(t, base+".snapshot", "tost")
			case "metadata":
				write(t, base+".json", `{}`)
			case "missing":
				if err := os.Remove(base + ".snapshot"); err != nil {
					t.Fatal(err)
				}
			case "symlink", "directory link":
				name := base + ".snapshot"
				if fault == "directory link" {
					name = filepath.Dir(base)
				}
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.Rename(name, outside); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, name); err != nil {
					if runtime.GOOS == "windows" {
						t.Skip("no Windows symlink privileges")
					}
					t.Fatal(err)
				}
			case "metadata mismatch":
				write(t, base+".json", strings.Replace(content(t, base+".json"), "Bytes\":4", "Bytes\":3", 1))
			case "oversize":
				if err := os.Truncate(base+".snapshot", library.MaxDocumentBytes+1); err != nil {
					t.Fatal(err)
				}
			case "opaque":
				write(t, filepath.Join(src, historyDir, "unknown"), "test")
			}
			if _, err := Inspect(src); err == nil {
				t.Fatal("accepted bad backup")
			}
		})
	}
}

func TestPathsFormatsAndCollisions(t *testing.T) {
	for _, p := range []string{"../escape.md", "/abs.md", "a/../b.md", "a\\b.md", "C:/test.md", ".secret.md", "file.txt/target/c.md", "b.exe", "nested/.a/file.md", "\x00.md", "sub./note.md"} {
		if validDocument(p) {
			t.Errorf("unsafe path %q", p)
		}
	}
	for _, p := range []string{"../notes", "/a/../b", `\\host\share`, "/a\x01b", "https://h"} {
		if validWorkspace(p) {
			t.Errorf("unsafe workspace %q", p)
		}
	}
	if !validWorkspace(`\\?\C:\notes\文件`) {
		t.Fatal("valid Windows workspace rejected")
	}
	for _, payload := range []string{`{}`, `{"viva.theme":"dark","viva.theme":"light"}`, `{"token":"foreign"}`, `{"viva.theme":"cyan"}`, `{"viva.language":"unknown"}`, `{"viva.sidebarWidth":"NaN"}`, `{"viva.session.v2":"{\"openDocuments\":[\"a.md\"]}"}`} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, settingsFile), payload)
		if _, err := Inspect(dir); err == nil {
			t.Errorf("accepted %s", payload)
		}
	}
	src := t.TempDir()
	legacy(t, src, "/notes", "example.md", "")
	p, err := Inspect(src)
	if err != nil || p.Summary.Workspace != "" || p.Summary.ViewMode != "live" || p.Summary.Theme != "system" || !p.Summary.SidebarVisible || p.Summary.Versions != 1 {
		t.Fatalf("history-only backup: %+v %v", p, err)
	}
	if err := p.Apply(filepath.Join(src, "nested")); err == nil {
		t.Fatal("wrote inside source")
	}
	dst := t.TempDir()
	if err := p.Apply(dst); !errors.Is(err, fs.ErrExist) {
		t.Errorf("existing directory: %v", err)
	}
	file := filepath.Join(dst, "occupied")
	write(t, file, "unchanged")
	if err := p.Apply(file); !errors.Is(err, fs.ErrExist) || content(t, file) != "unchanged" {
		t.Fatal("replaced an existing file")
	}
}

func TestOfflineWebKitExport(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("WebKit export is Mac only")
	}
	src := t.TempDir()
	db := filepath.Join(src, sqliteFile)
	want := preferences(t, "/Notes/🌱")
	sql := `CREATE TABLE ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB NOT NULL ON CONFLICT FAIL); INSERT INTO ItemTable VALUES ('foreign', 'do not copy');`
	for key, v := range want {
		data, err := binary.Append(nil, binary.LittleEndian, utf16.Encode([]rune(v)))
		if err != nil {
			t.Fatal(err)
		}
		sql += fmt.Sprintf("INSERT INTO ItemTable VALUES ('%s', X'%x');", key, data)
	}
	if out, err := exec.Command("/usr/bin/sqlite3", "-init", "/dev/null", db, sql).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	original := content(t, db)
	data, err := ExportSettings(src)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err = json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("keys changed: %+v %v", got, err)
	}
	p, err := Inspect(src)
	if err != nil || p.Summary.Workspace != "/Notes/🌱" {
		t.Fatalf("raw WebKit backup: %+v %v", p, err)
	}
	dest := filepath.Join(t.TempDir(), "imported")
	if err := p.Apply(dest); err != nil {
		t.Fatal(err)
	}
	if content(t, db) != original {
		t.Fatal("touched original database")
	}
	if entries, err := os.ReadDir(src); err != nil || len(entries) != 1 {
		t.Fatal("created SQLite sidecars in source")
	}
	if _, err := os.Stat(filepath.Join(dest, sqliteFile)); !os.IsNotExist(err) {
		t.Fatal("retained foreign database")
	}
}

func TestConcurrentApplyCreatesOneCompleteProfile(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, settingsFile), encoded(t, preferences(t, "/workspace")))
	plan, err := Inspect(src)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "import")
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() { <-start; done <- plan.Apply(dest) }()
	}
	close(start)
	a, b := <-done, <-done
	if (a == nil) == (b == nil) {
		t.Fatalf("want a single successful import: %v %v", a, b)
	}
	if p, err := Load(dest); err != nil || !reflect.DeepEqual(p, plan.Summary) {
		t.Fatal(p, err)
	}
	// A racing process may claim an empty directory after preview.
	if err := publish(t.TempDir(), t.TempDir()); err == nil {
		t.Fatal("replaced an empty directory")
	}
}

func TestMissingSizeIsNotAnEmptyVersion(t *testing.T) {
	src := t.TempDir()
	base := legacy(t, src, "/workspace", "empty.md", "")
	write(t, base+".json", fmt.Sprintf(`{"versionId":"%s","createdAtMs":1}`, filepath.Base(base)))
	if _, err := Inspect(src); err == nil {
		t.Fatal("accepted missing sizeBytes")
	}
}

func TestRejectsLinkedBackupEvenWithTrailingSeparator(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, settingsFile), `{"viva.theme":"light"}`)
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(src, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("no Windows symlink privileges")
		}
		t.Fatal(err)
	}
	if _, err := Inspect(link + string(os.PathSeparator)); err == nil {
		t.Fatal("accepted linked directory")
	}
}

func TestImportedSettingsRemainSeparateFromDiskPaths(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	settings := preferences(t, filepath.Join(dir, "not-a-real-folder"))
	write(t, filepath.Join(src, settingsFile), encoded(t, settings))
	p, err := Inspect(src)
	if err != nil {
		t.Fatal(err)
	}
	p.Summary.Workspace = "/overridden"
	dest := filepath.Join(dir, "new")
	if err = p.Apply(dest); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dest)
	if err != nil || got.Workspace != filepath.Join(dir, "not-a-real-folder") {
		t.Fatal(got, err)
	}
	if _, err = os.Stat(got.Workspace); !os.IsNotExist(err) {
		t.Fatal("followed a stored path")
	}
	if err = os.Remove(filepath.Join(dest, receiptFile)); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(dest); err == nil {
		t.Fatal("accepted incomplete import")
	}
}
