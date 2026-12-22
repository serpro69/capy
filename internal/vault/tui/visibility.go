package tui

import (
	"sort"
	"strings"

	"github.com/serpro69/capy/internal/vault"
)

// toolMode is how the reader shows tool activity: calls, their inputs and
// their results. An edit or a subagent launch is not tool activity.
type toolMode uint8

const (
	toolsHidden toolMode = iota // the opening state
	toolsFull
)

// next is the mode the t key selects from this one.
func (t toolMode) next() toolMode { return (t + 1) % (toolsFull + 1) }

func (t toolMode) label() string {
	if t == toolsFull {
		return "full"
	}
	return "off"
}

// readerPrefs are the reader's visibility choices. The root model holds one
// set for the whole invocation and hands each viewer a copy. The zero value is
// the opening state.
type readerPrefs struct {
	system bool     // show decoded system messages
	tools  toolMode // how tool activity is shown
}

// shows reports whether a message that is one display element is shown. A tool
// result, an executable input or a patch output is tool activity. An edit is
// classified by decoded evidence (TranscriptMessage.Edit), never by a name.
func (p readerPrefs) shows(m vault.TranscriptMessage) bool {
	switch m.Role {
	case vault.RoleSystem:
		return p.system
	case vault.RoleTool:
		return m.Edit || p.showsCalls()
	}
	return true
}

// showsCalls reports whether a call inside an assistant message has a row.
func (p readerPrefs) showsCalls() bool { return p.tools != toolsHidden }

// hidesAny reports whether the preferences hide the message or one of its
// calls. The details linked from a call are messages of their own.
func (p readerPrefs) hidesAny(m vault.TranscriptMessage) bool {
	if len(m.Parts) == 0 {
		return !p.shows(m)
	}
	if p.showsCalls() {
		return false
	}
	for _, part := range m.Parts {
		if part.Call && part.Start < part.End {
			return true
		}
	}
	return false
}

// jumpReveal is the reveal for a global result's source group: all of it when
// the preferences hide any of it, because the line alone does not say which of
// its messages or calls the result matched. An empty group, for a line whose
// record the viewer does not show, reveals nothing. Only a jump calls it, so an
// ordinary opening reveals nothing even though it also starts at line zero.
func (p readerPrefs) jumpReveal(messages []vault.TranscriptMessage, g sourceGroup) reveal {
	for i := g.first; i < g.limit; i++ {
		if p.hidesAny(messages[i]) {
			return reveal{message: g.first, more: g.limit - g.first - 1, active: true}
		}
	}
	return reveal{}
}

// revealFor is the reveal that keeps a canonical position readable under these
// preferences: none when they already show it. A position inside a call of a
// mixed message reveals that call alone, and any other its whole message.
func (p readerPrefs) revealFor(messages []vault.TranscriptMessage, pos findPosition) reveal {
	if pos.message < 0 || pos.message >= len(messages) {
		return reveal{}
	}
	m := messages[pos.message]
	if len(m.Parts) == 0 || pos.field != findBody {
		if p.shows(m) {
			return reveal{}
		}
		return reveal{message: pos.message, active: true}
	}
	if i := partAt(m.Parts, pos.offset); i >= 0 && m.Parts[i].Call && !p.showsCalls() {
		return reveal{message: pos.message, part: i + 1, active: true}
	}
	return reveal{}
}

// partAt returns the part whose bytes of the canonical body include offset, or
// -1. Parts without bytes include none. Two parts never share an offset: a
// newline separates them.
func partAt(parts []vault.TranscriptPart, offset int) int {
	i := sort.Search(len(parts), func(i int) bool { return parts[i].End >= offset })
	for ; i < len(parts) && parts[i].Start <= offset; i++ {
		if parts[i].Start < parts[i].End {
			return i
		}
	}
	return -1
}

// A reveal shows what the preferences hide, in its place: one message or one
// call for a search hit inside it, or a global result's source group. It never
// changes a preference. A frame has at most one. The zero value reveals
// nothing.
type reveal struct {
	message int
	// more counts the messages after message that are revealed with it. A
	// source group is consecutive in the canonical slice.
	more int
	// part, when set, limits the reveal to one call of message and the detail
	// linked from it: the part's index plus one. Zero reveals whole messages.
	part   int
	active bool
}

func (r reveal) last() int { return r.message + r.more }

// covers reports whether a whole message is revealed.
func (r reveal) covers(i int) bool {
	return r.part == 0 && r.within(i)
}

// within reports whether the reveal shows a message or any part of it.
func (r reveal) within(i int) bool {
	return r.active && r.message <= i && i <= r.last()
}

// coversCall reports whether one call of a message is revealed, alone or with
// the rest of its message.
func (r reveal) coversCall(i, part int) bool {
	return r.within(i) && (r.part == 0 || r.part == part+1)
}

// visibility is the filter one layout was built with. A layout serves only the
// visibility it records: scope and width alone do not identify its rows.
type visibility struct {
	prefs  readerPrefs
	reveal reveal
	// detail marks a tool detail the reader or a search opened. It shows its
	// one message whatever the preferences hide.
	detail bool
}

