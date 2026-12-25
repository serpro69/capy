package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/serpro69/capy/internal/vault"
)

// renderedTranscript is a styled, viewport-ready transcript: the display rows
// plus, for each source message, the row where its rendering starts. msgRowStart
// is what turns a search hit's line_index into a scroll offset (see rowForLine).
//
// IMPLEMENTATION NOTE — eager render (deliberate v1 deviation from design.md's
// "lazy windowed" viewer). design.md §Read-path performance specifies a lazy
// \n-offset index that unmarshals only visible lines. We instead parse + style
// the whole transcript once here. Rationale: (1) the design's lazy+no-dedup
// combination would re-show every progressive assistant snapshot (3× growing
// copies of one message) — poor UX; deduping requires cross-line state that
// breaks per-line laziness anyway; (2) the eager cost (a transient parse, then a
// retained display string ≈ blob size) equals what `capy vault show` already
// pays, and typical sessions are ≤1MB (design DB projection: 536KB avg main
// JSONL); (3) the search→scroll *contract* (line_index/subagent_id anchors,
// never turn_index) is fully preserved via msgRowStart. Lazy windowing is a
// deferred performance optimization — see the tasks.md follow-up. Revisit if
// profiling shows lag on multi-MB sessions.
//
// INVARIANT — one rows element == one viewport line. Scroll bounds and marker
// positions count prepared rows directly. A single multi-line row silently
// shifts every later row's true line below its recorded msgRowStart — e.g. ]/[
// navigation scrolls the focused marker off-screen. Body rows uphold this because
// wrapBody/renderDiffBody split per-line; marker rows must be flattened with
// singleLine (labels can carry newlines). Any new rows producer must do the same.
//
// INVARIANT — a row of user or assistant prose leaves its first proseGutter
// cells blank. The normal view paints role cues and the left border of a
// prompt there (paintRow), over the row's first cell. Rendered Markdown has
// the gutter as its margin and plain rows as padding (wrapProse): any new
// producer of prose rows must leave it too.
type renderedTranscript struct {
	messages    []vault.TranscriptMessage // complete canonical scope, including hidden messages
	platform    vault.Platform            // decides the element order
	width       int                       // content width the rows were wrapped to (normal layout only)
	shown       visibility                // the filter these rows were laid out under
	hasSystem   bool                      // the s preference changes this transcript
	hasTools    bool                      // the t preference changes this transcript
	hasEdits    bool                      // the d preference changes this transcript
	hasProgress bool                      // the p preference changes this transcript
	elements    []displayElement          // complete physical display order, independent of canonical message order
	groups      []toolGroup               // runs of tool activity in display order, grouped mode only
	painted     []int                     // indices in elements of those that paint rows, in row order
	drafts      int                       // painted elements whose rows stand in for Markdown the rendered mode wants (formSource)
	failures    int                       // painted elements whose Markdown failed to render (formFailed)
	revealed    paintedSpan               // from the first to the last painted element the reveal covers
	rows        []string                  // display rows, one line each (see INVARIANT)
	wide        []wideSpan                // runs of rows that are not wrapped, in row order: the regions the reader pans (pan.go)
	msgRowStart []int                     // first row of each canonical message, not necessarily sorted; a hidden message has the row of its element (see displayElement)
	markers     []int                     // openable markers in display order: a message index, or a group header (groupMarker)
	focusedRows []string                  // normal layout only, indexed by marker position
}

// draftTranscript lays a transcript out on Update: styled, wrapped display
// rows for a viewport of the given content width. width <= 0 disables
// wrapping. The platform selects the assistant label and the order of display
// elements. Messages that shown hides get no rows. Text that the build
// renders as Markdown gets its escaped source, so that no renderer runs
// there. In the plain mode that is what the reader asked for. In the rendered
// mode it is a stand-in, which a reflow replaces away from Update
// (ensureLayout): only the worker makes a final layout (runFindRequest).
func draftTranscript(p vault.Platform, messages []vault.TranscriptMessage, st Styles, width int, shown visibility) renderedTranscript {
	// The only error of a layout is its context's, and this one never ends.
	out, _ := layoutTranscript(context.Background(), nil, p, messages, st, width, shown, true)
	return out
}

