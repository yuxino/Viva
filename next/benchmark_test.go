package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Benchmark the same 4.5 MiB draft and 1280×800 headless window as
// TestVivaLongDraft. Each input event includes the resulting MyGo frame.
// Run with go test -run '^$' -bench '^BenchmarkVivaLongDraft' -benchmem .
func BenchmarkVivaLongDraft(b *testing.B) {
	text := longDraft()
	b.Run("FirstFrame", func(b *testing.B) {
		// Start from a previously read document. Include a fresh session,
		// editor buffer and layout, excluding filesystem I/O and teardown.
		base, doc := editorFixture(b, text)
		b.ReportAllocs()
		b.SetBytes(int64(len(text)))
		for b.Loop() {
			a := newSession(base.base, "en")
			a.frozen = true
			a.attach(base.root, base.home, base.lib, base.list, base.folders)
			a.showDocument(doc, 0)
			tt := ui.NewTester(a.view, 1280, 800)
			b.StopTimer()
			if first, last := a.current().st.VisibleLines(); first != 0 || last <= first {
				b.Fatalf("invalid first frame, lines %d–%d", first, last)
			}
			tt.Close()
			b.StartTimer()
		}
	})

	// Reverse direction periodically so a long run never hits EOF.
	b.Run("Page", func(b *testing.B) {
		_, tt := openEditor(b, text)
		b.ReportAllocs()
		for i := 0; b.Loop(); i++ {
			key := ui.KeyPageDown
			if i/32%2 != 0 {
				key = ui.KeyPageUp
			}
			tt.Key(0, key)
		}
	})
	b.Run("Scroll", func(b *testing.B) {
		_, tt := openEditor(b, text)
		b.ReportAllocs()
		for i := 0; b.Loop(); i++ {
			dy := float32(120)
			if i/32%2 != 0 {
				dy = -dy
			}
			tt.Scroll(editorPoint, 0, dy)
		}
	})
	b.Run("TypeAndBackspace", func(b *testing.B) {
		a, tt := openEditor(b, text)
		buf := a.current().st.Buffer
		a.jump(buf.LineCount() / 2)
		tt.Frame()
		before := buf.Version()
		b.ReportAllocs()
		for b.Loop() {
			tt.Type("字")
			tt.Key(0, ui.KeyBackspace)
		}
		if buf.Version() == before || buf.String() != text {
			b.Fatal("edit did not round-trip")
		}
	})
}