func (v visibility) shows(i int, m vault.TranscriptMessage) bool {
	return v.detail || v.prefs.shows(m) || v.reveal.covers(i)
}

// showsCall reports whether the call at one part of message i has a row.
func (v visibility) showsCall(i, part int) bool {
	return v.detail || v.prefs.showsCalls() || v.reveal.coversCall(i, part)
}

// showsLinked reports whether the detail a call links to is shown. It is
// message i, and a reveal of its call alone shows it too.
func (v visibility) showsLinked(owner, part, i int, m vault.TranscriptMessage) bool {
	return v.shows(i, m) || v.reveal.part != 0 && v.reveal.coversCall(owner, part)
}

// wanted is the visibility of the active frame's normal layout.
func (m viewerModel) wanted() visibility {
	return visibility{prefs: m.prefs, reveal: m.reveal, detail: m.target.kind == viewerTargetTool}
}

// revealAt is the reveal that keeps a position of the active frame's own scope
// readable. A tool detail hides nothing, so it needs none.
func (m viewerModel) revealAt(messages []vault.TranscriptMessage, pos findPosition) reveal {
	if m.target.kind == viewerTargetTool {
		return reveal{}
	}
	return m.prefs.revealFor(messages, pos)
}

// canonicalMessages is the complete transcript of the frame's own scope. A
// plain find view may present one tool's detail instead.
func (m viewerModel) canonicalMessages() []vault.TranscriptMessage {
	if m.find.view.plain {
		return m.find.view.normal.messages
	}
	return m.active.messages
}

// appliedPrefs returns the preferences of the rows on screen. A plain find
// view records them on its owner projection, which a detail never replaces.
func (m viewerModel) appliedPrefs() readerPrefs {
	if f := m.find.view; f.plain && f.ownerProjection != nil {
		return f.ownerProjection.transcript.shown.prefs
	}
	return m.active.shown.prefs
}

// setPrefs applies the invocation's preferences to the active frame. Suspended
// frames catch up when they are restored (restoreTarget).
func (m viewerModel) setPrefs(p readerPrefs) viewerModel {
	if p == m.prefs {
		return m
	}
	m.prefs = p
	if !m.ready {
		return m
	}
	m = m.retireShownReveal()
	if m.find.editing || m.find.view.plain || m.find.latest != nil {
		return m.reissueFind(true)
	}
	return m.refilter()
}

// refilter lays the normal view out again after a preference or reveal change
// at the same width, without rendering what both filters show. It keeps the
// top element and the reader's row within it, clamped to the rows that element
// now has. When that element is no longer shown, the last row of the nearest
// preceding visible element takes its place, or failing that the first row.
func (m viewerModel) refilter() viewerModel {
	want := m.wanted()
	if m.active.shown == want {
		return m
	}
	top, ok := m.active.elementAt(m.vp.YOffset)
	rt := m.active.refiltered(m.styles, want)
	if !ok {
		return m.withLayout(rt, m.wrapWidth, 0)
	}
	// A header belongs to its message, whichever element it now heads. Any
	// other row is counted from the start of its element's own text.
	inText := m.vp.YOffset - top.row - top.headerRows()
	pos := findPosition{message: top.message}
	if inText >= 0 {
		pos = top.position(rt.messages)
	}
	row := 0
	if i := rt.elementFor(pos); i >= 0 {
		e := rt.elements[i]
		row = e.row
		if !e.hidden && inText >= 0 {
			row += min(e.headerRows()+inText, rt.end(i)-e.row-1)
		}
	}
	return m.withLayout(rt, m.wrapWidth, row)
}

// retireShownReveal drops a reveal that the preferences now show anyway, all
// of it, so a later change of preference hides it with the rest.
func (m viewerModel) retireShownReveal() viewerModel {
	if !m.reveal.active {
		return m
	}
	messages := m.canonicalMessages()
	for i := m.reveal.message; i <= m.reveal.last() && i < len(messages); i++ {
		if m.prefs.hidesAny(messages[i]) {
			return m
		}
	}
	m.reveal = reveal{}
	return m
}

// retireLeftReveal drops the normal view's reveal once the reader has scrolled
// it fully off screen. Only the reader's own scrolling and marker jumps call
// it: a resize, a status or a restored frame never dismisses a reveal. Rows
// above the window may disappear, so the reading position is re-anchored
// first. A search keeps its reveal wherever the reader scrolls, and one still
// being prepared is left alone.
func (m viewerModel) retireLeftReveal() viewerModel {
	if !m.reveal.active || m.findShown() || m.find.latest != nil || m.active.shown.reveal != m.reveal {
		return m
	}
	if m.active.revealOnScreen(m.vp.YOffset, m.vp.Height) {
		return m
	}
	m.reveal = reveal{}
	return m.refilter()
}

// emptyState tells the reader why a transcript with messages shows no rows,
// and which keys bring some back.
func (m viewerModel) emptyState() string {
	parts := []string{"no visible messages"}
	if m.active.hasTools && !m.prefs.showsCalls() {
		parts = append(parts, "t shows tool calls")
	}
	if m.active.hasSystem && !m.prefs.system {
		parts = append(parts, "s shows system messages")
	}
	return fitRow(m.styles.Help.Render(strings.Join(parts, " · ")), m.width)
}
