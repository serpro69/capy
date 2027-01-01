package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// The normal view shows a transcript as a conversation. A prompt stands in a
// border that carries its label and time. An assistant message has no heading:
// a cue in the gutter marks where its prose starts, an answer or a progress
// note, and its time ends the first row it shows, prose or call, where the
// text leaves room. Activity that follows a message stays with it: a blank row
// separates blocks, not messages (arrange).
//
// Borders, cues and times are painted beside the rows, never into them
// (paintRow): a row holds the text its element owns, so a layout keeps its
// rows through a preference that changes only what stands beside them, and
// nothing painted here is ever copied.

// proseGutter is how many cells user and assistant prose leaves blank on
// either side. Rendered Markdown has them as its margin (markdownLook) and
// wrapped source as padding (wrapProse), so a row of prose never starts in its
// first two cells: the reader paints cues and the left border of a prompt
// there.
const proseGutter = 2

// cueKind is what the normal view paints beside the rows of an element's own
// text.
type cueKind uint8

const (
	cueNone     cueKind = iota
	cuePrompt           // a border around the rows of a user prompt
	cueAnswer           // a glyph before the first row of an assistant message's prose
	cueProgress         // the same for explicit commentary
)

// The cues tell an answer from a progress note without color.
const (
	glyphAnswer   = "●"
	glyphProgress = "·"
)

// isProse reports a role whose text is prose: laid out with the gutter, and
// rendered as Markdown where the build and the reader's mode allow.
func isProse(role string) bool {
	return role == vault.RoleUser || role == vault.RoleAssistant
}

// wrapProse wraps the escaped source of prose like wrapBody and leaves the
// gutter blank on both sides, as rendered Markdown does. A width that cannot
// hold the gutter and one cell of text wraps at one cell, and the window clips
// the rows.
func wrapProse(text string, style lipgloss.Style, width int) []string {
	if width <= 0 {
		return wrapBody(text, style.PaddingLeft(proseGutter), width)
	}
	return wrapBody(text, style.Padding(0, proseGutter), max(width, 2*proseGutter+1))
}

// plainRows lays text out without a renderer: prose with its gutter, anything
// else from its first cell.
func plainRows(role, text string, st Styles, width int) []string {
	if isProse(role) {
		return wrapProse(text, st.Body, width)
	}
	return wrapBody(text, st.Body, width)
}

// arrange gives a fresh element order the look of the normal view. A prompt
// gets its border and an assistant message loses its heading: the first run of
// its prose carries a cue instead, and the element that leads it the time its
// heading had. Blank rows then separate blocks. One
// follows the last element shown of a message that has a heading or a border
// of its own, and one precedes the element that leads a message, unless that
// element is the first member under the header of its own tool group. A marker
// or a group header begins no block, so activity stays with the message it
// follows, and a header keeps its row whether its group is open or closed. A
// transcript that ends in a block ends in a blank row, as before.
func (r *renderedTranscript) arrange() {
	// tail marks the last element shown of its message, as markEnds left it.
	tail := make([]bool, len(r.elements))
	prev := -1
	for i := range r.elements {
		e := &r.elements[i]
		tail[i], e.closes = e.closes, false
		m := r.messages[e.message]
		switch {
		case e.header || isMarker(m):
		case m.Role == vault.RoleUser:
			e.cue = cuePrompt
		case m.Role == vault.RoleAssistant:
			e.headed, e.cue, e.timed = false, proseCue(m, *e), e.leads
		}
		if e.hidden {
			continue
		}
		if prev >= 0 {
			before := r.elements[prev]
			ends := tail[prev] && r.ownsBlock(before) && r.messages[before.message].Role != vault.RoleAssistant
			begins := e.leads && r.ownsBlock(*e) && !(before.header && before.group == e.group)
			r.elements[prev].closes = ends || begins
		}
		prev = i
	}
	if prev >= 0 {
		// The last element shown is the last one shown of its message.
		r.elements[prev].closes = r.ownsBlock(r.elements[prev])
	}
}

