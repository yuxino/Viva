package main

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
)

// A private Markdown file, never a replacement for the workspace file.
// Keep an earlier unresolved round until the writer reviews it.
type inputCopy struct {
	name   string
	digest [32]byte
	size   int64
}

func (a *session) observeInput(t *tab, ev ui.InputEvent) {
	prev := t.input
	commit := ev.Kind == ui.InputText && t.st.Composing() && prev != nil && prev.active
	t.observeReplacement(ev)
	if commit && t.input == prev.earlier {
		// OnEdit observes the completed edit. An identical literal commit may
		// change no bytes, so also check after this input turn.
		t.committing = prev
		a.post(func() {
			if t.committing == prev {
				a.finishInput(t)
			}
		})
	} else if d := t.input; d != nil && d != prev && d.active {
		t.committing = nil
		if t.modified() || t.backupFailed {
			a.checkpointInput(t, d)
		}
	}
}

func (a *session) finishInput(t *tab) {
	if t.committing == nil || t.st.Composing() {
		return
	}
	t.committing = nil
	if a.closed || !a.touch(t) {
		return
	}
	if t.modified() || t.backupFailed {
		a.checkpointInput(t, nil)
	} else if t.input == nil {
		a.forgetInput(t)
	}
}

func (t *tab) pendingInput() bool {
	return t.input != nil && (t.st.Composing() || t.input.preeditAt == t.st.Buffer.Version())
}

func (a *session) checkpointInput(t *tab, owner *inputDraft) {
	err := a.persistInput(t, owner)
	wasFailed := t.backupFailed
	t.backupFailed = err != nil
	if err != nil {
		a.say(a.t("Draft backup failed. Save to retry.", "草稿备份失败，请保存以重试。"))
	} else if wasFailed {
		a.say(a.t("Draft backup restored.", "草稿备份已恢复。"))
	}
	if wasFailed != t.backupFailed {
		a.bump()
	}
}

func (t *tab) persistRounds(root *os.Root, owner *inputDraft, verify bool) error {
	var failures []error
	for d := t.input; d != nil; d = d.earlier {
		if !verify && d != owner {
			continue
		}
		name, e := t.storeSnapshot(root, d.format, d.before)
		if e != nil {
			failures = append(failures, e)
			continue
		}
		d.copyName = name
	}
	return errors.Join(failures...)
}

func (a *session) persistInput(t *tab, owner *inputDraft) error {
	root, err := a.recoveryArea()
	if err != nil {
		return err
	}
	defer root.Close()
	err = t.persistRounds(root, owner, t.backupFailed)
	var name string
	if owner == nil && !t.pendingInput() && t.modified() {
		var currentErr error
		name, currentErr = t.storeSnapshot(root, t.draft(), t.st.Buffer.Snapshot())
		err = errors.Join(err, currentErr)
	}
	// Never retire anything after a partial write.
	if err != nil {
		return err
	}
	keep := map[string]bool{name: true}
	for d := t.input; d != nil; d = d.earlier {
		keep[d.copyName] = true
	}
	a.pruneInput(t, root, keep)
	return nil
}

// Plain LF snapshots already contain the required bytes. Borrow their
// immutable chunks rather than constructing a full second document.
func (t *tab) storeSnapshot(root *os.Root, format library.Document, body editor.Snapshot) (string, error) {
	size := int64(body.Len())
	var parts []string
	if format.SameFormat(library.Document{}) {
		body.Chunks(0, body.Len(), func(s string) bool { parts = append(parts, s); return true })
	} else {
		raw := format.EncodedText(body.String())
		parts = []string{raw}
		size = int64(len(raw))
	}
	sum := inputDigest(parts...)
	if name := t.findInputCopy(root, sum, size); name != "" {
		return name, nil
	}
	name := filepath.Base(t.doc.Path)
	if len(name) > 160 {
		name = "Draft.md"
	}
	name = time.Now().Format("20060102-150405-") + rand.Text() + "-" + name
	if err := writeRecovery(root, name, parts...); err != nil {
		return "", err
	}
	t.backups = append(t.backups, inputCopy{name, sum, size})
	return name, nil
}

func inputDigest(parts ...string) [32]byte {
	h := sha256.New()
	buf := make([]byte, 32<<10)
	for _, part := range parts {
		for len(part) > 0 {
			n := copy(buf, part)
			h.Write(buf[:n])
			part = part[n:]
		}
	}
	return [32]byte(h.Sum(nil))
}

func (t *tab) findInputCopy(root *os.Root, sum [32]byte, size int64) string {
	for _, b := range t.backups {
		if b.size == size && b.digest == sum && b.unchanged(root) {
			return b.name
		}
	}
	return ""
}

func (a *session) forgetInput(t *tab) {
	t.backupFailed = false
	if len(t.backups) == 0 {
		return
	}
	root, err := a.recoveryArea()
	if err != nil {
		a.failure(err)
		return
	}
	defer root.Close()
	a.pruneInput(t, root, nil)
}

// Only this tab's own files qualify. Never collect files left by a
// previous session, or anything a reader has since edited.
func (a *session) pruneInput(t *tab, root *os.Root, keep map[string]bool) {
	next := t.backups[:0]
	for _, b := range t.backups {
		if keep[b.name] {
			next = append(next, b)
			continue
		}
		if !b.unchanged(root) {
			continue
		}
		if err := root.Remove(b.name); err != nil {
			a.failure(err)
			next = append(next, b)
		}
	}
	for i := len(next); i < len(t.backups); i++ {
		t.backups[i] = inputCopy{}
	}
	t.backups = next
}

func (b inputCopy) unchanged(root *os.Root) bool {
	info, err := root.Lstat(b.name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != b.size {
		return false
	}
	f, err := root.Open(b.name)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, b.size+1))
	return err == nil && n == b.size && [32]byte(h.Sum(nil)) == b.digest
}
