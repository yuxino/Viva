package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
	"github.com/yuxino/Viva/next/internal/migrate"
)

const previewName = "Viva Preview"

type tab struct {
	backups                        []inputCopy
	backupFailed                   bool
	committing                     *inputDraft
	input                          *inputDraft
	doc                            library.Document
	st                             *editor.State
	editorView                     ui.Element
	pending, previous, formatDraft *library.Document
	location                       *ui.Signal[string]
	missing, saving                bool
	bufferEndings                  bool
	endingSource                   *library.Document
	breaks                         breakHistory
	seq                            uint64
}
type prefs struct {
	Root                        string
	Tabs                        []string
	Active, Locale, Theme, Mode string
	SidebarHidden               bool
	Width, Ratio                float64
}
type review struct {
	input    *inputDraft
	tab      *tab
	other    library.Document
	historic bool
	view     *editor.DiffState
}
type item struct {
	Path, Title, Detail string
	Line                int
	Folder              bool
}
type session struct {
	postToView                                  func(func())
	naming                                      *ui.Signal[*naming]
	pendingCopy                                 *naming
	profilesOpen, settings                      *ui.Signal[bool]
	profilesList                                []string
	root, home, base, defaultLocale             string
	lib                                         *library.Library
	win                                         *mygo.Window
	tabs                                        []*tab
	list                                        []string
	folders                                     []string
	folded                                      map[string]bool
	selected                                    *ui.Signal[*tab]
	changed, workspaceID                        *ui.Signal[int]
	historyID, previewID                        uint64
	deferred                                    []string
	quitting                                    bool
	mode, section, notice, query, locale, theme *ui.Signal[string]
	sidebar, focus                              *ui.Signal[bool]
	comparison                                  *ui.Signal[*review]
	items                                       *ui.Signal[[]item]
	palette                                     *command.State
	searchCancel, stopWatch, cancelInitialRead  context.CancelFunc
	generation, scan, search, selection         uint64
	width, ratio                                float64
	initial                                     prefs
	history                                     *ui.Signal[[]library.Version]
	importing, busy, frozen, closed             bool
}

