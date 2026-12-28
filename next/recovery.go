package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/yuxino/Viva/next/internal/library"
)

func (t *tab) modified() bool { return t.formatDraft != nil || t.st.Buffer.Modified() }
func (t *tab) draft() library.Document {
	if t.formatDraft != nil {
		d := t.doc.WithFormat(*t.formatDraft)
		if t.formatDraft.MixedEndings() {
			return mappedEndings(d, *t.formatDraft, t.breaks.edits[t.breaks.staged:])
		}
		return d
	}
	if t.endingSource != nil && !t.breaks.native() {
		return mappedEndings(t.doc, *t.endingSource, t.breaks.edits)
	}
	// A mixed file can temporarily become uniform or one line. Its undo
	// stack still owns the exact separators of the deleted lines.
	if t.bufferEndings || t.breaks.native() {
		var body strings.Builder
		_, _ = t.st.Buffer.Snapshot().WriteTo(&body)
		return t.doc.WithLineEndings(body.String())
	}
	return t.doc
}
func (a *session) recoveryRoot() string { return filepath.Join(a.base, "Recovered") }

func (a *session) recoveryArea() (*os.Root, error) {
	base, err := os.OpenRoot(a.base)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if err := base.Mkdir("Recovered", 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := base.Lstat("Recovered")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("recovery path is not a directory")
	}
	return base.OpenRoot("Recovered")
}
func writeRecovery(dir *os.Root, name string, parts ...string) error {
	tmp := ".writing-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if len(parts) == 1 {
		_, err = f.WriteString(parts[0])
	} else {
		w := bufio.NewWriterSize(f, 64<<10)
		for _, part := range parts {
			if _, err = w.WriteString(part); err != nil {
				break
			}
		}
		if err == nil {
			err = w.Flush()
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = dir.Rename(tmp, name)
	}
	if err != nil {
		_ = dir.Remove(tmp)
	}
	return err
}

// System shutdown cannot be delayed for an async dialog. Never write into the workspace.
func (a *session) rescue() error {
	if a.pendingCopy == nil && !slices.ContainsFunc(a.tabs, func(t *tab) bool { return t.dirty() }) {
		return nil
	}
	root, err := a.recoveryArea()
	if err != nil {
		return err
	}
	defer root.Close()
	var dir *os.Root
	defer func() {
		if dir != nil {
			dir.Close()
		}
	}()
	var failures []error
	write := func(i int, path, contents string) bool {
		// An existing checkpoint may already cover every dirty tab.
		if dir == nil {
			id := time.Now().Format("20060102-150405-") + rand.Text()
			if e := root.Mkdir(id, 0700); e != nil {
				failures = append(failures, e)
				return false
			}
			child, e := root.OpenRoot(id)
			if e != nil {
				failures = append(failures, e)
				return false
			}
			dir = child
		}
		name := fmt.Sprintf("%03d-%s", i+1, filepath.Base(path))
		if len(name) > 220 {
			name = fmt.Sprintf("%03d-recovered.md", i+1)
		}
		err := writeRecovery(dir, name, contents)
		if err != nil {
			failures = append(failures, err)
		}
		return err == nil
	}
	n := a.pendingCopy
	for i, t := range a.tabs {
		if !t.dirty() {
			continue
		}
		// Rescue every unresolved draft independently. A failure on one
		// draft must not suppress any later attempt or remove a prior copy.
		if e := t.persistRounds(root, nil, true); e != nil {
			failures = append(failures, e)
		}
		if t.pendingInput() {
			continue
		}
		raw := t.draft().EncodedText(t.st.Buffer.String())
		saved := t.findInputCopy(root, inputDigest(raw), int64(len(raw))) != "" || write(i, t.doc.Path, raw)
		if saved && n != nil && t == n.tab && t.st.Buffer.Version() == n.snapshot.Version() && t.draft() == n.source {
			n = nil // The same draft is already covered by the tab.
		}
	}
	if n != nil {
		write(len(a.tabs), "copy-"+filepath.Base(n.source.Path), n.source.EncodedText(n.snapshot.String()))
	}
	return errors.Join(failures...)
}
func (a *session) quitNext() {
	if a.closed {
		return
	}
	a.quitting = false
	if a.copyBlocked() {
		return
	}
	if a.busy || a.importing {
		a.say(a.t("Try again when the current operation finishes.", "当前操作完成后再退出。"))
		return
	}
	for _, t := range a.tabs {
		if t.saving || t.st.Composing() {
			a.say(a.t("Finish typing or saving before quitting.", "请先完成输入或保存。"))
			return
		}
	}
	for _, t := range a.tabs {
		if a.reviewInput(t) {
			return
		}
		if !t.dirty() {
			continue
		}
		a.activate(t)
		if t.pending != nil || t.missing {
			if t.pending != nil {
				a.reviewDisk(t)
			}
			a.say(a.t("Keep a copy or close the tab before quitting.", "退出前请保留副本或关闭这个标签。"))
			return
		}
		a.quitting = true
		a.ask(a.t("Save before quitting?", "退出前保存？"), t.doc.Path, []string{a.t("Cancel", "取消"), a.t("Save", "保存"), a.t("Discard", "放弃更改")}, a.closeDecision(t, true))
		return
	}
	mygo.App.Quit()
}
