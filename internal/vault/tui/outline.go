package tui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// promptOutline lists the prompts of a transcript in chronological order, each
// with its turn number. A query keeps the prompts whose full text matches it
// (matchFindFuzzy), in the same order. The filter runs on the key that changes
// the query, so the rows on screen always belong to the query beside them and
// enter can accept no row of an earlier one.
type promptOutline struct {
	// The canonical messages and prompts of the transcript the outline was
	// opened on. Both are immutable and shared with its frame.
	messages []vault.TranscriptMessage
	prompts  []int
	// title is that transcript's. A search step that delivers behind the
	// outline can put a tool detail, with a title of its own, in the frame.
	title string
	input textinput.Model
	// matches are the positions in prompts of the listed ones, ascending.
	matches []int
	// chosen is the position in prompts the reader chose last: the turn they
	// opened the outline on, or the row they moved to. The highlight is on it
	// while the query lists it, and otherwise on the next prompt listed.
	chosen      int
	cursor, top int
}

// outlineRows is how many rows of the list a window of a height shows. The
// query has the first claim on it, then one prompt, so that enter never
// accepts a row the reader cannot see, then the footer and last the header.
func outlineRows(height int) int {
	switch {
	case height < 2:
		return 0
	case height < 4:
		return 1
	}
	return height - 3
}

// outlineInput is what stands around the query in a window of a width: the
// editor's prompt and the counter. A narrow window shortens the first and then
// gives up the second, so that the reader sees what they type.
func (o promptOutline) outlineInput(width int) (prompt, counter string) {
	const long, short, value = "prompts> ", "> ", 10 // with the cursor
	counter = o.counter()
	needs := func(prompt string) int { return len(prompt) + value + 2 + len(counter) }
	switch {
	case width <= 0 || width >= needs(long):
		return long, counter
	case width >= needs(short):
		return short, counter
	}
	return short, ""
}

// openOutline opens the outline on the reader's turn, or on the first prompt
// from the preamble. A tool detail has no turns.
func (m viewerModel) openOutline() viewerModel {
	if !m.ready || m.target.kind == viewerTargetTool {
		return m
	}
	at, _ := m.turn()
	input := newQueryInput("", "") // sizeOutline gives it its prompt
	// No blink message reaches an overlay (updateOverlay), so the cursor is static.
	input.Cursor.SetMode(cursor.CursorStatic)
	m.overlay = overlayOutline
	m.outline = promptOutline{
		messages: m.canonicalMessages(), prompts: m.targets.of(jumpPrompt), title: m.title(),
		input: input, chosen: max(0, at-1),
	}
	return m.filterOutline()
}

// matchPrompts returns the positions of the prompts that match a query, in
// order. An empty query matches every prompt.
func matchPrompts(ctx context.Context, messages []vault.TranscriptMessage, prompts []int, query string) ([]int, error) {
	runes := foldFindQuery(query)
	matches := make([]int, 0, len(prompts))
	for i, message := range prompts {
		if len(runes) > 0 {
			spans, _, err := matchFindFuzzy(ctx, messages[message].Body, runes)
			if err != nil {
				return nil, err
			}
			if len(spans) == 0 {
				continue
			}
		}
		matches = append(matches, i)
	}
	return matches, nil
}

// filterOutline lists the prompts the query matches and puts the highlight on
// the reader's choice, or on the next prompt listed after it.
func (m viewerModel) filterOutline() viewerModel {
	o := &m.outline
	// The only error is the end of the program's context. Nothing is listed
	// then, so that no row of the previous query can be accepted.
	o.matches, _ = matchPrompts(m.find.ctx, o.messages, o.prompts, o.input.Value())
	o.cursor = sort.SearchInts(o.matches, o.chosen)
	return m.sizeOutline()
}

// sizeOutline fits the query and the window of an open outline to the
// terminal.
func (m viewerModel) sizeOutline() viewerModel {
	if m.overlay != overlayOutline {
		return m
	}
	o := &m.outline
	o.cursor, o.top = pickWindow(o.cursor, o.top, len(o.matches), outlineRows(m.height))
	var counter string
	o.input.Prompt, counter = o.outlineInput(m.width)
	boundInputWidth(&o.input, m.width, ansi.StringWidth(counter))
	return m
}