func newSession(home, lang string) *session {
	a := &session{naming: ui.NewSignal[*naming](nil), profilesOpen: ui.NewSignal(false), settings: ui.NewSignal(false), base: home, defaultLocale: lang, home: filepath.Join(home, "default"), width: 254, ratio: 0.5,
		selected: ui.NewSignal[*tab](nil), changed: ui.NewSignal(0), workspaceID: ui.NewSignal(0), mode: ui.NewSignal("live"), section: ui.NewSignal("files"), notice: ui.NewSignal(""), query: ui.NewSignal(""), locale: ui.NewSignal(lang), theme: ui.NewSignal("system"), sidebar: ui.NewSignal(true), focus: ui.NewSignal(false), comparison: ui.NewSignal[*review](nil), items: ui.NewSignalFunc[[]item](nil, slices.Equal[[]item]), history: ui.NewSignalFunc[[]library.Version](nil, nil), palette: command.NewState(), folded: map[string]bool{}}
	return a
}
func (a *session) t(en, zh string) string {
	if strings.HasPrefix(a.locale.Peek(), "zh") {
		return zh
	}
	return en
}
func (a *session) bump() { a.changed.Update(func(n int) int { return n + 1 }) }
func (a *session) post(f func()) {
	if a.win == nil {
		if a.postToView != nil {
			a.postToView(f)
			return
		}
		f()
		return
	}
	a.win.Update(func() {
		if !a.closed {
			f()
		}
	})
}
func (a *session) say(s string) { a.notice.Set(s) }
func (a *session) failure(err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	switch {
	case errors.Is(err, library.ErrConflict):
		msg = a.t("Disk changed. Review it or save a copy.", "磁盘内容已变化。请审阅差异或另存副本。")
	case errors.Is(err, library.ErrInvalidPath):
		msg = a.t("Choose a visible Markdown file inside this folder.", "请选择此目录内可见的 Markdown 文件。")
	case errors.Is(err, library.ErrEncoding):
		msg = a.t("This file is not UTF-8 text.", "文件不是 UTF-8 文本。")
	case errors.Is(err, os.ErrNotExist):
		msg = a.t("File missing. Save a copy to keep your work.", "找不到原文件，请另存副本。")
	case errors.Is(err, os.ErrExist):
		msg = a.t("Name already taken. Choose another name.", "文件已存在，请使用其他名称。")
	}
	a.say(msg)
}
func (a *session) current() *tab     { return a.selected.Peek() }
func (a *session) touch(t *tab) bool { return t != nil && slices.Contains(a.tabs, t) }
func (a *session) byPath(p string) *tab {
	for _, t := range a.tabs {
		if t.doc.Path == p {
			return t
		}
	}
	return nil
}
func (t *tab) dirty() bool {
	return t.input != nil || t.missing || t.pending != nil || t.modified() || t.st.Composing() || t.saving
}
func (a *session) unsafe() bool {
	if a.busy || a.importing || a.pendingCopy != nil {
		return true
	}
	for _, t := range a.tabs {
		if t.dirty() {
			return true
		}
	}
	return false
}
func (a *session) persist() {
	if a.frozen {
		return
	}
	p := prefs{Root: a.root, Mode: a.mode.Peek(), Locale: a.locale.Peek(), Theme: a.theme.Peek(), SidebarHidden: !a.sidebar.Peek(), Width: a.width, Ratio: a.ratio}
	for _, t := range a.tabs {
		p.Tabs = append(p.Tabs, t.doc.Path)
	}
	p.Tabs = append(p.Tabs, a.deferred...)
	if a.root == "" {
		p.Root = a.initial.Root
		p.Tabs = a.initial.Tabs
		p.Active = a.initial.Active
	}
	if t := a.current(); t != nil {
		p.Active = t.doc.Path
	}
	b, _ := json.Marshal(p)
	if err := os.MkdirAll(a.home, 0700); err != nil {
		a.failure(err)
		return
	}
	f, err := os.CreateTemp(a.home, ".session-*")
	if err != nil {
		a.failure(err)
		return
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(a.home, "session.json"))
	}
	a.failure(err)
}
func loadPrefs(home string) (p prefs) {
	b, err := os.ReadFile(filepath.Join(home, "session.json"))
	if err == nil && len(b) < 1<<20 {
		_ = json.Unmarshal(b, &p)
	}
	return
}
func (a *session) usePrefs(p prefs) {
	if p.Locale == "system" {
		a.locale.Set(a.defaultLocale)
	} else if p.Locale != "" {
		a.locale.Set(p.Locale)
	}
	if slices.Contains([]string{"light", "dark", "system"}, p.Theme) {
		a.theme.Set(p.Theme)
	}
	if slices.Contains([]string{"live", "edit", "split", "preview"}, p.Mode) {
		a.mode.Set(p.Mode)
	}
	a.sidebar.Set(!p.SidebarHidden)
	if p.Width != 0 {
		a.width = max(218, min(p.Width, 360))
	}
	if p.Ratio > 0 {
		a.ratio = max(0.3, min(p.Ratio, 0.7))
	}
}
func (a *session) blocked() bool {
	if a.copyBlocked() {
		return true
	}
	if a.unsafe() {
		a.say(a.t("Finish saving or close unsaved tabs first.", "请先保存或关闭未保存的标签页。"))
		return true
	}
	return false
}
func (a *session) attach(root, home string, lib *library.Library, files, folders []string) {
	if a.stopWatch != nil {
		a.stopWatch()
	}
	if a.searchCancel != nil {
		a.searchCancel()
	}
	if a.lib != nil {
		a.lib.Close()
	}
	a.generation++

	a.historyID++
	a.previewID++
	a.deferred = nil
	a.selection++
	a.search++
	a.scan++
	a.root = root
	a.home = home
	a.lib = lib
	a.list = files
	a.folders = folders
	a.folded = map[string]bool{}
	a.tabs = nil
	a.comparison.Set(nil)
	a.selected.Set(nil)
	a.focus.Set(false)
	a.section.Set("files")
	a.query.Set("")
	a.notice.Set("")
	a.refreshRows()
	a.workspaceID.Set(int(a.generation))
	a.bump()
}
func (a *session) openRoot(root, home string, p prefs, wanted string) {
	a.openRootWith(root, home, p, wanted, library.Open)
}

