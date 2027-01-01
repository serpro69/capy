package tui

import (
	"slices"
	"sort"
	"strings"

	"github.com/serpro69/capy/internal/vault"
)

// toolMode is how the reader shows tool activity: calls, their inputs and
// their results. An edit or a subagent launch is not tool activity.
type toolMode uint8

const (
	toolsHidden  toolMode = iota // the opening state
	toolsGrouped                 // a header for each run of activity, which enter opens
	toolsFull
)

// next is the mode the t key selects from this one.
func (t toolMode) next() toolMode { return (t + 1) % (toolsFull + 1) }

func (t toolMode) label() string {
	switch t {
	case toolsGrouped:
		return "grouped"
	case toolsFull:
		return "full"
	}
	return "off"
}

// readerPrefs are the reader's choices of what is shown and how. The root
// model holds one set for the whole invocation and hands each viewer a copy.
// The zero value is the opening state.
type readerPrefs struct {
	system       bool     // show decoded system messages
	tools        toolMode // how tool activity is shown
	hideEdits    bool     // hide edit markers, which an opening shows
	hideProgress bool     // hide the prose of explicit commentary, which an opening shows dimmed
	hideTimes    bool     // hide the recorded times, which an opening shows
	plainText    bool     // show prose as its escaped source, which an opening renders as Markdown
}

// filter is what the preferences show, whatever the rendering mode: the mode
// changes how prose is laid out and never which text has a row.
func (p readerPrefs) filter() readerPrefs {
	p.plainText = false
	return p
}

// modeLabel names the rendering mode.
func (p readerPrefs) modeLabel() string {
	if p.plainText {
		return "plain text"
	}
	return "Markdown"
}

// shows reports whether a message that is one display element is shown. A tool
// result, an executable input or a patch output is tool activity. An edit is
// classified by decoded evidence (TranscriptMessage.Edit), never by a name,
// and has a preference of its own: the tool mode does not apply to it.
func (p readerPrefs) shows(m vault.TranscriptMessage) bool {
	switch m.Role {
	case vault.RoleSystem:
		return p.system
	case vault.RoleTool:
		if m.Edit {
			return !p.hideEdits
		}
		return p.showsCalls()
	}
	return true
}

// forDetail are the preferences the rows of a tool detail depend on. A detail
// shows its one message whatever a filter hides, and only the time in its
// heading follows a preference.
func (p readerPrefs) forDetail() readerPrefs { return readerPrefs{hideTimes: p.hideTimes} }

// showsCalls reports whether the preferences alone give every call inside an
// assistant message a row. In grouped mode a call has one only while the
// reader keeps its group open.
func (p readerPrefs) showsCalls() bool { return p.tools == toolsFull }

// showsProse reports whether the preferences show the prose of an assistant
// message. Only explicit commentary (TranscriptMessage.Progress) can be
// hidden, and its calls keep their own decision.
func (p readerPrefs) showsProse(m vault.TranscriptMessage) bool {
	return !p.hideProgress || !m.Progress
}

// hidesPart reports whether the preferences hide one part of an assistant
// message: a call by the tool mode, prose by the progress preference.
func (p readerPrefs) hidesPart(m vault.TranscriptMessage, part vault.TranscriptPart) bool {
	if part.Call {
		return !p.showsCalls()
	}
	return !p.showsProse(m)
}

// hidesAny reports whether the preferences hide the message, one of its calls
// or its prose. The details linked from a call are messages of their own. A
// group the reader opened is not consulted: a reveal over rows it already
// shows changes nothing.
func (p readerPrefs) hidesAny(m vault.TranscriptMessage) bool {
	if len(m.Parts) == 0 {
		return !p.shows(m)
	}
	for _, part := range m.Parts {
		if part.Start < part.End && p.hidesPart(m, part) {
			return true
		}
	}
	return false
}

