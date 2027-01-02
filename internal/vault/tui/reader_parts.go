package tui

import (
	"context"
	"sort"
	"strings"

	"github.com/serpro69/capy/internal/vault"
)

// A display element is a whole message (limit == 0), one call, or a run of
// prose parts that no visible call or marker interrupts. Its row is assigned
// by the layout that owns the index. A hidden element keeps its place in the
// order and paints no row, so hidden commentary still ends a run of tool
// activity. Its row is then the last row of the nearest preceding visible
// element, or the first row. A hidden member of a group has the row of its
// header.
type displayElement struct {
	message      int
	first, limit int
	line, row    int
	hidden       bool
	// group is one more than the position in renderedTranscript.groups of the
	// run of tool activity the element belongs to, or zero. header marks the
	// synthetic row that precedes the run in grouped mode. It carries the
	// place of the run's first member and no text of its own.
	group  int
	header bool
	// leads marks the element that stands for its message's first row: the
	// first one shown, or the first of a message that shows nothing. closes
	// marks an element that a blank row follows. In a plain find view that is
	// the last one shown of its message. The normal view separates blocks
	// instead (arrange).
	leads, closes bool
	// headed marks an element whose rows start with one structural row before
	// its own text: the heading of its message, the top border of a prompt or
	// the only row of a marker. A plain find view heads every message where it
	// leads. The normal view heads no assistant message (arrange).
	headed bool
	// opens marks the first run of prose of its message, where the run is made
	// (addEntry): the one an assistant message's cue stands beside.
	opens bool
	// cue is what the normal view paints beside the element's own text. A
	// plain find view has none.
	cue cueKind
	// timed marks the element whose first row ends in its message's recorded
	// time in the normal view: the one that leads an assistant message,
	// whether prose or a call (arrange). Every other message, and every
	// message of a plain find view, has its time in its heading or border.
	timed bool
	// revealed marks an element the layout's reveal keeps on screen for,
	// whether or not the preferences would show it anyway: what it covers,
	// and the prose around a call it reveals alone.
	revealed bool
	// form says what the rows of the element's own text are: those it paints,
	// or those a hidden element keeps.
	form bodyForm
	// kept are the rows a hidden element had when a layout last showed it, for
	// the layout that shows it again. Nil when it was never laid out, when
	// its rows were of another rendering mode, and for a marker.
	kept []string
	// wide are the runs of rows of the element's own text that are not
	// wrapped, by their positions in that text: the rows it paints or keeps.
	// The layout that reuses the rows takes the runs with them.
	wide []wideSpan
}

// paintedSpan is a run of painted elements by their positions in
// renderedTranscript.painted, both ends included. The zero value is not
// empty: see noSpan.
type paintedSpan struct{ from, to int }

// noSpan covers nothing.
var noSpan = paintedSpan{from: 0, to: -1}

// elementKey identifies an element's own text across layouts of the same
// messages at the same width. A run of prose is literal exactly when its
// message has prose outside it, so the key also decides how it renders. The
// rendering mode is no part of it: an element has the rows of one mode at a
// time, and their form says which (bodyForm).
type elementKey struct{ message, first, limit int }

func (e displayElement) key() elementKey {
	return elementKey{message: e.message, first: e.first, limit: e.limit}
}

// newTranscriptLayout orders every display element of the complete transcript
// and marks those the visibility hides. The caller lays out the rest in order.
func newTranscriptLayout(platform vault.Platform, messages []vault.TranscriptMessage, shown visibility) renderedTranscript {
	r := renderedTranscript{
		messages:    messages,
		platform:    platform,
		shown:       shown,
		msgRowStart: make([]int, len(messages)),
		elements:    make([]displayElement, 0, len(messages)),
		revealed:    noSpan,
	}
	for i := range r.msgRowStart {
		r.msgRowStart[i] = -1
	}
	for mi := 0; mi < len(messages); {
		mi = r.addEntry(mi)
	}
	if platform == vault.PlatformCodex {
		sort.SliceStable(r.elements, func(i, j int) bool { return r.elements[i].line < r.elements[j].line })
	}
	if shown.grouped() {
		r.groupTools()
	}
	markEnds(r.elements, len(messages))
	return r
}

