//go:build glamour

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Rendered Markdown takes its colors from the reader's styles: the terminal's
// 16-color palette and no background. Headings keep their marks, so they read
// the same without color, and every row leaves the gutter. A terminal that
// takes no styling gets the renderer's own plain style, which writes structure
// out as text, and the backticks of inline code with it.
func TestMarkdownLookFollowsThePalette(t *testing.T) {
	const body = "## Plan\n\nSome **bold** and *slanted* text with `code` and [a link](https://example.com/x).\n\n- one\n- two\n\n> quoted\n\n---\n\nEnd."
	look := terminalStyles(t, true).markdownLook()
	require.True(t, look.styled)
	out, err := glamourRender(t.Context(), body, 60, look)
	require.NoError(t, err)
	requirePalette(t, out)
	for name, want := range map[string]string{
		"heading":     "\x1b[34;1m## \x1b[0m\x1b[34;1mPlan\x1b[0m",
		"strong":      "\x1b[1mbold\x1b[0m",
		"emphasis":    "\x1b[3mslanted\x1b[0m",
		"inline code": "\x1b[33mcode\x1b[0m",
		"link text":   "\x1b[1ma link\x1b[0m",
		"link":        "\x1b[34;4mhttps://example.com/x\x1b[0m",
		"rule":        "\x1b[90m--------",
	} {
		assert.Contains(t, out, want, name)
	}
	text := ansi.Strip(out)
	for _, row := range strings.Split(strings.Trim(text, "\n"), "\n") {
		if strings.TrimSpace(row) != "" {
			assert.True(t, strings.HasPrefix(row, strings.Repeat(" ", proseGutter)), "%q leaves the gutter", row)
		}
	}
	for _, want := range []string{"  ## Plan", "  • one", "  │ quoted", "  End."} {
		assert.Contains(t, text, want)
	}

	plain := terminalStyles(t, false).markdownLook()
	assert.Equal(t, markdownLook{}, plain)
	got, err := glamourRender(t.Context(), body, 60, plain)
	require.NoError(t, err)
	assert.NotContains(t, got, "\x1b")
	for _, marks := range []string{"  ## Plan", "**bold**", "*slanted*", "`code`", "  • one", "  | quoted", "  --------"} {
		assert.Contains(t, got, marks, "structure is text where there is no styling")
	}
	// But for those backticks it is the renderer's style for output that is
	// no terminal.
	notty, err := glamour.NewTermRenderer(glamour.WithStandardStyle("notty"), glamour.WithWordWrap(60))
	require.NoError(t, err)
	const unmarked = "## Plan\n\nSome **bold** and *slanted* text and [a link](https://example.com/x).\n\n- one\n- two\n\n> quoted\n\n---\n\nEnd."
	want, err := notty.Render(unmarked)
	require.NoError(t, err)
	got, err = glamourRender(t.Context(), unmarked, 60, plain)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// The cached renderer serves one width and one look.
func TestGlamourRendererIsRebuiltForAnotherLook(t *testing.T) {
	resetGlamourCache()
	t.Cleanup(resetGlamourCache)
	styled := terminalStyles(t, true).markdownLook()
	_, err := glamourRender(t.Context(), "hello", 80, styled)
	require.NoError(t, err)
	first := currentGlamourRenderer()
	_, err = glamourRender(t.Context(), "world", 80, styled)
	require.NoError(t, err)
	assert.Same(t, first, currentGlamourRenderer(), "the same look reuses the renderer")
	out, err := glamourRender(t.Context(), "**again**", 80, markdownLook{})
	require.NoError(t, err)
	assert.NotSame(t, first, currentGlamourRenderer(), "another look rebuilds it")
	assert.Contains(t, out, "**again**")
}

// The mock-up with the Markdown of its answer: a heading on the row of the
// cue, emphasis and inline code, the table and a highlighted block, on a
// terminal with the palette and on one without styling. The prompt's border,
// the cues, the times and the spacing are the same while the Markdown is
// still its source, and in the plain mode.
func TestConversationMarkdownMockup(t *testing.T) {
	_, asked := clockAt(14, 32)
	_, answered := clockAt(14, 35)
	const answer = "## Result\n\nThe handlers now share **one** `validate` function.\n\n" +
		"| Check | Result |\n|---|---|\n| Regression tests | 124 passed |\n| Duplicate checks | Removed |\n\n" +
		"```go\nfunc validate() error { return nil } // done\n```"
	lead := []string{
		promptTopRow("You · "+asked, 99),
		framedRow(mockupPrompt, 99),
		promptBottomRow(99),
		"",
		timedRow(glyphProgress+" "+mockupNote, asked, 99),
		mockupEdit,
		"",
		timedRow(glyphAnswer+" ## Result", answered, 99),
	}
	table := []string{
		"  Check             Result",
		"  ────────────────  ──────────",
		"  Regression tests  124 passed",
		"  Duplicate checks  Removed",
	}
	const code = "    func validate() error { return nil } // done"

	styled := sessionViewer(t, terminalStyles(t, true), mockupSession(t, answer), 100, 30)
	want := append(append(append(append([]string{}, lead...), "", "  The handlers now share one validate function.", ""), table...), "", code)
	assert.Equal(t, want, viewRows(styled)[1:1+len(want)])
	requirePalette(t, styled.View())
	painted := strings.Split(styled.View(), "\n")[1:]
	assert.True(t, strings.HasPrefix(painted[7], "\x1b[1;32m"+glyphAnswer+"\x1b[0m \x1b[34;1m## \x1b[0m\x1b[34;1mResult\x1b[0m"), "%q", painted[7])
	assert.Equal(t, "  The handlers now share \x1b[1mone\x1b[0m \x1b[33mvalidate\x1b[0m function.", painted[9])
	assert.Equal(t, "  \x1b[1mCheck\x1b[0m             \x1b[1mResult\x1b[0m", painted[11])
	assert.Equal(t, "  \x1b[90m────────────────\x1b[0m  \x1b[90m──────────\x1b[0m", painted[12])
	assert.Equal(t, "    \x1b[35mfunc\x1b[0m validate() \x1b[35merror\x1b[0m { \x1b[35mreturn\x1b[0m \x1b[35mnil\x1b[0m } \x1b[90m// done\x1b[0m", painted[16])

	plain := sessionViewer(t, terminalStyles(t, false), mockupSession(t, answer), 100, 30)
	want = append(append(append(append([]string{}, lead...), "", "  The handlers now share **one** `validate` function.", ""), table...), "", code)
	assert.Equal(t, want, viewRows(plain)[1:1+len(want)], "emphasis and inline code keep their marks")
	assert.NotContains(t, plain.View(), "\x1b")

	// A draft, before the worker delivers: the answer is its source.
	source := []string{"", "  The handlers now share **one** `validate` function.", "", "  | Check | Result |"}
	draft := newViewerModel(terminalStyles(t, false), 100, 30).loadSession(mockupSession(t, answer), nil)
	require.Positive(t, draft.active.drafts)
	assert.Equal(t, append(append([]string{}, lead...), source...), viewRows(draft)[1:1+len(lead)+len(source)])

	// The plain mode shows the same rows as a lasting state.
	mode := setViewerPrefs(t, plain, readerPrefs{plainText: true})
	require.Zero(t, mode.active.drafts)
	assert.Equal(t, append(append([]string{}, lead...), source...), viewRows(mode)[1:1+len(lead)+len(source)])
}

// A code block or a table inside a prompt pans between the prompt's borders,
// which stay where they are. One that starts an answer pans behind the
// answer's cue, which keeps its cell on the block's first row: an answer and a
// progress note are told apart while the reader pans, also without color. The
// block's other rows leave that cell blank and keep their columns. A block the
// window cannot hold ends in no time.
func TestConversationPansInsideBorders(t *testing.T) {
	const pasted = "func pasted(a, b, c, d int) (int, error) { return a + b + c + d, nil } // PROMPT-END"
	const answered = "func answer(a, b, c, d int) (int, error) { return a + b + c + d, nil } // ANSWER-END"
	_, shown := clockAt(9, 5)
	recorded := time.Date(2026, 5, 1, 9, 5, 0, 0, time.UTC)
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "Paste:\n\n```go\n" + pasted + "\n```\n\nthanks"},
		{Role: vault.RoleAssistant, Body: "```go\n" + answered + "\nshort()\n```\n\nSee above.", Time: recorded},
		{Role: vault.RoleAssistant, Body: "```go\n" + answered + "\n```", Progress: true},
		{Role: vault.RoleUser, Body: "```go\nfirst()\n```"},
	}
	const width = 44
	v := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, messages, width, 20)
	require.Len(t, v.active.wide, 4)
	var framed, cued []bool
	for _, region := range v.active.wide {
		framed, cued = append(framed, region.framed), append(cued, region.cued)
	}
	assert.Equal(t, []bool{true, false, false, true}, framed, "the blocks inside a prompt")
	assert.Equal(t, []bool{false, true, true, false}, cued, "the blocks that start an assistant message: a prompt has no cue, wherever its block starts")
	margin := strings.Repeat(" ", 2*markdownMargin)
	inPrompt, inAnswer := margin+pasted, margin+answered
	rows := func(v viewerModel) (prompt, answer, second, note string) {
		t.Helper()
		shown := viewRows(v)
		return shown[4], shown[9], shown[10], shown[14]
	}

	// The prompt's window starts after its left border and ends before its
	// right one. The answer's fills the terminal's width after the cue.
	prompt, answer, second, note := rows(v)
	assert.Equal(t, "│"+inPrompt[1:width-3]+cueRight+"│", prompt)
	assert.Equal(t, glyphAnswer+inAnswer[1:width-1]+cueRight, answer)
	assert.Equal(t, margin+"short()", second)
	assert.Equal(t, glyphProgress+inAnswer[1:width-1]+cueRight, note)
	assert.Contains(t, viewRows(v)[len(viewRows(v))-1], "h/l pan · 0 reset")
	assert.Equal(t, []string{promptTopRow("You", width-1), framedRow("Paste:", width-1), framedRow("", width-1)}, viewRows(v)[1:4])
	assert.NotContains(t, ansi.Strip(v.View()), shown, "the time would stand on the cell that says more follows")

	// One step: every region moves by one cell, each behind its own cue. The
	// cue of the pan follows the cue of the message.
	one := findKey(t, v, "l")
	prompt, answer, second, note = rows(one)
	assert.Equal(t, "│"+cueLeft+inPrompt[2:width-3]+cueRight+"│", prompt)
	assert.Equal(t, glyphAnswer+cueLeft+inAnswer[2:width-1]+cueRight, answer, "the answer keeps its cue")
	assert.Equal(t, " "+cueLeft+margin[2:]+"short()", second, "a later row of the block leaves the cue's cell blank")
	assert.Equal(t, glyphProgress+cueLeft+inAnswer[2:width-1]+cueRight, note, "and the note its own")
	assert.Equal(t, framedRow("thanks", width-1), viewRows(one)[6], "the prose of the prompt stays where it is")
	for _, row := range strings.Split(one.View(), "\n") {
		assert.LessOrEqual(t, ansi.StringWidth(row), width, "%q fits the window", row)
	}

	// To the end: the last cell of each stands in the last cell of its window.
	end := one
	for range len(inPrompt) {
		end = findKey(t, end, "l")
	}
	prompt, answer, _, note = rows(end)
	assert.Equal(t, "│"+cueLeft+inPrompt[len(inPrompt)-(width-4):]+"│", prompt)
	assert.Equal(t, glyphAnswer+cueLeft+inAnswer[len(inAnswer)-(width-2):], answer)
	assert.Equal(t, glyphProgress+cueLeft+inAnswer[len(inAnswer)-(width-2):], note)

	reset := findKey(t, end, "0")
	assert.Equal(t, viewRows(v), viewRows(reset))

	// A window that was not measured shows a block whole, the answer's behind
	// its cue.
	whole := viewRows(v.setSize(0, 20))
	assert.Equal(t, []string{glyphAnswer + inAnswer[1:], margin + "short()"}, whole[9:11])
}

