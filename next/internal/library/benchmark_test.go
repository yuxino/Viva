package library

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func longText() string {
	const target = (9 << 19)
	line := "## 夏日来信\n\n在海边写下第二段。 **行间注释** and `code`.\n\n"
	return strings.Repeat(line, (target-len("终章"))/len(line)) + strings.Repeat(" ", (target-len("终章"))%len(line)) + "终章"
}

func BenchmarkLongDocument(b *testing.B) {
	lib, root, _ := workspace(b)
	raw := longText()
	write(b, filepath.Join(root, "long.md"), raw)
	b.Run("Read4.5MiB", func(b *testing.B) {
		b.SetBytes(int64(len(raw)))
		for b.Loop() {
			d, err := lib.Read("long.md")
			check(b, err)
			if len(d.Text) != len(raw) {
				b.Fatal("truncation")
			}
		}
	})
	b.Run("FindLastLine", func(b *testing.B) {
		for b.Loop() {
			matches, err := lib.Search(b.Context(), "终章")
			check(b, err)
			if len(matches) != 1 {
				b.Fatal("missing final line")
			}
		}
	})
	b.Run("SaveWithHistory", func(b *testing.B) {
		d, err := lib.Read("long.md")
		check(b, err)
		for i := 0; b.Loop(); i++ {
			d.Text = raw + fmt.Sprint(i)
			d, err = lib.Save(d)
			check(b, err)
			if d.HistoryWarning {
				b.Fatal("version not saved")
			}
		}
	})
}

func BenchmarkTenThousandFiles(b *testing.B) {
	lib, root, _ := workspace(b)
	for d := range 100 {
		dir := filepath.Join(root, fmt.Sprintf("笔记-%03d", d))
		check(b, os.Mkdir(dir, 0700))
		for i := range 100 {
			text := "# 随笔\n\nA plain text Markdown file."
			if d == 99 && i == 99 {
				text += "\n唯一命中"
			}
			write(b, filepath.Join(dir, fmt.Sprintf("日记-%03d.md", i)), text)
		}
	}
	b.Run("List", func(b *testing.B) {
		for b.Loop() {
			files, err := lib.List()
			check(b, err)
			if len(files) != 10_000 {
				b.Fatal("missing files")
			}
		}
	})
	b.Run("SearchLastFile", func(b *testing.B) {
		for b.Loop() {
			results, err := lib.Search(b.Context(), "唯一命中")
			check(b, err)
			if len(results) != 1 || results[0].Path != "笔记-099/日记-099.md" || results[0].Line != 4 {
				b.Fatalf("lost result: %#v", results)
			}
		}
	})
}