// hides reports whether the preferences hide any of what a reveal covers: the
// one part it names, or any part of its messages.
func (p readerPrefs) hides(messages []vault.TranscriptMessage, r reveal) bool {
	if r.part != 0 {
		if r.message >= len(messages) || r.part > len(messages[r.message].Parts) {
			return false
		}
		m := messages[r.message]
		return p.hidesPart(m, m.Parts[r.part-1])
	}
	for i := r.message; i <= r.last() && i < len(messages); i++ {
		if p.hidesAny(messages[i]) {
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
// preferences: none when they already show it. A position inside a call or
// inside hidden prose of an assistant message reveals that part alone, and any
// other its whole message.
func (p readerPrefs) revealFor(messages []vault.TranscriptMessage, pos findPosition) reveal {
	// A group header is synthetic: it shows no text a preference could hide.
	if pos.message < 0 || pos.message >= len(messages) || pos.field == findGroup {
		return reveal{}
	}
	m := messages[pos.message]
	if len(m.Parts) == 0 || pos.field != findBody {
		if p.shows(m) {
			return reveal{}
		}
		return reveal{message: pos.message, active: true}
	}
	if i := partAt(m.Parts, pos.offset); i >= 0 && p.hidesPart(m, m.Parts[i]) {
		return reveal{message: pos.message, part: i + 1, active: true}
	}
	return reveal{}
}

// selectionReveal is the reveal a search gives its selected occurrence in the
// rows of its owner: none for a collapsed message, whose detail opens instead.
func (p readerPrefs) selectionReveal(messages []vault.TranscriptMessage, pos findPosition) reveal {
	if messages[pos.message].Collapsed {
		return reveal{}
	}
	return p.revealFor(messages, pos)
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

// A reveal shows what the preferences hide, in its place: one message, one
// call or one run of prose for a search hit inside it, or a global result's
// source group. It never changes a preference. A frame has at most one. The
// zero value reveals nothing.
type reveal struct {
	message int
	// more counts the messages after message that are revealed with it. A
	// source group is consecutive in the canonical slice.
	more int
	// part, when set, limits the reveal to one part of message: a call and the
	// detail linked from it, or the run of prose the part belongs to. It is
	// the part's index plus one. Zero reveals whole messages.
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

// coversProse reports whether the run of prose over parts [first, limit) of a
// message is revealed: by the part of it a hit lies in, or with the rest of
// its message. A call revealed alone is in no run, because it interrupts the
// prose around it.
func (r reveal) coversProse(i, first, limit int) bool {
	return r.within(i) && (r.part == 0 || first < r.part && r.part <= limit)
}

// visibility is the filter one layout was built with. A layout serves only the
// visibility it records: scope and width alone do not identify its rows.
type visibility struct {
	prefs  readerPrefs
	reveal reveal
	// opened are the tool groups the reader opened in this frame. They show
	// their members in grouped mode only and are remembered in the others.
	opened *openGroups
	// detail marks a tool detail the reader or a search opened. It shows its
	// one message whatever the preferences hide.
	detail bool
}

// grouped reports whether runs of tool activity are laid out under a header.
// A tool detail is one message and has none.
func (v visibility) grouped() bool { return !v.detail && v.prefs.tools == toolsGrouped }

func (v visibility) shows(i int, m vault.TranscriptMessage) bool {
	return v.detail || v.prefs.shows(m) || v.reveal.covers(i)
}

// showsCall reports whether the call at one part of message i has a row.
func (v visibility) showsCall(i, part int) bool {
	return v.detail || v.prefs.showsCalls() || v.reveal.coversCall(i, part)
}

// showsProse reports whether the run of prose over parts [first, limit) of
// message i has rows. A tool detail holds no prose.
func (v visibility) showsProse(i int, m vault.TranscriptMessage, first, limit int) bool {
	return v.prefs.showsProse(m) || v.reveal.coversProse(i, first, limit)
}

// showsLinked reports whether the detail a call links to is shown. It is
// message i, and a reveal of its call alone shows it too.
func (v visibility) showsLinked(owner, part, i int, m vault.TranscriptMessage) bool {
	return v.shows(i, m) || v.reveal.part != 0 && v.reveal.coversCall(owner, part)
}

// interrupts reports whether a call paints a row between the prose around it:
// its own, the detail it links to or, in grouped mode, the header of its
// group. A call without a summary paints nothing in any mode.
func (v visibility) interrupts(messages []vault.TranscriptMessage, mi, i int) bool {
	part := messages[mi].Parts[i]
	if part.Silent() {
		return false
	}
	if v.grouped() || part.Start < part.End && v.showsCall(mi, i) {
		return true
	}
	di := mi + part.Detail
	return part.Detail != 0 && v.showsLinked(mi, i, di, messages[di])
}

// frameFilter is the filter of a frame's normal rows. A tool detail shows its
// one message, which is no prose: its rows are the same in both rendering
// modes, so its filter records none and the mode never makes them stale.
func frameFilter(prefs readerPrefs, shown reveal, opened *openGroups, detail bool) visibility {
	if detail {
		prefs = prefs.filter()
	}
	return visibility{prefs: prefs, reveal: shown, opened: opened, detail: detail}
}

// wanted is the visibility of the active frame's normal layout.
func (m viewerModel) wanted() visibility {
	return frameFilter(m.prefs, m.reveal, m.opened, m.target.kind == viewerTargetTool)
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

// appliedShown returns the filter of the rows on screen. A plain find view
// records it on its owner projection, which a detail never replaces.
func (m viewerModel) appliedShown() visibility {
	if f := m.find.view; f.plain && f.ownerProjection != nil {
		return f.ownerProjection.transcript.shown
	}
	return m.active.shown
}

// rowsFollowReader reports whether the rows on screen were laid out under the
// frame's current filter: the reader's preferences, the groups they opened and
// the frame's reveal. A reveal that was retired while its rows are still on
// screen shows nothing the reader may copy or open any longer. A tool detail
// shows its one message under every filter, so its rows follow the few
// preferences that change them (forDetail). Rows of another rendering mode
// show the same text, as rows of another width do.
func (m viewerModel) rowsFollowReader() bool {
	applied := m.appliedShown()
	if applied.detail {
		return applied.prefs.forDetail() == m.prefs.forDetail()
	}
	return applied.prefs.filter() == m.prefs.filter() && applied.opened == m.opened && applied.reveal == m.reveal
}

// setPrefs applies the invocation's preferences to the active frame. Suspended
// frames catch up when they are restored (restoreTarget).
func (m viewerModel) setPrefs(p readerPrefs) viewerModel {
	if p == m.prefs {
		return m
	}
	filtered := p.filter() != m.prefs.filter()
	m.prefs = p
	if !m.ready {
		return m
	}
	if !filtered {
		// The rendering mode hides nothing. Normal rows stay until the reflow
		// the scheduler queues replaces them (ensureLayout), and a plain find
		// view has the same rows in both modes, so search work that prepares
		// one goes on. Normal rows a cleared search or a return is waiting
		// for are prepared in the mode the reader now wants.
		if r := m.find.latest; r != nil && r.normal && !r.follow {
			return m.reissueFind(true)
		}
		return m
	}
	return m.retireShownReveal().applyChoices()
}

// toggleGroup opens or closes one tool group of the active frame. The frame
// remembers it through every tool mode. The reveal is retired when the
// reader's own groups show everything it covers, before or after the change:
// they made that text visible themselves, so closing a group hides it like
// the rest. A search then reveals its selected occurrence again with the rows
// it prepares.
func (m viewerModel) toggleGroup(key groupKey) viewerModel {
	before := m.opened
	m.opened = before.toggled(key)
	if m.active.revealShownBy(m.reveal, before) || m.active.revealShownBy(m.reveal, m.opened) {
		m.reveal = reveal{}
	}
	return m.applyChoices()
}

// applyChoices lays the frame out again after the reader changed a preference
// or a group. Normal rows are replaced on the key that changes them, also
// while a draft or pending search work stands over them. A plain find view
// has its rows prepared in the worker (rowsAwaitReader).
func (m viewerModel) applyChoices() viewerModel {
	searching := m.searching()
	if !m.find.view.plain {
		m = m.refilter()
	}
	if searching {
		return m.reissueFind(true)
	}
	return m
}

// inModeOf is the filter in the rendering mode that rows record.
func (v visibility) inModeOf(rows visibility) visibility {
	v.prefs.plainText = rows.prefs.plainText
	return v
}

// filterOnUpdate is the frame's filter in the rendering mode its rows have. A
// layout made on Update changes what is shown and never the mode, as it never
// changes the width: the worker does both (ensureLayout).
func (m viewerModel) filterOnUpdate() visibility {
	return m.wanted().inModeOf(m.active.shown)
}

// refilter lays the normal view out again after a preference or reveal change,
// without rendering what both filters show. Newly shown text is a draft: this
// runs on Update, at the width and in the rendering mode the rows have. It
// keeps the top element and the reader's row within it (readingPlace).
func (m viewerModel) refilter() viewerModel {
	want := m.filterOnUpdate()
	if m.active.shown == want {
		return m
	}
	place := m.active.placeAt(m.vp.YOffset)
	rt := m.active.redrafted(m.styles, want)
	// In grouped mode no preference shows a call: the reader's open groups do.
	// Once they and the preferences show all the reveal covers, it adds
	// nothing and is retired, so that a later choice hides that text with the
	// rest.
	if want.reveal.active && want.grouped() && rt.revealShownBy(want.reveal, want.opened) {
		m.reveal = reveal{}
		rt = rt.redrafted(m.styles, m.filterOnUpdate())
	}
	// The rows this replaces are needed no longer: the search state must not
	// keep them as the layout its next request starts from.
	m.find.view.normal, m.find.view.normalWidth = rt, m.wrapWidth
	return m.withLayout(rt, m.wrapWidth, rt.rowForPlace(place))
}

// retireOpenedReveal is refilter's retirement for normal rows the worker laid
// out: a reveal that the reader's open groups show anyway is dropped and its
// rows are laid out without it.
func (m viewerModel) retireOpenedReveal() viewerModel {
	shown := m.active.shown
	if !shown.reveal.active || !shown.grouped() || !m.active.revealShownBy(shown.reveal, shown.opened) {
		return m
	}
	m.reveal = reveal{}
	return m.refilter()
}

// retireShownReveal drops a reveal that the preferences now show anyway, all
// of it, so a later change of preference hides it with the rest.
func (m viewerModel) retireShownReveal() viewerModel {
	if m.reveal.active && !m.prefs.hides(m.canonicalMessages(), m.reveal) {
		m.reveal = reveal{}
	}
	return m
}

// retireLeftReveal drops the normal view's reveal once the reader has scrolled
// it fully off screen. Only the reader's own scrolling and marker jumps call
// it: a resize, a status or a restored frame never dismisses a reveal. Rows
// above the window may disappear, so the reading position is re-anchored
// first. A search keeps its reveal wherever the reader scrolls, and one still
// being prepared is left alone. A reflow in flight is no search: its request
// no longer serves the frame's filter and the scheduler replaces it.
func (m viewerModel) retireLeftReveal() viewerModel {
	if !m.reveal.active || m.findShown() || m.searching() || m.active.shown.reveal != m.reveal {
		return m
	}
	if m.active.revealOnScreen(m.vp.YOffset, m.vp.Height) {
		return m
	}
	m.reveal = reveal{}
	return m.refilter()
}

// A groupKey names one run of tool activity by its first and its last member.
// Runs are formed before any filter applies, so the key holds in every layout
// of the frame's transcript.
type groupKey struct{ first, last elementKey }

// openGroups is an immutable set of the groups the reader opened. A frame
// replaces it on every change, so two frames never share a mutable set and
// the pointer identifies its contents. Nil is the empty set.
type openGroups struct{ keys []groupKey }

func (o *openGroups) has(key groupKey) bool {
	return o != nil && slices.Contains(o.keys, key)
}

// toggled returns the set with key added or removed.
func (o *openGroups) toggled(key groupKey) *openGroups {
	if !o.has(key) {
		next := &openGroups{}
		if o != nil {
			next.keys = slices.Clone(o.keys)
		}
		next.keys = append(next.keys, key)
		return next
	}
	if len(o.keys) == 1 {
		return nil
	}
	return &openGroups{keys: slices.DeleteFunc(slices.Clone(o.keys), func(k groupKey) bool { return k == key })}
}

// toolCategory is a kind of call a group header counts, in the order the
// header names them.
type toolCategory uint8

const (
	toolReads toolCategory = iota
	toolSearches
	toolCommands
	toolOther
	toolCategories
)

// categoryOf classifies a call by its structured name alone. A search run
// through a shell is a command: arguments are never inspected. Unknown and
// absent names are other calls.
func categoryOf(name string) toolCategory {
	switch name {
	case "Read", "NotebookRead":
		return toolReads
	case "Grep", "Glob", "WebSearch", "web_search":
		return toolSearches
	case "Bash", "exec", "exec_command", "shell", "shell_command":
		return toolCommands
	}
	return toolOther
}

// A toolGroup is one run of consecutive tool activity in display order: call
// rows, the inputs linked from them and results. A prompt, prose, an edit, a
// system message or a launch ends a run, also when a filter hides it.
type toolGroup struct {
	key    groupKey
	header int // index of its header in the layout's elements
	open   bool
	// calls counts each invocation once, by category. An input or a result
	// adds no call. results counts the member messages, inputs and results
	// alike: it names a run without a call, which holds results alone.
	calls   [toolCategories]int
	results int
}

// isToolActivity reports whether an element is a call row or a message the
// tool preference hides.
func (r renderedTranscript) isToolActivity(e displayElement) bool {
	m := r.messages[e.message]
	if e.limit == 0 {
		return m.Role == vault.RoleTool && !m.Edit
	}
	return m.Parts[e.first].Call
}

// groupTools forms the runs of tool activity over the complete display order
// and puts a header before each. A member is shown while the reader keeps its
// group open, or by the layout's reveal. A call without a summary has no
// element: it is no member, is not counted and never starts a group.
func (r *renderedTranscript) groupTools() {
	elements := make([]displayElement, 0, len(r.elements)+len(r.elements)/4)
	for i := 0; i < len(r.elements); {
		if !r.isToolActivity(r.elements[i]) {
			elements = append(elements, r.elements[i])
			i++
			continue
		}
		end := i + 1
		for end < len(r.elements) && r.isToolActivity(r.elements[end]) {
			end++
		}
		g := toolGroup{key: groupKey{first: r.elements[i].key(), last: r.elements[end-1].key()}, header: len(elements)}
		g.open = r.shown.opened.has(g.key)
		header := r.elements[i]
		header.header, header.group, header.hidden, header.revealed = true, len(r.groups)+1, false, false
		elements = append(elements, header)
		for _, e := range r.elements[i:end] {
			e.group = header.group
			e.hidden = e.hidden && !g.open
			if e.limit != 0 {
				g.calls[categoryOf(r.messages[e.message].Parts[e.first].Name)]++
			} else {
				g.results++
			}
			elements = append(elements, e)
		}
		r.groups = append(r.groups, g)
		i = end
	}
	r.elements = elements
}

// groupIndex returns the position in groups of the run a key names, or -1.
func (r renderedTranscript) groupIndex(key groupKey) int {
	return slices.IndexFunc(r.groups, func(g toolGroup) bool { return g.key == key })
}

// revealShownBy reports whether a set of opened groups, with the preferences,
// shows everything a reveal covers, so that the reveal adds nothing to it. The
// members of a group do not depend on a reveal: any grouped rows of the
// transcript answer for any reveal of it, also one they were not laid out
// with, as in a frame restored while its rows are still being prepared.
func (r renderedTranscript) revealShownBy(shown reveal, opened *openGroups) bool {
	if !shown.active {
		return true
	}
	for _, e := range r.elements {
		m := r.messages[e.message]
		var covered, prose bool
		switch {
		case e.header:
		case e.limit == 0:
			// The detail linked from a call revealed alone is a member of
			// that call's group, which answers for both.
			covered = shown.covers(e.message)
		case m.Parts[e.first].Call:
			covered = shown.coversCall(e.message, e.first)
		default:
			covered, prose = shown.coversProse(e.message, e.first, e.limit), true
		}
		switch {
		case !covered:
		case e.group != 0:
			if !opened.has(r.groups[e.group-1].key) {
				return false
			}
		case e.limit == 0 && !r.shown.prefs.shows(m):
			return false // a system message or an edit: no group shows it
		case prose && !r.shown.prefs.showsProse(m):
			return false // hidden commentary: no group shows it either
		}
	}
	return true
}

// emptyState tells the reader why a transcript with messages shows no rows,
// and which keys bring some back.
func (m viewerModel) emptyState() string {
	parts := []string{"no visible messages"}
	if m.active.hasTools && !m.prefs.showsCalls() {
		parts = append(parts, "t shows tool calls")
	}
	if m.active.hasEdits && m.prefs.hideEdits {
		parts = append(parts, "d shows edits")
	}
	if m.active.hasProgress && m.prefs.hideProgress {
		parts = append(parts, "p shows progress")
	}
	if m.active.hasSystem && !m.prefs.system {
		parts = append(parts, "s shows system messages")
	}
	return fitRow(m.styles.Help.Render(strings.Join(parts, " · ")), m.width)
}
