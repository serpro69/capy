package tui

import (
	"fmt"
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
// INVARIANT — one rows element == one viewport line. content() joins rows with
// "\n" and the bubbletea viewport (SetContent) splits that string back on "\n", so
// the whole scroll/anchor layer (msgRowStart, rowForMarker, rowForLine/lineForRow,
// focusedMarkerVisible, and viewer.focusMarker's SetYOffset) is correct ONLY while
// no rows element contains an embedded newline. A single multi-line row silently
// shifts every later row's true line below its recorded msgRowStart — e.g. ]/[
// navigation scrolls the focused marker off-screen. Body rows uphold this because
// wrapBody/renderDiffBody split per-line; marker rows must be flattened with
// singleLine (labels can carry newlines). Any new rows producer must do the same.
type renderedTranscript struct {
	messages    []vault.TranscriptMessage
	rows        []string // display rows; one line each (see INVARIANT) — join with "\n" for the viewport
	msgRowStart []int    // msgRowStart[i] = first row index of messages[i]
	markers     []int    // indices into messages that are openable RoleSubagent markers
}

// renderTranscript styles parsed messages into wrapped display rows for a
// viewport of the given content width. width <= 0 disables wrapping. p is the
// session's platform: it selects the assistant header label (roleLabel) and
// nothing else — rows, markers and anchors are platform-blind.
func renderTranscript(p vault.Platform, messages []vault.TranscriptMessage, st Styles, width int) renderedTranscript {
	out := renderedTranscript{messages: messages}
	out.msgRowStart = make([]int, len(messages))

	for i, m := range messages {
		out.msgRowStart[i] = len(out.rows)
		if m.Role == vault.RoleSubagent {
			if m.Openable {
				out.markers = append(out.markers, i)
			}
			out.rows = append(out.rows, st.markerRow(m, false))
			continue
		}
		// A collapsed tool_result (A1) renders as an openable marker, sharing the
		// ]/[ + enter cycle with subagent markers; enter opens its full body inline
		// (viewer.openInlineContent).
		if m.Role == vault.RoleTool && m.Collapsed {
			out.markers = append(out.markers, i)
			out.rows = append(out.rows, st.toolMarkerRow(m, false))
			continue
		}
		out.rows = append(out.rows, st.transcriptMessageHeader(m, p))
		if m.Role == vault.RoleTool && m.Diff {
			// An expanded Edit/Write diff (A3): color by unified-diff prefix instead
			// of word-wrapping as plain text (and never route through glamour, which
			// would mangle the diff — renderDiffBody bypasses the renderBody seam).
			out.rows = append(out.rows, renderDiffBody(m.Body, st, width)...)
		} else {
			out.rows = append(out.rows, renderBody(m.Role, m.Body, st, width)...)
		}
		out.rows = append(out.rows, "") // blank separator between messages
	}
	return out
}

// content joins the rows into a single string for viewport.SetContent.
func (r renderedTranscript) content() string {
	return strings.Join(r.rows, "\n")
}

// focusedContent overlays marker focus without changing immutable base rows.
// Search restoration also calls this in its worker when focus changed while the
// normal viewport was suspended.
func (r renderedTranscript) focusedContent(st Styles, focused int) string {
	if focused < 0 || focused >= len(r.markers) {
		return r.content()
	}
	mi := r.markers[focused]
	row := r.msgRowStart[mi]
	if row < 0 || row >= len(r.rows) {
		return r.content()
	}
	rows := make([]string, len(r.rows))
	copy(rows, r.rows)
	rows[row] = st.markerRowFor(r.messages[mi], true)
	return strings.Join(rows, "\n")
}

// rowForLine maps a source JSONL line index to the row to scroll to: the start
// row of the latest source-line group at or before that line. An explicit
// SourceAnchor in that group wins; otherwise its last message wins as before.
// Deduped assistant snapshots resolve to their canonical first line.
// Returns 0 when there is no match (empty transcript or a line before the first
// message).
func (r renderedTranscript) rowForLine(line int) int {
	row := 0
	groupLine, anchored := -1, false
	for i, m := range r.messages {
		if m.SourceLine > line {
			break
		}
		if m.SourceLine != groupLine {
			groupLine, anchored = m.SourceLine, false
		}
		if !anchored || m.SourceAnchor {
			row = r.msgRowStart[i]
		}
		anchored = anchored || m.SourceAnchor
	}
	return row
}

// lineForRow is the inverse of rowForLine: the source JSONL line of the message
// rendered at display row. Used to keep the scroll position stable across a
// re-wrap (terminal resize) — capture the top line before re-rendering, then
// restore the offset via rowForLine afterward. Returns 0 when row precedes the
// first message.
func (r renderedTranscript) lineForRow(row int) int {
	line := 0
	for i, start := range r.msgRowStart {
		if start <= row {
			line = r.messages[i].SourceLine
		} else {
			break
		}
	}
	return line
}

// rowForMarker returns the start row of an openable marker by its position in
// the markers slice, or -1 if out of range.
func (r renderedTranscript) rowForMarker(markerPos int) int {
	if markerPos < 0 || markerPos >= len(r.markers) {
		return -1
	}
	return r.msgRowStart[r.markers[markerPos]]
}

// markerFromViewport resolves an openable marker relative to the viewport top row
// (yOffset): for a forward delta the first marker at or below the top, otherwise
// the last marker at or above it. Bounds are inclusive so a marker sitting exactly
// at the top is selected (it then becomes the focused marker for sequential
// stepping — see focusMarker). Marker rows are strictly increasing (msgRowStart
// is), so the first/last match is unambiguous. Navigation wraps (first↔last) so it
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
		for pos, mi := range r.markers {
			if r.msgRowStart[mi] >= yOffset {
				return pos
			}
		}
		return 0 // every marker is above the top → wrap to the first
	}
	// prev: last marker at or above the top
	for pos := n - 1; pos >= 0; pos-- {
		if r.msgRowStart[r.markers[pos]] <= yOffset {
			return pos
		}
	}
	return n - 1 // every marker is below the top → wrap to the last
}

