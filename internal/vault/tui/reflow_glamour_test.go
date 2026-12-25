//go:build glamour

package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// markdownSession is a prompt and two answers written as Markdown, the first
// with a call the reader does not see at opening.
func markdownSession(t *testing.T) vault.Session {
	t.Helper()
	return vault.Session{UUID: "3a4cd0e0-0000-0000-0000-000000000000", Title: "Markdown", RawJSONL: jsonlLines(t,
		userLine("please **summarize** the change"),
		assistantLine("a1", []map[string]any{textBlock("# Summary\n\nThe `handler` now *shares* one check.\n\n- first\n- second"), bashUse("b1", "go test ./...")}),
		toolResultFor("b1", "ok"),
		assistantLine("a2", []map[string]any{textBlock("## Details\n\n" + strings.Repeat("A long paragraph of **plain** prose. ", 30))}),
	)}
}

// An opening shows the filtered conversation at once as escaped source. The
// worker renders the Markdown, and the reader moves freely in the meantime.
func TestViewerOpensPlainThenRendersMarkdown(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 80, 12).loadSession(markdownSession(t), nil)
	require.True(t, v.ready)
	require.Equal(t, 3, v.active.drafts, "the prompt and both answers")
	first := ansi.Strip(v.active.content())
	for _, source := range []string{"please **summarize** the change", "# Summary", "The `handler` now *shares* one check.", "- first", "## Details"} {
		assert.Contains(t, first, source, "escaped source on the first frame")
	}
	assert.NotContains(t, first, "go test", "the first frame is filtered")
	assert.NotContains(t, first, "Tool result")
	assert.Contains(t, ansi.Strip(v.header()), "laying out…")
	assert.Contains(t, ansi.Strip(v.View()), "t tools off")

	v, rendering := held(t, v)
	details := v.active.msgRowStart[3]
	v.vp.SetYOffset(details + 3)
	v, cmd, _ := v.Update(keyMsg("j"))
	assert.Nil(t, cmd)
	assert.Equal(t, details+4, v.vp.YOffset, "the reader scrolls while the worker runs")
	text, ok := v.copyText()
	require.True(t, ok)
	assert.Contains(t, text, "## Details", "a copy is the original message")

	v, cmd, _ = v.Update(findResult(t, rendering))
	assert.Nil(t, cmd)
	assert.Zero(t, v.active.drafts)
	assert.Zero(t, v.active.failures)
	// List items are rendered whatever the terminal takes. Inline code keeps
	// its backticks only where it takes no styling, which the environment of
	// a test run decides: the text is compared without them.
	rendered := withoutBackticks(ansi.Strip(v.active.content()))
	for _, syntax := range []string{"- first", "- second"} {
		assert.NotContains(t, rendered, syntax, "Markdown is rendered")
	}
	for _, text := range []string{"summarize", "Summary", "The handler now", "Details", "• first", "• second"} {
		assert.Contains(t, rendered, text)
	}
	assert.NotContains(t, rendered, "go test")
	assert.Equal(t, v.active.msgRowStart[3]+4, v.vp.YOffset, "the same message and row")
	assert.NotContains(t, ansi.Strip(v.header()), "laying out…")
}

// No layout is enriched before the terminal reports its width.
func TestViewerEnrichesOnlyAtMeasuredWidth(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 0, 0).loadSession(markdownSession(t), nil)
	require.Equal(t, 3, v.active.drafts)
	v, cmd := v.nextFindCommand()
	assert.Nil(t, cmd)
	assert.Empty(t, v.layoutNote(), "nothing is pending until then")

	v = v.setSize(60, 12)
	assert.Equal(t, 59, v.wrapWidth)
	assert.Equal(t, 3, v.active.drafts, "the first measured width is a draft too")
	assert.Contains(t, ansi.Strip(v.active.content()), "- first")
	v = reflowed(t, v)
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, 59, v.wrapWidth)
	assert.Contains(t, ansi.Strip(v.active.content()), "• first")
}