func (a *session) openRootWith(root, home string, p prefs, wanted string, open func(string, string) (*library.Library, error)) {
	if a.blocked() {
		return
	}
	if a.lib != nil && a.home == home && a.root == root {
		if wanted != "" {
			a.open(wanted, 0)
		} else {
			a.rescan()
			a.checkAll()
		}
		return
	}
	a.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	if a.lib == nil && home == a.home {
		a.cancelInitialRead = cancel
	}
	a.say(a.t("Reading folder…", "正在读取文件夹…"))
	go func() {
		lib, err := open(root, home)
		var files, folders []string
		var restored []library.Document
		var deferred []string
		if err == nil && ctx.Err() == nil {
			files, folders, err = lib.Scan()
		}
		if err == nil && p.Root == root {
			seen := map[string]bool{}
			total := 0
			for _, name := range append([]string{p.Active}, p.Tabs...) {
				if ctx.Err() != nil {
					break
				}
				if name == "" || seen[name] {
					continue
				}
				seen[name] = true
				if len(restored) >= 20 || total >= 24<<20 {
					deferred = append(deferred, name)
					continue
				}
				if d, e := lib.Read(name); e == nil {
					restored = append(restored, d)
					total += len(d.Text)
				} else {
					deferred = append(deferred, name)
				}
			}
			slices.SortStableFunc(restored, func(i, j library.Document) int { return slices.Index(p.Tabs, i.Path) - slices.Index(p.Tabs, j.Path) })
		}
		a.post(func() {
			defer cancel()
			a.busy = false
			a.cancelInitialRead = nil
			if ctx.Err() != nil || err != nil || a.blocked() {
				if lib != nil {
					lib.Close()
				}
				a.failure(err)
				return
			}
			a.persist()
			a.attach(root, home, lib, files, folders)
			if p.Root == root {
				a.usePrefs(p)
				a.applyAppearance()
			}
			a.frozen = true
			for _, d := range restored {
				a.showDocument(d, 0)
			}
			if t := a.byPath(p.Active); t != nil {
				a.activate(t)
			}
			a.deferred = deferred
			if len(deferred) > 0 {
				a.say(fmt.Sprintf(a.t("%d tabs pending. Open from the file list.", "另有 %d 个标签待载入，可从文件列表打开。"), len(deferred)))
			}
			a.frozen = false
			a.startWatch()
			if wanted != "" {
				a.open(wanted, 0)
			} else {
				a.persist()
			}
		})
	}()
}
func (a *session) canNavigate() bool {
	if old := a.current(); old != nil && old.st.Composing() {
		a.say(a.t("Finish typing first.", "请先确认输入法候选。"))
		return false
	}
	return true
}
func (a *session) open(name string, line int) {
	if a.lib == nil || a.busy || !a.canNavigate() {
		return
	}
	if t := a.byPath(name); t != nil {
		a.activateAt(t, line)
		return
	}
	a.selection++
	seq, lib := a.selection, a.lib
	go func() {
		doc, err := lib.Read(name)
		a.post(func() {
			if seq != a.selection || lib != a.lib {
				return
			}
			if err != nil {
				a.failure(err)
				return
			}
			a.showDocument(doc, line)
		})
	}()
}
func (a *session) showDocument(d library.Document, line int) {
	// Typing may have started while the file was being read. Check before
	// changing the tab list or moving the caret to a search result.
	if !a.canNavigate() {
		return
	}
	t := a.byPath(d.Path)
	if t == nil {
		b := editor.NewBuffer(d.EditorText())
		a.deferred = slices.DeleteFunc(a.deferred, func(p string) bool { return p == d.Path })
		t = &tab{bufferEndings: b.MixedLineEndings(), location: ui.NewSignal(d.Path), doc: d, st: &editor.State{Buffer: b, Label: d.Path, SoftWrap: true, NoStickyScroll: true, NoScrollPastEnd: true, NoActiveLine: true, NoAutoClose: true, NoIndentGuides: true, NoFolding: true}}
		b.OnEdit(t.breaks.record)
		b.OnEdit(func(old, next editor.Snapshot, changes []editor.Change) {
			t.afterInputEdit(old, next, changes)
			if t.committing != nil && next.Version() == b.Version() {
				a.finishInput(t)
			}
		})
		// Let the window handle Outline and History. The editor defaults would
		// select every matching word or move input into Find and Replace.
		t.st.Bindings = []editor.Binding{
			{Mods: ui.Cmd | ui.Shift, Key: ui.KeyL, Command: editor.NoCommand},
			{Mods: ui.Cmd | ui.Shift, Key: ui.KeyH, Command: editor.NoCommand},
		}
		a.tabs = append(a.tabs, t)
	}
	a.activateAt(t, line)
}
func (a *session) activate(t *tab) {
	if a.canNavigate() {
		a.activateAt(t, 0)
	}
}
func (a *session) activateAt(t *tab, line int) {
	a.selection++
	a.previewID++
	a.comparison.Set(nil)
	a.selected.Set(t)
	a.notice.Set("")
	a.bump()
	if t != nil && t.st.Buffer.Len() > 1<<20 {
		a.say(a.largeMessage())
	}
	if t != nil && t.pending != nil {
		a.say(a.t("A newer version is on disk.", "磁盘上有新的版本。"))
	}
	if a.section.Peek() == "history" {
		a.loadHistory()
	}
	if a.section.Peek() == "outline" {
		a.refreshRows()
	}
	a.jump(line)
	a.persist()
}
func (a *session) jump(line int) {
	t := a.current()
	if t == nil || line <= 0 {
		return
	}
	if a.mode.Peek() == "preview" {
		a.mode.Set("live")
	}
	t.st.GoTo(editor.Pos{Line: line - 1})
}
func (a *session) closeTab(t *tab) {
	if !a.touch(t) || t.saving || t.st.Composing() || a.busy {
		return
	}
	if n := a.pendingCopy; n != nil && n.tab == t {
		a.copyBlocked()
		return
	}
	if a.reviewInput(t) {
		return
	}
	if t.modified() || t.missing || t.pending != nil {
		a.ask(a.t("Save changes?", "保存修改？"), t.doc.Path, []string{a.t("Cancel", "取消"), a.t("Save", "保存"), a.t("Discard", "放弃更改")}, a.closeDecision(t, false))
		return
	}
	a.remove(t)
}

