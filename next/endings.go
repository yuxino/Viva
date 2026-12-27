package main

import (
	"crypto/sha256"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
)

// A format received after local edits refers to breaks in the last disk
// snapshot, not the lines currently visible. Keep the actual splice positions
// from MyGo. This records neither keystrokes nor a second copy of the text.
type breakEdit struct{ before, after, delta int }
type breakBatch []breakEdit

type breakHistory struct {
	edits         []breakBatch
	saved, staged int
	restore       *replacement
}

// A disk format change over local edits leaves the native undo stack
// in its earlier format. After a whole-document replacement MyGo owns
// exact separators again. Remember the boundary, including the breaks,
// so Undo returns to the mapped draft and Redo to the restored snapshot.
// Only whole replacements need comparison. No document copy is retained.
type replacement struct {
	before, after [32]byte
	active        bool
}

func snapshotKey(s editor.Snapshot) [32]byte {
	hash := sha256.New()
	_, _ = s.WriteTo(hash)
	var key [32]byte
	hash.Sum(key[:0])
	return key
}

func (h *breakHistory) useNative(before, after editor.Snapshot) {
	h.restore = &replacement{snapshotKey(before), snapshotKey(after), true}
}

func (h *breakHistory) native() bool { return h.restore != nil && h.restore.active }

func (h *breakHistory) record(old, next editor.Snapshot, changes []editor.Change) {
	if r := h.restore; r != nil && len(changes) == 1 && changes[0] == (editor.Change{OldEnd: old.Len(), NewEnd: next.Len()}) {
		from, to := snapshotKey(old), snapshotKey(next)
		if from == r.after && to == r.before {
			r.active = false
		} else if from == r.before && to == r.after {
			r.active = true
		}
	}
	var batch breakBatch
	for _, c := range changes {
		from, at := old.LineOf(c.OldStart), next.LineOf(c.NewStart)
		removed := old.LineOf(c.OldEnd) - from
		added := next.LineOf(c.NewEnd) - at
		// Like MyGo, preserve paired breaks on a replacement. The
		// surplus is inserted or removed after the paired range.
		if added != removed {
			paired := min(removed, added)
			batch = append(batch, breakEdit{from + paired, at + paired, added - removed})
		}
	}
	if len(batch) > 0 {
		h.edits = append(h.edits, batch)
	}
}

// Keep only edits newer than the newly accepted formatting. A save may
// finish after more input, so the saved index is captured with its snapshot.
func (h *breakHistory) advance(saved, start int) {
	h.restore = nil
	h.edits = h.edits[start:]
	h.saved, h.staged = saved-start, 0
	if len(h.edits) == 0 {
		h.edits = nil
	}
}

// Cancel inverse edits before applying any line styles. Undoing a join
// restores the removed break itself, not the style of its new neighbour.
func netBreakEdits(edits []breakBatch) []breakBatch {
	var result []breakBatch
	inverse := func(a, b breakEdit) bool {
		return a.before == b.after && a.after == b.before && a.delta == -b.delta
	}
	for _, edit := range edits {
		if n := len(result); n > 0 && slices.EqualFunc(result[n-1], edit, inverse) {
			result = result[:n-1]
		} else {
			result = append(result, edit)
		}
	}
	return result
}

// Replay just the structural edits on a private buffer. MyGo supplies
// the same line-ending inheritance rules as normal typing. The resulting
// template is used only for its separators, never as the user's content.
func mappedEndings(d, source library.Document, edits []breakBatch) library.Document {
	body := source.EditorText()
	steps := netBreakEdits(edits)
	if len(steps) == 0 {
		return d.WithLineEndings(body)
	}
	shadow := editor.NewBuffer(body)
	for _, batch := range steps {
		for _, step := range batch {
			s := shadow.Snapshot()
			if step.delta > 0 {
				i := s.LineStart(step.after)
				shadow.EditRemote(editor.Edit{Start: i, End: i, Text: strings.Repeat(".\n", step.delta)})
			} else {
				shadow.EditRemote(editor.Edit{Start: s.LineStart(step.after), End: s.LineStart(step.after - step.delta)})
			}
		}
	}
	var result strings.Builder
	_, _ = shadow.Snapshot().WriteTo(&result)
	return d.WithLineEndings(result.String())
}