// Text a choice of the reader's newly shows is plain on the key and rendered
// by the worker. What both filters show keeps its rendered rows throughout.
func TestViewerNewlyShownProseIsDraftFirst(t *testing.T) {
	v := progressViewer(t, hiddenProgress, 80, 40)
	require.Zero(t, v.active.drafts)
	answer := rowNamed(t, v.active, progressAnswers[1])
	rendered := v.active.rows[answer]

	v = v.setPrefs(readerPrefs{})
	assert.Equal(t, 2, v.active.drafts, "the two notes")
	assert.Equal(t, 2, rowsNamed(v.active, progressCommentary[0])+rowsNamed(v.active, progressCommentary[1]))
	assert.Equal(t, rendered, v.active.rows[rowNamed(t, v.active, progressAnswers[1])], "rendered rows are reused")
	v, enriching := held(t, v)
	result := findResult(t, enriching)

	// Hiding them again needs no worker: the job that runs is superseded and
	// no other starts.
	hidden := v.setPrefs(hiddenProgress)
	assert.Zero(t, hidden.active.drafts)
	hidden, cmd, _ := hidden.Update(result)
	assert.Nil(t, cmd)
	assert.Zero(t, rowsNamed(hidden.active, progressCommentary[0]))
	assert.Nil(t, hidden.find.latest)
	assert.Empty(t, hidden.layoutNote())

	v, cmd, _ = v.Update(result)
	assert.Nil(t, cmd)
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, 1, rowsNamed(v.active, progressCommentary[0]))
	assert.Equal(t, rendered, v.active.rows[rowNamed(t, v.active, progressAnswers[1])])
}

// A renderer failure shows the escaped source and says how many messages it
// touched, without their text. It is final: no layout is attempted again.
func TestViewerMarkdownFailureIsReported(t *testing.T) {
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	renderMarkdown = func(context.Context, string, int, markdownLook) (string, error) {
		return "", errors.New("renderer broke on the handler")
	}

	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 30).loadSession(markdownSession(t), nil))
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, 3, v.active.failures)
	content := ansi.Strip(v.active.content())
	assert.Contains(t, content, "# Summary", "the escaped source")
	assert.Contains(t, content, "please **summarize** the change")
	screen := ansi.Strip(v.View())
	assert.Contains(t, screen, "Markdown failed · 3 as plain text")
	assert.NotContains(t, screen, "renderer broke")
	var cmd tea.Cmd
	v, cmd = v.nextFindCommand()
	assert.Nil(t, cmd, "a failure is not repeated")

	// A filter change keeps the failed rows and does not render them again.
	v = reflowed(t, v.setPrefs(fullTools))
	assert.Equal(t, 3, v.active.failures)
	assert.Contains(t, ansi.Strip(v.active.content()), "→ Bash go test ./...")
}