// redrafted lays the same transcript out under another visibility on Update,
// for the platform and width r records. Rows are immutable, so text both
// filters show keeps the rows it has, rendered ones too, and only newly shown
// text is laid out, as a draft. st must be the styles r was rendered with: a
// viewer never changes them.
func (r renderedTranscript) redrafted(st Styles, shown visibility) renderedTranscript {
	out, _ := layoutTranscript(context.Background(), &r, r.platform, r.messages, st, r.width, shown, true)
	return out
}

// bodyForm says what the rows of an element's own text are, which decides the
// layouts that can reuse them.
type bodyForm uint8

const (
	// formLiteral is text no rendering mode changes: a call, tool output, a
	// diff, system text, or prose that a shown call splits.
	formLiteral bodyForm = iota
	// formSource is the escaped source of text the rendered mode shows as
	// Markdown. The plain mode shows it as it is. In the rendered mode it is a
	// stand-in, which only a draft takes.
	formSource
	// formRendered is what the rendered mode shows for such text.
	formRendered
	// formFailed is the escaped source of text whose rendering failed. The
	// rendered mode keeps it and does not try again.
	formFailed
)

// serves reports whether rows of this form are what a layout wants, in the
// plain or the rendered mode, as a draft or a final one.
func (f bodyForm) serves(plain, draft bool) bool {
	switch f {
	case formSource:
		return plain || draft
	case formRendered, formFailed:
		return !plain
	}
	return true
}

// elementRows are the rows of one element's own text and what they are.
type elementRows struct {
	rows []string
	form bodyForm
	// wide are the runs of rows that are not wrapped, by their positions in
	// rows.
	wide []wideSpan
	// painted marks rows that are a window of the layout they were painted
	// in, which stays reachable through them.
	painted bool
}

// layoutTranscript renders every visible element in display order. prev, when
// set, is a layout of the same messages, platform, styles and width. A filter
// can join or split the prose of a message, so its elements are matched by
// their text (elementKey), not by their index. Each element has one set of
// rows at a time: those prev has are reused where they are what this layout
// wants (bodyForm.serves), shown or hidden, and are dropped otherwise, as
// are those of an element this layout does not have, such as a run of prose
// that a newly shown call splits. A draft gives Markdown its escaped source
// as a stand-in and keeps any rows prev has. A final layout renders it and
// takes no stand-in from prev. The plain mode wants the escaped source. The
// worker passes its context, which is checked between elements, inside a long
// diff and before a renderer call starts: a call in progress finishes. A
// cancelled layout returns the context's error and no usable rows.
func layoutTranscript(ctx context.Context, prev *renderedTranscript, p vault.Platform, messages []vault.TranscriptMessage, st Styles, width int, shown visibility, draft bool) (renderedTranscript, error) {
	out := newTranscriptLayout(p, messages, shown)
	out.arrange()
	out.width = width
	plain := shown.prefs.plainText
	var laid map[elementKey]elementRows
	if prev != nil {
		laid = make(map[elementKey]elementRows, len(prev.elements))
		for i, e := range prev.elements {
			switch {
			case e.header || isMarker(messages[e.message]) || !e.form.serves(plain, draft):
			case !e.hidden:
				laid[e.key()] = elementRows{rows: prev.body(i), form: e.form, wide: e.wide, painted: true}
			case e.kept != nil:
				laid[e.key()] = elementRows{rows: e.kept, form: e.form, wide: e.wide}
			}
		}
	}
	for ei, element := range out.elements {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if element.hidden {
			out.skip(ei)
			out.keep(ei, laid)
			continue
		}
		i := element.message
		m := messages[i]
		out.begin(ei)
		// A group header shares the ]/[ + enter cycle too: enter opens or
		// closes its group in place (viewer.toggleGroup).
		if element.header {
			row, focused := st.groupRows(out.groups[element.group-1], width)
			out.markers = append(out.markers, groupMarker(element.group-1))
			out.rows = append(out.rows, row)
			out.focusedRows = append(out.focusedRows, focused)
			if element.closes {
				out.rows = append(out.rows, "")
			}
			continue
		}
		if m.Role == vault.RoleSubagent {
			if m.Openable {
				out.markers = append(out.markers, i)
				out.focusedRows = append(out.focusedRows, st.markerRow(m, true))
			}
			out.rows = append(out.rows, st.markerRow(m, false))
			if element.closes {
				out.rows = append(out.rows, "")
			}
			continue
		}
		// A collapsed tool_result (A1) renders as an openable marker, sharing the
		// ]/[ + enter cycle with subagent markers; enter opens its full body inline
		// (viewer.openInlineContent).
		if m.Role == vault.RoleTool && m.Collapsed {
			out.markers = append(out.markers, i)
			label := toolMarkerLabel(m) // count the body once for both styles
			out.rows = append(out.rows, st.MarkerOpenable.Render("▸ "+label))
			out.focusedRows = append(out.focusedRows, st.MarkerFocused.Render("▶ "+label))
			if element.closes {
				out.rows = append(out.rows, "")
			}
			continue
		}
		// A prompt starts with its top border, and a tool result or a system
		// message with its heading. An assistant message has neither: a cue
		// is painted beside its prose (arrange).
		switch {
		case !element.headed:
		case element.cue == cuePrompt:
			out.rows = append(out.rows, st.promptTop(m, !shown.prefs.hideTimes, width))
		default:
			out.rows = append(out.rows, st.transcriptMessageHeader(m, p, shown.prefs, width))
		}
		body, ok := laid[element.key()]
		switch {
		case ok:
		case element.limit != 0:
			body = element.renderBody(ctx, m, st, width, draft || plain)
		case m.Role == vault.RoleTool && m.Diff:
			// An expanded Edit/Write diff (A3): color by unified-diff prefix instead
			// of word-wrapping as plain text (and never route through glamour, which
			// would mangle the diff — renderDiffBody bypasses the Markdown seam).
			var err error
			if body.rows, err = renderDiffBody(ctx, m.Body, st, width); err != nil {
				return out, err
			}
		default:
			body = bodyRows(ctx, m.Role, m.Body, st, width, draft || plain)
		}
		for _, w := range body.wide {
			// A region on the first row of the text shares it with the cue.
			cued := w.first == 0 && (element.cue == cueAnswer || element.cue == cueProgress)
			w = w.from(len(out.rows))
			w.framed, w.cued = element.cue == cuePrompt, cued
			out.wide = append(out.wide, w)
		}
		out.rows = append(out.rows, body.rows...)
		out.elements[ei].form, out.elements[ei].wide = body.form, body.wide
		switch {
		case body.form == formSource && !plain:
			out.drafts++
		case body.form == formFailed:
			out.failures++
		}
		if element.cue == cuePrompt {
			out.rows = append(out.rows, st.promptBottom(width))
		}
		if element.closes {
			out.rows = append(out.rows, "") // blank separator between blocks
		}
	}
	// The last element may have been cut short like any other.
	return out, ctx.Err()
}

