package main

import (
	_ "embed"
	"fmt"
	"github.com/egoist/mygo"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
)

//go:embed art/portrait.png
var artwork []byte
var portrait, _ = ui.DecodeBitmap(artwork)
var (
	ink      = s.LightDark(s.Hex("#282726"), s.Hex("#f5f3ed"))
	muted    = s.LightDark(s.Hex("#686661"), s.Hex("#c3c1bd"))
	paper    = s.LightDark(s.Hex("#fffefc"), s.Hex("#222120"))
	shelf    = s.LightDark(s.Hex("#f7f6f2"), s.Hex("#1b1a19"))
	accent   = s.LightDark(s.Hex("#302b29"), s.Hex("#f2e1c6"))
	selected = s.LightDark(s.Hex("#ebe6de"), s.Hex("#494239"))
	line     = s.LightDark(s.Hex("#e7e4de"), s.Hex("#413e3b"))
	clear    = s.RGBA(0, 0, 0, 0)
	fill     = s.Of(s.Grow(1), s.MinWidth(0), s.Width(s.Fill), s.MinHeight(0))
	full     = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	small    = s.Of(s.FontSize(12), s.TextColor(muted))
	quiet    = s.Of(s.Background(clear), s.BorderWidth(0), s.Radius(7), s.Padding(6, 9), s.TextColor(muted), s.Hover(s.Background(ink.Alpha(.07)), s.TextColor(ink)))
	on       = s.Of(s.Background(selected), s.TextColor(accent), s.FontWeight(s.Semibold))
	row      = s.Of(s.Align(s.Center), s.Gap(7))
	ellipsis = s.Of(s.NoWrap(true), s.MinWidth(0), s.Ellipsis("…"))
)

