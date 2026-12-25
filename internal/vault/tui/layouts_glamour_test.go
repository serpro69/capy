//go:build glamour

package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countRenders records the text the Markdown renderer is given from here on.
func countRenders(t *testing.T) *[]string {
	t.Helper()
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	var bodies []string
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		bodies = append(bodies, body)
		return renderer(ctx, body, width, look)
	}
	return &bodies
}

// m switches the prose between rendered Markdown and its plain source. The
// rows on screen stay while the worker lays the other mode out, the reader
// moves freely, and the result lands where they are. The plain mode needs no
// renderer. Going back renders each document once more: an element has the
// rows of one mode.
func TestAppRenderingMode(t *testing.T) {
	m := visibilityApp(t, markdownSession(t), 80, 12)
	require.Zero(t, m.viewer.active.drafts)
	assert.Contains(t, ansi.Strip(m.View()), "t tools off · m Markdown · ")
	assert.Contains(t, ansi.Strip(visibilityApp(t, systemSession(t, 1), 80, 12).View()), "s system off · m Markdown · ", "after the filters")
	rendered := m.viewer.active
	require.Contains(t, ansi.Strip(rendered.content()), "• first")
	renders := countRenders(t)

	m.viewer.vp.SetYOffset(rendered.msgRowStart[3] + 2)
	next, cmd := m.Update(keyMsg("m"))
	m = next.(Model)
	require.NotNil(t, cmd, "the other mode is laid out in the worker")
	assert.Equal(t, plainMode, m.prefs)
	assert.Equal(t, plainMode, m.viewer.prefs)
	assert.Equal(t, rendered.rows, m.viewer.active.rows, "the rows stay until their replacement applies")
	screen := ansi.Strip(m.View())
	assert.Contains(t, screen, "laying out…")
	assert.Contains(t, screen, "t tools off · m plain text · ", "the mode the reader asked for")
	assert.True(t, m.viewer.showsTranscript(), "rows of the other mode are still the reader's rows")
	text, ok := m.viewer.copyText()
	require.True(t, ok)
	assert.Contains(t, text, "## Details")

	// The reader moves on while the worker runs.
	next, moving := m.Update(keyMsg("j"))
	m = next.(Model)
	assert.Nil(t, moving)
	m = settleAppFind(t, m, cmd)
	assert.Empty(t, *renders, "the plain mode renders nothing")
	plain := m.viewer.active
	assert.Zero(t, plain.drafts)
	assert.False(t, m.viewer.layoutStale())
	assert.Equal(t, plainMode, plain.shown.prefs)
	source := ansi.Strip(plain.content())
	for _, syntax := range []string{"please **summarize** the change", "# Summary", "The `handler` now *shares* one check.", "- first", "## Details"} {
		assert.Contains(t, source, syntax)
	}
	assert.NotContains(t, source, "go test", "the filter is the reader's")
	assert.Equal(t, plain.msgRowStart[3]+3, m.viewer.vp.YOffset, "the same message and the row the reader moved to")
	screen = ansi.Strip(m.View())
	assert.NotContains(t, screen, "laying out…")
	assert.Contains(t, screen, "m plain text · ")
	next, cmd = m.Update(keyMsg("j"))
	m = next.(Model)
	assert.Nil(t, cmd, "rows of the wanted mode need no work")

	m = appFindKey(t, m, "m")
	assert.Equal(t, readerPrefs{}, m.prefs)
	assert.Len(t, *renders, 3, "the prompt and both answers")
	assert.Equal(t, rendered.rows, m.viewer.active.rows)
	assert.Contains(t, ansi.Strip(m.View()), "m Markdown · ")

	// A tool detail holds no prose: it shows no hint for the mode, and the
	// mode still reaches the transcript behind it.
	detail := reflowed(t, newViewerModel(DefaultStyles(), 80, 12).loadSession(collapsedSession(t), nil).setPrefs(fullTools))
	detail = findKey(t, findKey(t, detail, "]"), "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.NotContains(t, ansi.Strip(detail.View()), "m Markdown")
	assert.NotContains(t, ansi.Strip(detail.View()), "m plain text")
	rows := detail.active.rows
	detail = detail.setPrefs(readerPrefs{tools: toolsFull, plainText: true})
	assert.Empty(t, detail.layoutNote(), "its rows are the same in both modes")
	detail, working := detail.nextFindCommand()
	assert.Nil(t, working, "so the mode gives the worker nothing to do")
	assert.True(t, sameRows(rows, detail.active.rows))
	back := reflowed(t, findKey(t, detail, "esc"))
	assert.Contains(t, ansi.Strip(back.active.content()), "Running `make`.")
}

// collapsedSession is a prompt and an answer around a command whose output is
// long enough to collapse.
func collapsedSession(t *testing.T) vault.Session {
	t.Helper()
	return vault.Session{UUID: "3a4cd0e0-0000-0000-0000-000000000002", Title: "Collapsed", RawJSONL: jsonlLines(t,
		userLine("run **everything**"),
		assistantLine("a1", []map[string]any{textBlock("Running `make`."), bashUse("b1", "make test")}),
		toolResultFor("b1", bigBody()),
		assistantLine("a2", []map[string]any{textBlock("All **green**.")}))}
}

// Once a document is rendered it is not rendered again while the reader
// filters: hiding it keeps its rows for the key that shows it again, and
// tool modes, groups, times and the other filters leave it alone. No such key
// needs the worker either.
func TestViewerRepeatedTogglesRenderNothing(t *testing.T) {
	v := progressViewer(t, readerPrefs{}, 80, 40)
	require.Zero(t, v.active.drafts)
	shown := v.active.rows
	renders := countRenders(t)
	choose := func(prefs readerPrefs) {
		t.Helper()
		v = v.setPrefs(prefs)
		assert.Zero(t, v.active.drafts, "%+v: every row is final on the key", prefs)
		var cmd tea.Cmd
		v, cmd = v.nextFindCommand()
		assert.Nil(t, cmd, "%+v: no layout is queued", prefs)
		assert.Empty(t, *renders, "%+v", prefs)
	}
	for range 3 {
		choose(hiddenProgress)
		require.Zero(t, rowsNamed(v.active, progressCommentary[0]))
		choose(readerPrefs{})
		require.Equal(t, shown, v.active.rows)
	}
	for _, prefs := range []readerPrefs{
		{hideTimes: true}, {}, groupedTools, fullTools, {tools: toolsFull, hideProgress: true}, fullTools,
		{tools: toolsFull, hideProgress: true, hideEdits: true, system: true}, groupedTools, {tools: toolsGrouped, hideProgress: true}, hiddenProgress, {},
	} {
		choose(prefs)
	}
	require.Equal(t, shown, v.active.rows)

	// A group opened and closed in place renders nothing either.
	choose(groupedTools)
	v = findKey(t, v, "]")
	for range 2 {
		var cmd tea.Cmd
		v, cmd, _ = v.Update(keyMsg("enter"))
		assert.Nil(t, cmd)
		assert.Zero(t, v.active.drafts)
	}
	assert.Empty(t, *renders)
}

// A call that becomes visible inside prose splits the document it was part
// of. Its rendered rows are dropped with it, the fragments are literal, and
// hiding the call again lays the document out once more: the prose before its
// fence and the prose after it are rendered, and the fence is highlighted
// apart from them. Prose that no call splits is not touched.
func TestViewerSplitProseIsRenderedAgainWhenJoined(t *testing.T) {
	raw := jsonlLines(t,
		userLine("show **me**"),
		assistantLine("m", []map[string]any{
			textBlock("Intro.\n\n```go\nfirst()"), bashUse("c1", "echo **raw**"),
			textBlock("second()\n```\n\nClosing."),
		}),
		toolResultFor("c1", "ok"),
		assistantLine("tail", []map[string]any{textBlock("All `done`.")}))
	v := reflowed(t, newViewerModel(styledReader(t), 80, 30).loadSession(vault.Session{RawJSONL: raw}, nil))
	joined := v.active.rows
	require.NotContains(t, ansi.Strip(v.active.content()), "```")
	renders, lexed := countRenders(t), watchLexer(t)

	v = reflowed(t, v.setPrefs(fullTools))
	assert.Empty(t, *renders, "fragments are literal")
	assert.Empty(t, *lexed)
	assert.Contains(t, ansi.Strip(v.active.content()), "```go")
	assert.Contains(t, ansi.Strip(v.active.content()), "→ Bash echo **raw**")

	v = v.setPrefs(readerPrefs{})
	assert.Equal(t, 1, v.active.drafts, "the document is a draft again on the key")
	assert.Contains(t, ansi.Strip(v.active.content()), "```go", "as its escaped source")
	v = reflowed(t, v)
	assert.Equal(t, []string{"Intro.\n\n", "\nClosing."}, *renders, "the prose around the fence, and nothing else")
	assert.Equal(t, []lexCall{{"go", "first()\nsecond()\n"}}, *lexed, "the fence is laid out apart from the prose")
	assert.Equal(t, joined, v.active.rows)
}

// A search shows plain text in both modes, so m only sets the mode for the
// return: the rows stay, nothing is prepared and nothing waits. Clearing the
// search returns to the mode the reader chose meanwhile. A draft takes the
// key as text.
func TestAppRenderingModeDuringFind(t *testing.T) {
	m := visibilityApp(t, markdownSession(t), 80, 12)
	rendered := m.viewer.active.rows
	renders := countRenders(t)
	typed := appFindKey(t, appFindKey(t, m, "/"), "m")
	assert.Equal(t, "m", typed.viewer.find.input.Value())
	assert.Equal(t, readerPrefs{}, typed.prefs)

	search := func(m Model, query string) Model {
		t.Helper()
		for _, key := range []string{"/", "ctrl+u", query, "enter"} {
			m = appFindKey(t, m, key)
		}
		require.True(t, m.viewer.find.view.plain)
		require.NotEmpty(t, m.viewer.find.view.hits)
		return m
	}
	m = search(m, "Summary")
	require.Len(t, m.viewer.find.view.hits, 1)
	found, projection := m.viewer.active.rows, m.viewer.find.view.ownerProjection
	next, cmd := m.Update(keyMsg("m"))
	m = next.(Model)
	assert.Nil(t, cmd, "a plain view has nothing to lay out")
	assert.Equal(t, plainMode, m.viewer.prefs)
	assert.Nil(t, m.viewer.find.latest)
	assert.True(t, sameRows(found, m.viewer.active.rows))
	assert.True(t, m.viewer.showsTranscript(), "its rows are current")
	assert.Equal(t, 0, m.viewer.find.view.selected)

	// Search work that prepares plain rows goes on: a step to the next
	// occurrence is not started again for the mode.
	stepping := search(m, "plain")
	require.Greater(t, len(stepping.viewer.find.view.hits), 1)
	next, step := stepping.Update(keyMsg("n"))
	stepping = next.(Model)
	require.NotNil(t, step)
	requested := stepping.viewer.find.latest
	require.True(t, requested.navigation)
	next, cmd = stepping.Update(keyMsg("m"))
	stepping = next.(Model)
	assert.Nil(t, cmd)
	assert.Same(t, requested, stepping.viewer.find.latest)
	stepping = settleAppFind(t, stepping, step)
	assert.Equal(t, 1, stepping.viewer.find.view.selected)
	assert.Empty(t, *renders)

	// The rows a filter change prepares for the search record no mode
	// either, so the mode never makes them stale.
	m = appFindKey(t, appFindKey(t, m, "T"), "T")
	assert.NotSame(t, projection, m.viewer.find.view.ownerProjection)
	assert.Equal(t, readerPrefs{}, m.viewer.find.view.ownerProjection.transcript.shown.prefs, "a projection records no mode")

	m = appFindKey(t, m, "esc")
	require.False(t, m.viewer.find.view.plain)
	assert.Empty(t, *renders)
	assert.Equal(t, plainMode, m.viewer.active.shown.prefs)
	assert.Contains(t, ansi.Strip(m.viewer.active.content()), "- first")
	assert.False(t, m.viewer.layoutStale())

	m = search(m, "Summary")
	next, cmd = m.Update(keyMsg("m"))
	m = next.(Model)
	assert.Nil(t, cmd)
	m = appFindKey(t, m, "esc")
	assert.Len(t, *renders, 3, "the return renders what the reader asked for")
	assert.Equal(t, rendered, m.viewer.active.rows)
	assert.False(t, m.viewer.layoutStale())

	// Normal rows that are being prepared for a cleared search end in the
	// mode the reader chose while they waited.
	*renders = nil
	m = appFindKey(t, search(m, "Summary"), "T")
	next, clearing := m.Update(keyMsg("esc"))
	m = next.(Model)
	require.NotNil(t, clearing, "the cleared search waits for normal rows without times")
	require.True(t, m.viewer.find.view.plain)
	next, cmd = m.Update(keyMsg("m"))
	m = next.(Model)
	assert.Nil(t, cmd, "one job at a time")
	next, cmd = m.Update(findResult(t, clearing))
	m = next.(Model)
	require.NotNil(t, cmd, "the rows are prepared again for the mode the reader chose")
	assert.True(t, m.viewer.find.view.plain, "rows of the mode they left do not apply first")
	m = settleAppFind(t, m, cmd)
	assert.False(t, m.viewer.find.view.plain)
	assert.Equal(t, readerPrefs{hideTimes: true, plainText: true}, m.viewer.active.shown.prefs)
	assert.Empty(t, *renders, "rows of the mode the reader left are not made")
	assert.False(t, m.viewer.layoutStale())
}

// A search cleared after the mode changed returns to its normal rows at once,
// in the mode they have. The other mode is laid out like any mode change:
// where the reader is when it arrives, and not on the cleared occurrence.
func TestAppClearAfterModeFollowsReader(t *testing.T) {
	for _, plain := range []bool{true, false} {
		m := visibilityApp(t, markdownSession(t), 80, 12)
		if !plain {
			m = appFindKey(t, m, "m")
		}
		before := m.viewer.active
		for _, key := range []string{"/", "Summary", "enter", "m"} {
			m = appFindKey(t, m, key)
		}
		require.True(t, m.viewer.find.view.plain)
		require.Equal(t, plain, m.prefs.plainText)

		next, layout := m.Update(keyMsg("esc"))
		m = next.(Model)
		require.NotNil(t, layout)
		assert.False(t, m.viewer.find.view.plain, "plain=%v: the normal rows are back on the key", plain)
		assert.True(t, sameRows(before.rows, m.viewer.active.rows), "plain=%v: in the mode they have", plain)
		assert.True(t, m.viewer.reflowing())
		assert.Contains(t, ansi.Strip(m.View()), "laying out…")
		hit := m.viewer.active.placeAt(m.viewer.vp.YOffset)
		assert.Equal(t, 1, hit.pos.message, "plain=%v: on the cleared occurrence", plain)

		// Left alone, the reader stays on that message when the mode arrives.
		still := settleAppFind(t, m, nil)
		result := findResult(t, layout)
		next, _ = still.Update(result)
		still = next.(Model)
		assert.Equal(t, plain, still.viewer.active.shown.prefs.plainText)
		assert.Equal(t, 1, still.viewer.active.placeAt(still.viewer.vp.YOffset).pos.message)

		// A reader who moved on meanwhile is not brought back.
		next, cmd := m.Update(keyMsg("G"))
		m = next.(Model)
		assert.Nil(t, cmd)
		next, cmd = m.Update(result)
		m = next.(Model)
		assert.Nil(t, cmd)
		assert.Equal(t, plain, m.viewer.active.shown.prefs.plainText, "plain=%v", plain)
		assert.Equal(t, m.viewer.vp.maxOffset(), m.viewer.vp.YOffset, "plain=%v: still on the last page", plain)
		assert.Positive(t, m.viewer.vp.YOffset)
		assert.False(t, m.viewer.layoutStale())
	}
}

// A result for a mode the reader has left again does not apply, whatever else
// changed meanwhile. A choice made while the worker runs filters the rows on
// screen in the mode they have, and the worker then delivers both.
func TestViewerRenderingModeStaleWork(t *testing.T) {
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 12).loadSession(markdownSession(t), nil))
	rendered := v.active.rows
	renders := countRenders(t)

	// Back before the plain rows arrive: the rows on screen are the wanted
	// ones again and the request is dropped.
	v, first := held(t, v.setPrefs(plainMode))
	v = v.setPrefs(readerPrefs{})
	v, cmd := v.nextFindCommand()
	assert.Nil(t, cmd)
	assert.Nil(t, v.find.latest)
	assert.Empty(t, v.layoutNote())
	v, cmd, _ = v.Update(findResult(t, first))
	assert.Nil(t, cmd, "its result retires the worker and nothing follows")
	assert.Equal(t, rendered, v.active.rows)
	assert.Empty(t, *renders)

	// A resize over a pending mode change: one request for both.
	v, first = held(t, v.setPrefs(plainMode))
	v = v.setSize(60, 12)
	v, cmd = v.nextFindCommand()
	assert.Nil(t, cmd, "one job at a time")
	require.NotNil(t, v.find.pending)
	assert.Equal(t, 59, v.find.pending.width)
	assert.True(t, v.find.pending.prefs.plainText)
	v, second, _ := v.Update(findResult(t, first))
	require.NotNil(t, second)
	assert.Equal(t, rendered, v.active.rows, "plain rows of the earlier width do not apply")
	v = settleViewerFind(t, v, second)
	assert.Equal(t, 59, v.wrapWidth)
	assert.Equal(t, plainMode, v.active.shown.prefs)
	assert.Contains(t, ansi.Strip(v.active.content()), "- first")
	assert.Empty(t, *renders)

	// A filter chosen while the rendered rows are prepared applies on its key
	// to the plain rows on screen. The worker's rows for the earlier filter
	// are dropped, and the next ones are rendered and filtered.
	v, first = held(t, v.setPrefs(readerPrefs{}))
	v = v.setPrefs(fullTools)
	assert.Equal(t, readerPrefs{tools: toolsFull, plainText: true}, v.active.shown.prefs, "in the mode the rows have")
	assert.Contains(t, ansi.Strip(v.active.content()), "→ Bash go test ./...")
	assert.Contains(t, ansi.Strip(v.active.content()), "- first")
	assert.Empty(t, *renders, "nothing is rendered on Update")
	v, second, _ = v.Update(findResult(t, first))
	require.NotNil(t, second)
	assert.Equal(t, readerPrefs{tools: toolsFull, plainText: true}, v.active.shown.prefs)
	v = settleViewerFind(t, v, second)
	assert.Equal(t, fullTools, v.active.shown.prefs)
	assert.Contains(t, ansi.Strip(v.active.content()), "→ Bash go test ./...")
	assert.NotContains(t, ansi.Strip(v.active.content()), "- first")
	assert.Contains(t, ansi.Strip(v.active.content()), "• first")
	assert.False(t, v.layoutStale())
}