// keep lets a hidden element retain the rows it had, so that showing it again
// lays nothing out. Rows that were painted are copied out of their layout,
// which they would otherwise keep reachable whole.
func (r *renderedTranscript) keep(i int, laid map[elementKey]elementRows) {
	e := &r.elements[i]
	body, ok := laid[e.key()]
	if !ok {
		return
	}
	if body.painted {
		body.rows = slices.Clone(body.rows)
	}
	e.kept, e.form, e.wide = body.rows, body.form, body.wide
}

// bodyRows lays out the text of a whole message, or of prose the build may
// render as Markdown. System text is dimmed. With source set, prose takes its
// escaped source wherever the rendered mode would render it: the plain mode's
// rows, and a draft's stand-in. Otherwise it is rendered, and a renderer
// failure is reported with rows that are the escaped source too.
func bodyRows(ctx context.Context, role, text string, st Styles, width int, source bool) elementRows {
	switch {
	case role == vault.RoleSystem:
		return elementRows{rows: wrapBody(text, st.System, width)}
	case !rendersMarkdown(role, width):
		return elementRows{rows: plainRows(role, text, st, width)}
	case source:
		return elementRows{rows: wrapProse(text, st.Body, width), form: formSource}
	}
	rows, wide, failed := renderMarkdownBody(ctx, role, text, st, width)
	if failed {
		return elementRows{rows: rows, form: formFailed}
	}
	return elementRows{rows: rows, form: formRendered, wide: wide}
}

// isMarker reports a message that paints one marker row instead of its text: a
// subagent launch, or a collapsed tool result, input or edit.
func isMarker(m vault.TranscriptMessage) bool {
	return m.Role == vault.RoleSubagent || m.Role == vault.RoleTool && m.Collapsed
}