func svg(d string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="` + d + `"/></svg>`))
}

var glyph = map[string]*ui.SVG{
	"book":   svg("M12 6c-3-2-6-2-10-2v15c4 0 7 0 10 2 3-2 6-2 10-2V4c-4 0-7 0-10 2v15M16 5v7l2-1 2 1V5"),
	"folder": svg("M3 6a2 2 0 0 1 2-2h5l3 3h6a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM3 10h18"),
	"file":   svg("M5 3h9l5 5v13H5zM14 3v6h5M9 13h6M9 16h4"),
	"new":    svg("M5 12h14M12 5v14"), "close": svg("M6 6l12 12M6 18L18 6"),
	"search":   svg("M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6"),
	"files":    svg("M3 6h18v14H3zM7 3h10M3 10h18M8 10v10"),
	"outline":  svg("M4 5h.1M4 12h.1M4 19h.1M9 5h12M9 12h9M9 19h11"),
	"history":  svg("M3 11a9 9 0 1 1 2 7M3 6v5h5M12 7v6l4 2"),
	"settings": svg("M3 7h3m5 0h10M3 17h10m5 0h3M11 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0M18 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0"),
	"sidebar":  svg("M3 4h18v16H3zM9 4v16"),
	"focus":    svg("M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5M9 12h6"),
	"save":     svg("M4 3h12l4 4v14H4zM8 3v6h7V3M8 21v-8h8v8"),
	"chev":     svg("M8 5l7 7-7 7"), "down": svg("M5 8l7 7 7-7"),
	"copy":    svg("M8 8h12v13H8zM4 16V4h12"),
	"command": svg("M9 9V6a3 3 0 1 0-3 3h12a3 3 0 1 0-3-3v12a3 3 0 1 0 3-3H6a3 3 0 1 0 3 3z"),
}

func icon(id string, size float32) {
	ui.Icon(glyph[id]).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}
func action(id, label string, fn func()) ui.Element {
	return ui.Button("").Label(label).Tooltip(label).Style(quiet, s.Padding(6)).OnClick(fn).Children(func() { icon(id, 17) })
}
func space()            { ui.Box().Style(s.Grow(1)) }
func rule()             { ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(line), s.NoShrink(true)) }
func untrack(fn func()) { ui.Untrack(func() int { fn(); return 0 }) }
func (a *session) view() {
	ui.Column().Style(full, s.Background(paper), s.TextColor(ink), s.FontSize(14)).OnFileDrop(func(files []string) {
		if len(files) == 1 {
			a.loadPath(files[0])
		}
	}).Children(func() {
		ui.Dynamic(func() {
			a.locale.Get()
			if a.workspaceID.Get() > 0 {
				untrack(a.workspace)
			} else {
				untrack(a.welcome)
			}
		})
	})
	a.commands()
	a.dialogs()
}
func (a *session) welcome() {
	ui.Row().Style(s.Padding(22, 30), row).Children(func() {
		ui.Row().Style(row, s.TextColor(accent)).Children(func() {
			icon("book", 23)
			ui.Text("Viva").Style(s.Font("Georgia"), s.FontSize(23), s.FontWeight(s.Bold))
		})
		space()
		ui.Button(a.t("简体中文", "English")).Style(quiet).OnClick(a.language)
		action("settings", a.t("Settings", "设置"), func() { a.settings.Set(true) })
	})
	ui.Row().Style(fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(36), s.Padding(0, 24, 52)).Children(func() {
		ui.Column().Style(s.Width(402), s.Gap(17), s.Align(s.Start)).Children(func() {
			ui.Text(a.t("LOCAL MARKDOWN", "本地 Markdown")).Style(s.FontWeight(s.Semibold), s.FontSize(12), s.TextColor(accent))
			ui.Text(a.t("Ready to write?", "今天想写什么？")).Style(s.Font("Georgia"), s.FontSize(41), s.FontWeight(s.Bold))
			ui.Text(a.t("Open a folder of notes, or drop a Markdown file here. Your files stay where you put them.", "打开笔记文件夹，或将 Markdown 文档拖到这里。\n文件留在原处，随时可用其他编辑器打开。")).Style(s.FontSize(16), s.LineHeight(1.6), s.TextColor(muted))
			ui.Row().Style(row, s.Padding(10, 0)).Children(func() {
				ui.Button(a.t("Open folder…", "打开文件夹…")).Style(s.Background(s.Hex("#302b29")), s.TextColor(s.Hex("#ffffff")), s.Padding(11, 20), s.Radius(9), s.BorderWidth(0), s.Hover(s.Background(s.Hex("#171513")))).OnClick(a.chooseFolder)
				ui.Button(a.t("Open a file…", "打开文件…")).Style(quiet, s.TextColor(ink), s.Padding(11, 16)).OnClick(a.chooseFile)
			})
			if root := a.initial.Root; root != "" {
				rule()
				ui.Button(a.t("Continue in  ", "继续写作　")+filepath.Base(root)).Style(quiet, s.TextColor(accent), s.MaxWidth(390)).Tooltip(root).OnClick(func() { a.loadPath(root) })
			}
			ui.Text(a.notice).Style(small)
		})
		ui.Image(portrait).Fit(ui.Contain).Style(s.Width(280), s.Height(280))
	})
	ui.Row().Style(row, s.Padding(16, 30)).Children(func() {
		ui.Button(a.t("Import Viva 2 backup…", "导入 Viva 2 备份…")).Style(quiet).OnClick(a.importBackup)
		ui.Button(a.t("Profiles", "配置")).Style(quiet).OnClick(a.profiles)
		if d, e := os.ReadDir(a.recoveryRoot()); e == nil && len(d) > 0 {
			ui.Button(a.t("Recovered drafts…", "查看紧急恢复稿…")).Style(quiet, on).OnClick(func() {
				go func() {
					if e := mygo.Shell.OpenPath(a.recoveryRoot()); e != nil {
						a.post(func() { a.failure(e) })
					}
				}()
			})
		}
		space()
		ui.Text(a.t("Viva 3.0 Preview", "Viva 3.0 预览版")).Style(small)
	})
}
func (a *session) workspace() {
	width := ui.NewSignal(float32(a.width))
	ui.Watch(width.Get, func(v, _ float32) { a.width = float64(v) })
	ui.Split(width, a.navigation, a.desk).Gap(1).Handle(6).Reset(254).Limits(ui.SplitLimits{FirstMin: 218, FirstMax: 360, SecondMin: 610}).Collapsed(func() bool { return !a.sidebar.Get() || a.focus.Get() }).Style(full)
}
func (a *session) navigation() {
	ui.Column().Style(full, s.Padding(12, 10), s.Background(shelf), s.Gap(9)).Children(func() {
		ui.Row().Style(row, s.Padding(0, 3)).Children(func() {
			ui.Button("").Label(a.t("Open folder", "打开文件夹")).Tooltip(a.root).Style(quiet, row, s.MinWidth(0), s.Grow(1), s.Justify(s.Start), s.TextColor(ink)).OnClick(a.chooseFolder).Children(func() {
				ui.Icon(glyph["book"]).Style(s.Width(21), s.Height(21), s.TextColor(accent))
				ui.Text(filepath.Base(a.root)).Style(ellipsis, s.FontWeight(s.Semibold), s.FontSize(15))
			})
			action("new", a.t("New note", "新建文档"), a.newNote)
		})
		ui.Row().Style(row, s.Gap(4), s.Padding(0, 3)).Children(func() {
			for _, it := range []struct{ id, label string }{{"files", a.t("Files", "文件")}, {"search", a.t("Search folder", "全局搜索")}, {"outline", a.t("Outline", "大纲")}, {"history", a.t("History", "历史版本")}} {
				action(it.id, it.label, func() { a.setSection(it.id) }).Style(s.Grow(1), s.When(func() bool { return a.section.Get() == it.id }, on))
			}
		})
		rule()
		ui.Dynamic(func() {
			sec := a.section.Get()
			if sec == "search" {
				ui.TextInput(a.query).Placeholder(a.t("Search notes…", "搜索文件内容…")).OnChange(func() { a.doSearch(a.query.Peek()) }).OnSubmit(func() {
					rows := a.items.Peek()
					if len(rows) > 0 {
						a.chooseRow(rows[0])
					}
				}).Label(a.t("Search notes", "搜索文件内容")).Focus()
			} else {
				title := map[string]string{"files": a.t("FILES", "文件"), "outline": a.t("OUTLINE", "大纲"), "history": a.t("SAVED VERSIONS", "历史版本")}[sec]
				ui.Row().Style(row, s.Height(27), s.Padding(0, 7)).Children(func() {
					ui.Text(title).Style(small, s.FontWeight(s.Semibold))
					space()
					if sec == "files" {
						action("folder", a.t("New folder", "新建文件夹"), func() { a.nameDialog("folder", "", nil) })
					}
				})
			}
			if sec == "history" {
				ui.Show(func() bool { return len(a.history.Get()) == 0 }, func() { ui.Text(a.t("No saved versions", "暂无历史版本")).Style(small, s.Padding(8)) })
				ui.List(a.history, func(v library.Version) string { return v.ID + fmt.Sprint(v.CreatedAtMS) }, func(v library.Version, _ ui.ListRow) {
					label := time.UnixMilli(v.CreatedAtMS).Local().Format("01-02  15:04:05") + fmt.Sprintf("     %d B", v.SizeBytes)
					ui.Button(label).Style(quiet, s.Width(s.Fill), s.Justify(s.Start), s.TextColor(ink)).OnClick(func() { a.historical(v.ID) })
				}).Style(fill)
			} else {
				ui.Show(func() bool { return len(a.items.Get()) == 0 }, func() {
					ui.Text(map[string]string{"files": a.t("Create a note to start.", "新建一篇文档。"), "search": a.t("No results", "暂无结果"), "outline": a.t("Add a heading with #", "用 # 添加标题")}[sec]).Style(small, s.Padding(8))
				})
				ui.List(a.items, func(it item) string { return fmt.Sprintf("%s:%d", it.Path, it.Line) }, func(it item, _ ui.ListRow) {
					isActive := func() bool {
						t := a.selected.Get()
						a.changed.Get()
						return t != nil && t.doc.Path == it.Path && sec == "files"
					}
					ui.Button("").Label(it.Title).Tooltip(it.Path).Style(quiet, s.Padding(8, 9), s.Width(s.Fill), s.Gap(8), s.TextColor(ink), s.Justify(s.Start), s.When(isActive, on)).OnClick(func() { a.chooseRow(it) }).Children(func() {
						if sec == "files" {
							depth := min(strings.Count(it.Path, "/"), 6)
							if depth > 0 {
								ui.Box().Style(s.Width(10 * depth))
							}
							if it.Folder {
								ui.Dynamic(func() {
									a.changed.Get()
									if a.folded[it.Path] {
										icon("chev", 14)
									} else {
										icon("down", 14)
									}
								})
							} else {
								icon("file", 15)
							}
						}
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
							ui.Text(it.Title).Style(ellipsis, s.FontSize(13))
							if it.Detail != "" {
								ui.Text(it.Detail).Style(ellipsis, small)
							}
						})
					})
				}).OnActivate(a.chooseRow).Style(fill)
			}
		})
		space()
		rule()
		ui.Row().Style(row).Children(func() {
			action("settings", a.t("Settings", "设置"), func() { a.settings.Set(true) })
			ui.Button(a.t("Commands", "命令")).Style(quiet, small).OnClick(func() { a.palette.Open.Set(true) })
			space()
			action("command", a.t("Quick open", "快速打开"), a.quickOpen)
		})
	})
}
func (a *session) desk() {
	ui.Column().Style(full, s.Background(paper)).Children(func() {
		ui.Show(func() bool { return !a.focus.Get() }, func() {
			ui.Row().Style(row, s.Padding(10, 14), s.Height(55)).Children(func() {
				action("sidebar", a.t("Toggle sidebar", "切换侧栏"), func() { a.sidebar.Set(!a.sidebar.Peek()) })
				ui.Row().Style(row, s.Grow(1), s.MinWidth(0), s.Overflow(s.ScrollX)).Children(func() {
					ui.Dynamic(func() {
						a.changed.Get()
						for _, t := range a.tabs {
							active := func() bool { return a.selected.Get() == t }
							ui.Row().Style(s.NoShrink(true), s.Radius(7), s.Align(s.Center), s.When(active, s.Background(shelf))).Children(func() {
								ui.Button(func() string {
									t.st.Version()
									a.changed.Get()
									prefix := ""
									if t.modified() {
										prefix = "• "
									}
									if t.pending != nil || t.missing {
										prefix = "! "
									}
									return prefix + path.Base(t.doc.Path)
								}).Style(quiet, s.MaxWidth(175), s.When(active, s.TextColor(ink), s.FontWeight(s.Semibold))).Tooltip(t.doc.Path).OnClick(func() { a.activate(t) })
								action("close", a.t("Close ", "关闭 ")+t.doc.Path, func() { a.closeTab(t) }).Style(s.Padding(3))
							})
						}
					})
				})
				ui.Show(func() bool { return a.selected.Get() != nil }, func() {
					ui.Row().Style(row, s.Gap(2), s.NoShrink(true)).Children(func() {
						for _, m := range []string{"live", "edit", "split", "preview"} {
							label := map[string]string{"live": a.t("Write", "写作"), "edit": a.t("Source", "源码"), "split": a.t("Split", "分栏"), "preview": a.t("Read", "阅读")}[m]
							ui.Button(label).Style(quiet, s.FontSize(13), s.When(func() bool {
								t := a.selected.Get()
								if t == nil {
									return false
								}
								t.st.Version()
								return a.effectiveMode(t) == m
							}, on)).OnClick(func() { a.switchMode(m) })
						}
					})
					action("search", a.t("Find and replace", "查找和替换"), func() {
						if t := a.current(); t != nil && !t.st.Composing() {
							if a.mode.Peek() == "preview" {
								a.switchMode("live")
							}
							t.st.Run(editor.FindReplace)
						}
					})
				})
				action("focus", a.t("Focus", "专注模式"), a.toggleFocus)
				action("save", a.t("Save", "保存"), func() { a.save(a.current(), nil) }).Style(s.TextColor(accent))
			})
			rule()
		}, func() {
			ui.Row().Style(s.Height(36), s.Justify(s.End), s.Padding(2, 12)).Children(func() { action("focus", a.t("Exit focus", "退出专注"), a.toggleFocus) })
		})
		ui.Dynamic(func() {
			t := a.selected.Get()
			if t == nil {
				ui.Column().Style(fill, s.Align(s.Center), s.Justify(s.Center), s.Gap(13)).Children(func() {
					ui.Image(portrait).Fit(ui.Contain).Style(s.Width(124), s.Height(124))
					ui.Text(a.t("What are you writing today?", "今天想写点什么？")).Style(s.FontSize(23), s.Font("Georgia"))
					ui.Button(a.t("New note", "新建文档")).Style(quiet, on).OnClick(a.newNote)
					ui.Button(a.t("Quick open", "快速打开")).Style(quiet).OnClick(a.quickOpen)
					ui.Text(a.notice).Style(small)
				})
				return
			}
			untrack(func() { a.editorDesk(t) })
		})
	})
}
func (a *session) editorDesk(t *tab) {
	ui.Show(func() bool { a.changed.Get(); return (t.pending != nil || t.missing) && a.comparison.Get() == nil }, func() {
		ui.Row().Style(row, s.Padding(7, 16), s.Background(selected)).Children(func() {
			ui.Text(func() string {
				a.changed.Get()
				if t.missing {
					return a.t("File moved or unavailable", "原文件已移动或无法读取")
				}
				return a.t("Also edited on disk", "磁盘上的文件也被修改了")
			}).Style(s.TextColor(accent))
			space()
			ui.Show(func() bool { a.changed.Get(); return t.pending != nil }, func() {
				ui.Button(a.t("Review changes", "审阅差异")).Style(quiet, s.TextColor(ink)).OnClick(func() { a.reviewDisk(t) })
			})
			ui.Button(a.t("Save a copy", "另存副本")).Style(quiet, s.TextColor(ink)).OnClick(func() { a.copyAs(t) })
		})
	})
	ui.Dynamic(func() {
		r := a.comparison.Get()
		if r != nil && r.tab == t {
			untrack(func() { a.showReview(r) })
			return
		}
		t.location.Get()
		m := a.effectiveMode(t)
		pad := 24
		if m == "split" {
			pad = 14
		}
		ui.Column().Style(fill, s.Padding(pad, 8, 0)).Children(func() { untrack(func() { a.paper(t, m) }) })
	})
	rule()
	a.status(t)
}
func (a *session) showReview(r *review) {
	ui.Row().Style(row, s.Padding(8, 16), s.Background(shelf)).Children(func() {
		left, confirm := a.t("Disk   /   Your draft", "磁盘版本   /   你的草稿"), a.t("Keep both…", "保留两份…")
		if r.historic {
			left = a.t("Earlier   /   Current", "历史版本   /   当前版本")
			confirm = a.t("Restore as draft", "恢复为草稿")
		}
		if r.input != nil {
			left = a.t("Before input   /   Current", "输入前   /   当前草稿")
		}
		ui.Text(left).Style(s.FontWeight(s.Semibold))
		space()
		ui.Button(a.t("Back", "返回")).Style(quiet).OnClick(func() { a.comparison.Set(nil) })
		if r.input != nil {
			ui.Button(a.t("Keep current draft", "保留当前草稿")).Style(quiet).OnClick(func() {
				if a.comparison.Peek() == r && r.tab == a.current() && r.tab.input == r.input {
					r.tab.input = r.input.earlier
					a.comparison.Set(nil)
					a.bump()
				}
			})
		}
		ui.Button(confirm).Style(quiet, on).OnClick(func() { a.applyReview(r) })
	})
	draft := r.tab.draft()
	if !draft.SameFormat(r.other) {
		if detail := a.formatDiff(r.other.EncodedText(r.other.Text), draft.EncodedText(r.tab.st.Buffer.String())); detail != "" {
			ui.Text(detail).Style(small, s.Padding(6, 16), s.Background(shelf), s.Width(s.Fill))
		}
	}
	editor.DiffView(r.view).Style(fill)
}

// The diff viewer only sees normalized text. Show the first differing
// separator even when both files use a mixture of line endings.
func (a *session) formatDiff(left, right string) string {
	var details []string
	encoding := func(raw string) string {
		if strings.HasPrefix(raw, "\ufeff") {
			return "UTF-8 BOM"
		}
		return "UTF-8"
	}
	if l, r := encoding(left), encoding(right); l != r {
		details = append(details, l+"  /  "+r)
	}
	ending := func(raw string) (string, string) {
		i := strings.IndexAny(raw, "\r\n")
		if i < 0 {
			return "", ""
		}
		if raw[i] == '\n' {
			return "LF", raw[i+1:]
		}
		if strings.HasPrefix(raw[i:], "\r\n") {
			return "CRLF", raw[i+2:]
		}
		return "CR", raw[i+1:]
	}
	for n := 1; ; n++ {
		var l, r string
		l, left = ending(left)
		r, right = ending(right)
		if l == "" || r == "" {
			break
		}
		if l != r {
			details = append(details, fmt.Sprintf(a.t("Line %d   %s  /  %s", "第 %d 行   %s  /  %s"), n, l, r))
			break
		}
	}
	return strings.Join(details, "   ·   ")
}
func (a *session) language() {
	if strings.HasPrefix(a.locale.Peek(), "zh") {
		a.locale.Set("en")
	} else {
		a.locale.Set("zh-Hans")
	}
	a.applyAppearance()
	a.persist()
}
func (a *session) toggleFocus() { a.focus.Set(!a.focus.Peek()) }
func (a *session) quickOpen()   { a.palette.Open.Set(true) }
func (a *session) dialogs() {
	// A backdrop click or Escape must not discard a copy that may no
	// longer exist in the source tab. Keep the field and its selection.
	ui.Watch(a.naming.Get, func(current, previous *naming) {
		if current == nil && previous != nil && a.pendingCopy == previous && !a.busy {
			a.naming.Set(previous)
			a.copyBlocked()
		}
	})
	ui.DialogFor(a.naming, func(n *naming, panel ui.Element) {
		label := map[string]string{"new": a.t("New note", "新建文档"), "copy": a.t("Save a copy", "另存副本"), "folder": a.t("New folder", "新建文件夹"), "rename": a.t("Rename or move", "重命名或移动")}[n.op]
		panel.Label(label).Style(s.Width(420), s.Padding(24), s.Gap(14))
		ui.Text(label).Style(s.FontWeight(s.Bold), s.FontSize(20))
		ui.Text(a.t("Path inside this folder. Existing files are never replaced.", "输入工作区内的相对路径，不会覆盖已有文件。")).Style(small)
		field := ui.TextInput(n.name).OnSubmit(func() { a.named(n) })
		field.Label(a.t("File name", "文件名")).Focus()
		field.SetTextSelection(0, len(n.name.Peek()))
		cancel := a.t("Cancel", "取消")
		if n.op == "copy" {
			cancel = a.t("Discard copy", "放弃副本")
		}
		ui.Row().Style(row, s.Justify(s.End)).Children(func() {
			ui.Button(cancel).OnClick(func() { a.cancelName(n) })
			ui.Button(label).Style(on).OnClick(func() { a.named(n) })
		})
	})
	ui.Dialog(a.profilesOpen, func(panel ui.Element) {
		panel.Style(s.Width(440), s.Gap(12))
		ui.Text(a.t("Workspace profiles", "工作区配置")).Style(s.FontSize(18))
		ui.ScrollView().Style(s.MaxHeight(400)).Children(func() {
			for _, n := range a.profilesList {
				ui.Button(n).Style(quiet).OnClick(func() { a.switchProfile(n) })
			}
		})
	})
	ui.Dialog(a.settings, func(panel ui.Element) {
		panel.Style(s.Width(462), s.Gap(17), s.Padding(26))
		ui.Dynamic(func() {
			a.locale.Get()
			ui.Row().Style(row).Children(func() {
				ui.Text(a.t("Preferences", "偏好设置")).Style(s.FontSize(20), s.FontWeight(s.Bold))
				space()
				action("close", a.t("Done", "完成"), func() { a.settings.Set(false) })
			})
			ui.Row().Style(row).Children(func() {
				ui.Text(a.t("Appearance", "外观"))
				space()
				for _, k := range []string{"system", "light", "dark"} {
					ui.Button(map[string]string{"system": a.t("System", "系统"), "light": a.t("Light", "浅色"), "dark": a.t("Dark", "深色")}[k]).Style(quiet, s.When(func() bool { return a.theme.Get() == k }, on)).OnClick(func() { a.theme.Set(k); a.applyAppearance(); a.persist() })
				}
			})
			ui.Row().Style(row).Children(func() {
				ui.Text(a.t("Language", "语言"))
				space()
				ui.Button(a.t("简体中文", "English")).OnClick(a.language)
			})
			rule()
			ui.Button(a.t("Import Viva 2 backup…", "导入 Viva 2 备份…")).OnClick(func() { a.settings.Set(false); a.importBackup() })
			ui.Button(a.t("Switch profile…", "切换配置…")).OnClick(func() { a.settings.Set(false); a.profiles() })
			ui.Text(a.t("Viva Preview 3.0   ·   Local files   ·   Separate settings", "Viva 3.0 预览版   ·   本地文件   ·   独立配置")).Style(small)
		})
	})
}

type actionDef struct {
	id, label string
	key       ui.Key
	mod       ui.Modifiers
	run       func()
}

func (a *session) commands() {
	actions := func() []actionDef {
		return []actionDef{
			{"file", a.t("Open file…", "打开文件…"), ui.KeyO, ui.Cmd, a.chooseFile},
			{"folder", a.t("Open folder…", "打开文件夹…"), ui.KeyO, ui.Cmd | ui.Shift, a.chooseFolder},
			{"new", a.t("New note", "新建文档"), ui.KeyN, ui.Cmd, a.newNote},
			{"save", a.t("Save", "保存"), ui.KeyS, ui.Cmd, func() { a.save(a.current(), nil) }},
			{"copy", a.t("Save a copy…", "另存副本…"), ui.KeyS, ui.Cmd | ui.Shift, func() { a.copyAs(a.current()) }},
			{"rename", a.t("Rename or move…", "重命名或移动…"), ui.KeyF2, 0, a.rename},
			{"search", a.t("Search folder", "全局搜索"), ui.KeyF, ui.Cmd | ui.Shift, func() { a.setSection("search") }},
			{"outline", a.t("Document outline", "文档大纲"), ui.KeyL, ui.Cmd | ui.Shift, func() { a.setSection("outline") }},
			{"history", a.t("History", "历史版本"), ui.KeyH, ui.Cmd | ui.Shift, func() { a.setSection("history") }},
			{"close", a.t("Close tab", "关闭标签"), ui.KeyW, ui.Cmd, func() { a.closeTab(a.current()) }},
			{"image", a.t("Paste image", "粘贴图片"), ui.KeyV, ui.Cmd | ui.Alt, a.pasteImage},
			{"focus", a.t("Focus mode", "专注模式"), ui.KeyF, ui.Cmd | ui.Alt | ui.Shift, a.toggleFocus},
			{"settings", a.t("Settings", "设置"), ui.KeyComma, ui.Cmd, func() { a.settings.Set(true) }},
			{"live", a.t("Write", "写作"), ui.Key1, ui.Cmd, func() { a.switchMode("live") }},
			{"edit", a.t("Source", "源码"), ui.Key2, ui.Cmd, func() { a.switchMode("edit") }},
			{"split", a.t("Split", "分栏"), ui.Key3, ui.Cmd, func() { a.switchMode("split") }},
			{"preview", a.t("Read", "阅读"), ui.Key4, ui.Cmd, func() { a.switchMode("preview") }},
		}
	}
	for _, act := range actions() {
		ui.Shortcut(act.mod, act.key, act.run)
	}
	ui.Shortcut(ui.Cmd, ui.KeyB, func() { a.sidebar.Set(!a.sidebar.Peek()) })
	ui.Shortcut(ui.Cmd, ui.KeyP, a.quickOpen)
	ui.Shortcut(ui.Cmd, ui.KeyK, a.quickOpen)
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.comparison.Peek() != nil {
			a.comparison.Set(nil)
		} else {
			a.focus.Set(false)
		}
	})
	command.Palette(a.palette, func() []command.Item {
		a.locale.Get()
		a.changed.Get()
		var list []command.Item
		for _, act := range actions() {
			list = append(list, command.Item{ID: act.id, Title: act.label, Shortcut: command.Shortcut{Mods: act.mod, Key: act.key}})
		}
		for _, name := range a.list {
			list = append(list, command.Item{ID: "file:" + name, Title: path.Base(name), Detail: path.Dir(name), Keywords: name})
		}
		return list
	}, func(id string) {
		if name, ok := strings.CutPrefix(id, "file:"); ok {
			a.open(name, 0)
			return
		}
		for _, act := range actions() {
			if act.id == id {
				act.run()
				return
			}
		}
	})
}
