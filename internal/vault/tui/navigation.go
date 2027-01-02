package tui

import (
	"fmt"

	"github.com/serpro69/capy/internal/vault"
)

// The reader jumps by turn and by edit: { and } go to the previous and the
// next prompt, ( and ) to the previous and the next recorded edit. Both wrap.
// A jump puts its target on the first row of the window, unless the last page
// holds it further down, and the frame remembers that target until the reader
// scrolls or moves the focus themselves (jumpTarget). The next jump starts
// from it, so that consecutive jumps advance through targets the last page
// shows together, and every normal layout the frame installs lands on it again
// (landOnGoal): a reflow cannot put the clamped row in its place.
//
// A tool detail has no turns of its own. The jumps do nothing there, also in
// a detail a search opened: the reader returns to its transcript first.

// jumpKind is what a jump goes to.
type jumpKind uint8

const (
	jumpNone   jumpKind = iota
	jumpPrompt          // a user prompt, which starts a turn
	jumpEdit            // a recorded edit
)

// isTarget reports whether a canonical message is a target of the kind. Every
// human entry is a prompt, a queued one too. An edit is classified by decoded
// evidence (TranscriptMessage.Edit), never by a tool name.
func (k jumpKind) isTarget(m vault.TranscriptMessage) bool {
	switch k {
	case jumpPrompt:
		return m.Role == vault.RoleUser
	case jumpEdit:
		return m.Role == vault.RoleTool && m.Edit
	}
	return false
}

// navIndex holds the jump targets of one transcript scope: its canonical
// messages that are prompts and those that are edits, each in canonical order.
// It is derived once, when the scope is opened (setActive), and is immutable:
// frames and earlier models share it. Nil has no targets.
type navIndex struct {
	prompts, edits []int
}

// indexTargets derives the jump targets of a scope from its canonical
// messages.
func indexTargets(messages []vault.TranscriptMessage) *navIndex {
	var index navIndex
	for i, m := range messages {
		switch {
		case jumpPrompt.isTarget(m):
			index.prompts = append(index.prompts, i)
		case jumpEdit.isTarget(m):
			index.edits = append(index.edits, i)
		}
	}
	return &index
}

// of returns the targets of a kind.
func (n *navIndex) of(kind jumpKind) []int {
	switch {
	case n == nil:
	case kind == jumpPrompt:
		return n.prompts
	case kind == jumpEdit:
		return n.edits
	}
	return nil
}

// jumpTarget is the logical target of the reader's last jump: a canonical
// message of the frame's scope. The zero value is none.
type jumpTarget struct {
	kind    jumpKind
	message int
}

func (t jumpTarget) set() bool { return t.kind != jumpNone }

// glyphTarget marks the border of the prompt a jump went to, where the last
// page holds it below the window's first row. It is the glyph of a focused
// marker, which says the same of an edit.
const glyphTarget = "▶"

// jump goes to the previous (delta < 0) or the next target of a kind. A scope
// without one leaves the reader where they are, and a search as it is.
func (m viewerModel) jump(kind jumpKind, delta int) viewerModel {
	message, ok := m.jumpFrom(kind, delta)
	if !ok {
		return m
	}
	return m.goTo(jumpTarget{kind: kind, message: message})
}

// jumpFrom returns the target a jump of a kind reaches, one step before or
// after the place it starts from: the frame's last target, or else the first
// row the window paints (topRow). Places are compared in display order, which for a Codex call
// shown after an edit is not the canonical one. The step wraps. ok is false
// when the scope has no target of the kind.
func (m viewerModel) jumpFrom(kind jumpKind, delta int) (message int, ok bool) {
	if len(m.targets.of(kind)) == 0 {
		return 0, false
	}
	r, top := m.active, m.topRow()
	// from is the element the jump starts from. A target that is this element
	// lies before the start only for a reader below its first row.
	from, below := r.elementIndexAt(top), false
	if m.goal.set() {
		from = r.elementFor(findPosition{message: m.goal.message})
	} else if from >= 0 {
		below = top > r.elements[from].row
	}
	first, last, before, after := -1, -1, -1, -1
	for i, e := range r.elements {
		// A prompt or an edit is one element. A group header borrows the place
		// of its first member, which is neither.
		if e.limit != 0 || e.header || !kind.isTarget(r.messages[e.message]) {
			continue
		}
		if first < 0 {
			first = e.message
		}
		last = e.message
		switch {
		case i < from || i == from && below:
			before = e.message
		case i > from && after < 0:
			after = e.message
		}
	}
	switch {
	case first < 0:
		return 0, false
	case delta < 0 && before >= 0:
		return before, true
	case delta < 0:
		return last, true
	case after >= 0:
		return after, true
	}
	return first, true
}

