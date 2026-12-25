package tui

import (
	"fmt"
)

// A reflow prepares the rows of the normal view again away from Update: at a
// new width, in the other rendering mode, or with the Markdown a draft layout
// left as escaped source. It runs on the frame's one worker (findController)
// as a normal request that follows the reader: its result lands on the element
// and row the reader is on when it applies, not where they were when it was
// queued. Until then the rows on screen stay usable, clipped to the window.

// readingPlace is where the reader is in a normal layout: the element that
// owns the top row and the row within that element's own text.
type readingPlace struct {
	pos findPosition
	// inText counts the rows below the first row of the element's own text. It
	// is negative on the heading of the element's message.
	inText int
	header bool // the element is the header of a tool group
	ok     bool
}

// placeAt is the reading place of a row. A message heading belongs to its
// message, whichever element it heads. Any other row is counted from the start
// of its element's own text: for a group header that is its one row and the
// separator below it.
func (r renderedTranscript) placeAt(row int) readingPlace {
	top, ok := r.elementAt(row)
	if !ok {
		return readingPlace{}
	}
	place := readingPlace{pos: findPosition{message: top.message}, inText: row - top.row - top.headerRows(), header: top.header, ok: true}
	if place.inText >= 0 {
		place.pos = top.position(r.messages)
	}
	return place
}

// rowForPlace maps a place into another layout of the same messages: the
// element, and the reader's row within it clamped to the rows it now has.
// When that element is no longer shown, the last row of the nearest preceding
// visible element takes its place, or failing that the first row.
func (r renderedTranscript) rowForPlace(place readingPlace) int {
	i := r.elementFor(place.pos)
	if !place.ok || i < 0 {
		return 0
	}
	e := r.elements[i]
	row := e.row
	// The member that stands for a header these rows do not have starts on its
	// own first row.
	if !e.hidden && place.inText >= 0 && e.header == place.header {
		row += min(e.headerRows()+place.inText, r.end(i)-e.row-1)
	}
	return row
}

// reflowLanding is what a reflow keeps of the window it replaces: the reader's
// place, whether they were on the last page, and whether they could see the
// focused marker.
type reflowLanding struct {
	place         readingPlace
	bottom, focus bool
}

func (m viewerModel) landing() reflowLanding {
	return reflowLanding{
		place:  m.active.placeAt(m.vp.YOffset),
		bottom: m.vp.maxOffset() > 0 && m.vp.YOffset == m.vp.maxOffset(),
		focus:  m.focusedMarkerVisible(),
	}
}

// land puts the window on the rows a reflow has just installed. The reader
// keeps their element and row. On the last page they stay on the last page,
// whose top row is another one once the rows above it wrap differently: G
// pressed while the worker ran is not undone. A focused marker they could see
// stays in the window.
func (m viewerModel) land(from reflowLanding) viewerModel {
	row := m.active.rowForPlace(from.place)
	if from.bottom {
		row = m.vp.maxOffset()
	}
	m.vp.SetYOffset(row)
	if at := m.active.rowForMarker(m.focusedMarker); from.focus && at >= 0 && !m.focusedMarkerVisible() {
		if at > m.vp.YOffset {
			at -= m.vp.Height - 1
		}
		m.vp.SetYOffset(at)
	}
	return m
}

// searching reports that a search owns the frame's worker and its next rows:
// a draft, a committed plain view or search work still being prepared. A
// reflow is none of these: it prepares the rows on screen again.
func (m viewerModel) searching() bool {
	return m.find.editing || m.find.view.plain || m.find.latest != nil && !m.reflowing()
}

// reflowing reports that the work in flight is a reflow of the normal rows.
func (m viewerModel) reflowing() bool {
	return m.find.latest != nil && m.find.latest.follow
}

// layoutStale reports that the normal rows on screen are not the ones the
// frame wants: they were wrapped to another width, laid out under another
// filter or in the other rendering mode, or some of them stand in for
// Markdown.
func (m viewerModel) layoutStale() bool {
	return m.wrapWidth != m.contentWidth() || m.active.shown != m.wanted() || m.active.drafts > 0
}

// ensureLayout queues a reflow when the normal view is on screen with stale
// rows and no search stands over it. The scheduler calls it before every
// command (nextFindCommand), so the desired layout needs no bookkeeping of its
// own: leaving a search, returning to a suspended frame, a resize and a filter
// change all end here. Rows are enriched only at a measured width. A reflow
// that failed is not repeated until the width or the filter changes.
func (m viewerModel) ensureLayout() viewerModel {
	if !m.ready || m.width <= 0 || m.find.editing || m.find.view.plain || m.find.err != "" {
		return m
	}
	if r := m.find.latest; r != nil {
		// Search work replaces the rows itself. A reflow for another width or
		// filter is superseded, and dropped where the rows on screen have
		// become the ones the frame wants.
		if !r.follow || r.width == m.contentWidth() && r.wants() == m.wanted() {
			return m
		}
		if !m.layoutStale() {
			return m.invalidateFind()
		}
	} else if !m.layoutStale() {
		return m
	}
	return m.queueReflow()
}

func (m viewerModel) queueReflow() viewerModel {
	m.find.view.normal, m.find.view.normalWidth = m.active, m.wrapWidth
	anchor := m.active.anchorAt(m.vp.YOffset)
	m = m.queueFind("", anchor, anchor, false, true)
	m.find.latest.follow = true
	return m
}