// messageHeader renders a role label line, e.g. "▌ You" / "▌ Claude" / "▌ Codex".
// A queued user message (A2) is annotated "▌ You · queued"; the role (and thus
// its style) is unchanged — it is a normal user turn that happened to arrive
// mid-assistant-turn. p names the assistant (see roleLabel).
func (s Styles) messageHeader(role string, queued bool, p vault.Platform) string {
	label := roleLabel(role, p)
	if queued {
		label += " · queued"
	}
	return s.roleStyle(role).Render("▌ " + label)
}

// transcriptMessageHeader is shared by normal and find projections. Flatten
// overrides so a header always occupies exactly one viewport row.
func (s Styles) transcriptMessageHeader(m vault.TranscriptMessage, p vault.Platform) string {
	if m.Heading != "" {
		return s.roleStyle(m.Role).Render("▌ " + singleLine(m.Heading))
	}
	return s.messageHeader(m.Role, m.Queued, p)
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

// markerRowFor renders an openable marker for either kind: a subagent launch
// point or a collapsed tool_result (A1). The dispatch keeps viewportContent's
// focus-overlay agnostic to which kind a focused marker is. renderTranscript
// builds the initial (unfocused) rows by calling markerRow/toolMarkerRow directly
// — it already branches on role there — so this helper only handles the focused
// re-render (viewportContent passes focused=true).
func (s Styles) markerRowFor(m vault.TranscriptMessage, focused bool) string {
	if m.Role == vault.RoleTool {
		return s.toolMarkerRow(m, focused)
	}
	return s.markerRow(m, focused)
}

// toolMarkerRow renders a collapsed tool_result as an openable marker, styled like
// an openable subagent marker so the same focus/open affordances apply. The full
// body lives on the message (TranscriptMessage.Body) for the open target
// (viewer.openInlineContent). A diff marker (A3) shows the "(+a −b)" stat already
// baked into ToolSummary; any other collapsed result shows the omitted line count.
func (s Styles) toolMarkerRow(m vault.TranscriptMessage, focused bool) string {
	label := singleLine(m.ToolSummary)
	if label == "" {
		label = "tool result"
	}
	if !m.Diff {
		label = fmt.Sprintf("%s  ⋯ %d line(s)", label, strings.Count(m.Body, "\n")+1)
	}
	if focused {
		return s.MarkerFocused.Render("▶ " + label + "  (enter to expand)")
	}
	return s.MarkerOpenable.Render("▸ " + label + "  (enter to expand)")
}

// renderDiffBody styles reconstructed unified-diff text (A3) line by line: added
// (+) green, removed (-) red, hunk header (@@) cyan, context (leading space) the
// default body style. Each line is wrapped to width with its own style so a long
// diff line still fits the viewport (continuation rows lose prefix alignment — an
// accepted tradeoff over horizontal truncation). width <= 0 leaves lines unwrapped.
func renderDiffBody(body string, st Styles, width int) []string {
	lines := strings.Split(body, "\n")
	rows := make([]string, 0, len(lines))
	for _, line := range lines {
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
	return rows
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
// Only "\n"/"\r" threaten that invariant — they are what the viewport splits on, so
// the fast-path keys on them alone and leaves newline-free labels (tabs, repeated
// spaces) untouched. When a line break *is* present, strings.Fields additionally
// tidies those other whitespace runs as a side effect.
//
// renderTranscript appends each marker (markerRow/toolMarkerRow) as a single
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