// rowForLine maps a source JSONL line index to the row to scroll to: the start
// row of the latest source-line group at or before that line. An explicit
// SourceAnchor in that group wins; otherwise its last message wins as before.
// Deduped assistant snapshots resolve to their canonical first line.
// Returns 0 when there is no match (empty transcript or a line before the first
// message).
func (r renderedTranscript) rowForLine(line int) int {
	if i := sourceMessage(r.messages, line); i >= 0 {
		return r.msgRowStart[i]
	}
	return 0
}

// sourceMessage resolves a source line to a canonical message by the rule of
// rowForLine, or -1 when no message starts at or before the line.
func sourceMessage(messages []vault.TranscriptMessage, line int) int {
	chosen := -1
	groupLine, anchored := -1, false
	for i, m := range messages {
		if m.SourceLine > line {
			break
		}
		if m.SourceLine != groupLine {
			groupLine, anchored = m.SourceLine, false
		}
		if !anchored || m.SourceAnchor {
			chosen = i
		}
		anchored = anchored || m.SourceAnchor
	}
	return chosen
}

// lineForRow returns the canonical source line, including for a call displayed
// after an intervening edit. Several display elements may share that line.
func (r renderedTranscript) lineForRow(row int) int {
	if e, ok := r.elementAt(row); ok {
		return r.messages[e.message].SourceLine
	}
	return 0
}

// groupMarker is the entry in markers of the header of the run at a position
// in groups. A message marker is never negative, and -1 stays the value for
// no marker and no message throughout the package.
func groupMarker(group int) int { return -2 - group }

// markerGroup returns the position in groups that a group header's marker
// names.
func markerGroup(marker int) (int, bool) { return -2 - marker, marker <= -2 }

// rowForMarker returns the start row of an openable marker by its position in
// the markers slice, or -1 if out of range.
func (r renderedTranscript) rowForMarker(markerPos int) int {
	if markerPos < 0 || markerPos >= len(r.markers) {
		return -1
	}
	if g, ok := markerGroup(r.markers[markerPos]); ok {
		return r.elements[r.groups[g].header].row
	}
	return r.msgRowStart[r.markers[markerPos]]
}

// markerOf returns the position in markers of the marker that stands for a
// message: its own, or the header of the closed group that hides it. -1 when
// the rows show neither.
func (r renderedTranscript) markerOf(message int) int {
	if at := slices.Index(r.markers, message); at >= 0 {
		return at
	}
	for _, e := range r.elements {
		if e.message == message && e.limit == 0 && e.group != 0 && e.hidden && !e.header {
			return slices.Index(r.markers, groupMarker(e.group-1))
		}
	}
	return -1
}

// markerLike returns the position in markers of the marker prev has at pos:
// the same group, or the marker that stands for the same message (markerOf).
func (r renderedTranscript) markerLike(prev renderedTranscript, pos int) int {
	if pos < 0 || pos >= len(prev.markers) {
		return -1
	}
	if g, ok := markerGroup(prev.markers[pos]); ok {
		if g = r.groupIndex(prev.groups[g].key); g < 0 {
			return -1
		}
		return slices.Index(r.markers, groupMarker(g))
	}
	return r.markerOf(prev.markers[pos])
}

// markerFromViewport resolves an openable marker relative to the viewport top row
// (yOffset): for a forward delta the first marker at or below the top, otherwise
// the last marker at or above it. Bounds are inclusive so a marker sitting exactly
// at the top is selected (it then becomes the focused marker for sequential
// stepping — see focusMarker). Markers are in display order, even when their
// message ordinals are not. Navigation wraps (first↔last) so it
// never dead-ends. Returns -1 only when there are no openable markers.
//
// delta carries direction only — callers pass ±1 (next/prev). A non-positive delta
// resolves as previous; delta == 0 is never passed and is treated as previous.
//
// This is the A4 "resolve from current viewport" half of ]/[ navigation: once the
// user has scrolled the focused marker out of view, the next/prev marker is chosen
// from where they are looking rather than by replaying from a stale focusedMarker.
func (r renderedTranscript) markerFromViewport(yOffset, delta int) int {
	n := len(r.markers)
	if n == 0 {
		return -1
	}
	if delta > 0 { // next: first marker at or below the top
		for pos := range r.markers {
			if r.rowForMarker(pos) >= yOffset {
				return pos
			}
		}
		return 0 // every marker is above the top → wrap to the first
	}
	// prev: last marker at or above the top
	for pos := n - 1; pos >= 0; pos-- {
		if r.rowForMarker(pos) <= yOffset {
			return pos
		}
	}
	return n - 1 // every marker is below the top → wrap to the last
}