// Native dialogs return asynchronously. A decision applies only to the draft
// and disk state that prompted it, including a format-only history restore.
func (a *session) closeDecision(t *tab, quitting bool) func(int) {
	version, draft := t.st.Buffer.Version(), t.draft()
	pending, missing := t.pending, t.missing
	return func(choice int) {
		if quitting {
			a.quitting = false
		}
		if choice == 0 || a.closed || !a.touch(t) {
			return
		}
		if a.busy || a.importing || a.pendingCopy != nil || t.saving || t.st.Composing() ||
			t.st.Buffer.Version() != version || t.draft() != draft || t.pending != pending || t.missing != missing {
			a.say(a.t("The document changed. Review it before closing.", "文档状态已变化，请确认后再关闭。"))
			return
		}
		switch choice {
		case 1:
			if quitting {
				a.save(t, a.quitNext)
				return
			}
			a.save(t, func() {
				if !t.dirty() {
					a.remove(t)
				}
			})
		case 2:
			a.remove(t)
			if quitting {
				a.quitNext()
			}
		}
	}
}

func (a *session) remove(t *tab) {
	i := slices.Index(a.tabs, t)
	if i < 0 {
		return
	}
	a.forgetInput(t)
	a.tabs = slices.Delete(a.tabs, i, i+1)
	if a.current() == t {
		var next *tab
		if len(a.tabs) > 0 {
			next = a.tabs[min(i, len(a.tabs)-1)]
		}
		a.activate(next)
	} else {
		a.bump()
		a.persist()
	}
}
func (a *session) save(t *tab, done func()) {
	if t == nil || t.saving || t.st.Composing() || a.busy {
		return
	}
	if t.backupFailed {
		a.checkpointInput(t, nil)
	}
	if a.reviewInput(t) {
		return
	}
	if t.pending != nil {
		a.reviewDisk(t)
		return
	}
	if t.missing {
		a.copyAs(t)
		return
	}
	if !t.modified() {
		if done != nil {
			done()
		}
		return
	}
	t.saving = true
	t.seq++
	lib := a.lib
	d := t.draft()
	// New typing can arrive before the write completes.
	t.st.Buffer.EndGroup()
	snapshot := t.st.Buffer.Snapshot()
	savedAt := len(t.breaks.edits)
	a.say(a.t("Saving…", "正在保存…"))
	a.bump()
	go func() {
		d.Text = snapshot.String()
		saved, err := lib.Save(d)
		a.post(func() {
			if !a.touch(t) || lib != a.lib {
				return
			}
			t.saving = false
			t.seq++
			a.bump()
			if err != nil {
				a.failure(err)
				a.checkDisk(t)
				return
			}
			t.st.Buffer.MarkSavedAt(snapshot)
			if t.formatDraft != nil {
				t.adoptEndings(*t.formatDraft, savedAt, t.breaks.staged)
			} else if t.endingSource == nil {
				t.breaks.advance(savedAt, savedAt)
			} else {
				t.breaks.saved = savedAt
			}
			t.doc = saved
			t.formatDraft = nil
			if t.input == nil && !t.st.Composing() && t.st.Buffer.Version() == snapshot.Version() && !t.modified() {
				a.forgetInput(t)
			}
			if t.modified() {
				a.say(a.t("Earlier changes saved. New edits remain.", "之前的修改已保存，仍有新草稿。"))
			} else {
				a.say(a.t("Saved", "已保存"))
			}
			if saved.HistoryWarning {
				a.say(a.t("Saved. History is unavailable.", "正文已保存，历史记录不可用。"))
			}
			if a.section.Peek() == "history" {
				a.loadHistory()
			}
			if done != nil {
				done()
			}
			a.checkDisk(t)
		})
	}()
}
func (a *session) rescan() {
	if a.lib == nil {
		return
	}
	a.scan++
	lib, seq := a.lib, a.scan
	go func() {
		files, folders, err := lib.Scan()
		a.post(func() {
			if a.lib != lib || seq != a.scan {
				return
			}
			if err != nil {
				a.failure(err)
				return
			}
			a.list = files
			a.folders = folders
			a.refreshRows()
		})
	}()
}
func (a *session) startWatch() {
	ctx, cancel := context.WithCancel(context.Background())
	a.stopWatch = cancel
	root, lib := a.root, a.lib
	go func() {
		watcher, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{Recursive: true, Debounce: 160 * time.Millisecond, MaxEntries: 64000, Ignore: func(p string, dir bool) bool {
			name := path.Base(p)
			return strings.HasPrefix(name, ".") || dir && (name == "node_modules" || name == "target" || name == "dist")
		}})
		if err == nil {
			defer watcher.Close()
			for {
				batch, e := watcher.Next(ctx)
				if e != nil {
					break
				}
				a.post(func() {
					if lib != a.lib || ctx.Err() != nil {
						return
					}
					tree, all := false, false
					for _, ev := range batch {
						if ev.IsDir || ev.Op == mygo.FileHint {
							all = true
						}
						if ev.Op != mygo.FileWrite {
							tree = true
						}
						if !all {
							for _, t := range a.tabs {
								if t.doc.Path == ev.Path || t.doc.Path == ev.OldPath {
									a.checkDisk(t)
								}
							}
						}
					}
					if all {
						a.checkAll()
					}
					if tree {
						a.rescan()
					}
				})
			}
		}
		if ctx.Err() == nil {
			a.post(func() {
				if lib == a.lib {
					a.say(a.t("Folder watcher unavailable. Checking open files every 5 seconds.", "文件监听不可用，改为每 5 秒核对打开的文档。"))
				}
			})
		}
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				a.post(func() {
					if a.lib == lib {
						a.checkAll()
					}
				})
			}
		}
	}()
}
func (a *session) checkAll() {
	for _, t := range a.tabs {
		a.checkDisk(t)
	}
}
func (a *session) checkDisk(t *tab) {
	if t.saving || !a.touch(t) {
		return
	}
	t.seq++
	seq, lib, p := t.seq, a.lib, t.doc.Path
	go func() {
		d, err := lib.Read(p)
		a.post(func() {
			if a.lib != lib || !a.touch(t) || t.seq != seq || t.saving {
				return
			}
			if err != nil {
				t.missing = true
				t.pending = nil
				if a.current() == t {
					a.comparison.Set(nil)
					a.failure(err)
				}
				a.bump()
				return
			}
			a.reconcile(t, d)
		})
	}()
}

