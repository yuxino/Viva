package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
	"github.com/yuxino/Viva/next/internal/migrate"
)

func main() {
	mygo.App.SetName(previewName)
	mygo.App.SetVersion("3.0.0-preview.1")
	home, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	home = filepath.Join(home, "app.yuxino.viva.preview")
	if custom := os.Getenv("VIVA_PREVIEW_HOME"); filepath.IsAbs(custom) {
		home = filepath.Join(custom, "app.yuxino.viva.preview")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		log.Fatal(err)
	}
	var arg string
	for _, v := range os.Args[1:] {
		if !strings.HasPrefix(v, "-") {
			arg, _ = filepath.Abs(v)
			break
		}
	}
	mygo.App.SetLanguages("en", "zh-Hans")
	a := newSession(home, mygo.App.Locale())
	a.initial = loadPrefs(a.home)
	a.usePrefs(a.initial)
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			if err := a.rescue(); err != nil {
				log.Print(err)
			}
			a.persist()
			return
		}
		if !a.mayQuit() {
			e.PreventDefault()
		}
	})
	mygo.App.OnOpenFile(func(p string) {
		if a.win != nil {
			a.post(func() { a.loadPath(p) })
		} else {
			arg = p
		}
	})
	mygo.App.WhenReady(func() {
		a.applyAppearance()
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: previewName, Width: 1280, Height: 800, MinWidth: 900, MinHeight: 600, Content: ui.View(a.view)})
		a.win.OnClose(func(e *mygo.CloseEvent) {
			if !a.mayQuit() {
				e.PreventDefault()
			}
		})
		a.win.OnFocus(func() { a.post(a.checkAll) })
		a.win.OnClosed(func() {
			a.closed = true
			if a.stopWatch != nil {
				a.stopWatch()
			}
			if a.searchCancel != nil {
				a.searchCancel()
			}
			if a.lib != nil {
				a.lib.Close()
			}
			mygo.App.Quit()
		})
		if arg != "" {
			a.post(func() { a.loadPath(arg) })
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
func (a *session) mayQuit() bool {
	if a.closed {
		return true
	}
	// A first read may be stuck in the OS. Leave the previous session intact.
	if a.busy && a.cancelInitialRead != nil && !a.importing && a.lib == nil && a.root == "" && len(a.tabs) == 0 {
		a.cancelInitialRead()
		return true
	}
	if a.unsafe() {
		if !a.quitting {
			a.quitting = true
			a.post(a.quitNext)
		}
		return false
	}
	a.persist()
	return true
}
func (a *session) applyAppearance() {
	mygo.Theme.SetSource(mygo.ThemeSource(a.theme.Peek()))
	mygo.App.SetLocale(a.locale.Peek())
}
func (a *session) loadPath(p string) {
	if p == "" {
		return
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		a.failure(err)
		return
	}
	info, err := os.Lstat(abs)
	if err != nil {
		a.failure(err)
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		a.failure(library.ErrInvalidPath)
		return
	}
	if info.IsDir() {
		a.openRoot(abs, a.home, loadPrefs(a.home), "")
		return
	}
	if a.root != "" {
		if name, e := filepath.Rel(a.root, abs); e == nil && filepath.IsLocal(name) {
			a.open(filepath.ToSlash(name), 0)
			return
		}
	}
	a.openRoot(filepath.Dir(abs), a.home, loadPrefs(a.home), filepath.Base(abs))
}
func (a *session) ask(title, detail string, buttons []string, done func(int)) {
	win := a.win
	go func() {
		r, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: win, Message: title, Detail: detail, Buttons: buttons, DefaultButton: 0, CancelButton: 0})
		a.post(func() {
			if err != nil {
				a.failure(err)
				return
			}
			done(r.Button)
		})
	}()
}
func (a *session) choose(dir bool, title string, callback func(string)) {
	opts := mygo.OpenDialogOptions{Title: title, Parent: a.win, Directory: dir}
	if !dir {
		opts.Filters = []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md", "markdown", "txt", "mdx"}}}
	}
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		a.post(func() {
			if err != nil {
				a.failure(err)
			} else if len(paths) == 1 {
				callback(paths[0])
			}
		})
	}()
}
func (a *session) chooseFolder() {
	if !a.blocked() {
		a.choose(true, a.t("Open folder", "打开文件夹"), a.loadPath)
	}
}
func (a *session) chooseFile() {
	a.choose(false, a.t("Open Markdown file", "打开 Markdown 文件"), a.loadPath)
}
func (a *session) newNote() {
	if a.lib == nil {
		a.chooseFolder()
		return
	}
	a.nameDialog("new", untitled(), nil)
}
func (a *session) copyAs(t *tab) {
	if t == nil || t.st.Composing() || t.saving {
		return
	}
	if a.reviewInput(t) {
		return
	}
	ext := path.Ext(t.doc.Path)
	a.nameDialog("copy", strings.TrimSuffix(t.doc.Path, ext)+a.t(" copy", " 副本")+ext, t)
}
func (a *session) rename() {
	if t := a.current(); t != nil && !t.saving {
		a.nameDialog("rename", t.doc.Path, t)
	}
}