// messageHeader renders a role label line, e.g. "▌ You" / "▌ Claude" / "▌ Codex".
// A queued user message (A2) is annotated "▌ You · queued"; the role (and thus
// its style) is unchanged — it is a normal user turn that happened to arrive
// mid-assistant-turn. p names the assistant (see roleLabel). The normal view
// shows these labels for tool results and system messages only: a prompt has
// its border (promptTop) and an assistant message its cue (arrange).
func (s Styles) messageHeader(role string, queued bool, p vault.Platform) string {
	label := roleLabel(role, p)
	if queued {
		label += " · queued"
	}
	return s.roleStyle(role).Render("▌ " + label)
}

// transcriptMessageHeader is the heading of every message in a plain find
// view, and of a tool result or a system message in the normal view. Flatten
// overrides so a header always occupies exactly one viewport row. The time its
// entry recorded follows the label as local HH:MM, unless the reader hid the
// times, the entry has none or a positive width cannot hold it.
func (s Styles) transcriptMessageHeader(m vault.TranscriptMessage, p vault.Platform, prefs readerPrefs, width int) string {
	header := s.messageHeader(m.Role, m.Queued, p)
	if m.Heading != "" {
		header = s.roleStyle(m.Role).Render("▌ " + singleLine(m.Heading))
	}
	if prefs.hideTimes || m.Time.IsZero() {
		return header
	}
	timed := header + s.Time.Render(" · "+clock(m))
	if width > 0 && lipgloss.Width(timed) > width {
		return header
	}
	return timed
}

// sgrReset ends the styling of a rendered span.
const sgrReset = "\x1b[0m"

// subdued dims rows that are already styled, for explicit commentary. Faint
// composes with the colors a row carries, so Markdown keeps its structure. A
// reset inside a row would end it, so it is applied again after each one.
// Only the application's own sequence is added. Where the terminal takes no
// styling the rows are returned as they are.
func (s Styles) subdued(rows []string) []string {
	on, _, ok := strings.Cut(s.Progress.Render("x"), "x")
	if !ok || on == "" {
		return rows
	}
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = on + strings.ReplaceAll(row, sgrReset, sgrReset+on) + sgrReset
	}
	return out
}

// unpadded returns the rows of rendered Markdown without the spaces the
// renderer adds on the right to fill its width: styled one by one, they are
// most of what a rendered row weighs. Only a space that paints nothing is
// padding. One under a background, an underline or a reversed style stays, as
// do tabs and everything before the last cell that shows. A row whose style
// is still open where it now ends is closed with a reset. The rows that are
// returned share one compact copy and none of the padded text.
//
// Not for the rows of a code block, whose trailing spaces are the source's
// own: the renderer is given those apart and pads none of them (codeRows).
func unpadded(rows []string) []string {
	type cut struct {
		keep int
		open bool
	}
	cuts := make([]cut, len(rows))
	size, trimmed := 0, false
	for i, row := range rows {
		keep, open := paddingStart(row)
		// A row that ends in no padding stays as it is, with the sequences
		// that end it.
		if strings.IndexByte(row[keep:], ' ') < 0 {
			keep, open = len(row), false
		}
		cuts[i] = cut{keep, open}
		size += keep
		if open {
			size += len(sgrReset)
		}
		trimmed = trimmed || keep < len(row)
	}
	if !trimmed {
		return rows
	}
	var compact strings.Builder
	compact.Grow(size)
	ends := make([]int, len(rows))
	for i, row := range rows {
		compact.WriteString(row[:cuts[i].keep])
		if cuts[i].open {
			compact.WriteString(sgrReset)
		}
		ends[i] = compact.Len()
	}
	text, start := compact.String(), 0
	out := make([]string, len(rows))
	for i, end := range ends {
		out[i], start = text[start:end], end
	}
	return out
}

// paddingStart returns where the trailing padding of a rendered row starts:
// the end of its last cell that shows, which is anything but a space that no
// style paints. open reports a style that is in effect there. A row the
// function cannot read as text and SGR sequences is all content.
func paddingStart(row string) (keep int, open bool) {
	styled, painted := false, false // a style is in effect, and it shows on a space
	for i := 0; i < len(row); {
		switch {
		case strings.HasPrefix(row[i:], "\x1b["):
			end := strings.IndexByte(row[i:], 'm')
			if end < 0 {
				return len(row), false
			}
			styled, painted = sgrState(row[i+2:i+end], styled, painted)
			i += end + 1
			continue
		case row[i] != ' ' || painted:
			keep, open = i+1, styled
		}
		i++
	}
	return keep, open
}