// A suspended parent keeps its rows. On return they are reused as they are
// when nothing changed, laid out in the other mode when the reader switched
// it in the child, and laid out from nothing at another width.
func TestAppRenderingModeAcrossChildReturn(t *testing.T) {
	parent := codexParentSession(t, codexParentID, codexChildID, 6)
	child := codexChildSession(t, codexChildID, codexParentID)
	m, _ := codexFamilyApp(t, parent, child)
	m = press(t, m, "enter", "G", "]")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	rendered := m.viewer.active
	documents := 0
	for _, e := range rendered.elements {
		if !e.hidden && e.form == formRendered {
			documents++
		}
	}
	require.Equal(t, 8, documents, "the prompt and seven answers")
	renders := countRenders(t)

	m = press(t, m, "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	inChild := len(*renders)
	require.Positive(t, inChild)
	next, cmd := m.Update(keyMsg("esc"))
	m = next.(Model)
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	assert.Nil(t, cmd, "current rows need no work")
	assert.True(t, sameRows(rendered.rows, m.viewer.active.rows), "the parent's own rows, untouched")
	assert.Len(t, *renders, inChild)

	// The mode switched in the child reaches the parent on return.
	m = press(t, m, "enter", "m")
	require.Equal(t, plainMode, m.viewer.active.shown.prefs)
	*renders = nil
	next, cmd = m.Update(keyMsg("esc"))
	m = next.(Model)
	require.NotNil(t, cmd)
	assert.True(t, sameRows(rendered.rows, m.viewer.active.rows), "the first frame after the return")
	assert.Contains(t, ansi.Strip(m.View()), "laying out…")
	m = settleAppFind(t, m, cmd)
	assert.Equal(t, plainMode, m.viewer.active.shown.prefs)
	assert.Empty(t, *renders)
	assert.Equal(t, rendered.markers, m.viewer.active.markers)

	// Back to Markdown in the child, at another width: none of the parent's
	// rows serve, and each of its documents is rendered once.
	m = press(t, m, "enter", "m")
	next, resized := m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	m = settleAppFind(t, next.(Model), resized)
	*renders = nil
	next, cmd = m.Update(keyMsg("esc"))
	m = next.(Model)
	require.NotNil(t, cmd)
	assert.Equal(t, 99, m.viewer.wrapWidth, "at the width and in the mode the suspended rows have")
	assert.Equal(t, plainMode, m.viewer.active.shown.prefs)
	m = settleAppFind(t, m, cmd)
	assert.Equal(t, 69, m.viewer.wrapWidth)
	assert.Equal(t, readerPrefs{}, m.viewer.active.shown.prefs)
	assert.Len(t, *renders, documents)
	assert.Zero(t, m.viewer.active.drafts)
}

// darkRenderer replaces the renderer with one that styles as a dark terminal
// does, whatever the test runs on: wrapped at the width it is asked for, and
// not wrapped for a width of zero. It returns the wrapping renderer of a
// width, to compare its output with the rows a layout keeps.
func darkRenderer(t *testing.T) func(width int) *glamour.TermRenderer {
	t.Helper()
	renderers := map[int]*glamour.TermRenderer{}
	at := func(width int) *glamour.TermRenderer {
		if renderers[width] == nil {
			r, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(width))
			require.NoError(t, err)
			renderers[width] = r
		}
		return renderers[width]
	}
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	renderMarkdown = func(_ context.Context, body string, width int, _ markdownLook) (string, error) {
		return at(width).Render(body)
	}
	return at
}