// ownsBlock reports an element of a message that is laid out as a block of
// its own: neither a marker nor the header of a tool group.
func (r renderedTranscript) ownsBlock(e displayElement) bool {
	return !e.header && !isMarker(r.messages[e.message])
}

// proseCue is the cue of an element of an assistant message: one for the
// first run of its prose and none for a call or a later run, which continues
// the message.
func proseCue(m vault.TranscriptMessage, e displayElement) cueKind {
	switch {
	case e.limit != 0 && !e.opens:
		return cueNone
	case m.Progress:
		return cueProgress
	}
	return cueAnswer
}

// clock is a recorded time as the reader sees it: local HH:MM.
func clock(m vault.TranscriptMessage) string {
	return m.Time.Local().Format("15:04")
}

// promptTop is the top border of a prompt with its label: "╭─ You · 14:32 ─╮".
// A queued prompt (A2) says so. The time follows the label unless the reader
// hid the times, the entry has none or a positive width cannot hold it. A
// width that is not positive has no rule to fill.
func (s Styles) promptTop(m vault.TranscriptMessage, timed bool, width int) string {
	label := roleLabel(vault.RoleUser, "")
	if m.Queued {
		label += " · queued"
	}
	stamp := ""
	if timed && !m.Time.IsZero() {
		stamp = " · " + clock(m)
	}
	const open, shut = "╭─ ", "╮"
	fixed := lipgloss.Width(open+label) + 1 + lipgloss.Width(shut)
	if width > 0 && fixed+lipgloss.Width(stamp) > width {
		stamp = ""
	}
	rule := strings.Repeat("─", max(width-fixed-lipgloss.Width(stamp), 0))
	border := s.Prompt.Render(open) + s.RoleUser.Render(label)
	if stamp != "" {
		border += s.Time.Render(stamp)
	}
	return border + s.Prompt.Render(" "+rule+shut)
}

// promptBottom is the bottom border of a prompt.
func (s Styles) promptBottom(width int) string {
	return s.Prompt.Render("╰" + strings.Repeat("─", max(width-2, 0)) + "╯")
}

// timesShown reports whether the rows on screen were laid out to show
// recorded times. The normal view is laid out again on the key that hides or
// shows them (applyChoices), so what is painted beside its rows follows them.
func (m viewerModel) timesShown() bool {
	return !m.active.shown.prefs.hideTimes
}

// paintRow paints one row of the normal view: the row as its layout made it,
// clipped to the window, with what stands beside it. Rows wrapped to an
// earlier width are clipped until their reflow applies, and borders follow the
// window as it is now. A wide region shows the slice the reader panned to
// (paintWide).
func (m viewerModel) paintRow(row int) string {
	line := m.active.rows[row]
	k := m.active.paintedAt(row)
	if k < 0 {
		return fitRow(line, m.width)
	}
	e := m.active.elements[m.active.painted[k]]
	// own is the row's place in the element's own text, which has size rows:
	// those up to the next painted element, less the rows around the text.
	own := row - e.row - e.headerRows()
	size := func() int {
		end := len(m.active.rows)
		if k+1 < len(m.active.painted) {
			end = m.active.elements[m.active.painted[k+1]].row
		}
		rows := end - e.row - e.headerRows() - e.footRows()
		if e.closes {
			rows--
		}
		return rows
	}
	switch {
	case e.cue == cuePrompt:
		return m.paintPrompt(row, line, e, own, size())
	case own < 0:
		if heading, ok := m.timelessHeading(row); ok {
			line = heading
		}
	case own == 0 && (e.cue != cueNone || e.timed):
		// Every element that is shown owns a row (renderMarkdownBody).
		if painted, ok := m.paintLead(row, line, e); ok {
			return painted
		}
	}
	if painted, ok := m.paintWide(row, line); ok {
		return painted
	}
	// Preserve the viewport's tab expansion before clipping rich text.
	return fitRow(line, m.width)
}

