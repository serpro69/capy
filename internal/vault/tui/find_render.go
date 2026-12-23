package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// A row maps a contiguous range of original field bytes. Escapes and grapheme
// highlights are derived only for visible rows, avoiding a per-character map
// over the full archive. Structural rows have line == -1 and no searchable text.
type findRow struct {
	line       int
	start, end int
}

type findProjection struct {
	width      int
	transcript renderedTranscript
	rows       []findRow
	lineRows   []int
	// Detail rows retain the owner's corpus ordinals while their displayed
	// transcript contains just one message (for copy and marker consumers).
	messageOffset int
	detail        bool
}

// findGlyph returns safe presentation text and the original byte length. The
// printable-ASCII fast path still consults the grapheme segmenter when a Unicode
// continuation might attach to the preceding ASCII rune (e.g. e + combining mark).
func findGlyph(s string) (display string, size, cells int) {
	if s[0] >= ' ' && s[0] < 0x7f && (len(s) == 1 || s[1] < utf8.RuneSelf) {
		return s[:1], 1, 1
	}
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n == 1 {
		return fmt.Sprintf("\\x%02x", s[0]), 1, 4
	}
	if unicode.IsControl(r) {
		return fmt.Sprintf("\\u%04x", r), n, 6
	}
	cluster, width := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
	return cluster, len(cluster), width
}

// wrapFindLine prefers whitespace boundaries but retains the whitespace itself.
// No source bytes are consumed without a row, even when a glyph is too wide for
// a tiny viewport. View clips such a glyph whole until more cells are available.
func wrapFindLine(ctx context.Context, line findLine, width int, emit func(start, end int, text string)) error {
	text := line.text
	if text == "" {
		emit(line.position.offset, line.position.offset, "")
		return ctx.Err()
	}
	nextCheck := 0
	for start := 0; start < len(text); {
		end, cells, space := start, 0, -1
		for end < len(text) {
			if end >= nextCheck {
				if err := ctx.Err(); err != nil {
					return err
				}
				nextCheck = end + findCheckBytes
			}
			_, size, w := findGlyph(text[end:])
			if cells+w > width && end > start {
				if space > start {
					end = space
				}
				break
			}
			r, _ := utf8.DecodeRuneInString(text[end:])
			end += size
			cells += w
			if unicode.IsSpace(r) {
				space = end
			}
		}
		var safe strings.Builder
		safe.Grow(end - start)
		for offset := start; offset < end; {
			display, size, _ := findGlyph(text[offset:end])
			safe.WriteString(display)
			offset += size
		}
		emit(line.position.offset+start, line.position.offset+end, safe.String())
		start = end
	}
	return ctx.Err()
}

func buildFindProjection(ctx context.Context, c *findCorpus, messages []vault.TranscriptMessage, platform vault.Platform, st Styles, width int, shown visibility) (*findProjection, error) {
	return buildFindTargetProjection(ctx, c, messages, platform, st, width, -1, shown)
}

