package tui

import "github.com/serpro69/capy/internal/vault"

// readerPrefs are the reader's visibility choices. The root model holds one
// set for the whole invocation and hands each viewer a copy. The zero value is
// the opening state.
type readerPrefs struct {
	system bool // show decoded system messages
}

func (p readerPrefs) shows(m vault.TranscriptMessage) bool {
	return p.system || m.Role != vault.RoleSystem
}

// jumpReveal is the reveal for a global result's source group: all of it when
// the preferences hide any of it, because the line alone does not say which of
// its messages the result matched. An empty group, for a line whose record the
// viewer does not show, reveals nothing. Only a jump calls it, so an ordinary
// opening reveals nothing even though it also starts at line zero.
func (p readerPrefs) jumpReveal(messages []vault.TranscriptMessage, g sourceGroup) reveal {
	for i := g.first; i < g.limit; i++ {
		if !p.shows(messages[i]) {
			return reveal{message: g.first, more: g.limit - g.first - 1, active: true}
		}
	}
	return reveal{}
}

// revealFor is the reveal that keeps canonical message i readable under these
// preferences: none when they already show it.
func (p readerPrefs) revealFor(messages []vault.TranscriptMessage, i int) reveal {
	if i < 0 || i >= len(messages) || p.shows(messages[i]) {
		return reveal{}
	}
	return reveal{message: i, active: true}
}

// A reveal shows canonical messages that the preferences hide, in their place:
// one message for a search hit inside it, or a global result's source group.
// It never changes a preference. A frame has at most one. The zero value
// reveals nothing.
type reveal struct {
	message int
	// more counts the messages after message that are revealed with it. A
	// source group is consecutive in the canonical slice.
	more   int
	active bool
}

func (r reveal) last() int { return r.message + r.more }

func (r reveal) covers(i int) bool {
	return r.active && r.message <= i && i <= r.last()
}

// visibility is the filter one layout was built with. A layout serves only the
// visibility it records: scope and width alone do not identify its rows.
type visibility struct {
	prefs  readerPrefs
	reveal reveal
}

func (v visibility) shows(i int, m vault.TranscriptMessage) bool {
	return v.prefs.shows(m) || v.reveal.covers(i)
}

// wanted is the visibility of the active frame's normal layout.
func (m viewerModel) wanted() visibility {
	return visibility{prefs: m.prefs, reveal: m.reveal}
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
// top element and the reader's row within it. When that element is no longer
// shown, the last row of the nearest preceding visible element takes its
// place, or failing that the first row.
func (m viewerModel) refilter() viewerModel {
	want := m.wanted()
	if m.active.shown == want {
		return m
	}
	top, _ := m.active.elementAt(m.vp.YOffset)
	anchor, delta := m.active.anchorAt(m.vp.YOffset), m.vp.YOffset-top.row
	rt := m.active.refiltered(m.styles, want)
	m = m.withLayout(rt, m.wrapWidth, rt.rowForAnchor(anchor))
	if rt.showsMessage(anchor.message) {
		m.vp.SetYOffset(m.vp.YOffset + delta)
	}
	return m
}

// retireShownReveal drops a reveal that the preferences now show anyway, all
// of it, so a later change of preference hides those messages with the rest.
func (m viewerModel) retireShownReveal() viewerModel {
	if !m.reveal.active {
		return m
	}
	messages := m.canonicalMessages()
	for i := m.reveal.message; i <= m.reveal.last() && i < len(messages); i++ {
		if !m.prefs.shows(messages[i]) {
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
	for i := m.reveal.message; i <= m.reveal.last(); i++ {
		if m.active.onScreen(i, m.vp.YOffset, m.vp.Height) {
			return m
		}
	}
	m.reveal = reveal{}
	return m.refilter()
}

// emptyState tells the reader why a transcript with messages shows no rows.
func (m viewerModel) emptyState() string {
	return fitRow(m.styles.Help.Render("no visible messages · s shows system messages"), m.width)
}
