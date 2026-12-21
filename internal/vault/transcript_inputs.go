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
// the arrow on a call. A launch has no body bytes. Detail is the positive
// distance to the appended marker in the canonical slice, or zero for none.
// It identifies a specific occurrence even when call IDs repeat or are empty.
type TranscriptPart struct {
	Start, End int
	Line       int
	Call       bool
	Name, ID   string
	Summary    string
	Detail     int
	Paragraph  bool // promote the preceding prose separator for display and copy
}

// Keep the canonical field and detail order independent of display order.
func assistantBodyAndDetails(e Entry) (TranscriptMessage, []TranscriptMessage) {
	m := TranscriptMessage{Role: RoleAssistant, SourceLine: e.LineIndex, Parts: make([]TranscriptPart, 0, len(e.Parts))}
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
			if p.Call.Summary == "" {
				continue
			}
			part.Summary = p.Call.Summary
			text = "→ " + part.Summary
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
type proseBoundary struct {
	fence string
	block bool
	seen  bool
}

func (b *proseBoundary) add(text string) bool {
	paragraph := b.seen && b.fence == "" && !b.block
	b.seen = true
	first := true
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case b.fence != "":
			if strings.HasPrefix(trimmed, b.fence) && strings.Trim(trimmed, b.fence[:1]) == "" {
				b.fence = ""
			}
		case trimmed == "":
			b.block = false
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			b.fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
		case strings.HasPrefix(line, "    "), strings.HasPrefix(line, "\t"), proseBlockLine(trimmed):
			b.block = true
		}
		if first {
			paragraph = paragraph && !b.block && b.fence == ""
			first = false
		}
	}
	return paragraph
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
