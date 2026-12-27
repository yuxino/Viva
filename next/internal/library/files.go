// Package library manages local Markdown workspaces. Paths crossing its API are
// slash-separated and relative to the explicitly opened workspace.
package library

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	MaxDocumentBytes = 10 << 20
	maxDepth         = 64
	maxEntries       = 50_000
	bom              = "\xef\xbb\xbf"
)

var (
	ErrConflict       = errors.New("the document changed on disk")
	ErrInvalidPath    = errors.New("invalid workspace path")
	ErrTooLarge       = errors.New("file exceeds size limit")
	ErrEncoding       = errors.New("expected a UTF-8 text document")
	ErrWorkspaceLimit = errors.New("workspace scan limit reached")
)

type Library struct {
	root, state *os.Root
	workspaceID string
}

type Document struct {
	Path, Text, Revision string
	// HistoryWarning means the document was saved but its separate history
	// store could not be updated. Retrying the write is not necessary.
	HistoryWarning bool
	// A known empty template means LF without BOM, including when restoring
	// an empty snapshot over a document that has a BOM.
	format    string
	formatSet bool
	hasBOM    bool
}

// EditorText carries per-line endings into the editor's undo stack. The
// signature is not editable content. Always use the current text: a copy
// can have a new body while inheriting the source document's separators.
func (d Document) EditorText() string { return encode(d.Text, d.format) }

// WithLineEndings takes the editor's separators, leaving the signature and
// optimistic write revision alone. One line gives no new format information.
func (d Document) WithLineEndings(body string) Document {
	if strings.ContainsAny(body, "\r\n") {
		d.format, d.formatSet = formatTemplate(body), true
	}
	return d
}

// EncodedText applies this document’s line endings and BOM to a recovery draft.
func (d Document) EncodedText(text string) string {
	body := encode(text, d.format)
	if d.hasBOM {
		return bom + body
	}
	return body
}

// CopyAs prepares a create-only draft with the source document's BOM and
// line endings. The source need not still exist when the copy is saved.
func (d Document) CopyAs(name, text string) Document {
	return Document{Path: name, Text: text}.WithFormat(d)
}

// WithFormat takes the source's encoding without changing the destination's
// text, path or revision guard. Save remains an explicit operation.
func (d Document) WithFormat(source Document) Document {
	d.format, d.formatSet, d.hasBOM = source.format, true, source.hasBOM
	return d
}

// SameFormat compares the BOM and newline style independently of the text.
// For mixed line endings, the order of separators matters.
func (d Document) SameFormat(other Document) bool {
	return d.hasBOM == other.hasBOM && d.SameEndings(other)
}

// SameEndings ignores the UTF-8 signature, which never belongs to the buffer.
func (d Document) SameEndings(other Document) bool {
	a, b := d.format, other.format
	if a == b {
		return true
	}
	for {
		left, nextA := nextEnding(a)
		right, nextB := nextEnding(b)
		if left != right {
			return false
		}
		if left == "" {
			return true
		}
		a, b = nextA, nextB
	}
}

// Open never discovers another app's settings. stateDir is a private directory
// supplied by the caller and must not be shared with the old application.
func Open(root, stateDir string) (*Library, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(stateDir) {
		return nil, ErrInvalidPath
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	workspace, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	state, err := openState(stateDir)
	if err != nil {
		workspace.Close()
		return nil, err
	}
	return &Library{workspace, state, WorkspaceHistoryKey(canonical)}, nil
}

func openState(name string) (*os.Root, error) {
	if err := os.MkdirAll(name, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, ErrInvalidPath
	}
	return os.OpenRoot(name)
}

func (l *Library) Close() error {
	return errors.Join(l.root.Close(), l.state.Close())
}

func ignored(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "target", "dist", "build", "out", "coverage", "vendor", "deriveddata":
		return true
	}
	return false
}