// Use a new mixed template without injecting a synthetic edit or
// dropping an existing undo/redo chain. A BOM-only change leaves the
// buffer's own history of individual breaks intact.
func (t *tab) adoptEndings(d library.Document, saved, anchor int) {
	// A format-only restore can also repair shifted breaks in the
	// live draft even though the two disk snapshots are identical.
	if t.formatDraft == nil && t.doc.SameEndings(d) && t.doc.Text == d.Text {
		t.breaks.saved = saved
		return
	}
	t.breaks.advance(saved, anchor)
	t.bufferEndings, t.endingSource = false, nil
	if !d.MixedEndings() {
		return
	}
	b := t.st.Buffer
	if !b.CanUndo() && !b.CanRedo() && !b.Modified() && b.String() == d.Text {
		b.Reset(d.EditorText())
		t.bufferEndings = true
		return
	}
	// The buffer still knows its previous format. Keep the accepted
	// template across saves so undo can recover a removed separator.
	t.endingSource = &d
}

func (t *tab) acceptDisk(d library.Document) {
	t.adoptEndings(d, t.breaks.saved, t.breaks.saved)
	t.doc = d
}

func (a *session) reconcile(t *tab, d library.Document) {
	if d.Path != t.doc.Path {
		return
	}
	if t.st.Composing() {
		time.AfterFunc(400*time.Millisecond, func() { a.post(func() { a.checkDisk(t) }) })
		return
	}
	if d.Revision == t.doc.Revision && t.pending == nil && !t.missing {
		return
	}
	wasMissing := t.missing
	t.missing = false
	if t.pending != nil && t.pending.Revision == d.Revision {
		return
	}
	if a.current() == t && a.comparison.Peek() != nil {
		a.comparison.Set(nil)
	}
	if d.Text == t.doc.Text {
		// A history restore may be a BOM or line-ending edit alone. Merge
		// identical changes, but keep the original revision if both sides
		// chose different formats so Save must go through review.
		// Local line insertions are absent from both source snapshots.
		// Check convergence before applying them to the restored format.
		if t.formatDraft != nil && t.formatDraft.SameFormat(d) {
			t.formatDraft = nil
		}
		if t.formatDraft == nil || t.doc.SameFormat(d) {
			t.acceptDisk(d)
			t.pending = nil
			a.bump()
			return
		}
	}
	if t.input != nil || wasMissing || t.pending != nil || t.modified() {
		if d.Text == t.st.Buffer.String() && (t.formatDraft == nil || t.draft().SameFormat(d)) {
			t.formatDraft = nil
			t.st.Buffer.EndGroup()
			t.st.Buffer.MarkSaved()
			t.breaks.saved = len(t.breaks.edits)
			t.acceptDisk(d)
			t.pending = nil
			a.bump()
			return
		}
		t.pending = &d
		a.bump()
		if a.current() == t {
			a.say(a.t("Two versions. Your draft is safe.", "内容有分歧，草稿仍在。"))
		}
		return
	}
	previous := t.doc
	t.previous = &previous
	a.reload(t, d)
}
func (a *session) reload(t *tab, d library.Document) {
	ed := t.st
	pos, y, x := ed.CursorPos(), ed.ScrollY(), ed.ScrollX()
	ed.Buffer.Reset(d.EditorText())
	t.breaks = breakHistory{}
	t.bufferEndings, t.endingSource = ed.Buffer.MixedLineEndings(), nil
	t.doc = d
	t.formatDraft = nil
	t.pending = nil
	t.missing = false
	pos.Line = min(pos.Line, ed.Buffer.LineCount()-1)
	ln := ed.Buffer.Line(pos.Line)
	pos.Col = min(pos.Col, len(ln))
	for pos.Col > 0 && pos.Col < len(ln) && !utf8.RuneStart(ln[pos.Col]) {
		pos.Col--
	}
	ed.GoTo(pos)
	ed.SetScrollY(y)
	ed.SetScrollX(x)
	if a.current() == t {
		a.say(a.t("Reloaded from disk", "已载入外部修改"))
	}
	if a.current() == t {
		a.comparison.Set(nil)
	}
	a.bump()
}
func (a *session) compare(t *tab, d library.Document, historic bool) {
	a.compareWithInput(t, d, historic, nil)
}
func (a *session) compareWithInput(t *tab, d library.Document, historic bool, input *inputDraft) {
	if !a.touch(t) || t != a.current() || t.st.Composing() {
		return
	}
	v := &editor.DiffState{Font: editor.Font{Size: 15}, LineHeight: 1.62, Theme: reviewTheme(), Indicators: editor.DiffClassic, ExpandUnchanged: t.st.Buffer.LineCount() < 80, Old: editor.NewBuffer(d.Text), New: t.st.Buffer, Wrap: true, Layout: editor.DiffSplit, Inline: editor.DiffInlineWord}
	a.comparison.Set(&review{tab: t, other: d, historic: historic, view: v, input: input})
}
func (a *session) reviewDisk(t *tab) {
	if t != nil && t.pending != nil {
		a.compare(t, *t.pending, false)
	}
}
func (a *session) loadHistory() {
	a.historyID++
	a.history.Set(nil)
	t := a.current()
	if t == nil {
		return
	}
	lib, p, seq := a.lib, t.doc.Path, a.historyID
	go func() {
		h, e := lib.History(p)
		a.post(func() {
			if lib == a.lib && t == a.current() && t.doc.Path == p && seq == a.historyID {
				a.history.Set(h)
				a.failure(e)
			}
		})
	}()
}
func (a *session) historical(id string) {
	t := a.current()
	if t == nil {
		return
	}
	a.previewID++
	lib, d, seq := a.lib, t.doc, a.previewID
	go func() {
		old, e := lib.Restore(d, id)
		a.post(func() {
			if lib != a.lib || seq != a.previewID || t != a.current() || t.doc.Path != d.Path {
				return
			}
			if e != nil {
				a.failure(e)
				return
			}
			if t.doc.Revision == d.Revision {
				a.compare(t, old, true)
			}
		})
	}()
}