// redraft lays the normal view out at the current width on Update, as a
// draft. Only the first measured width uses it: a session opened before the
// terminal reported its size has rows of a fallback width, and the reader's
// first frame must not wait for the worker.
func (m viewerModel) redraft() viewerModel {
	place := m.active.placeAt(m.vp.YOffset)
	width := m.contentWidth()
	rt := draftTranscript(m.activePlatform(), m.active.messages, m.styles, width, m.wanted())
	return m.withLayout(rt, width, rt.rowForPlace(place))
}

// layoutNote tells the reader that the rows on screen are being prepared
// again, or why they are not what they asked for. It never holds transcript
// text.
func (m viewerModel) layoutNote() string {
	switch {
	case m.find.reflowFailed:
		return "layout failed"
	case m.width > 0 && m.layoutStale():
		return "laying out…"
	case m.active.failures > 0:
		return fmt.Sprintf("Markdown failed · %d as plain text", m.active.failures)
	}
	return ""
}

// awaited is the filter of the rows being prepared for the frame: its own,
// with the reveal a committed search gives its selected occurrence.
func (m viewerModel) awaited() visibility {
	want := m.wanted()
	f := m.find.view
	if !f.plain || want.detail || f.selected < 0 || f.selected >= len(f.hits) {
		return want
	}
	want.reveal = m.prefs.selectionReveal(f.normal.messages, f.corpus.position(f.hits[f.selected]))
	return want
}

// concealed marks, by position in painted, the elements of the rows on screen
// that the frame's filter no longer shows. Rows that await the reader
// (rowsAwaitReader) are being prepared again in the worker. Until its result
// applies they are painted without what the reader has just hidden: a
// preference, a closed group or a retired reveal. Text the new filter shows in
// addition arrives with the result. Nil when nothing is concealed.
func (m viewerModel) concealed() []bool {
	t := m.active
	if !m.ready || t.shown.detail || m.rowsFollowReader() {
		return nil
	}
	next := newTranscriptLayout(t.platform, t.messages, m.awaited())
	type part struct{ message, part int }
	shown := make(map[part]bool, len(next.elements))
	for _, e := range next.elements {
		switch {
		case e.hidden || e.header:
		case e.limit == 0:
			shown[part{e.message, -1}] = true
		default:
			for i := e.first; i < e.limit; i++ {
				if e.owns(t.messages[e.message], i) {
					shown[part{e.message, i}] = true
				}
			}
		}
	}
	var hide []bool
	for k, at := range t.painted {
		e, gone := t.elements[at], false
		switch {
		case e.header:
			// Runs do not depend on a filter: grouped rows have this header.
			gone = !next.shown.grouped()
		case e.limit == 0:
			gone = !shown[part{e.message, -1}]
		default:
			for i := e.first; i < e.limit && !gone; i++ {
				gone = e.owns(t.messages[e.message], i) && !shown[part{e.message, i}]
			}
		}
		if gone {
			if hide == nil {
				hide = make([]bool, len(t.painted))
			}
			hide[k] = true
		}
	}
	return hide
}

// timelessHeading returns the heading a row holds without its recorded time,
// where the row was laid out before the reader hid the times. T hides no row,
// so nothing is concealed for it: the headings of rows that await the reader
// are laid out again as they are painted, also in a tool detail. Showing the
// times again waits for the rows that have them. The normal view does not
// wait: it is laid out again on the key, and the border of a prompt and the
// time that ends the first row of an assistant message are painted from those
// rows (timesShown). The border of a prompt is no heading of this kind.
func (m viewerModel) timelessHeading(row int) (string, bool) {
	t := m.active
	if !m.prefs.hideTimes || t.shown.prefs.hideTimes {
		return "", false
	}
	e, ok := t.elementAt(row)
	if !ok || !e.headed || row != e.row || isMarker(t.messages[e.message]) {
		return "", false
	}
	return m.styles.transcriptMessageHeader(t.messages[e.message], t.platform, m.prefs, m.wrapWidth), true
}

// rowConcealed reports whether a row belongs to an element the mask hides.
func (r renderedTranscript) rowConcealed(hide []bool, row int) bool {
	if hide == nil {
		return false
	}
	k := r.paintedAt(row)
	return k >= 0 && hide[k]
}

// windowRows returns the rows the window paints: from the top row on, those
// the frame's filter still shows (concealed).
func (m viewerModel) windowRows() []int {
	hide := m.concealed()
	rows := make([]int, 0, m.vp.Height)
	for row := m.vp.YOffset; row < len(m.active.rows) && len(rows) < m.vp.Height; row++ {
		if !m.active.rowConcealed(hide, row) {
			rows = append(rows, row)
		}
	}
	return rows
}

// pastConcealed moves a window that a scroll from row left on a concealed row
// to the next row the frame's filter still shows, in the direction of the
// scroll, so that every step moves what the reader sees. It stays where no
// such row is left.
func (m viewerModel) pastConcealed(from int) viewerModel {
	hide := m.concealed()
	if hide == nil {
		return m
	}
	step := 1
	if m.vp.YOffset < from {
		step = -1
	}
	row := m.vp.YOffset
	for row >= 0 && row < len(m.active.rows) && m.active.rowConcealed(hide, row) {
		row += step
	}
	if row >= 0 && row < len(m.active.rows) {
		m.vp.SetYOffset(row)
	}
	return m
}