// addEntry adds the elements of message mi and of the details its calls link
// to, and returns the next message. Details follow their owner in the
// canonical slice. They are emitted at the linked occurrence instead,
// including launches with no placeholder bytes.
func (r *renderedTranscript) addEntry(mi int) int {
	m := r.messages[mi]
	if len(m.Parts) == 0 {
		line := m.SourceLine
		if m.LaunchLine != nil {
			line = *m.LaunchLine
		}
		r.addWhole(mi, line, r.shown.shows(mi, m), r.shown.reveal.covers(mi))
		return mi + 1
	}
	next := mi + 1
	opened := false
	for i := 0; i < len(m.Parts); {
		if m.Parts[i].Call {
			next += r.addCall(mi, i)
			i++
			continue
		}
		// A run of prose spans the calls that paint nothing between its parts.
		end, last := i+1, i
		for end < len(m.Parts) && (!m.Parts[end].Call || !r.shown.interrupts(r.messages, mi, end)) {
			if !m.Parts[end].Call {
				last = end
			}
			end++
		}
		// A run ends on its last prose part, so the calls after it do not
		// change its identity when they are shown.
		end = last + 1
		r.hasProgress = r.hasProgress || m.Progress
		r.elements = append(r.elements, displayElement{message: mi, first: i, limit: end, line: m.Parts[i].Line,
			hidden: !r.shown.showsProse(mi, m, i, end), revealed: r.shown.reveal.within(mi), opens: !opened})
		opened = true
		for j := i + 1; j < end; j++ {
			if m.Parts[j].Call {
				next += r.addCall(mi, j)
			}
		}
		i = end
	}
	return next
}

// addWhole adds a message that is one element: on its own, or linked from a
// call of its owner.
func (r *renderedTranscript) addWhole(mi, line int, visible, revealed bool) {
	m := r.messages[mi]
	r.hasSystem = r.hasSystem || m.Role == vault.RoleSystem
	r.hasTools = r.hasTools || m.Role == vault.RoleTool && !m.Edit
	r.hasEdits = r.hasEdits || m.Role == vault.RoleTool && m.Edit
	r.elements = append(r.elements, displayElement{message: mi, line: line, hidden: !visible, revealed: revealed})
}

// addCall adds a call's own row and the detail linked from it, and returns how
// many details it added.
func (r *renderedTranscript) addCall(mi, i int) int {
	part := r.messages[mi].Parts[i]
	revealed := r.shown.reveal.coversCall(mi, i)
	if part.Start < part.End {
		r.hasTools = true
		r.elements = append(r.elements, displayElement{message: mi, first: i, limit: i + 1, line: part.Line,
			hidden: !r.shown.showsCall(mi, i), revealed: revealed})
	}
	if part.Detail == 0 {
		return 0
	}
	di := mi + part.Detail
	r.addWhole(di, part.Line, r.shown.showsLinked(mi, i, di, r.messages[di]), revealed || r.shown.reveal.covers(di))
	return 1
}

// markEnds sets leads, headed and closes on elements in display order: for
// each message the first and the last element shown, or the first one of a
// message that shows nothing. A group header heads no message. It can close
// the one its first member belongs to, as that member does when it is the
// last one shown: the separator then follows the header whether its group is
// open or closed, and the header keeps its row when the reader toggles it.
func markEnds(elements []displayElement, messages int) {
	lead, tail := make([]int, messages), make([]int, messages)
	for i := range lead {
		lead[i], tail[i] = -1, -1
	}
	for i, e := range elements {
		if e.hidden {
			continue
		}
		if lead[e.message] < 0 && !e.header {
			lead[e.message] = i
		}
		tail[e.message] = i
	}
	for i := range elements {
		e := &elements[i]
		if e.header {
			e.closes = tail[e.message] == i
			continue
		}
		if lead[e.message] < 0 {
			lead[e.message] = i // nothing of the message is shown
		}
		e.leads, e.closes = lead[e.message] == i, tail[e.message] == i
		e.headed = e.leads
	}
}

