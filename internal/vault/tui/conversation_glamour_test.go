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
// which stay where they are. One that starts an answer carries the answer's
// cue until the reader pans it, and then the cue of the pan.
func TestConversationPansInsideBorders(t *testing.T) {
	const pasted = "func pasted(a, b, c, d int) (int, error) { return a + b + c + d, nil } // PROMPT-END"
	const answered = "func answer(a, b, c, d int) (int, error) { return a + b + c + d, nil } // ANSWER-END"
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "Paste:\n\n```go\n" + pasted + "\n```\n\nthanks"},
		{Role: vault.RoleAssistant, Body: "```go\n" + answered + "\n```\n\nSee above."},
	}
	const width = 44
	v := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, messages, width, 20)
	require.Len(t, v.active.wide, 2)
	assert.True(t, v.active.wide[0].framed, "the block inside the prompt")
	assert.False(t, v.active.wide[1].framed)
	margin := strings.Repeat(" ", 2*markdownMargin)
	inPrompt, inAnswer := margin+pasted, margin+answered
	rows := func(v viewerModel) (prompt, answer string) {
		t.Helper()
		shown := viewRows(v)
		return shown[4], shown[9]
	}

	// The prompt's window starts after its left border and ends before its
	// right one. The answer's fills the terminal's width after the cue.
	prompt, answer := rows(v)
	assert.Equal(t, "│"+inPrompt[1:width-3]+cueRight+"│", prompt)
	assert.Equal(t, glyphAnswer+inAnswer[1:width-1]+cueRight, answer)
	assert.Contains(t, viewRows(v)[len(viewRows(v))-1], "h/l pan · 0 reset")
	assert.Equal(t, []string{promptTopRow("You", width-1), framedRow("Paste:", width-1), framedRow("", width-1)}, viewRows(v)[1:4])

	// One step: both regions move by one cell, each behind its own cue.
	one := findKey(t, v, "l")
	prompt, answer = rows(one)
	assert.Equal(t, "│"+cueLeft+inPrompt[2:width-3]+cueRight+"│", prompt)
	assert.Equal(t, cueLeft+inAnswer[1:width-1]+cueRight, answer, "the cue of the pan takes the cell of the answer's cue")
	assert.Equal(t, framedRow("thanks", width-1), viewRows(one)[6], "the prose of the prompt stays where it is")

	// To the end: the last cell of each stands in the last cell of its window.
	end := one
	for range len(inPrompt) {
		end = findKey(t, end, "l")
	}
	prompt, answer = rows(end)
	assert.Equal(t, "│"+cueLeft+inPrompt[len(inPrompt)-(width-4):]+"│", prompt)
	assert.Equal(t, cueLeft+inAnswer[len(inAnswer)-(width-1):], answer)

	reset := findKey(t, end, "0")
	assert.Equal(t, viewRows(v), viewRows(reset))
}

// A message whose Markdown lays out no row, such as an empty fence that names
// a language, has no row to carry a cue: the blank row that follows it stays
// blank.
func TestConversationCueNeedsARow(t *testing.T) {
	recorded := time.Date(2026, 5, 1, 9, 5, 0, 0, time.UTC)
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Body: "```go\n```", Time: recorded},
		{Role: vault.RoleAssistant, Body: "after"},
	}
	v := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, messages, 40, 10)
	require.Equal(t, []string{"", "after", ""}, stripRows(v.active.rows), "the empty fence has no row of its own")
	assert.Equal(t, []string{"", glyphAnswer + " after"}, viewRows(v)[1:3])
}