// A result opened through the root lands on its line in the first layout and
// stays there when the Markdown arrives, also behind a detail it opened.
func TestAppJumpHeldThroughRendering(t *testing.T) {
	sess := vault.Session{UUID: "3a4cd0e0-0000-0000-0000-000000000001", Title: "Jump", RawJSONL: jsonlLines(t,
		userLine("run **everything**"),
		assistantLine("a1", []map[string]any{textBlock(strings.Repeat("One `line` of prose.\n", 12)), bashUse("b1", "make test")}),
		toolResultFor("b1", bigBody()+"\nneedle in the output"),
		assistantLine("a2", []map[string]any{textBlock("## Done\n\nAll **green**.")}),
	)}
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	m = next.(Model)
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, sess.RawJSONL, nil)
	result := 2
	require.True(t, messages[result].Collapsed)

	m, err = m.openSession(sess.UUID, modeSearch, &searchJump{line: messages[result].SourceLine})
	require.NoError(t, err)
	require.Equal(t, viewerTargetTool, m.viewer.target.kind, "the collapsed result opens as its detail")
	assert.Contains(t, ansi.Strip(m.View()), "log line 0")
	require.Len(t, m.viewer.parents, 1)
	assert.Positive(t, m.viewer.parents[0].active.drafts, "the transcript behind it is still a draft")

	// The detail holds no Markdown. The transcript is rendered on return.
	next, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	m = next.(Model)
	assert.Nil(t, cmd)
	next, cmd = m.Update(keyMsg("esc"))
	m = next.(Model)
	require.Equal(t, viewerTargetMain, m.viewer.target.kind)
	require.NotNil(t, cmd)
	marker := func(m Model) int { return m.viewer.active.rowForMarker(m.viewer.focusedMarker) }
	require.Equal(t, result, m.viewer.active.markers[m.viewer.focusedMarker])
	draftRow := marker(m)
	assert.True(t, m.viewer.focusedMarkerVisible())
	m = settleAppFind(t, m, cmd)
	assert.Zero(t, m.viewer.active.drafts)
	assert.Less(t, marker(m), draftRow, "the rendered prose above it has fewer rows")
	assert.Equal(t, result, m.viewer.active.markers[m.viewer.focusedMarker])
	assert.True(t, m.viewer.focusedMarkerVisible(), "the reader is still on the result's marker")
	assert.Contains(t, withoutBackticks(ansi.Strip(m.viewer.active.content())), "prose. One line", "the lines of the source are one paragraph")
}

// withoutBackticks drops the marks inline code keeps where the terminal takes
// no styling, so that an assertion on rendered text holds in either look.
func withoutBackticks(text string) string {
	return strings.ReplaceAll(text, "`", "")
}

// No renderer runs on Update: an opening, a first width, a choice that shows
// new prose, a detail, a jump and a return all lay their text out as a draft.
// Only the commands the scheduler returns render Markdown.
func TestViewerUpdateNeverRendersMarkdown(t *testing.T) {
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	working, onUpdate, inWorker := false, 0, 0
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		if working {
			inWorker++
		} else {
			onUpdate++
		}
		return renderer(ctx, body, width, look)
	}
	work := func(v viewerModel) viewerModel {
		t.Helper()
		working = true
		defer func() { working = false }()
		return reflowed(t, v)
	}

	sess, files := toolsSession(t)
	v := newViewerModel(DefaultStyles(), 0, 0).loadSession(sess, files)
	v = v.setSize(80, 12)
	v = v.setPrefs(fullTools).setPrefs(groupedTools).setPrefs(readerPrefs{})
	v = v.jumpTo("", v.active.messages[3].SourceLine)
	v = v.setSize(60, 12)
	side := v.openSubagent("xyz", 0)
	require.Equal(t, viewerTargetSidecar, side.target.kind)
	require.Positive(t, side.active.drafts)
	back := side.returnToParent()
	require.Equal(t, viewerTargetMain, back.target.kind)
	require.Zero(t, onUpdate, "nothing rendered Markdown on Update")
	require.Zero(t, inWorker)

	side = work(side)
	assert.Zero(t, side.active.drafts)
	back = work(back)
	assert.Zero(t, back.active.drafts)
	assert.Positive(t, inWorker, "the worker rendered it")
	rendered := inWorker

	// Leaving a search, a choice and a reveal on finished rows are no exception.
	back = searchViewer(t, back, "All done")
	back, clearing, _ := back.Update(keyMsg("esc"))
	back = back.setPrefs(fullTools).setPrefs(readerPrefs{})
	back = back.restoreTarget(back.targetSnapshot().frame)
	assert.Zero(t, onUpdate)
	working = true
	back = settleViewerFind(t, back, clearing)
	working = false
	assert.Zero(t, back.active.drafts)
	assert.Zero(t, onUpdate)
	assert.GreaterOrEqual(t, inWorker, rendered)
}