func validPath(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || strings.Count(name, "/") >= maxDepth {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if ignored(part) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

func documentPath(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx", ".txt":
		return validPath(name)
	}
	return false
}

// os.Root anchors each operation to an open directory handle. It permits
// in-root symlinks by default, so check every component and bind the opened
// directory to the entry we actually inspected.
func openDir(root *os.Root, name string, create bool) (*os.Root, error) {
	dir, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if name == "." {
		return dir, nil
	}
	for part := range strings.SplitSeq(name, "/") {
		child, err := openChild(dir, part, create)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = child
	}
	return dir, nil
}

func openChild(parent *os.Root, name string, create bool) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if create && errors.Is(err, fs.ErrNotExist) {
		if err = parent.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		info, err = parent.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrInvalidPath
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if !sameDirectory(child, info) {
		child.Close()
		return nil, ErrConflict
	}
	return child, nil
}

func sameDirectory(dir *os.Root, want fs.FileInfo) bool {
	got, err := dir.Stat(".")
	return err == nil && os.SameFile(got, want)
}

func (l *Library) directory(name string) (*os.Root, error) {
	info, err := os.Lstat(l.root.Name())
	if err != nil || !sameDirectory(l.root, info) {
		return nil, ErrConflict
	}
	return openDir(l.root, name, false)
}

func (l *Library) checkParent(dir *os.Root, name string) error {
	current, err := l.directory(path.Dir(name))
	if err != nil {
		return ErrConflict
	}
	defer current.Close()
	info, err := current.Stat(".")
	if err != nil || !sameDirectory(dir, info) {
		return ErrConflict
	}
	return nil
}

func readFile(dir *os.Root, name string, limit int64) (string, fs.FileInfo, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return "", nil, err
	}
	if !st.Mode().IsRegular() {
		return "", nil, ErrInvalidPath
	}
	if st.Size() > limit {
		return "", nil, ErrTooLarge
	}
	file, err := dir.Open(name)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", nil, err
	}
	if !os.SameFile(opened, st) {
		return "", nil, ErrConflict
	}
	var b strings.Builder
	b.Grow(int(st.Size()))
	buffer := make([]byte, min(st.Size()+1, 32<<10))
	if _, err = io.CopyBuffer(&b, io.LimitReader(file, st.Size()+1), buffer); err != nil {
		return "", nil, err
	}
	if int64(b.Len()) > limit {
		return "", nil, ErrTooLarge
	}
	after, err := dir.Lstat(name)
	if err != nil || !os.SameFile(st, after) || st.Size() != int64(b.Len()) || st.Size() != after.Size() || !st.ModTime().Equal(after.ModTime()) {
		return "", nil, ErrConflict
	}
	return b.String(), st, nil
}

func validText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, '\x00')
}