func (m viewerModel) updateOutline(msg tea.KeyMsg) (viewerModel, tea.Cmd) {
	delta, page := 0, max(1, outlineRows(m.height))
	switch msg.String() {
	case "esc":
		return m.closeOverlay(), nil
	case "enter":
		return m.acceptOutline(), nil
	case "up", "ctrl+p":
		delta = -1
	case "down", "ctrl+n":
		delta = 1
	case "pgup":
		delta = -page
	case "pgdown":
		delta = page
	}
	if delta != 0 {
		return m.moveOutline(delta), nil
	}
	o := &m.outline
	before := o.input.Value()
	var cmd tea.Cmd
	o.input, cmd = o.input.Update(msg)
	if o.input.Value() != before {
		m = m.filterOutline()
	}
	return m, cmd
}

// moveOutline moves the highlight by a number of prompts, as far as the list
// goes. Where it lands is the reader's choice.
func (m viewerModel) moveOutline(delta int) viewerModel {
	o := &m.outline
	if len(o.matches) > 0 {
		o.cursor = max(0, min(o.cursor+delta, len(o.matches)-1))
		o.chosen = o.matches[o.cursor]
	}
	return m.sizeOutline()
}

// acceptOutline closes the outline and jumps to the highlighted prompt, which
// ends a search as any prompt jump does (goTo). A list without rows accepts
// nothing. A search step taken just before the outline was opened can have
// opened a tool detail behind it: the prompt is in the transcript that detail
// belongs to, so the reader returns there first.
func (m viewerModel) acceptOutline() viewerModel {
	o := m.outline
	if len(o.matches) == 0 {
		return m
	}
	m = m.closeOverlay()
	if m.target.searchSelected {
		m = m.invalidateFind().clearFindOwner().returnToParent()
	}
	return m.goTo(jumpTarget{kind: jumpPrompt, message: o.prompts[o.matches[o.cursor]]})
}

// counter says which of the listed prompts is highlighted, or why none is.
func (o promptOutline) counter() string {
	switch {
	case len(o.prompts) == 0:
		return "no prompts"
	case len(o.matches) == 0:
		return "no matches"
	}
	return fmt.Sprintf("%d/%d", o.cursor+1, len(o.matches))
}

// previewBytes bounds what a preview reads of a prompt, which can be a pasted
// log of any size. It is more than the widest row shows.
const previewBytes = 1024

// promptPreview is the start of a prompt on one line of at most width cells.
func promptPreview(body string, width int) string {
	cut := len(body) > previewBytes
	if cut {
		end := previewBytes
		for end > 0 && !utf8.RuneStart(body[end]) {
			end--
		}
		body = body[:end]
	}
	text := oneLine(body)
	if cut {
		text += "…"
	}
	return ansi.Truncate(text, width, "…")
}

// outlineView is the outline in place of the frame. The highlighted row is
// marked by a glyph as well as by weight.
func (m viewerModel) outlineView() string {
	o, width, height := m.outline, max(1, m.width), max(1, m.height)
	var rows []string
	if height >= 4 {
		rows = append(rows, fitRow(m.styles.Title.Render("prompts · "+o.title), width))
	}
	if _, counter := o.outlineInput(m.width); counter != "" {
		rows = append(rows, inputRow(o.input.View(), counter, width))
	} else {
		rows = append(rows, ansi.Truncate(o.input.View(), width, ""))
	}
	digits := len(strconv.Itoa(len(o.prompts)))
	for i := range outlineRows(height) {
		if o.top+i >= len(o.matches) {
			rows = append(rows, "")
			continue
		}
		turn, mark, style := o.matches[o.top+i], "  ", m.styles.Body
		if o.top+i == o.cursor {
			mark, style = "> ", m.styles.Title
		}
		number := fmt.Sprintf("%s%*d  ", mark, digits, turn+1)
		preview := promptPreview(o.messages[o.prompts[turn]].Body, max(0, width-len(number)))
		rows = append(rows, fitRow(style.Render(number+preview), width))
	}
	if height >= 3 {
		footer := m.styles.Help.Render("↑/↓ select · pgup/pgdown page · enter jump · esc cancel")
		rows = append(rows, fitRow(footer, width))
	}
	return strings.Join(rows, "\n")
}