type naming struct {
	op       string
	tab      *tab
	name     *ui.Signal[string]
	lib      *library.Library
	source   library.Document
	snapshot editor.Snapshot
}

func (a *session) nameDialog(op, name string, t *tab) {
	if a.busy || a.lib == nil || a.naming.Peek() != nil || a.pendingCopy != nil {
		return
	}
	n := &naming{op: op, tab: t, name: ui.NewSignal(name), lib: a.lib}
	// A disk write can match the draft and a later write can reload it
	// while the user is naming the copy. Pin both text and format now.
	if op == "copy" {
		n.source, n.snapshot = t.draft(), t.st.Buffer.Snapshot()
		// The copy can be the only remaining draft. Keep it through retries
		// and the in-flight write, even if the source tab has become clean.
		a.pendingCopy = n
	}
	a.naming.Set(n)
}
func (a *session) copyBlocked() bool {
	if a.pendingCopy == nil {
		return false
	}
	a.say(a.t("Save or discard the pending copy first.", "请先保存或放弃这份副本。"))
	return true
}
func (a *session) cancelName(n *naming) {
	if a.naming.Peek() == n && !a.busy {
		a.pendingCopy = nil
		a.naming.Set(nil)
	}
}
func (a *session) named(n *naming) {
	p := strings.TrimSpace(n.name.Peek())
	if p == "" || a.busy || n.lib != a.lib || a.naming.Peek() != n {
		return
	}
	lib, t := a.lib, n.tab
	if a.byPath(p) != nil {
		a.failure(os.ErrExist)
		return
	}
	d := library.Document{Path: p}
	if t != nil {
		if !a.touch(t) || t.saving || t.st.Composing() {
			return
		}
		if n.op == "rename" {
			d = t.doc
		}
		t.saving = true
		t.seq++
	}
	a.busy = true
	a.naming.Set(nil)
	a.bump()
	go func() {
		var err error
		switch n.op {
		case "folder":
			err = lib.CreateFolder(p)
		case "rename":
			d, err = lib.Rename(d, p)
		case "copy":
			d, err = lib.Save(n.source.CopyAs(p, n.snapshot.String()))
		default:
			d, err = lib.Save(d)
		}
		a.post(func() {
			a.busy = false
			if t != nil {
				t.saving = false
				t.seq++
			}
			a.bump()
			if err != nil {
				if n.op == "copy" {
					// A retry must keep the same snapshot, even after a reload.
					a.naming.Set(n)
					if errors.Is(err, os.ErrExist) {
						err = os.ErrExist
					}
				}
				a.failure(err)
				return
			}
			if a.pendingCopy == n {
				a.pendingCopy = nil
			}
			switch n.op {
			case "folder":
				a.say(a.t("Folder created", "已新建文件夹"))
			case "rename":
				t.doc = d
				t.location.Set(p)
				t.st.Label = p
				a.activate(t)
				a.checkDisk(t)
			default:
				if t != nil && t.input == nil && !t.st.Composing() && t.st.Buffer.Version() == n.snapshot.Version() && t.draft() == n.source {
					if t.missing {
						a.remove(t)
					} else if t.pending != nil {
						a.reload(t, *t.pending)
						a.checkDisk(t)
					}
				}
				a.showDocument(d, 0)
				a.say(a.t("Saved", "已保存"))
			}
			if d.HistoryWarning {
				a.say(a.t("Saved without history", "已保存，但未能写入历史"))
			}
			a.rescan()
		})
	}()
}
func (a *session) pasteImage() {
	t := a.current()
	if t == nil || t.st.Composing() || a.mode.Peek() == "preview" || a.comparison.Peek() != nil {
		return
	}
	b := mygo.Clipboard.ReadImage()
	if len(b) == 0 {
		a.say(a.t("Copy a picture first", "请先复制一张图片"))
		return
	}
	lib, p, sel := a.lib, t.doc.Path, t.st.Selection()
	v := t.st.Buffer.Version()
	go func() {
		url, e := lib.PasteImage(p, b)
		a.post(func() {
			if lib != a.lib {
				return
			}
			if e != nil {
				a.failure(e)
				return
			}
			if a.current() == t && t.doc.Path == p && v == t.st.Buffer.Version() && !t.st.Composing() && t.st.Selection() == sel {
				t.st.Insert("![](" + url + ")")
			} else {
				a.say(a.t("Image saved at ", "图片已保存到 ") + url)
			}
		})
	}()
}
func (a *session) importBackup() {
	if a.blocked() {
		return
	}
	a.choose(true, a.t("Choose a Viva 2 backup folder", "选择 Viva 2 备份文件夹"), func(src string) {
		if a.blocked() {
			return
		}
		a.importing = true
		go func() {
			plan, err := migrate.Inspect(src)
			a.post(func() {
				a.importing = false
				if err != nil {
					a.failure(err)
					return
				}
				s := plan.Summary
				folder := s.Workspace
				if folder == "" {
					folder = a.t("Not recorded", "未记录")
				}
				msg := fmt.Sprintf(a.t("Folder: %s\n%d tabs · %d versions\nCreate an isolated profile. No Markdown files are copied or overwritten. Select the original workspace separately.", "文件夹：%s\n%d 个标签页 · %d 个历史版本\n将创建独立配置。不会复制或覆盖 Markdown 文件。请另行选择原工作区。"), folder, len(s.OpenDocuments), s.Versions)
				if s.HasCustomBackground {
					msg += a.t("\nCustom backgrounds are not displayed in this preview.", "\n此预览版暂不显示自定义背景。")
				}
				a.ask(a.t("Import Viva 2 backup?", "导入 Viva 2 备份？"), msg, []string{a.t("Cancel", "取消"), a.t("Select workspace…", "选择工作区…")}, func(i int) {
					if i != 1 {
						return
					}
					a.choose(true, a.t("Confirm original folder", "确认原工作区"), func(root string) {
						if a.blocked() {
							return
						}
						dst := filepath.Join(a.base, "import-"+time.Now().Format("20060102-150405.000000000"))
						a.importing = true
						go func() {
							if !matchesWorkspace(root, plan) {
								a.post(func() {
									a.importing = false
									a.say(a.t("Folder does not match the backup. Choose the original workspace.", "文件夹与备份不符，请选择原工作区。"))
								})
								return
							}
							e := plan.Apply(dst)
							a.post(func() {
								a.importing = false
								if e != nil {
									a.failure(e)
									return
								}
								p := imported(s)
								p.Root = root
								a.openRoot(root, dst, p, "")
							})
						}()
					})
				})
			})
		}()
	})
}
func (a *session) profiles() {
	entries, e := os.ReadDir(a.base)
	if e != nil {
		a.failure(e)
		return
	}
	names := []string{"default"}
	for _, v := range entries {
		if v.IsDir() && strings.HasPrefix(v.Name(), "import-") {
			names = append(names, v.Name())
		}
	}
	a.profilesList = names
	a.profilesOpen.Set(true)
}
func (a *session) switchProfile(name string) {
	if a.blocked() {
		return
	}
	a.profilesOpen.Set(false)
	home := filepath.Join(a.base, name)
	p := loadPrefs(home)
	if p.Root == "" && name != "default" {
		s, err := migrate.Load(home)
		if err != nil {
			a.failure(err)
			return
		}
		p = imported(s)
	}
	if p.Root == "" {
		a.choose(true, a.t("Choose workspace", "选择工作区"), func(root string) { a.openRoot(root, home, p, "") })
		return
	}
	a.ask(a.t("Open profile?", "打开此配置？"), p.Root, []string{a.t("Cancel", "取消"), a.t("Open", "打开")}, func(i int) {
		if i == 1 {
			a.openRoot(p.Root, home, p, "")
		}
	})
}
func (a *session) doSearch(query string) {
	if a.searchCancel != nil {
		a.searchCancel()
	}
	a.search++
	a.items.Set(nil)
	if a.lib == nil || strings.TrimSpace(query) == "" {
		return
	}
	lib, seq := a.lib, a.search
	ctx, cancel := context.WithCancel(context.Background())
	a.searchCancel = cancel
	time.AfterFunc(150*time.Millisecond, func() {
		if ctx.Err() != nil {
			return
		}
		matches, err := lib.Search(ctx, query)
		if ctx.Err() != nil {
			return
		}
		items := make([]item, 0, len(matches))
		for _, m := range matches {
			items = append(items, item{Path: m.Path, Title: m.Text, Line: m.Line, Detail: fmt.Sprintf("%s · %d", m.Path, m.Line)})
		}
		a.post(func() {
			if seq == a.search && a.section.Peek() == "search" && a.lib == lib {
				a.items.Set(items)
				if errors.Is(err, library.ErrWorkspaceLimit) {
					a.say(a.t("Search limit reached. Showing partial results.", "已达搜索上限，显示部分结果。"))
				} else {
					a.failure(err)
				}
			}
		})
	})
}