// A negative detail ordinal renders the owner under shown. Its hidden lines
// stay in the corpus and get no row. Otherwise both original fields of that
// tool are mapped, without rebuilding or renumbering the owner's corpus. A
// detail is one message at ordinal zero, shown whatever the preferences hide,
// so shown must carry no owner reveal.
func buildFindTargetProjection(ctx context.Context, c *findCorpus, messages []vault.TranscriptMessage, platform vault.Platform, st Styles, width, detail int, shown visibility) (*findProjection, error) {
	p := &findProjection{width: width, lineRows: make([]int, len(c.lines)), detail: detail >= 0}
	if p.detail {
		p.messageOffset = detail
		msg := messages[detail]
		msg.Collapsed = false
		messages = []vault.TranscriptMessage{msg}
		shown.detail = true
	}
	p.transcript = newTranscriptLayout(platform, messages, shown)
	for i := range p.lineRows {
		p.lineRows[i] = -1
	}
	structural := func(text string) {
		p.transcript.rows = append(p.transcript.rows, ansi.Truncate(text, max(1, width), ""))
		p.rows = append(p.rows, findRow{line: -1})
	}
	for ei, element := range p.transcript.elements {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if element.hidden {
			p.transcript.skip(ei)
			continue
		}
		mi := element.message
		msg := messages[mi]
		first := p.transcript.begin(ei)
		if element.header {
			// A header is synthetic: it has a row and a marker and no line.
			row, _ := st.groupRows(p.transcript.groups[element.group-1], width)
			p.transcript.markers = append(p.transcript.markers, groupMarker(element.group-1))
			structural(row)
			if element.closes {
				structural("")
			}
			continue
		}
		switch {
		case msg.Collapsed:
			p.transcript.markers = append(p.transcript.markers, mi)
			structural(st.MarkerOpenable.Render("▸ tool result · enter to expand"))
		case msg.Role == vault.RoleSubagent:
			if msg.Openable {
				p.transcript.markers = append(p.transcript.markers, mi)
			}
			structural(st.MarkerOpenable.Render("▸ subagent"))
		case first:
			structural(st.transcriptMessageHeader(msg, platform, shown.prefs, width))
		}
		// Parts start at canonical line boundaries. Only the corpus is
		// ordinal-sorted, so seek there even when a later call follows an edit.
		// The calls inside a run of prose paint nothing: map the prose alone.
		for part := element.first; part == element.first || part < element.limit; part++ {
			pos := findPosition{message: mi + p.messageOffset}
			end := len(msg.Body)
			if element.limit != 0 {
				if msg.Parts[part].Call && part != element.first {
					continue
				}
				pos.field, pos.offset, end = findBody, msg.Parts[part].Start, msg.Parts[part].End
			}
			li := sort.Search(len(c.lines), func(i int) bool { return !c.lines[i].position.before(pos) })
			for ; li < len(c.lines) && c.lines[li].position.message == pos.message; li++ {
				line := c.lines[li]
				if element.limit != 0 && line.position.offset > end {
					break
				}
				if line.hidden && !p.detail {
					continue
				}
				p.lineRows[li] = len(p.rows)
				err := wrapFindLine(ctx, line, max(1, width-2), func(start, end int, text string) {
					p.rows = append(p.rows, findRow{li, start, end})
					p.transcript.rows = append(p.transcript.rows, text)
				})
				if err != nil {
					return nil, err
				}
			}
		}
		if element.closes {
			structural("")
		}
	}
	return p, ctx.Err()
}

func (p *findProjection) rowForHit(hit findHit) int {
	start := p.lineRows[hit.line]
	if start < 0 {
		return 0
	}
	end := sort.Search(len(p.rows)-start, func(i int) bool {
		row := p.rows[start+i]
		return row.line != hit.line || row.end > hit.start
	})
	return min(start+end, len(p.rows)-1)
}

func (p *findProjection) rowForPosition(c *findCorpus, position findPosition) int {
	// Structural anchors (headers and markers) have no source field. Preserve
	// that row across a suspended-frame resize instead of moving into its body.
	message := position.message - p.messageOffset
	if position.field == 0 && message >= 0 && message < len(p.transcript.msgRowStart) {
		return p.transcript.msgRowStart[message]
	}
	// A group header is a row without a line. Where these rows have no such
	// header, its first member's element stands for it.
	if position.field == findGroup && message >= 0 && message < len(p.transcript.msgRowStart) {
		position.message = message
		return p.transcript.rowForAnchor(position)
	}
	li := sort.Search(len(c.lines), func(i int) bool {
		line := c.lines[i]
		end := line.position
		end.offset += len(line.text)
		return !end.before(position)
	})
	if li < len(c.lines) && p.lineRows[li] >= 0 {
		if c.lines[li].text == "" {
			return p.lineRows[li] // a point anchor on an empty row has no hit span
		}
		return p.rowForHit(findHit{li, position.offset, position.offset})
	}
	// A line without a row is hidden. Its place is its own element's: the
	// last row of the nearest visible element before it, which for a hidden
	// call is not the row its message starts on.
	if message >= 0 && message < len(p.transcript.msgRowStart) {
		position.message = message
		return p.transcript.rowForAnchor(position)
	}
	return 0
}

