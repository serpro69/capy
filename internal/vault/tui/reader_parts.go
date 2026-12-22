package tui

import (
	"sort"
	"strings"

	"github.com/serpro69/capy/internal/vault"
)

// A display element is a whole message (limit == 0), one call, or a run of
// adjacent prose parts. Its row is assigned by the layout that owns the index.
// A hidden element keeps its place in the order and paints no row. Its row is
// then the last row of the nearest preceding visible element, or the first row.
type displayElement struct {
	message      int
	first, limit int
	line, row    int
	hidden       bool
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
	}
	for i := range r.msgRowStart {
		r.msgRowStart[i] = -1
	}
	// Details follow their owner in the canonical slice. Emit them at the
	// linked occurrence instead, including launches with no placeholder bytes.
	for mi := 0; mi < len(messages); {
		m := messages[mi]
		if len(m.Parts) == 0 {
			line := m.SourceLine
			if m.LaunchLine != nil {
				line = *m.LaunchLine
			}
			r.elements = append(r.elements, displayElement{message: mi, line: line})
			mi++
			continue
		}
		next := mi + 1
		for i := 0; i < len(m.Parts); {
			part := m.Parts[i]
			end := i + 1
			// A silent call keeps its place without interrupting the prose.
			for !part.Call && end < len(m.Parts) && (!m.Parts[end].Call || m.Parts[end].Silent()) {
				end++
			}
			if part.Start < part.End {
				r.elements = append(r.elements, displayElement{message: mi, first: i, limit: end, line: part.Line})
			}
			if part.Detail != 0 {
				r.elements = append(r.elements, displayElement{message: mi + part.Detail, line: part.Line})
				next++
			}
			i = end
		}
		mi = next
	}
	if platform == vault.PlatformCodex {
		sort.SliceStable(r.elements, func(i, j int) bool { return r.elements[i].line < r.elements[j].line })
	}
	for i := range r.elements {
		e := &r.elements[i]
		e.hidden = !shown.shows(e.message, messages[e.message])
		r.hasSystem = r.hasSystem || messages[e.message].Role == vault.RoleSystem
	}
	return r
}

// begin records the inverse mapping for wrapped and structural rows alike.
// Only the first element of a canonical message gets a heading.
func (r *renderedTranscript) begin(i int) bool {
	e := &r.elements[i]
	e.row = len(r.rows)
	if r.msgRowStart[e.message] >= 0 {
		return false
	}
	r.msgRowStart[e.message] = e.row
	return true
}

// skip places a hidden element on the nearest visible row. Visibility is
// decided per message, so no later element of that message can begin it.
func (r *renderedTranscript) skip(i int) {
	e := &r.elements[i]
	e.row = max(0, len(r.rows)-1)
	if r.msgRowStart[e.message] < 0 {
		r.msgRowStart[e.message] = e.row
	}
}

// elementAt returns the visible element that owns a row.
func (r renderedTranscript) elementAt(row int) (displayElement, bool) {
	if row < 0 || row >= len(r.rows) {
		return displayElement{}, false
	}
	i := sort.Search(len(r.elements), func(i int) bool { return r.elements[i].row > row }) - 1
	// A hidden element shares the last row of the visible one before it.
	for i >= 0 && r.elements[i].hidden {
		i--
	}
	if i < 0 {
		return displayElement{}, false
	}
	return r.elements[i], true
}

// showsMessage reports whether these rows include canonical message i.
func (r renderedTranscript) showsMessage(i int) bool {
	return i >= 0 && i < len(r.messages) && r.shown.shows(i, r.messages[i])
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

// onScreen reports whether a row of the message lies in the window.
func (r renderedTranscript) onScreen(message, top, height int) bool {
	for i, e := range r.elements {
		if !e.hidden && e.message == message && e.row < top+height && r.end(i) > top {
			return true
		}
	}
	return false
}

func (e displayElement) span(m vault.TranscriptMessage) (int, int) {
	if e.limit == 0 {
		return 0, len(m.Body)
	}
	return m.Parts[e.first].Start, m.Parts[e.limit-1].End
}

// Preserve the heading for the first element. Later elements of the same
// message need their body offset, including when the top row is a separator.
func (r renderedTranscript) anchorAt(row int) findPosition {
	e, ok := r.elementAt(row)
	pos := findPosition{message: e.message}
	if ok && e.limit != 0 && e.row != r.msgRowStart[e.message] {
		pos.field = findBody
		pos.offset = r.messages[e.message].Parts[e.first].Start
	}
	return pos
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

func (e displayElement) renderBody(m vault.TranscriptMessage, st Styles, width int) []string {
	part := m.Parts[e.first]
	if part.Call {
		return wrapBody(m.Body[part.Start:part.End], st.Body, width)
	}
	text := assistantProse(m.Body, m.Parts[e.first:e.limit])
	// An intervening call can split a fence, list or reference definition.
	// Keep both fragments literal instead of rendering incomplete Markdown.
	for i := e.first - 1; i >= 0; i-- {
		if !m.Parts[i].Call {
			return wrapBody(text, st.Body, width)
		}
	}
	for _, later := range m.Parts[e.limit:] {
		if !later.Call {
			return wrapBody(text, st.Body, width)
		}
	}
	return renderBody(m.Role, text, st, width)
}