// begin places a visible element on the next row and records the inverse
// mapping for wrapped and structural rows alike. It reports whether the
// element leads its message.
func (r *renderedTranscript) begin(i int) bool {
	e := &r.elements[i]
	e.row = len(r.rows)
	r.painted = append(r.painted, i)
	if e.revealed {
		if r.revealed == noSpan {
			r.revealed.from = len(r.painted) - 1
		}
		r.revealed.to = len(r.painted) - 1
	}
	if e.leads {
		r.msgRowStart[e.message] = e.row
	}
	return e.leads
}

// skip places a hidden element on the nearest visible row. A member of a
// group sits on its header, not on the separator that may follow it.
func (r *renderedTranscript) skip(i int) {
	e := &r.elements[i]
	e.row = max(0, len(r.rows)-1)
	if e.group != 0 {
		e.row = r.elements[r.groups[e.group-1].header].row
	}
	if e.leads {
		r.msgRowStart[e.message] = e.row
	}
}

// elementAt returns the visible element that owns a row.
func (r renderedTranscript) elementAt(row int) (displayElement, bool) {
	if i := r.elementIndexAt(row); i >= 0 {
		return r.elements[i], true
	}
	return displayElement{}, false
}

func (r renderedTranscript) elementIndexAt(row int) int {
	if k := r.paintedAt(row); k >= 0 {
		return r.painted[k]
	}
	return -1
}

// paintedAt returns the position in painted of the element that owns a row,
// or -1. Hidden elements share rows with the visible one before them, however
// many there are, so only painted elements are searched.
func (r renderedTranscript) paintedAt(row int) int {
	if row < 0 || row >= len(r.rows) {
		return -1
	}
	return sort.Search(len(r.painted), func(k int) bool { return r.elements[r.painted[k]].row > row }) - 1
}

// elementFor returns the element that stands for a canonical position, or -1
// when there is none: the one that owns the part the position lies in, which
// for a hidden call inside a run of prose is the call and not the run. A
// position without a body offset names its message, which the leading element
// stands for. A group header stands for the position that names it
// (findGroup). Where these rows have no such header, its first member does.
func (r renderedTranscript) elementFor(pos findPosition) int {
	if pos.message < 0 || pos.message >= len(r.messages) {
		return -1
	}
	m := r.messages[pos.message]
	structural := pos.field != findBody && pos.field != findGroup || len(m.Parts) == 0
	part := -1
	if !structural {
		part = partAt(m.Parts, pos.offset)
	}
	for i, e := range r.elements {
		if e.message != pos.message {
			continue
		}
		if e.header {
			// A header carries the place of its first member.
			if pos.field == findGroup && (structural && e.limit == 0 || !structural && e.owns(m, part)) {
				return i
			}
			continue
		}
		if structural {
			if e.leads {
				return i
			}
			continue
		}
		if e.owns(m, part) {
			return i
		}
	}
	return -1
}

// owns reports whether the element paints a part of its message. A run of
// prose spans the calls that do not interrupt it without painting them: each
// such call with bytes is a hidden element of its own.
func (e displayElement) owns(m vault.TranscriptMessage, part int) bool {
	if part < e.first || part >= e.limit {
		return false
	}
	return part == e.first || !m.Parts[part].Call
}

// showsPosition reports whether these rows include a canonical position.
func (r renderedTranscript) showsPosition(pos findPosition) bool {
	i := r.elementFor(pos)
	return i >= 0 && !r.elements[i].hidden
}

// end is the row after the last one of a visible element.
func (r renderedTranscript) end(i int) int {
	for _, next := range r.elements[i+1:] {
		if !next.hidden {
			return next.row
		}
	}
	return len(r.rows)
}

// body returns the rows of a visible element's own text, without the header,
// the bottom border and the separator its place in the transcript gives it.
// Not for a marker.
func (r renderedTranscript) body(i int) []string {
	e := r.elements[i]
	start, end := e.row+e.headerRows(), r.end(i)-e.footRows()
	if e.closes {
		end--
	}
	return r.rows[start:end]
}

