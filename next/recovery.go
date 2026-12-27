package main

import (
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
		return t.doc.WithFormat(*t.formatDraft)
	}
	if t.endingSource != nil {
		// A subsequent text-only change keeps the most recently saved
		// separators. Consult the earlier template only on restoration.
		lines := t.st.Buffer.LineCount() - 1
		if lines > strings.Count(t.doc.Text, "\n") && lines <= strings.Count(t.endingSource.Text, "\n") {
			return t.doc.WithLineEndings(t.endingSource.EditorText())
		}
		return t.doc
	}
	// A mixed file can temporarily become uniform or one line. Its undo
	// stack still owns the exact separators of the deleted lines.
	if t.bufferEndings {
		var body strings.Builder
		_, _ = t.st.Buffer.Snapshot().WriteTo(&body)
		return t.doc.WithLineEndings(body.String())
	}
	return t.doc
}
func (a *session) recoveryRoot() string { return filepath.Join(a.base, "Recovered") }

// System shutdown cannot be delayed for an async dialog. Never write into the workspace.
func (a *session) rescue() error {
	if a.pendingCopy == nil && !slices.ContainsFunc(a.tabs, func(t *tab) bool { return t.dirty() }) {
		return nil
	}
	base, err := os.OpenRoot(a.base)
	if err != nil {
		return err
	}
	defer base.Close()
	if err := base.Mkdir("Recovered", 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := base.Lstat("Recovered")
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("recovery path is not a directory")
	}
	root, err := base.OpenRoot("Recovered")
	if err != nil {
		return err
	}
	defer root.Close()
	id := time.Now().Format("20060102-150405-") + rand.Text()
	if err = root.Mkdir(id, 0700); err != nil {
		return err
	}
	dir, err := root.OpenRoot(id)
	if err != nil {
		return err
	}
	defer dir.Close()
	var failures []error
	write := func(i int, path, contents string) bool {
		name := fmt.Sprintf("%03d-%s", i+1, filepath.Base(path))
		if len(name) > 220 {
			name = fmt.Sprintf("%03d-recovered.md", i+1)
		}
		tmp := fmt.Sprintf(".writing-%03d", i)
		f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			failures = append(failures, err)
			return false
		}
		_, err = f.WriteString(contents)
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
			failures = append(failures, err)
		}
		return err == nil
	}
	n := a.pendingCopy
	for i, t := range a.tabs {
		if !t.dirty() {
			continue
		}
		saved := write(i, t.doc.Path, t.draft().EncodedText(t.st.Buffer.String()))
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