// Replace the body in one undo step. Its baseline is the file's format,
// never the shifted breaks of the discarded draft. Any format chosen by
// the user stays separate so Revert file format need not undo the body.
func (t *tab) restoreSnapshot(snapshot library.Document) {
	b := t.st.Buffer
	t.formatDraft = nil
	if b.String() != snapshot.Text {
		base := t.doc
		base.Text = snapshot.Text
		before := b.Snapshot()
		b.EditWithLineEndings(editor.Edit{End: before.Len(), Text: base.EditorText()})
		if t.endingSource != nil && !t.breaks.native() {
			t.breaks.useNative(before, b.Snapshot())
		}
	}
	if !t.doc.SameFormat(snapshot) || !t.draft().SameFormat(snapshot) {
		t.formatDraft = &snapshot
		t.breaks.staged = len(t.breaks.edits)
	}
}

func (a *session) applyReview(r *review) {
	if a.comparison.Peek() != r || r.tab != a.current() {
		return
	}
	t := r.tab
	if r.historic {
		if t.saving || t.st.Composing() || (r.input != nil && t.input != r.input) {
			return
		}
		t.restoreSnapshot(r.other)
		if r.input != nil {
			t.st.SetSelections(r.input.selections...)
			t.input = r.input.earlier
		}
		a.bump()
		a.comparison.Set(nil)
		a.say(a.t("Restored as a draft. Save when ready.", "已恢复为草稿，确认后保存。"))
		return
	}
	if t.pending == nil || t.pending.Revision != r.other.Revision {
		return
	}
	a.copyAs(t)
}
func imported(s migrate.Summary) prefs {
	return prefs{Root: s.Workspace, Locale: s.Language, Theme: s.Theme, Mode: s.ViewMode, Active: s.ActiveDocument, Tabs: s.OpenDocuments, SidebarHidden: !s.SidebarVisible, Width: s.SidebarWidth, Ratio: s.SplitPosition / 100}
}
func untitled() string { return fmt.Sprintf("Note %s.md", time.Now().Format("2006-01-02 150405")) }