// sgrState follows one SGR sequence's parameters: whether a style is in
// effect after it and whether that style shows on a space. Colors of the
// text, weight and slant do not. Every other attribute is taken to, until the
// next reset.
func sgrState(params string, styled, painted bool) (bool, bool) {
	// A styled row has a sequence around every padding cell, so the
	// parameters are walked in place.
	for more := true; more; {
		var field string
		field, params, more = strings.Cut(params, ";")
		switch field {
		case "", "0":
			styled, painted = false, false
			continue
		case "1", "2", "3", "22", "23", "39":
		case "38", "48", "58":
			// An extended color carries its own parameters, which are no
			// attributes: 5;n or 2;r;g;b.
			painted = painted || field != "38"
			skip := 2
			if strings.HasPrefix(params, "2;") || params == "2" {
				skip = 4
			}
			for ; skip > 0 && more; skip-- {
				_, params, more = strings.Cut(params, ";")
			}
		default:
			text := len(field) == 2 && (field[0] == '3' || field[0] == '9') && field[1] >= '0' && field[1] <= '7'
			painted = painted || !text
		}
		styled = true
	}
	return styled, painted
}

// markerRow renders a subagent launch marker. The leading glyph differs by state
// (focused "▶" vs unfocused "▸") so focus is visible even without color (NO_COLOR
// / dumb terminals, where lipgloss strips the highlight style). Focused markers
// are highlighted; openable markers are accented; visible-only markers are dimmed.
//
// The id shown is whichever target the marker opens: a Claude sidecar id
// (AgentID) or a Codex child SESSION uuid (ChildUUID — design § TUI). Both are
// rendered through shortID, so the label reads the same for either platform.
func (s Styles) markerRow(m vault.TranscriptMessage, focused bool) string {
	label := "subagent: " + m.Body
	if m.Openable && m.ChildUUID != "" {
		label = "subagent " + shortID(m.ChildUUID) + ": " + m.Body
	} else if m.Openable && m.AgentID != "" {
		label = "subagent " + shortID(m.AgentID) + ": " + m.Body
	}
	label = singleLine(label)
	switch {
	case focused:
		return s.MarkerFocused.Render("▶ " + label + "  (enter to open)")
	case m.Openable:
		return s.MarkerOpenable.Render("▸ " + label + "  (enter to open)")
	default:
		return s.Marker.Render("▸ " + label)
	}
}

// toolMarkerLabel keeps the full result behind the marker. Edit summaries
// already carry their stats or outcome, other results show the omitted line
// count.
func toolMarkerLabel(m vault.TranscriptMessage) string {
	label := singleLine(m.ToolSummary)
	if label == "" {
		label = "tool result"
	}
	if !m.Edit {
		label = fmt.Sprintf("%s  ⋯ %d line(s)", label, strings.Count(m.Body, "\n")+1)
	}
	return label + "  (enter to expand)"
}

// groupLabel names what a run of tool activity holds: its calls, each counted
// once and broken down by category in a fixed order, or its results when it
// has no call. It is synthetic: no transcript text enters it.
func groupLabel(g toolGroup, breakdown bool) string {
	count := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	total := 0
	for _, n := range g.calls {
		total += n
	}
	if total == 0 {
		return count(g.results, "tool result", "tool results")
	}
	parts := []string{count(total, "tool call", "tool calls")}
	if breakdown {
		names := [toolCategories][2]string{{"read", "reads"}, {"search", "searches"}, {"command", "commands"}, {"other", "other"}}
		for category, n := range g.calls {
			if n > 0 {
				parts = append(parts, count(n, names[category][0], names[category][1]))
			}
		}
	}
	return strings.Join(parts, " · ")
}

// groupRows renders a group header, unfocused and focused. The glyph tells a
// closed group from an open one and the focus without color. A header is one
// row: at a width that cannot hold it, the hint goes first and the breakdown
// next, before the total is clipped.
func (s Styles) groupRows(g toolGroup, width int) (row, focused string) {
	glyphs, hint := [2]string{"▸ ", "▶ "}, "  (enter to expand)"
	if g.open {
		glyphs, hint = [2]string{"▾ ", "▼ "}, "  (enter to collapse)"
	}
	label := groupLabel(g, true)
	switch fits := func(text string) bool { return width <= 0 || lipgloss.Width(glyphs[0]+text) <= width }; {
	case fits(label + hint):
		label += hint
	case !fits(label):
		label = groupLabel(g, false)
	}
	label = singleLine(label)
	return s.MarkerOpenable.Render(glyphs[0] + label), s.MarkerFocused.Render(glyphs[1] + label)
}