// Rendered rows lose the padding the renderer fills them with, which is most
// of their weight in a styled terminal, and nothing else: the text, the
// styles and a heading's painted margin stay. A code block and a table are no
// part of that: the renderer is given neither, their rows are not padded, and
// the spaces a code line ends in are its own.
func TestMarkdownRowsDropRendererPadding(t *testing.T) {
	const width = 60
	styled := darkRenderer(t)(width)

	body := "# Plan\n\nChecking `main.go` and the **handlers**, then:\n\n- run the tests\n- read [the log](https://example.com/log)\n\n" +
		// Styled spans that wrap, and lines that fill the width or nearly do.
		"A **bold span long enough to wrap across the boundary of this narrow line for sure**, a [link whose text wraps across lines as well](https://example.com/a/long/path) and `inline code that wraps too at this width, certainly`.\n"
	for n := 50; n <= 58; n++ {
		body += "\n**" + strings.Repeat("a", n) + "**\n"
	}
	out, err := styled.Render(body)
	require.NoError(t, err)
	padded := strings.Split(strings.Trim(out, "\n"), "\n")
	// The renderer closes its styles on every row, so a row is judged on its
	// own: none inherits a style that trimming could leave open.
	for i, row := range padded {
		require.False(t, endsStyledRow(row), "rendered row %d carries a style into the next: %q", i, row)
	}
	rows := renderBody(vault.RoleAssistant, body, DefaultStyles(), width)
	require.Len(t, rows, len(padded))
	require.True(t, safeMarkdownOutput(strings.Join(rows, "\n")))
	weight := func(rows []string) (n int) {
		for _, row := range rows {
			n += len(row)
		}
		return n
	}
	t.Logf("rendered rows: %d bytes padded, %d bytes kept", weight(padded), weight(rows))
	assert.Less(t, 2*weight(rows), weight(padded), "less than half of the padded rows")
	heading := false
	for i, row := range rows {
		assert.Equal(t, strings.TrimRight(ansi.Strip(padded[i]), " "), strings.TrimRight(ansi.Strip(row), " "), "row %d keeps its text", i)
		assert.True(t, strings.HasPrefix(padded[i], strings.TrimSuffix(row, sgrReset)), "row %d is the start of the padded row", i)
		assert.False(t, endsStyledRow(row), "row %d ends its styles: %q", i, row)
		assert.LessOrEqual(t, displayWidth(row), width)
		if strings.Contains(row, "Plan") {
			heading = true
			assert.True(t, strings.HasSuffix(ansi.Strip(row), " Plan "), "the painted margin of the heading stays: %q", row)
		} else {
			assert.Equal(t, strings.TrimRight(ansi.Strip(row), " "), ansi.Strip(row), "row %d ends where its text ends", i)
		}
	}
	assert.True(t, heading)

	// A message with a code line that ends in spaces and prose the renderer
	// pads: the prose is trimmed all the same, and the code line keeps its
	// spaces, because the renderer pads no row of a code block.
	spaced := "Before, in a paragraph that the renderer pads to its width.\n\n```\nkeep  \n\tnext\n```\n\nAfter."
	out, err = styled.Render(spaced)
	require.NoError(t, err)
	rows = renderBody(vault.RoleAssistant, spaced, DefaultStyles(), width)
	require.True(t, safeMarkdownOutput(strings.Join(rows, "\n")))
	var text []string
	for _, row := range rows {
		assert.False(t, endsStyledRow(row), "%q", row)
		text = append(text, ansi.Strip(row))
	}
	assert.Equal(t, []string{"  Before, in a paragraph that the renderer pads to its", "  width.", "", "    keep  ", "        next", "", "  After."}, text,
		"a tab is four cells, as the viewer draws it")
	t.Logf("with a code line that ends in spaces: %d bytes rendered whole, %d bytes kept", len(out), weight(rows))
	assert.Less(t, 2*weight(rows), len(out), "the code line no longer keeps the padding of its message")

	// Without styling the padding is plain spaces, and goes all the same.
	renderMarkdown = glamourRender
	for _, row := range renderBody(vault.RoleAssistant, body, DefaultStyles(), width) {
		assert.Equal(t, strings.TrimRight(row, " "), row)
	}
}