// An answer that starts with a code block or a table the window holds ends
// that row in its time, like a row of prose: once, where the row leaves two
// cells before it. A block the window cannot hold has none, whatever its first
// row leaves: the time does not come and go as the reader pans.
func TestConversationTimeOnARegionRow(t *testing.T) {
	_, shown := clockAt(9, 5)
	recorded := time.Date(2026, 5, 1, 9, 5, 0, 0, time.UTC)
	tight := strings.Repeat("x", 39-2*markdownMargin-len(shown)-1)
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Body: "```go\nshort()\nlonger()\n```\n\nDone.", Time: recorded},
		{Role: vault.RoleAssistant, Body: "| Check | Result |\n|---|---|\n| Tests | 124 |", Time: recorded},
		{Role: vault.RoleAssistant, Body: "```\n" + tight + "\n```", Time: recorded},
		{Role: vault.RoleAssistant, Body: "```\nbrief()\n" + strings.Repeat("w", 60) + "\n```", Time: recorded},
	}
	margin := strings.Repeat(" ", 2*markdownMargin)
	for _, styled := range []bool{false, true} {
		v := messagesViewer(t, terminalStyles(t, styled), readerPrefs{}, messages, 40, 20)
		want := []string{
			timedRow(glyphAnswer+margin[1:]+"short()", shown, 39),
			margin + "longer()", "",
			"  Done.", "",
			timedRow(glyphAnswer+" Check  Result", shown, 39),
			"  ─────  ──────",
			"  Tests  124", "",
			glyphAnswer + margin[1:] + tight, "",
			glyphAnswer + margin[1:] + "brief()",
		}
		assert.Equal(t, want, viewRows(v)[1:1+len(want)], "styled=%t", styled)
		assert.Equal(t, 2, strings.Count(ansi.Strip(v.View()), shown), "once for each message with room")
		assert.NotContains(t, viewRows(v.setPrefs(readerPrefs{hideTimes: true})), shown)
		if styled {
			requirePalette(t, v.View())
			assert.True(t, strings.HasSuffix(strings.Split(v.View(), "\n")[1], "\x1b[90m"+shown+"\x1b[0m"), "%q", strings.Split(v.View(), "\n")[1])
		}
	}
}

