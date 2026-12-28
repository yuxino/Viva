package main

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	_ "golang.org/x/image/webp"
)

type heading struct {
	line, level int
	name        string
}

func inspectLines(b *editor.Buffer, style bool, selected []editor.Selection) ([]heading, []editor.LineStyle, []editor.Replacement) {
	var titles []heading
	var sizes []editor.LineStyle
	var marks []editor.Replacement
	var fence byte
	var length int
	n := b.LineCount()
	for i := 0; i < n; i++ {
		raw := b.Line(i)
		if raw == "" {
			if style && fence == 0 {
				sizes = append(sizes, editor.LineStyle{Line: i, Font: editor.Font{Size: 10}, LineHeight: 1.35})
			}
			continue
		}
		line := strings.TrimLeft(raw, " ")
		if len(raw)-len(line) > 3 || line == "" {
			continue
		}
		if i == 0 && line == "---" {
			fence = '-'
			continue
		}
		if fence == '-' {
			if line == "---" || line == "..." {
				fence = 0
			}
			continue
		}
		if line[0] == '~' || line[0] == 96 {
			count := 1
			for count < len(line) && line[count] == line[0] {
				count++
			}
			if count >= 3 {
				if fence == 0 {
					fence = line[0]
					length = count
				} else if fence == line[0] && count >= length && strings.TrimSpace(line[count:]) == "" {
					fence = 0
				}
				continue
			}
		}
		if fence != 0 {
			continue
		}
		rank := len(line) - len(strings.TrimLeft(line, "#"))
		title := rank > 0 && rank <= 6 && rank < len(line) && (line[rank] == ' ' || line[rank] == '\t')
		if title {
			titles = append(titles, heading{i, rank, strings.TrimSpace(line[rank:])})
		}
		if !style {
			continue
		}
		if title {
			sizes = append(sizes, editor.LineStyle{Line: i, Font: editor.Font{Size: []float32{0, 32, 24, 20, 18, 17, 16}[rank], Weight: 650}, LineHeight: 1.55})
		}
		start := b.Offset(editor.Pos{Line: i})
		if slices.ContainsFunc(selected, func(sel editor.Selection) bool { return sel.Start() <= start+len(raw) && sel.End() >= start }) {
			continue
		}
		start += len(raw) - len(line)
		mark := func(a, end int, label string) {
			marks = append(marks, editor.Replacement{Start: start + a, End: start + end, Text: label, Color: accent})
		}
		switch {
		case title:
			mark(0, rank+1, "")
		case strings.HasPrefix(line, "- [ ] "):
			mark(0, 5, "☐")
		case strings.HasPrefix(line, "- [x] ") || strings.HasPrefix(line, "- [X] "):
			mark(0, 5, "☑")
		case strings.HasPrefix(line, "- "):
			mark(0, 1, "•")
		case strings.HasPrefix(line, "> "):
			mark(0, 1, "│")
		}
		// Keep code, escapes and complex inline constructs literal. Decorations never change bytes.
		if strings.ContainsAny(line, "\\[]") || strings.ContainsRune(line, 96) {
			continue
		}
		for j := 0; j < len(line); {
			before, after, ok := strings.Cut(line[j:], "**")
			if !ok {
				break
			}
			end := strings.Index(after, "**")
			if end <= 0 {
				break
			}
			k := j + len(before)
			mark(k, k+2, "")
			mark(k+2+end, k+4+end, "")
			j = k + 4 + end
		}
	}
	return titles, sizes, marks
}
func (a *session) effectiveMode(t *tab) string {
	m := a.mode.Get()
	if t.st.Buffer.Len() > 1<<20 {
		return "edit"
	}
	return m
}
func (a *session) largeMessage() string {
	return a.t("Over 1 MiB. Source stays available without truncation.", "超过 1 MiB，保留完整源码编辑，不截断内容。")
}
func (a *session) switchMode(m string) {
	if t := a.current(); t != nil {
		if t.st.Composing() {
			a.say(a.t("Finish the current input first.", "请先确认输入法候选。"))
			return
		}
		if t.st.Buffer.Len() > 1<<20 && m != "edit" {
			a.say(a.t("Over 1 MiB. Source stays available without truncation.", "超过 1 MiB，保留完整源码编辑，不截断内容。"))
			return
		}
	}
	a.comparison.Set(nil)
	a.mode.Set(m)
	a.persist()
}
func (a *session) write(t *tab, live bool) {
	st := t.st
	st.Font = editor.Font{Size: 15}
	st.LineNumbers = editor.LineNumbersOn
	st.LineHeight = 1.65
	st.Theme = &editor.Theme{Background: paper, Text: ink, Selection: accent.Alpha(.24), Cursor: accent}
	if live {
		st.Font = editor.Font{Family: "Georgia", Size: 18}
		st.LineHeight = 1.73
		st.LineNumbers = editor.LineNumbersOff
	}
	if !live {
		st.Buffer.SetLanguage(editor.LanguageFor(t.doc.Path))
	} else {
		st.Buffer.SetLanguage(nil)
	}
	st.Refresh()
	if live {
		ui.Effect(func() {
			st.Version()
			sel := st.Selections()
			ui.Untrack(func() int {
				if st.Buffer.Len() > 512<<10 || st.Buffer.LineCount() > 5000 {
					st.SetLineStyles(nil)
					st.SetReplacements(nil)
					return 0
				}
				_, sizes, marks := inspectLines(st.Buffer, true, sel)
				st.SetLineStyles(sizes)
				st.SetReplacements(marks)
				return 0
			})
		})
	} else {
		st.SetReplacements(nil)
		st.SetLineStyles(nil)
	}
	editor.View(st).ObserveInput(func(ev ui.InputEvent) { a.observeInput(t, ev) }).Style(fill).Ref(&t.editorView).Focus()
}
func reviewTheme() *editor.Theme {
	return &editor.Theme{Background: paper, Text: ink, Added: s.LightDark(s.Hex("#435995"), s.Hex("#aec7ff")), Deleted: s.LightDark(s.Hex("#985116"), s.Hex("#ffd76a")), Modified: accent}
}
func (a *session) preview(t *tab) {
	lib, name := a.lib, t.doc.Path
	opts := &markdown.Options{Theme: &markdown.Theme{FontSize: 17, LineHeight: 1.52, Font: "Georgia", Link: accent},
		LoadImage: func(url string) (ui.ImageSource, error) {
			b, err := lib.ReadImage(name, url)
			if err != nil {
				return nil, err
			}
			return ui.DecodeBitmap(b)
		},
		OnLink: func(url string) bool {
			if strings.HasPrefix(url, "#") {
				return false
			}
			if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "mailto:") {
				return false
			}
			if !strings.Contains(url, ":") && !strings.HasPrefix(url, "/") {
				part, _, _ := strings.Cut(url, "#")
				a.open(path.Join(path.Dir(name), part), 0)
			}
			return true
		}}
	preview := ui.NewScrollState()
	if a.mode.Peek() == "split" {
		// Only source scrolling drives the preview. Reading the other pane never moves the caret.
		ui.Effect(func() {
			first, last := t.st.VisibleLines()
			y := t.st.ScrollY()
			cap := preview.MaxY()
			lines := t.st.Buffer.LineCount()
			if last <= first || cap == 0 {
				return
			}
			share := float32(first) / float32(max(1, lines-(last-first+1)))
			if y <= 0 {
				share = 0
			} else if last >= lines-1 {
				share = 1
			}
			ui.Untrack(func() int { preview.ScrollTo(0, cap*min(1, share)); return 0 })
		})
	}
	ui.ScrollView().TrackScroll(preview).Style(fill, s.Padding(0, 12, 24)).Children(func() {
		markdown.View(func() string {
			t.st.Version()
			if t.st.Buffer.Len() > 1<<20 {
				return a.t("Large document. Switch to source.", "长文请切换到源码。")
			}
			return t.st.Buffer.String()
		}, opts)
	})
}
func (a *session) paper(t *tab, m string) {
	if t.st.Buffer.Len() > 1<<20 {
		m = "edit"
	}
	if m == "split" {
		ratio := ui.NewSignal(float32(a.ratio * 100))
		ui.Watch(ratio.Get, func(v, _ float32) { a.ratio = float64(v) / 100 })
		ui.SplitPercent(ratio, func() { a.write(t, false) }, func() { a.preview(t) }).Limits(ui.SplitLimits{FirstMin: 245, SecondMin: 245}).Reset(50).Style(fill)
		return
	}
	ui.Column().Style(fill, s.Align(s.Center)).Children(func() {
		ui.Column().Style(fill, s.MaxWidth(806), s.Padding(0, 32)).Children(func() {
			if m == "preview" {
				a.preview(t)
			} else {
				a.write(t, m == "live")
			}
		})
	})
}
func (a *session) refreshRows() {
	switch a.section.Peek() {
	case "outline":
		if t := a.current(); t != nil {
			titles, _, _ := inspectLines(t.st.Buffer, false, nil)
			rows := make([]item, 0, len(titles))
			for _, h := range titles {
				rows = append(rows, item{Path: t.doc.Path, Title: strings.Repeat("   ", h.level-1) + h.name, Line: h.line + 1})
			}
			a.items.Set(rows)
		} else {
			a.items.Set(nil)
		}
	case "files":
		names := append(slices.Clone(a.list), a.folders...)
		sort.Strings(names)
		rows := make([]item, 0, len(names))
		dirs := map[string]bool{}
		for _, n := range a.folders {
			dirs[n] = true
		}
		for _, n := range names {
			visible := true
			for dir := path.Dir(n); dir != "."; dir = path.Dir(dir) {
				if a.folded[dir] {
					visible = false
					break
				}
			}
			if visible {
				rows = append(rows, item{Title: path.Base(n), Path: n, Folder: dirs[n]})
			}
		}
		a.items.Set(rows)
	}
}
func (a *session) setSection(s string) {
	a.focus.Set(false)
	a.sidebar.Set(true)
	a.section.Set(s)
	if s == "history" {
		a.loadHistory()
	} else if s == "search" {
		a.doSearch(a.query.Peek())
	} else {
		a.refreshRows()
	}
}
func (a *session) chooseRow(r item) {
	if r.Folder {
		a.folded[r.Path] = !a.folded[r.Path]
		a.refreshRows()
		a.bump()
		return
	}
	a.open(r.Path, r.Line)
}
func counts(text string) int {
	total := 0
	word := false
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			total++
			word = false
			continue
		}
		letter := unicode.IsLetter(r) || unicode.IsNumber(r)
		if letter && !word {
			total++
		}
		word = letter
	}
	return total
}
func (a *session) status(t *tab) {
	words := ui.NewSignal(-1)
	ui.Effect(func() {
		t.st.Version()
		snap := t.st.Buffer.Snapshot()
		section := a.section.Get()
		if a.win == nil {
			return
		}
		var cancel context.CancelFunc
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		time.AfterFunc(180*time.Millisecond, func() {
			if ctx.Err() != nil {
				return
			}
			count := counts(snap.String())
			a.post(func() {
				if ctx.Err() != nil || a.current() != t || t.st.Buffer.Version() != snap.Version() {
					return
				}
				words.Set(count)
				if section == "outline" {
					a.refreshRows()
				}
			})
		})
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(14), s.Height(36), s.Padding(0, 22), small).Children(func() {
		ui.Show(func() bool {
			a.changed.Get()
			return t.previous != nil && t.pending == nil && !t.missing && a.comparison.Get() == nil
		}, func() {
			ui.Button(a.t("Before reload", "查看刷新前版本")).Style(quiet, s.TextColor(accent)).OnClick(func() {
				if t.previous != nil {
					a.compare(t, *t.previous, true)
				}
			})
		})
		ui.Show(func() bool { a.changed.Get(); return t.formatDraft != nil }, func() {
			// A pointer press must not end composition before the guard runs.
			revert := ui.Button(a.t("Revert file format", "撤销格式更改")).KeepFocus().Style(quiet, s.TextColor(accent))
			revert.OnClick(func() {
				if !t.saving && !t.st.Composing() {
					// Keyboard activation removes the focused button. Return to
					// this tab's editor without moving its selection or viewport.
					if revert.Focused() {
						t.editorView.Focus(ui.FocusOptions{PreventScroll: true})
					}
					t.formatDraft = nil
					a.comparison.Set(nil)
					if t.pending != nil && t.pending.Text == t.doc.Text {
						t.acceptDisk(*t.pending)
						t.pending = nil
						a.say(a.t("Using the file format on disk", "已采用磁盘上的文件格式"))
					}
					a.bump()
				}
			})
		})
		ui.Text(a.notice).Style(s.Grow(1), s.MinWidth(0), s.NoWrap(true), s.Ellipsis("…"))
		ui.Text(func() string {
			a.changed.Get()
			t.st.Version()
			if t.backupFailed {
				return a.t("Backup failed · Save to retry", "备份失败 · 保存时重试")
			}
			if t.saving {
				return a.t("Saving…", "保存中")
			}
			if t.missing {
				return a.t("Only in memory", "仅在内存中")
			}
			if t.pending != nil {
				return a.t("Needs review", "待审阅")
			}
			if t.input != nil && !t.st.Composing() {
				return a.t("Review selection before saving", "保存前请核对选区")
			}
			if t.modified() {
				return a.t("Unsaved", "未保存")
			}
			return a.t("On disk", "已写入磁盘")
		})
		ui.Text(func() string {
			if words.Get() < 0 {
				return ""
			}
			return fmt.Sprintf(a.t("%d words", "%d 字词"), words.Get())
		})
		ui.Text(func() string {
			p := t.st.CursorPos()
			line := t.st.Buffer.Line(p.Line)
			n := utf8.RuneCountInString(line[:min(p.Col, len(line))])
			return fmt.Sprintf(a.t("Ln %d   Col %d", "行 %d   列 %d"), p.Line+1, n+1)
		})
	})
}
