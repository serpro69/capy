package vault

import "strings"

// executableOutputAliases is viewer-only and keyed by response call ID, never
// by a nested edit event's identity. Build it before composition so results can
// precede their calls without falling back to a large input-derived summary.
func executableOutputAliases(entries []Entry) map[string]string {
	aliases := make(map[string]string)
	for _, e := range entries {
		if e.Kind != EntryAssistant {
			continue
		}
		for _, p := range e.Parts {
			if p.Call != nil && p.Call.ID != "" && collapsedExecutableInput(p.Call) {
				aliases[p.Call.ID] = "exec · output"
			}
		}
	}
	return aliases
}

func collapsedExecutableInput(call *ToolCall) bool {
	return call.Launch == nil && call.CodeText != "" && overCollapseThreshold(call.CodeText)
}

// TranscriptPart spans [Start, End) in the canonical assistant Body, including
// the arrow on a call. A launch has no body bytes, and neither does a call
// without a summary. Detail is the positive distance to the appended marker in
// the canonical slice, or zero for none. It identifies a specific occurrence
// even when call IDs repeat or are empty.
type TranscriptPart struct {
	Start, End int
	Line       int
	Call       bool
	Name, ID   string
	Detail     int
	Paragraph  bool // promote the preceding prose separator for display and copy
}

// callArrow precedes a call's decoded summary in the canonical body.
const callArrow = "→ "

// Silent reports a call that has neither body bytes nor a detail: one without
// a summary. It paints no row and does not interrupt the prose around it.
func (p TranscriptPart) Silent() bool {
	return p.Call && p.Start == p.End && p.Detail == 0
}

// CallText returns a call's decoded summary from the canonical body it
// belongs to, which holds the same bytes after the arrow. Only for a call part.
func (p TranscriptPart) CallText(body string) string {
	return strings.TrimPrefix(body[p.Start:p.End], callArrow)
}

// Keep the canonical field and detail order independent of display order.
func assistantBodyAndDetails(e Entry) (TranscriptMessage, []TranscriptMessage) {
	m := TranscriptMessage{Role: RoleAssistant, SourceLine: e.LineIndex, Parts: make([]TranscriptPart, 0, len(e.Parts)),
		Time: e.Timestamp, Progress: e.Commentary}
	var lines []string
	offset := 0
	var details []TranscriptMessage
	var prose proseBoundary
	for _, p := range e.Parts {
		part := TranscriptPart{Line: e.LineIndex}
		if p.Call != nil {
			part.Call, part.Name, part.ID = true, p.Call.Name, p.Call.ID
			if p.Call.PhysicalLine != nil {
				part.Line = *p.Call.PhysicalLine
			}
		}
		text := p.Text
		switch {
		case p.Call != nil && p.Call.Launch != nil:
			l := p.Call.Launch
			details = append(details, TranscriptMessage{
				Role: RoleSubagent, Body: l.Label, LaunchLine: p.Call.PhysicalLine,
				ChildUUID: l.ChildUUID, Openable: l.ChildUUID != "",
			})
			part.Detail = len(details)
		case p.Call != nil && collapsedExecutableInput(p.Call):
			text = "→ exec · input"
			details = append(details, TranscriptMessage{
				Role: RoleTool, Body: p.Call.CodeText, Heading: "Tool input",
				Collapsed: true, ToolSummary: "exec · input",
			})
			part.Detail = len(details)
			m.SourceAnchor = true
		case p.Call != nil:
			// Without a summary the call keeps its place and identity only.
			text = ""
			if p.Call.Summary != "" {
				text = callArrow + p.Call.Summary
			}
		case text == "":
			continue
		default:
			if len(e.Parts) > 1 {
				part.Paragraph = prose.add(text)
			}
		}
		if text != "" && len(lines) > 0 {
			offset++ // canonical newline
		}
		part.Start, part.End = offset, offset+len(text)
		if text != "" {
			lines = append(lines, text)
			offset = part.End
		}
		m.Parts = append(m.Parts, part)
	}
	m.Body = strings.Join(lines, "\n") // reuses a sole body even with launch markers
	return m, details
}

// Track Markdown continuity across text parts, ignoring intervening calls.
// Promote only ordinary paragraph boundaries. Keep uncertain continuations
// (including lazy list/quote lines and table delimiters) single-spaced.
//
// Inline constructs are not tracked: a link, emphasis or code span split
// across two text parts gets a blank line. No such message was found in local
// archives, where every assistant message carried at most one text part.
type proseBoundary struct {
	fence       string // opening delimiter run while inside a fenced block
	fenceIndent int
	block       bool
	uncertain   bool // fence structure the line scan cannot resolve; stop promoting after it
	seen        bool
}

func (b *proseBoundary) add(text string) bool {
	// Decide the boundary before this part from what precedes it and from its
	// first line. Uncertainty found further down only affects later boundaries.
	paragraph := b.seen && b.fence == "" && !b.block && !b.uncertain
	b.seen = true
	first := true
	for line := range strings.SplitSeq(text, "\n") {
		// Only spaces and tabs indent a fence. Other Unicode spaces are text.
		content := strings.TrimRight(strings.TrimLeft(line, " \t"), " \t\r")
		indent := indentWidth(line)
		switch {
		case b.fence != "":
			if !strings.HasPrefix(content, b.fence) || strings.Trim(content, b.fence[:1]) != "" {
				break
			}
			// A closing fence is indented no deeper than its opener, or three
			// columns at the top level. Four columns past the opener is code.
			// In between, a list item's content column decides, which a line
			// scan cannot know.
			switch {
			case indent <= max(3, b.fenceIndent):
				b.fence = ""
			case indent <= b.fenceIndent+3:
				b.uncertain = true
			}
		case content == "":
			b.block = false
		case strings.HasPrefix(content, "```") || strings.HasPrefix(content, "~~~"):
			b.fence = content[:len(content)-len(strings.TrimLeft(content, content[:1]))]
			b.fenceIndent = indent
		case indent >= 4 || proseBlockLine(content):
			b.block = true
			// A fence can open after a list or quote marker on the same line.
			if strings.Contains(content, "```") || strings.Contains(content, "~~~") {
				b.uncertain = true
			}
		}
		if first {
			paragraph = paragraph && !b.block && b.fence == ""
			first = false
		}
	}
	return paragraph
}

// indentWidth counts leading columns, with tab stops every four.
func indentWidth(line string) int {
	width := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			width++
		case '\t':
			width += 4 - width%4
		default:
			return width
		}
	}
	return width
}

func proseBlockLine(line string) bool {
	if strings.Contains(line, "|") || strings.HasPrefix(line, ">") || strings.HasPrefix(line, "[") {
		return true
	}
	if strings.Trim(line, "-=") == "" {
		return true
	}
	marker := strings.TrimLeft(line, "0123456789")
	allowed := "-+*"
	if marker != line {
		allowed = ".)"
	}
	if marker == "" || !strings.ContainsRune(allowed, rune(marker[0])) {
		return false
	}
	return len(marker) == 1 || marker[1] == ' ' || marker[1] == '\t'
}