// Hostile text stays inert where the conversation is styled: in a heading, in
// a paragraph and in a fenced block, inside a prompt's borders and beside a
// cue, at rest and panned. A message with encoded controls is shown as its
// source. Nothing but styling of the terminal's own palette reaches the
// screen.
func TestConversationStyledMarkdownStaysInert(t *testing.T) {
	recorded := time.Date(2026, 5, 1, 9, 5, 0, 0, time.UTC)
	const encoded = "&#27;[31mred &#x1b;]52;c;ZXZpbA==&#7; and &#155;2J &#0;"
	wide := strings.Repeat("wide ", 16)
	body := "## " + hostileText + "\n\nText `" + hostileText + "` and **" + hostileText + "**.\n\n```sh\n" + wide + hostileText + " CODE-END\n```\n\n| " + hostileText + " | b |\n|---|---|\n| 1 | 2 |"
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: body, Time: recorded},
		{Role: vault.RoleAssistant, Body: "```sh\n" + wide + hostileText + " CODE-END\n```\n\n" + body, Time: recorded},
		{Role: vault.RoleUser, Body: encoded + "\n\n```sh\n" + encoded + "\n```"},
		{Role: vault.RoleAssistant, Body: "# " + encoded, Progress: true, Time: recorded},
	}
	v := messagesViewer(t, terminalStyles(t, true), readerPrefs{}, messages, 60, 80)
	require.Zero(t, v.active.failures, "no message fails to render")
	require.Len(t, v.active.wide, 5, "two blocks and two tables, and the block that starts the answer")
	assert.True(t, v.active.wide[0].framed)
	assert.True(t, v.active.wide[2].cued)
	panned := findKey(t, v, "l")
	require.NotEqual(t, v.View(), panned.View(), "the blocks pan")
	// The rows of the narrower window are those of this width, clipped.
	for name, frame := range map[string]string{"at rest": v.View(), "panned": panned.View(), "resized": panned.setSize(41, 80).View()} {
		requirePalette(t, frame)
		text := sgrSequence.ReplaceAllString(frame, "")
		requireInert(t, name, text)
		if name == "resized" {
			continue
		}
		assert.GreaterOrEqual(t, strings.Count(text, `\x1b]52;c;ZXZpbA==\a`), 6, "%s: the sequence stays readable as text", name)
		for _, source := range []string{"&#27;[31mred", "&#x1b;]52;c;ZXZpbA==&#7;", "# &#27;"} {
			assert.Contains(t, text, source, "%s: encoded controls are shown as written", name)
		}
	}
	assert.Contains(t, ansi.Strip(panned.View()), glyphAnswer+cueLeft, "the answer's block pans behind its cue")
}