// topRow is the first row the window paints. That is not always the row at its
// offset: rows that await the reader are painted without what they have just
// hidden (windowRows).
func (m viewerModel) topRow() int {
	if rows := m.windowRows(); len(rows) > 0 {
		return rows[0]
	}
	return m.vp.YOffset
}

// goTo makes a target the frame's goal and shows it. A committed search, or
// search work still being prepared, ends first, and the frame's normal rows
// are back on the same key (leaveFind): no clear waits for them, so none can
// bring the reader back to the occurrence the search had selected, and the
// keys that follow the jump act on its target. An edit the reader hid is
// shown by the frame's one reveal, as a search hit inside it would be.
//
// A tool detail has no turns and no edits of its own, and the targets its
// frame holds can be its owner's: nothing is a target there.
func (m viewerModel) goTo(t jumpTarget) viewerModel {
	if m.target.kind == viewerTargetTool {
		return m
	}
	m.goal = t
	// The focus is carried from the rows on screen to the rows the jump ends
	// on. The normal rows a search kept can be of an earlier filter, without
	// the marker the reader has focused since: going through them would lose
	// it.
	from, focus := m.active, m.focusedMarker
	if m.findShown() || m.searching() {
		m = m.leaveFind()
	}
	// The jump supersedes whatever the frame revealed: a search's selected
	// occurrence, a global result or the target of an earlier jump. Its own
	// target takes the frame's one reveal, or needs none.
	m.reveal = m.revealAt(m.active.messages, findPosition{message: t.message})
	m = m.refilter()
	m.focusedMarker = m.active.markerLike(from, focus)
	return m.landOnGoal()
}

// landOnGoal puts the window on the frame's goal: its first row on the
// window's first, or as near as the last page allows. An edit's marker takes
// the focus, so that enter opens it wherever the window had to stop. Every
// layout the frame installs passes here (withLayout), and so does a change of
// the window's height, so a goal the last page clamped is never replaced by
// the row the window happened to start on. A goal stands over normal rows
// only: a jump leaves a search (goTo) and a search gives the goal up
// (applyFindResult).
func (m viewerModel) landOnGoal() viewerModel {
	if !m.goal.set() {
		return m
	}
	m.vp.SetYOffset(m.active.msgRowStart[m.goal.message])
	if m.goal.kind == jumpEdit {
		m.focusedMarker = m.active.markerOf(m.goal.message)
	}
	return m
}

// goalBelow reports whether a prompt is the frame's goal and the last page
// holds it below the window's first row: its border then says so.
func (m viewerModel) goalBelow(message int) bool {
	return m.goal.kind == jumpPrompt && m.goal.message == message && m.active.msgRowStart[message] != m.vp.YOffset
}

// turn returns the turn the reader is in and how many the transcript has. A
// turn runs from a prompt to the next one, so the number is that of the last
// prompt at or above the reader's place: the goal of their last jump while it
// stands, also where the last page keeps an earlier turn on the first row,
// and the first row the window paints otherwise. Zero is the preamble before the first prompt. A
// tool detail has no turns.
func (m viewerModel) turn() (at, of int) {
	prompts := m.targets.of(jumpPrompt)
	if m.target.kind == viewerTargetTool || len(prompts) == 0 {
		return 0, 0
	}
	var row int
	if m.goal.set() {
		row = m.active.msgRowStart[m.goal.message]
	} else {
		row = m.topRow()
	}
	for _, p := range prompts {
		if m.active.msgRowStart[p] <= row {
			at++
		}
	}
	return at, len(prompts)
}

// position is what the header says of the reader's place: the turn, where the
// transcript has any, and how far the window is through the rows on screen.
func (m viewerModel) position() string {
	progress := fmt.Sprintf("%d%%", m.vp.ScrollPercent())
	switch at, of := m.turn(); {
	case of == 0:
		return progress
	case at == 0:
		return "Preamble · " + progress
	default:
		return fmt.Sprintf("Turn %d/%d · %s", at, of, progress)
	}
}