// paintPrompt paints a row of a prompt: its top border, a row of its text
// between the side borders, its bottom border or the separator below it. The
// left border stands in the gutter's first cell and the right one in the last
// cell of the content width, so the text keeps the column it has anywhere
// else, and a row of an earlier width is clipped a cell before the right
// border. A wide region pans between the two (regionWindow). The rows of the
// top and the bottom border hold them at the width of their layout, and serve
// while the window has it. The top border of the prompt a jump went to is
// marked where the last page keeps it off the window's first row (goalBelow).
func (m viewerModel) paintPrompt(row int, line string, e displayElement, own, size int) string {
	width := m.contentWidth()
	switch {
	case own < 0:
		if width != m.active.width {
			line = m.styles.promptTop(m.active.messages[e.message], m.timesShown(), width)
		}
		if m.goalBelow(e.message) {
			// The mark takes the border's second cell, beside the corner.
			line = m.styles.Prompt.Render("╭"+glyphTarget) + cutCells(fitRow(line, width), 2, width-2, false).text
		}
		return fitRow(line, m.width)
	case own == size:
		if width != m.active.width {
			line = m.styles.promptBottom(width)
		}
		return fitRow(line, m.width)
	case own > size:
		return fitRow(line, m.width)
	}
	inner := max(width-2, 0)
	var text string
	if region := m.active.wideAt(row); region >= 0 {
		text = m.regionRow(region, line)
	} else {
		text = cutCells(fitRow(line, width), 1, inner-1, false).text
	}
	side := m.styles.Prompt.Render("│")
	return fitRow(side+text+strings.Repeat(" ", max(inner-ansi.StringWidth(text), 0))+side, m.width)
}

// paintLead paints the first row of an element of an assistant message with
// what stands beside it, and reports whether anything does. The first run of
// the message's prose has its cue in the gutter's first cell, also on the row
// of a code block or a table, panned or not (regionWindow). The element that
// leads the message, prose or call, ends the row in the recorded time
// (withTime), unless the row belongs to a region the window cannot hold: its
// last cell then shows text or the cue that says more follows.
func (m viewerModel) paintLead(row int, line string, e displayElement) (string, bool) {
	glyph, from := "", 0
	switch e.cue {
	case cueAnswer:
		glyph, from = m.styles.RoleAssistant.Render(glyphAnswer), 1
	case cueProgress:
		glyph, from = m.styles.Progress.Render(glyphProgress), 1
	}
	stamp := ""
	if msg := m.active.messages[e.message]; e.timed && m.timesShown() && !msg.Time.IsZero() {
		stamp = clock(msg)
	}
	if region := m.active.wideAt(row); region >= 0 {
		// Only the run that is all the prose of its message lays out a
		// region (renderProse), and that run has the cue.
		body := glyph + m.regionRow(region, line)
		if stamp != "" && m.regionPan(region) == 0 {
			if timed, ok := m.withTime(body, stamp); ok {
				return timed, true
			}
		}
		return body, true
	}
	width := m.contentWidth()
	text := fitRow(line, width)
	if stamp != "" {
		// The row ends where its last cell shows: what follows is padding,
		// and a style still open there is closed by the cut.
		keep, _ := paddingStart(text)
		if timed, ok := m.withTime(glyph+cutCells(text[:keep], from, width, false).text, stamp); ok {
			return timed, true
		}
	}
	return fitRow(glyph+cutCells(text, from, width, false).text, m.width), glyph != ""
}

// withTime ends a painted row in a recorded time, in the last cells of the
// content width, where the row as it is painted leaves at least two cells
// before it.
func (m viewerModel) withTime(painted, stamp string) (string, bool) {
	room := m.contentWidth() - ansi.StringWidth(painted) - len(stamp)
	if room < 2 {
		return "", false
	}
	return fitRow(painted+strings.Repeat(" ", room)+m.styles.Time.Render(stamp), m.width), true
}