func normalize(text string) string {
	if !strings.Contains(text, "\r") {
		return text
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// Only a mixed file needs its original text for commonTail. Uniform files
// keep a compact template, avoiding a second full copy of CRLF documents.
func formatTemplate(body string) string {
	if !strings.Contains(body, "\r") {
		return ""
	}
	if !strings.Contains(body, "\n") {
		return "\r"
	}
	if n := strings.Count(body, "\r\n"); n == strings.Count(body, "\r") && n == strings.Count(body, "\n") {
		return "\r\n"
	}
	return body
}

func (d Document) withRawText(raw string) Document {
	body, hasBOM := strings.CutPrefix(raw, bom)
	d.Text = normalize(body)
	d.format, d.formatSet, d.hasBOM = formatTemplate(body), true, hasBOM
	return d
}

// Only a fresh read infers a signature. While editing, a leading U+FEFF can
// be user text. A single-line save also has no evidence of a new line style.
func (l *Library) savedDocument(d Document, raw string, st fs.FileInfo) Document {
	d.Revision = l.revision(d.Path, raw, st)
	d.HistoryWarning = false
	d.Text = normalize(d.Text)
	if strings.Contains(d.Text, "\n") {
		body := raw
		if d.hasBOM {
			body = strings.TrimPrefix(raw, bom)
		}
		d.format = formatTemplate(body)
	}
	return d
}

func nextEnding(s string) (separator, rest string) {
	i := strings.IndexAny(s, "\r\n")
	if i < 0 {
		return "", ""
	}
	end := i + 1
	if strings.HasPrefix(s[i:], "\r\n") {
		end++
	}
	return s[i:end], s[end:]
}

// Preserve individual line separators, including mixed LF/CRLF files.
// New lines after the last original line use the first style.
func encode(text, original string) string {
	text = normalize(text)
	if !strings.Contains(original, "\r") {
		return text
	}
	if original == "\r" || original == "\r\n" {
		return strings.ReplaceAll(text, "\n", original)
	}
	style, _ := nextEnding(original)
	var b strings.Builder
	b.Grow(len(text))
	// On insertion or deletion, retain the untouched trailing lines in
	// their original order, rather than shifting each separator by one.
	suffix := ""
	if strings.Count(text, "\n") != strings.Count(original, "\n")+strings.Count(original, "\r")-strings.Count(original, "\r\n") {
		left, right := commonTail(text, original)
		suffix = original[right:]
		original, text = original[:right], text[:left]
	}
	for line := range strings.SplitAfterSeq(text, "\n") {
		if !strings.HasSuffix(line, "\n") {
			b.WriteString(line)
			continue
		}
		b.WriteString(strings.TrimSuffix(line, "\n"))
		sep, rest := nextEnding(original)
		original = rest
		if sep == "" {
			sep = style
		}
		// Deleting the last character between a legacy CR and LF must not
		// accidentally fuse two logical line breaks into a single CRLF.
		if sep == "\n" && strings.HasSuffix(b.String(), "\r") {
			b.WriteByte('\r')
		}
		b.WriteString(sep)
	}
	if strings.HasPrefix(suffix, "\n") && strings.HasSuffix(b.String(), "\r") {
		b.WriteByte('\r')
	}
	b.WriteString(suffix)
	return b.String()
}

// A mixed template contains the original body. Uniform templates are
// empty (LF), CR or CRLF.
func (d Document) MixedEndings() bool {
	return d.format != "" && d.format != "\r" && d.format != "\r\n"
}

func commonTail(text, raw string) (int, int) {
	i, j := len(text), len(raw)
	for a, b := i, j; a > 0 && b > 0; {
		a--
		b--
		if text[a] == '\n' {
			if raw[b] == '\n' && b > 0 && raw[b-1] == '\r' {
				b--
			}
			if raw[b] != '\n' && raw[b] != '\r' {
				break
			}
		} else if text[a] != raw[b] {
			break
		}
		if b == 0 || raw[b-1] == '\n' || raw[b-1] == '\r' {
			// A joined line still ends in the original second line.
			// Keep that whole suffix, including its separator.
			if a == 0 || text[a-1] == '\n' || text[a] != '\n' {
				i, j = a, b
			}
		}
	}
	return i, j
}

// Avoid a second document-sized allocation for each hash computation.
func hashText(w io.Writer, text string) {
	const chunk = 32 << 10
	if len(text) <= chunk {
		io.WriteString(w, text)
		return
	}
	buffer := make([]byte, chunk)
	for len(text) > 0 {
		n := copy(buffer, text)
		w.Write(buffer[:n])
		text = text[n:]
	}
}

func (l *Library) revision(name, raw string, st fs.FileInfo) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00%d\x00", l.workspaceID, name, st.ModTime().UnixNano(), st.Size())
	hashText(h, raw)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (l *Library) document(name, raw string, st fs.FileInfo) Document {
	return Document{Path: name, Revision: l.revision(name, raw, st)}.withRawText(raw)
}

func (l *Library) Read(name string) (Document, error) {
	if !documentPath(name) {
		return Document{}, ErrInvalidPath
	}
	dir, err := l.directory(path.Dir(name))
	if err != nil {
		return Document{}, err
	}
	defer dir.Close()
	raw, st, err := readFile(dir, path.Base(name), MaxDocumentBytes)
	if err != nil {
		return Document{}, err
	}
	if !validText(raw) {
		return Document{}, ErrEncoding
	}
	return l.document(name, raw, st), nil
}

func (l *Library) current(dir *os.Root, doc Document) (string, fs.FileInfo, error) {
	raw, st, err := readFile(dir, path.Base(doc.Path), MaxDocumentBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, ErrConflict
	}
	if err != nil {
		return "", nil, err
	}
	if l.revision(doc.Path, raw, st) != doc.Revision {
		return "", nil, ErrConflict
	}
	if st.Mode().Perm()&0222 == 0 {
		return "", nil, fs.ErrPermission
	}
	return raw, st, nil
}

// Save creates only when Revision is empty. The old file remains intact until
// flushing the sibling temporary file and validating the destination again.
func (l *Library) Save(doc Document) (Document, error) {
	if !documentPath(doc.Path) {
		return doc, ErrInvalidPath
	}
	if len(doc.Text) > MaxDocumentBytes {
		return doc, ErrTooLarge
	}
	if !validText(doc.Text) {
		return doc, ErrEncoding
	}
	lock, err := l.writeLock()
	if err != nil {
		return doc, err
	}
	defer lock.Close()
	dir, err := l.directory(path.Dir(doc.Path))
	if err != nil {
		return doc, err
	}
	defer dir.Close()
	create := doc.Revision == ""
	old := ""
	mode := fs.FileMode(0600)
	var before fs.FileInfo
	if !create {
		old, before, err = l.current(dir, doc)
		if err != nil {
			return doc, err
		}
		mode = before.Mode().Perm()
	}
	if !doc.formatSet {
		doc = doc.WithFormat(Document{}.withRawText(old))
	}
	raw := doc.EncodedText(doc.Text)
	if len(raw) > MaxDocumentBytes {
		return doc, ErrTooLarge
	}
	if !create && old == raw {
		return l.savedDocument(doc, raw, before), nil
	}
	name := path.Base(doc.Path)
	err = writeAtomicWithSource(dir, name, raw, mode, create, before, func() error {
		if err := l.checkParent(dir, doc.Path); err != nil {
			return err
		}
		if !create {
			_, now, err := l.current(dir, doc)
			if err != nil {
				return err
			}
			if !os.SameFile(before, now) || before.Mode() != now.Mode() {
				return ErrConflict
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrExist) {
		return doc, errors.Join(ErrConflict, fs.ErrExist)
	}
	if err != nil {
		return doc, err
	}
	if err = l.checkParent(dir, doc.Path); err != nil {
		return doc, err
	}
	persisted, info, err := readFile(dir, name, MaxDocumentBytes)
	if err != nil {
		return doc, err
	}
	if persisted != raw {
		return doc, ErrConflict
	}
	saved := l.savedDocument(doc, raw, info)
	saved.HistoryWarning = l.record(doc.Path, old, raw, create) != nil
	return saved, nil
}

// A create-only commit cannot overwrite a file another application created
// after the picker closed. A replace commit is guarded by the revision check.
func writeAtomic(dir *os.Root, name, raw string, mode fs.FileMode, create bool, check func() error) error {
	return writeAtomicWithSource(dir, name, raw, mode, create, nil, check)
}

func writeAtomicWithSource(dir *os.Root, name, raw string, mode fs.FileMode, create bool, before fs.FileInfo, check func() error) error {
	temp := ".viva-" + rand.Text() + ".tmp"
	f, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	st, statErr := f.Stat()
	if statErr != nil {
		f.Close()
		return statErr
	}
	defer func() {
		if current, err := dir.Lstat(temp); err == nil && os.SameFile(st, current) {
			_ = dir.Remove(temp)
		}
	}()
	if _, err = f.WriteString(raw); err == nil && mode != 0600 {
		err = f.Chmod(mode)
	}
	if err == nil && before != nil && !create {
		err = preserveFinderMetadata(dir, name, before, f)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if check != nil {
		if err = check(); err != nil {
			return err
		}
	}
	current, err := dir.Lstat(temp)
	if err != nil || !os.SameFile(st, current) {
		return ErrConflict
	}
	if create {
		err = renameNew(dir, temp, name, st)
	} else {
		err = dir.Rename(temp, name)
	}
	if err == nil {
		syncDir(dir)
	}
	return err
}

func syncDir(dir *os.Root) {
	if file, err := dir.Open("."); err == nil {
		_ = file.Sync()
		_ = file.Close()
	}
}

func (l *Library) writeLock() (*os.File, error) {
	const name = ".document-writes.lock"
	f, err := l.state.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	entry, entryErr := l.state.Lstat(name)
	if err != nil || entryErr != nil || !entry.Mode().IsRegular() || !os.SameFile(st, entry) {
		f.Close()
		return nil, ErrInvalidPath
	}
	if err = lockExclusive(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