func (p *findProjection) positionForRow(c *findCorpus, row int) findPosition {
	if row >= 0 && row < len(p.rows) {
		r := p.rows[row]
		if r.line >= 0 {
			pos := c.lines[r.line].position
			pos.offset = r.start
			return pos
		}
	}
	pos := p.transcript.anchorAt(row)
	pos.message += p.messageOffset
	return pos
}

func findLineStyle(st Styles, msg vault.TranscriptMessage, line string) lipgloss.Style {
	if msg.Diff {
		switch {
		case strings.HasPrefix(line, "@@"):
			return st.DiffHunk
		case strings.HasPrefix(line, "+"):
			return st.DiffAdd
		case strings.HasPrefix(line, "-"):
			return st.DiffDel
		}
	}
	return st.Body
}

// Highlight only visible rows. Selection brackets are an overlay, never corpus
// text, and every row always wraps with the same two-cell reservation.
func (p *findProjection) highlightRow(c *findCorpus, rowIndex int, hits []findHit, selected int, st Styles) string {
	return p.highlightMatches(c, rowIndex, hits, selected, false, st)
}

func (p *findProjection) highlightFuzzyRow(c *findCorpus, rowIndex int, hits []findHit, st Styles) string {
	return p.highlightMatches(c, rowIndex, hits, -1, true, st)
}

func (p *findProjection) highlightMatches(c *findCorpus, rowIndex int, hits []findHit, selected int, fuzzy bool, st Styles) string {
	row := p.rows[rowIndex]
	if row.line < 0 {
		return p.transcript.rows[rowIndex]
	}
	line := c.lines[row.line]
	style := findLineStyle(st, p.transcript.messages[line.position.message-p.messageOffset], line.text)
	hi := sort.Search(len(hits), func(i int) bool {
		return hits[i].line > row.line || (hits[i].line == row.line && hits[i].end > row.start)
	})
	var chosen findHit
	if selected >= 0 && selected < len(hits) {
		chosen = hits[selected]
	} else {
		chosen.line = -1
	}
	if fuzzy && len(hits) > 0 {
		chosen = hits[0]
		chosen.end = hits[len(hits)-1].end
	}
	var out, run strings.Builder
	state := -1
	bracketed := false
	flush := func() {
		if run.Len() == 0 {
			return
		}
		text := run.String()
		switch state {
		case 2:
			if p.width >= 3 {
				text = "[" + text + "]"
			}
			out.WriteString(st.ResultSelected.Render(text))
		case 1:
			out.WriteString(style.Underline(true).Bold(true).Render(text))
		default:
			out.WriteString(style.Render(text))
		}
		run.Reset()
	}
	for offset := row.start; offset < row.end; {
		display, size, _ := findGlyph(line.text[offset-line.position.offset : row.end-line.position.offset])
		next := offset + size
		for hi < len(hits) && hits[hi].line == row.line && hits[hi].end <= offset {
			hi++
		}
		current := 0
		if hi < len(hits) && hits[hi].line == row.line && hits[hi].start < next {
			current = 1
		}
		inside := chosen.line == row.line && chosen.start < next && chosen.end > offset
		if fuzzy && p.width >= 3 && inside != bracketed {
			flush()
			if inside {
				out.WriteByte('[')
			} else {
				out.WriteByte(']')
			}
			bracketed = inside
		}
		if !fuzzy && inside {
			current = 2
		}
		if current != state {
			flush()
			state = current
		}
		run.WriteString(display)
		offset = next
	}
	flush()
	if bracketed {
		out.WriteByte(']')
	}
	return ansi.Truncate(out.String(), max(1, p.width), "")
}