// A reflow that is cancelled while it renders stops at the next message.
func TestViewerReflowCancelsBetweenMessages(t *testing.T) {
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	v := newViewerModel(DefaultStyles(), 80, 12).loadSession(markdownSession(t), nil)
	require.Equal(t, 3, v.active.drafts)
	v, rendering := held(t, v)
	calls := 0
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		calls++
		out, err := renderer(ctx, body, width, look)
		v = v.invalidateFind() // as a key would, while this call is in progress
		return out, err
	}
	result := findResult(t, rendering)
	assert.Equal(t, 1, calls, "the call in progress finishes and no other starts")
	require.ErrorIs(t, result.err, context.Canceled)
	v, cmd, _ := v.Update(result)
	assert.Equal(t, 3, v.active.drafts, "the escaped source stays")
	require.NotNil(t, cmd, "the layout is queued again")
	renderMarkdown = renderer
	v = settleViewerFind(t, v, cmd)
	assert.Zero(t, v.active.drafts)
}

// A job that was cancelled while it waited for the shared renderer starts no
// call and builds no renderer for its width.
func TestGlamourRenderStartsNoCallWhenCancelled(t *testing.T) {
	resetGlamourCache()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err := glamourRender(ctx, "# heading", 40, markdownLook{})
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, out)
	assert.Nil(t, currentGlamourRenderer(), "no renderer was built for the cancelled width")

	rows, _, failed := renderMarkdownBody(ctx, vault.RoleAssistant, "# heading", DefaultStyles(), 40)
	assert.False(t, failed, "a call that was not made is no renderer failure")
	assert.Nil(t, rows, "a cancelled layout is discarded whole and gets no rows")

	// A job cancelled while its call was in progress does nothing with the
	// output: it is not checked, not trimmed and counts no failure, whatever
	// the renderer returned.
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	for _, output := range []string{"a rendered row      ", "unsafe \x1b]52;c;ZXZpbA==\x07 output"} {
		ctx, cancel := context.WithCancel(t.Context())
		renderMarkdown = func(context.Context, string, int, markdownLook) (string, error) {
			cancel()
			return output, nil
		}
		rows, _, failed = renderMarkdownBody(ctx, vault.RoleAssistant, "# heading", DefaultStyles(), 40)
		assert.False(t, failed)
		assert.Nil(t, rows)
	}
}

// A layout cancelled inside its last message is discarded like any other: it
// does not apply with that message as escaped source, and it counts no
// failure.
func TestViewerReflowCancelledInLastMessage(t *testing.T) {
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	v := newViewerModel(DefaultStyles(), 80, 12).loadSession(markdownSession(t), nil)
	require.Equal(t, 3, v.active.drafts)
	v, rendering := held(t, v)
	calls := 0
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		if calls++; calls == 3 {
			v = v.invalidateFind() // the key arrives while the job waits its turn
		}
		return renderer(ctx, body, width, look)
	}
	result := findResult(t, rendering)
	require.Equal(t, 3, calls)
	require.ErrorIs(t, result.err, context.Canceled)
	v, cmd, _ := v.Update(result)
	assert.Equal(t, 3, v.active.drafts)
	assert.Zero(t, v.active.failures)
	require.NotNil(t, cmd)
	renderMarkdown = renderer
	v = settleViewerFind(t, v, cmd)
	assert.Zero(t, v.active.drafts)
	assert.Zero(t, v.active.failures)
}

// Renderer output that is not safe to show is discarded like a renderer
// error: the escaped source is shown, the failure is counted and nothing of
// the output reaches the screen.
func TestViewerUnsafeMarkdownOutputIsDiscarded(t *testing.T) {
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	renderMarkdown = func(context.Context, string, int, markdownLook) (string, error) {
		return "styled \x1b]52;c;ZXZpbA==\x07 and \x1b[2J text", nil
	}
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 30).loadSession(markdownSession(t), nil))
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, 3, v.active.failures)
	requireInert(t, "frame after unsafe renderer output", v.View())
	requireInert(t, "rows after unsafe renderer output", v.active.content())
	screen := ansi.Strip(v.View())
	assert.NotContains(t, screen, "styled")
	assert.Contains(t, screen, "# Summary", "the escaped source")
	assert.Contains(t, screen, "Markdown failed · 3 as plain text")
}
