package main

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/yuxino/Viva/next/internal/library"
)

// Each unresolved composition owns its pre-input draft. Snapshots share
// the editor's immutable text. A later selection cannot confirm an older one.
type inputDraft struct {
	earlier    *inputDraft
	copyName   string
	before     editor.Snapshot
	format     library.Document
	selections []editor.Selection
	active     bool
	restoredAt uint64
	markedAt   uint64
	preeditAt  uint64
	clearing   bool
	redo       editor.Snapshot
	hasRedo    bool
}

func (t *tab) observeReplacement(ev ui.InputEvent) {
	if (t.input == nil && ev.Kind != ui.InputCompose) || !t.st.Focused() {
		return
	}
	if t.st.Composing() {
		if d := t.input; d != nil {
			// OnEdit sees Composing() already false for the final empty mark.
			// Only this update belongs to the mark. A subsequent edit is separate.
			d.clearing = ev.Kind == ui.InputCompose && ev.Text == ""
		}
		// An explicit replacement, including an empty one, commits only
		// the selection that owns this composition.
		if ev.Kind == ui.InputText && t.input != nil && t.input.active {
			t.input = t.input.earlier
		}
		return
	}
	// The editor can end a mark without another buffer change. Reconcile
	// against the settled document at the next interaction.
	if d := t.input; d != nil && d.markedAt == t.st.Buffer.Version() && t.inputRestored() {
		t.input = d.earlier
	}
	if ev.Kind != ui.InputCompose || ev.Text == "" {
		return
	}
	if t.input != nil {
		t.input.active = false
	}
	sel := t.st.Selections()
	before, format := t.st.Buffer.Snapshot(), t.draft()
	prior := t.dropMatchingDrafts(before, format)
	// Reuse mixed-ending templates. The editor snapshot owns the text.
	if format.SameFormat(t.doc) {
		format = t.doc
	} else if d := t.input; d != nil && format.SameFormat(d.format) {
		format = d.format
	}
	format.Text = ""
	t.input = &inputDraft{earlier: t.input, copyName: prior, before: before, format: format, selections: sel, active: true, markedAt: before.Version()}
}

// Equality with one draft says nothing about the others. Repeatedly
// selecting the same draft replaces its selection, without stacking copies.
func (t *tab) dropMatchingDrafts(current editor.Snapshot, format library.Document) string {
	var prior string
	for p := &t.input; *p != nil; {
		d := *p
		if d.matches(current, format) {
			prior = d.copyName
			*p = d.earlier
			continue
		}
		p = &d.earlier
	}
	return prior
}

// Compare immutable text in pieces instead of materializing every draft.
func (d *inputDraft) matches(current editor.Snapshot, format library.Document) bool {
	if current.Len() != d.before.Len() || !format.SameFormat(d.format) {
		return false
	}
	at := 0
	current.Chunks(0, current.Len(), func(chunk string) bool {
		if d.before.Slice(at, at+len(chunk)) != chunk {
			return false
		}
		at += len(chunk)
		return true
	})
	return at == current.Len()
}

// Observe actual buffer edits, including paste and editor commands. On
// undo back to the checkpoint, remember the inverse of the last change:
// MyGo replays it first on redo, even for a multi-step composition.
func (t *tab) afterInputEdit(old, next editor.Snapshot, changes []editor.Change) {
	d := t.input
	if d == nil {
		return
	}
	if t.st.Composing() || d.clearing {
		d.clearing = false
		d.preeditAt = next.Version()
	}
	b := t.st.Buffer
	canRedo := b.CanRedo()
	// Retyping the original text also restores it, without a redo step.
	// Marked text can match it transiently before the composition ends.
	if next.Version() == b.Version() && t.inputRestored() {
		if t.st.Composing() {
			d.markedAt = next.Version()
			return
		}
		// Passing this point again on redo must not replace the first
		// target with the text of an earlier edit.
		if canRedo && !d.hasRedo {
			d.redo = old
		}
		d.hasRedo = canRedo
		d.restoredAt = next.Version()
		return
	}
	if canRedo {
		return
	}
	// Editor commands such as paste bypass input observation. An empty
	// marked update can only remove text. An insertion after the matching
	// mark ended is a new edit, even if UnmarkText emitted no buffer change.
	if old.Version() == d.markedAt && !t.st.Composing() &&
		slices.ContainsFunc(changes, func(c editor.Change) bool { return c.NewEnd > c.NewStart }) {
		t.input = d.earlier
		return
	}
	// Only a divergent edit off the restored version retires the checkpoint.
	// An edit indistinguishable from a redo keeps the protection.
	if d.restoredAt != 0 && old.Version() == d.restoredAt &&
		(!d.hasRedo || next.Len() != d.redo.Len() || snapshotKey(next) != snapshotKey(d.redo)) {
		t.input = d.earlier
	}
}

func (t *tab) inputRestored() bool {
	d := t.input
	return t.st.Buffer.Len() == d.before.Len() && d.matches(t.st.Buffer.Snapshot(), t.draft())
}

// Review at a destructive boundary, not between input-method callbacks.
// Neither opening nor accepting the comparison writes a file.
func (a *session) reviewInput(t *tab) bool {
	if t.input == nil {
		return false
	}
	if t.st.Composing() {
		return true
	}
	t.dropMatchingDrafts(t.st.Buffer.Snapshot(), t.draft())
	d := t.input
	if d == nil {
		a.bump()
		return false
	}
	if t != a.current() {
		a.activate(t)
	}
	if t == a.current() {
		previous := d.format
		previous.Text = d.before.String()
		a.compareWithInput(t, previous, true, d)
	}
	return true
}
