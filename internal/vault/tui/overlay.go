package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// overlayKind is what stands over the viewer's frame. An overlay takes every
// key and wheel step and is painted in place of the frame, which stays as it
// was: closing it shows the same rows, search, reveal and jump target again, so
// there is no state to restore. Work of the frame that was under way goes on
// behind it.
type overlayKind uint8

const (
	overlayNone    overlayKind = iota
	overlayOutline             // the prompts of the transcript (outline.go)
	overlayHelp                // the keys and signs of the frame
)

// takesKeys reports that the viewer has the keyboard to itself: a query or an
// overlay. The root's own keys are text or nothing there.
func (m viewerModel) takesKeys() bool { return m.find.editing || m.overlay != overlayNone }

// closeOverlay also drops the overlay's state: the next one starts afresh.
func (m viewerModel) closeOverlay() viewerModel {
	m.overlay, m.outline, m.helpTop = overlayNone, promptOutline{}, 0
	return m
}

// updateOverlay routes a message to the open overlay. Only keys mean anything
// to one here: a wheel step reaches it through viewerModel.wheel.
func (m viewerModel) updateOverlay(msg tea.Msg) (viewerModel, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	switch {
	case !ok:
		return m, nil
	case m.overlay == overlayOutline:
		return m.updateOutline(key)
	}
	return m.updateHelp(key), nil
}

func (m viewerModel) openHelp() viewerModel {
	if m.ready {
		m.overlay = overlayHelp
	}
	return m
}

// helpChromeRows are the help's header and footer.
const helpChromeRows = 2

// helpViewport is the window over the help at the current size.
func (m viewerModel) helpViewport(rows []string) readerViewport {
	vp := readerViewport{Height: max(1, m.height-helpChromeRows), total: len(rows)}
	vp.SetYOffset(m.helpTop)
	return vp
}

func (m viewerModel) updateHelp(key tea.KeyMsg) viewerModel {
	vp := m.helpViewport(m.helpRows())
	switch key.String() {
	case "esc", "?":
		return m.closeOverlay()
	case "j", "down":
		return m.scrollHelp(1)
	case "k", "up":
		return m.scrollHelp(-1)
	case "ctrl+d", "pgdown", " ":
		return m.scrollHelp(max(1, vp.Height/2))
	case "ctrl+u", "pgup", "b":
		return m.scrollHelp(-max(1, vp.Height/2))
	case "g", "home":
		return m.scrollHelp(-vp.total)
	case "G", "end":
		return m.scrollHelp(vp.total)
	}
	return m
}

// scrollHelp moves the first row of the help on screen by a number of rows, as
// far as the help goes.
func (m viewerModel) scrollHelp(rows int) viewerModel {
	vp := m.helpViewport(m.helpRows())
	vp.SetYOffset(vp.YOffset + rows)
	m.helpTop = vp.YOffset
	return m
}

func (m viewerModel) helpView() string {
	width, height := max(1, m.width), max(1, m.height)
	rows := m.helpRows()
	vp := m.helpViewport(rows)
	footer := fitRow(m.styles.Help.Render(fmt.Sprintf("esc/? close · j/k scroll · g/G top/bottom · %d%%", vp.ScrollPercent())), width)
	if height == 1 {
		return footer
	}
	out := []string{fitRow(m.styles.Title.Render("help"), width)}
	for i := range height - helpChromeRows {
		row := ""
		if at := vp.YOffset + i; at < len(rows) {
			row = rows[at]
		}
		out = append(out, row)
	}
	return strings.Join(append(out, footer), "\n")
}

// helpEntry is a key, or a sign the reader paints, and what it means. An entry
// without a key is a remark on the section.
type helpEntry struct{ key, text string }

type helpSection struct {
	title   string
	entries []helpEntry
}