// diffCheckLines is how many lines of a diff are styled between two looks at
// the context.
const diffCheckLines = 256

// renderDiffBody styles reconstructed unified-diff text (A3) line by line: added
// (+) green, removed (-) red, hunk header (@@) cyan, context (leading space) the
// default body style. Each line is wrapped to width with its own style so a long
// diff line still fits the viewport (continuation rows lose prefix alignment — an
// accepted tradeoff over horizontal truncation). width <= 0 leaves lines unwrapped.
// An opened edit is one element however long it is, so a cancelled layout
// stops inside it.
func renderDiffBody(ctx context.Context, body string, st Styles, width int) ([]string, error) {
	lines := strings.Split(body, "\n")
	rows := make([]string, 0, len(lines))
	for i, line := range lines {
		if i%diffCheckLines == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		style := st.Body
		switch {
		case strings.HasPrefix(line, "@@"):
			style = st.DiffHunk
		case strings.HasPrefix(line, "+"):
			style = st.DiffAdd
		case strings.HasPrefix(line, "-"):
			style = st.DiffDel
		}
		rows = append(rows, wrapBody(line, style, width)...)
	}
	return rows, nil
}

// roleLabel is the human label for a display/search role. The assistant label is
// the platform's display name ("Claude" / "Codex" — vault.Platform.DisplayName);
// every other role is platform-independent. An empty platform is Claude
// (Platform.OrClaude: a Session built in memory without the field is a Claude
// session, the same rule the viewer's loadSession applies).
func roleLabel(role string, p vault.Platform) string {
	switch role {
	case "user":
		return "You"
	case "assistant":
		return p.OrClaude().DisplayName()
	case "tool":
		return "Tool result"
	case "subagent":
		return "Subagent"
	default:
		return "System"
	}
}

// wrapBody wraps body text to width using lipgloss (which counts display width
// correctly for wide/!ASCII runes), then splits into individual rows so the
// caller can index them. width <= 0 leaves the text unwrapped.
//
// The body is transcript text: tool output, fetched pages, file contents.
// lipgloss, the viewport and bubbletea's renderer all pass escape sequences
// through, so they are made visible here, before any styling is added.
func wrapBody(body string, style lipgloss.Style, width int) []string {
	body = terminal.EscapeText(body)
	if width > 0 {
		body = style.Width(width).Render(body)
	} else {
		body = style.Render(body)
	}
	return strings.Split(body, "\n")
}

// singleLine collapses s to one display line when it carries a newline: runs of
// whitespace (including the newlines) become single spaces. It exists to enforce
// the viewer's core invariant that one rendered marker is exactly one out.rows
// element AND one viewport line.
//
// Only collapse whitespace when the label includes a line break. Preserve
// repeated spaces in single-line labels.
//
// layoutTranscript appends each marker (markerRow/toolMarkerLabel) as a single
// out.rows entry, and the scroll math throughout the viewer — msgRowStart,
// rowForMarker, rowForLine/lineForRow, and viewer.focusMarker's SetYOffset — treats
// row index and viewport line as interchangeable. A subagent launch label falls
// back to the (multi-line) prompt and is only rune-truncated (truncateRunes keeps
// embedded newlines), so without flattening a marker row would split into several
// viewport lines: every later row's true line would drift below its recorded
// msgRowStart, and ]/[ would scroll to an offset that leaves the focused marker
// off-screen. Body text rows don't need this — wrapBody/renderDiffBody already
// split on "\n" so each row is one line by construction.
//
// The result is also escaped (terminal.EscapeField): labels and headings are
// transcript text, and no control character may reach the row.
func singleLine(s string) string {
	if strings.ContainsAny(s, "\n\r") {
		s = strings.Join(strings.Fields(s), " ")
	}
	return terminal.EscapeField(s)
}

// shortID trims a long agent id for compact display.
func shortID(id string) string {
	if len(id) > 12 {
		id = id[:12]
	}
	return terminal.EscapeField(id)
}