// revealOnScreen reports whether the window meets the rows from the first to
// the last element the layout's reveal keeps on screen for. Anything displayed
// between two of them belongs to that extent: a Codex edit recorded between
// two revealed calls must not retire the reveal before the reader reaches the
// second. A call revealed alone stays with the prose of its message, which
// would otherwise join again around it under the reader's eyes.
func (r renderedTranscript) revealOnScreen(top, height int) bool {
	if r.revealed == noSpan {
		return false
	}
	end := len(r.rows)
	if next := r.revealed.to + 1; next < len(r.painted) {
		end = r.elements[r.painted[next]].row
	}
	return r.elements[r.painted[r.revealed.from]].row < top+height && end > top
}

// headerRows counts the row an element starts with before its own text: the
// header of its message, the top border of a prompt or the only row of a
// marker.
func (e displayElement) headerRows() int {
	if e.headed {
		return 1
	}
	return 0
}

// footRows counts the row that follows an element's own text before any
// separator: the bottom border of a prompt.
func (e displayElement) footRows() int {
	if e.cue == cuePrompt {
		return 1
	}
	return 0
}

func (e displayElement) span(m vault.TranscriptMessage) (int, int) {
	if e.limit == 0 {
		return 0, len(m.Body)
	}
	return m.Parts[e.first].Start, m.Parts[e.limit-1].End
}

// position is the canonical position an element starts at. A group header
// has that of its first member and says that it is the header (findGroup).
func (e displayElement) position(messages []vault.TranscriptMessage) findPosition {
	pos := findPosition{message: e.message}
	if e.limit != 0 {
		pos.field, pos.offset = findBody, messages[e.message].Parts[e.first].Start
	}
	if e.header {
		pos.field = findGroup
	}
	return pos
}

// Preserve the heading for the first element. Later elements of the same
// message need their body offset, including when the top row is a separator.
func (r renderedTranscript) anchorAt(row int) findPosition {
	e, ok := r.elementAt(row)
	if ok && !e.leads {
		return e.position(r.messages)
	}
	return findPosition{message: e.message}
}

// Join only decoded text, never an injected arrow or a linked marker. Single
// parts reuse their body bytes, even for a multi-megabyte assistant answer.
func assistantProse(body string, parts []vault.TranscriptPart) string {
	var first string
	var out strings.Builder
	for _, part := range parts {
		if part.Call {
			continue
		}
		text := body[part.Start:part.End]
		if first == "" {
			first = text
			continue
		}
		if out.Len() == 0 {
			out.WriteString(first)
		}
		if part.Paragraph {
			out.WriteByte('\n')
		}
		out.WriteByte('\n')
		out.WriteString(text)
	}
	if out.Len() == 0 {
		return first
	}
	return out.String()
}

// renderBody lays out the own text of a call or a run of prose. source asks
// for the escaped source of prose the rendered mode shows as Markdown
// (bodyRows). A call starts in the first cell, like the markers it stands
// among. Prose leaves the gutter.
func (e displayElement) renderBody(ctx context.Context, m vault.TranscriptMessage, st Styles, width int, source bool) elementRows {
	part := m.Parts[e.first]
	if part.Call {
		return elementRows{rows: wrapBody(m.Body[part.Start:part.End], st.Body, width)}
	}
	body := e.renderProse(ctx, m, st, width, source)
	if m.Progress {
		body.rows = st.subdued(body.rows)
	}
	return body
}

// renderProse lays out a run of prose: as Markdown where the run is all the
// prose of its message, and literally otherwise.
func (e displayElement) renderProse(ctx context.Context, m vault.TranscriptMessage, st Styles, width int, source bool) elementRows {
	text := assistantProse(m.Body, m.Parts[e.first:e.limit])
	// A visible call or marker can split a fence, list or reference
	// definition. Keep both fragments literal instead of rendering incomplete
	// Markdown.
	for i := e.first - 1; i >= 0; i-- {
		if !m.Parts[i].Call {
			return elementRows{rows: wrapProse(text, st.Body, width)}
		}
	}
	for _, later := range m.Parts[e.limit:] {
		if !later.Call {
			return elementRows{rows: wrapProse(text, st.Body, width)}
		}
	}
	return bodyRows(ctx, m.Role, text, st, width, source)
}