// helpSections lists what the keys do in the frame on screen: a transcript, a
// tool detail or a committed search of either. It holds no text of the
// transcript.
func (m viewerModel) helpSections() []helpSection {
	tool := m.target.kind == viewerTargetTool
	// An accepted fuzzy line is a search too while its rows are prepared: esc
	// clears it (update).
	search := m.findShown() || m.pendingFuzzySelection()
	p := m.prefs
	var out []helpSection
	section := func(title string, entries ...helpEntry) {
		out = append(out, helpSection{title: title, entries: entries})
	}
	when := func(ok bool, entries ...helpEntry) []helpEntry {
		if ok {
			return entries
		}
		return nil
	}

	section("Move",
		helpEntry{"j k ↓ ↑", "scroll one row"},
		helpEntry{"space b", "half a page down or up, also ctrl+d ctrl+u and pgdown pgup"},
		helpEntry{"g G", "first or last page, also home end"},
	)
	if !tool {
		// A tool detail is one message without a marker.
		move := &out[0]
		move.entries = append(move.entries,
			helpEntry{"] [", "next or previous marker that opens: an edit, a subagent, a long tool input or result, or a tool group. Also tab shift+tab"},
			helpEntry{"enter", "open the focused marker. On a tool group header: open or close the group in place"},
		)
	}
	if tool {
		section("Prompts and edits", helpEntry{"", "{ } ( ) and o work in the transcript. Return to it first."})
	} else {
		section("Prompts and edits",
			helpEntry{"o", "list the prompts, search their full text and jump to one"},
			helpEntry{"{ }", "previous or next prompt"},
			helpEntry{"( )", "previous or next recorded edit, with its marker focused. An edit that d hides is shown until the next jump, until you scroll it away or press d"},
			helpEntry{"", "Jumps go around the ends and clear a search. The next one starts from the last target, or from the top row once a scroll moves the window or you press g, G, ] or [, or open or close a tool group. None of these keys acts in a tool detail."},
		)
	}

	entries := []helpEntry{
		{"/", "find text, case-sensitive, as plain text"},
		{"ctrl+f", "find a line by fuzzy match"},
	}
	switch {
	case m.exactFindActive():
		entries = append(entries, helpEntry{"n N", "next or previous match"})
	case !tool:
		entries = append(entries, helpEntry{"n N", "next or previous match of a / search. Otherwise the same as ] ["})
	}
	entries = append(entries, when(search, helpEntry{"esc", "clear the search and return to the message of the match"})...)
	if tool && !m.target.searchSelected {
		entries = append(entries, helpEntry{"", "A search here covers this detail alone."})
	} else {
		entries = append(entries, helpEntry{"", "A search also reaches what t, d, p and s hide. It shows a hidden match in place or opens its detail, and hides it again after you clear the search and leave it."})
	}
	section("Search", entries...)

	show := []helpEntry{
		{"t", "tool calls and results: off, grouped or full (now " + p.tools.label() + "). Grouped shows one header for each run of calls"},
		{"d", "recorded edits (now " + onOff(!p.hideEdits) + ")"},
		{"p", "the prose of progress notes, not their tool calls (now " + onOff(!p.hideProgress) + ")"},
		{"s", "system messages (now " + onOff(p.system) + ")"},
		{"T", "recorded times (now " + onOff(!p.hideTimes) + ")"},
		{"m", "prose as rendered Markdown or as its plain source (now " + p.modeLabel() + "). During a search it sets the mode for the return"},
	}
	show = append(show, when(tool, helpEntry{"", "Only T changes this detail. The others apply to the transcript you return to."})...)
	section("Show and hide", show...)

	if !tool {
		section("Wide code and tables",
			helpEntry{"h l", "move the code and tables on screen that the window cannot hold, one cell at a time and each to its own end"},
			helpEntry{"0", "put them back"},
			helpEntry{"", "‹ and › mark text beyond the window. A search and the plain mode wrap everything, so nothing moves there. A message with code or a table inside a list or a quote, or with HTML tags outside code, is shown as its source."},
		)
	}

	if !tool {
		// The plain view of a search has headings in place of most of these.
		signs := when(!search,
			helpEntry{"Turn 7/24 · 32%", "at the right of the header: the turn you are in, or the one a jump went to, and how far the window is. Preamble comes before the first prompt, and a transcript without prompts shows the progress alone"},
			helpEntry{"╭─ You", "a prompt, in a box with its time"},
			helpEntry{"╭" + glyphTarget, "the prompt a jump went to, where the last page cannot bring it to the top"},
			helpEntry{glyphAnswer, "an answer starts"},
			helpEntry{glyphProgress, "a progress note starts"},
			helpEntry{"14:32", "ends the first row an assistant message shows, prose or call, where the text leaves two cells before it. Never a block the window cannot hold"},
		)
		signs = append(signs, helpEntry{"▸ ▶", "a marker, and the focused one. ▾ and ▼ for an open tool group"})
		section("What you see", signs...)
	}

	section("Session",
		helpEntry{"c", "copy what the top row belongs to, as it was recorded: a prompt, the prose of an answer, a call, a result or an edit. A tool group header has no text to copy"},
		helpEntry{"", "To copy part of a row, select it with your terminal. The reader leaves the mouse to it."},
		helpEntry{"v", "the archived JSONL of this transcript"},
		helpEntry{"e", "rename the session"},
		helpEntry{"ctrl+g", "set the project of the session"},
		helpEntry{"r R", "leave and restore the session, or resume it"},
	)
	back := "back to where you opened this transcript"
	if m.inDetail() {
		back = "return to the " + m.parentLabel()
	}
	leave := helpEntry{"esc q", back}
	if search {
		leave.key = "q"
	}
	last := &out[len(out)-1]
	last.entries = append(last.entries, leave, helpEntry{"ctrl+c", "quit"})
	return out
}

// Cells of the key column, and the narrowest window that has one: below it
// each key stands on a row of its own above its text.
const (
	helpKeyCells    = 17
	helpColumnWidth = 50
)

// helpRows lays the help out for the window's width. Every row fits it.
func (m viewerModel) helpRows() []string {
	width := m.width
	if width <= 0 {
		width = 80 // before the terminal reports its size
	}
	columns, indent := width >= helpColumnWidth, 4
	if columns {
		indent = 2 + helpKeyCells
	}
	var rows []string
	for i, s := range m.helpSections() {
		if i > 0 {
			rows = append(rows, "")
		}
		rows = append(rows, fitRow(m.styles.Heading.Render(s.title), width))
		for _, e := range s.entries {
			left := indent
			if e.key == "" {
				left = 2
			}
			text := strings.Split(ansi.Wrap(e.text, max(1, width-left), ""), "\n")
			for j, line := range text {
				text[j] = strings.Repeat(" ", left) + line
			}
			if e.key != "" {
				key := "  " + m.styles.Title.Render(e.key)
				if columns {
					gap := strings.Repeat(" ", max(1, indent-lipgloss.Width(key)))
					text[0] = key + gap + strings.TrimLeft(text[0], " ")
				} else {
					rows = append(rows, fitRow(key, width))
				}
			}
			for _, line := range text {
				rows = append(rows, fitRow(line, width))
			}
		}
	}
	return rows
}
