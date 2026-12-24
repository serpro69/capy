package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reflowMessages are two prompts with an answer each. An answer is one long
// paragraph, so it has more rows at every narrower width, in both builds.
func reflowMessages() []vault.TranscriptMessage {
	return []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "first prompt"},
		{Role: vault.RoleAssistant, Body: strings.Repeat("alpha beta gamma delta ", 60)},
		{Role: vault.RoleUser, Body: "second prompt"},
		{Role: vault.RoleAssistant, Body: strings.Repeat("omega ", 300)},
	}
}

// held asks the scheduler for its next command and does not run it: the
// worker is busy until the test delivers the result.
func held(t *testing.T, v viewerModel) (viewerModel, tea.Cmd) {
	t.Helper()
	v, cmd := v.nextFindCommand()
	require.NotNil(t, cmd, "the scheduler has work to start")
	return v, cmd
}

// findResult runs a held command and returns its result, undelivered.
func findResult(t *testing.T, cmd tea.Cmd) findResultMsg {
	t.Helper()
	for _, msg := range runCmds(cmd) {
		if result, ok := msg.(findResultMsg); ok {
			return result
		}
	}
	t.Fatal("the command produced no find result")
	return findResultMsg{}
}

// A width change keeps the rows on screen, clipped, while the worker prepares
// the new ones. One job runs, the latest request waits, and each result is
// checked again when it arrives: only the one for the current width applies,
// on the element and row the reader has reached by then.
func TestViewerReflowHeldThroughResizes(t *testing.T) {
	v := findTestViewer(t, reflowMessages(), 80, 10)
	wide := v.active
	v.vp.SetYOffset(wide.msgRowStart[1] + 4)

	v = v.setSize(50, 10)
	v, first := held(t, v)
	assert.Equal(t, wide.rows, v.active.rows, "the rows stay until their replacement applies")
	assert.Equal(t, 79, v.wrapWidth)
	assert.Equal(t, wide.msgRowStart[1]+4, v.vp.YOffset)
	assert.LessOrEqual(t, displayWidth(v.View()), 50, "clipped to the window")
	assert.Contains(t, ansi.Strip(v.header()), "laying out…")
	assert.Contains(t, ansi.Strip(v.View()), "alpha beta")

	// Navigation stays live and starts no second job.
	v, cmd, _ := v.Update(keyMsg("j"))
	assert.Nil(t, cmd)
	assert.Equal(t, wide.msgRowStart[1]+5, v.vp.YOffset)
	text, ok := v.copyText()
	require.True(t, ok)
	assert.Equal(t, wide.messages[1].Body, text, "rows of an earlier width are still the reader's rows")
	require.True(t, v.showsTranscript())

	// A second resize replaces the request that waits. The running job is not
	// interrupted mid-call: its result retires it.
	running := v.find.running
	v = v.setSize(40, 10)
	v, cmd = v.nextFindCommand()
	assert.Nil(t, cmd, "one job at a time")
	assert.Equal(t, running, v.find.running)
	require.NotNil(t, v.find.pending)
	assert.Equal(t, 39, v.find.pending.width)
	assert.True(t, v.find.pending.follow)

	v, second, _ := v.Update(findResult(t, first))
	require.NotNil(t, second, "the stale result retires the worker and the latest request starts")
	assert.Equal(t, wide.rows, v.active.rows, "a result for an earlier width does not apply")
	assert.Contains(t, ansi.Strip(v.header()), "laying out…")

	// The reader moves on while the second job runs. Its result lands there,
	// not where the reader was when it was queued.
	v.vp.SetYOffset(wide.msgRowStart[3] + 6)
	v, cmd, _ = v.Update(findResult(t, second))
	assert.Nil(t, cmd)
	assert.Equal(t, 39, v.wrapWidth)
	assert.Equal(t, 39, v.active.width)
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, v.active.msgRowStart[3]+6, v.vp.YOffset, "the same message and the reader's row within it")
	assert.Contains(t, ansi.Strip(v.View()), "omega")
	assert.NotContains(t, ansi.Strip(v.header()), "laying out…")
	assert.Equal(t, findWorkID{}, v.find.running)
	assert.Nil(t, v.find.pending)
	assert.Nil(t, v.find.latest)
	v, cmd = v.nextFindCommand()
	assert.Nil(t, cmd, "a current layout needs no work")

	// A change of height alone rebuilds nothing.
	rows := v.active.rows
	v = v.setSize(40, 6)
	v, cmd = v.nextFindCommand()
	assert.Nil(t, cmd)
	assert.Equal(t, rows, v.active.rows)

	// A result that arrives before the scheduler has seen a newer width is
	// checked against the window it would be painted in.
	v = v.setSize(60, 6)
	v, third := held(t, v)
	v = v.setSize(30, 6)
	v, fourth, _ := v.Update(findResult(t, third))
	assert.Equal(t, rows, v.active.rows, "rows for a width the window no longer has")
	require.NotNil(t, fourth)
	v = settleViewerFind(t, v, fourth)
	assert.Equal(t, 29, v.wrapWidth)
}

// A choice made while a reflow runs applies on its key, to the rows the frame
// has. The reflow is queued again for the new filter and lands where the
// reader is, and a reveal the reader scrolls away from is retired as always.
func TestViewerReflowHeldThroughChoices(t *testing.T) {
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 8).loadSession(systemSession(t, 3), nil))
	v = findKey(t, searchViewer(t, v, "system note 1"), "esc")
	require.False(t, v.find.view.plain)
	require.Equal(t, reveal{message: 4, active: true}, v.reveal, "the cleared search leaves its message readable")
	require.Equal(t, 1, rowsNamed(v.active, "system note"))

	v = v.setSize(60, 8)
	v, first := held(t, v)
	shown := v.setPrefs(readerPrefs{system: true})
	assert.Equal(t, 3, rowsNamed(shown.active, "system note"), "shown on the key")
	assert.Equal(t, 79, shown.wrapWidth, "at the width the rows have")
	assert.Equal(t, reveal{}, shown.reveal)
	require.Equal(t, 4, shown.active.placeAt(shown.vp.YOffset).pos.message, "the reader stays on the note")
	shown, second, _ := shown.Update(findResult(t, first))
	require.NotNil(t, second, "the reflow is queued again for the new filter")
	assert.Equal(t, 79, shown.wrapWidth, "rows of the earlier filter do not apply")
	// It still follows the reader, who moves on before it delivers.
	shown, cmd, _ := shown.Update(keyMsg("g"))
	assert.Nil(t, cmd)
	shown = settleViewerFind(t, shown, second)
	assert.Equal(t, 59, shown.wrapWidth)
	assert.Equal(t, 3, rowsNamed(shown.active, "system note"))
	assert.Zero(t, shown.vp.YOffset, "where the reader is, not where the choice was made")

	// Scrolling away from the revealed note retires it under a held worker
	// too, and the rows that arrive later are laid out without it.
	away, cmd, _ := v.Update(keyMsg("g"))
	assert.Nil(t, cmd)
	assert.Equal(t, reveal{}, away.reveal)
	assert.Zero(t, rowsNamed(away.active, "system note"), "hidden again on the key")
	away, second, _ = away.Update(findResult(t, first))
	require.NotNil(t, second)
	away = settleViewerFind(t, away, second)
	assert.Equal(t, 59, away.wrapWidth)
	assert.Zero(t, rowsNamed(away.active, "system note"))
	assert.Zero(t, away.vp.YOffset)
}

// A cancelled layout stops between two elements and returns no usable rows.
// An opened edit is one element however long its diff is, so the scan of its
// lines stops too.
func TestLayoutTranscriptStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rt, err := layoutTranscript(ctx, nil, vault.PlatformClaudeCode, reflowMessages(), DefaultStyles(), 80, visibility{}, false)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, rt.rows)

	diff := strings.Repeat("+added line\n-removed line\n", 4*diffCheckLines)
	rows, err := renderDiffBody(ctx, diff, DefaultStyles(), 80)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, rows)
	rows, err = renderDiffBody(t.Context(), diff, DefaultStyles(), 80)
	require.NoError(t, err)
	assert.Len(t, rows, 8*diffCheckLines+1)

	// A layout whose context ends inside its last element is no layout.
	looks := 0
	_, err = layoutTranscript(countedContext{Context: t.Context(), looks: &looks, limit: len(reflowMessages())}, nil,
		vault.PlatformClaudeCode, reflowMessages(), DefaultStyles(), 80, visibility{}, true)
	require.ErrorIs(t, err, context.Canceled)

	// The check is inside the scan: a context that ends after the first lines
	// were styled stops the rest.
	looks = 0
	rows, err = renderDiffBody(countedContext{Context: t.Context(), looks: &looks, limit: 2}, diff, DefaultStyles(), 80)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, rows)
	assert.Equal(t, 3, looks, "it stopped on the third look, a third of the way through at most")
}

// countedContext ends after a number of looks at it.
type countedContext struct {
	context.Context
	looks *int
	limit int
}

func (c countedContext) Err() error {
	if *c.looks++; *c.looks > c.limit {
		return context.Canceled
	}
	return nil
}

// A reader on the last page stays on the last page when a reflow applies, so
// G pressed while the worker runs is not undone by rows that wrap to more
// lines. A reader who then moves up is followed like any other.
func TestViewerReflowKeepsBottom(t *testing.T) {
	v := findTestViewer(t, reflowMessages(), 80, 10)
	v = v.setSize(40, 10)
	v, reflow := held(t, v)
	v, cmd, _ := v.Update(keyMsg("G"))
	assert.Nil(t, cmd)
	require.Equal(t, v.vp.maxOffset(), v.vp.YOffset)
	result := findResult(t, reflow)

	bottom, _, _ := v.Update(result)
	require.Equal(t, 39, bottom.wrapWidth)
	assert.Equal(t, bottom.vp.maxOffset(), bottom.vp.YOffset, "still on the last page")
	assert.Contains(t, ansi.Strip(bottom.View()), "omega")
	assert.Greater(t, len(bottom.active.rows), len(v.active.rows), "which starts further down now")

	up, _, _ := v.Update(keyMsg("k"))
	place := up.active.placeAt(up.vp.YOffset)
	up, _, _ = up.Update(result)
	require.Equal(t, 39, up.wrapWidth)
	assert.Equal(t, place, up.active.placeAt(up.vp.YOffset), "the reader's element and row")
	assert.Less(t, up.vp.YOffset, up.vp.maxOffset())

	// A transcript that fits its window has no last page to stay on: it stays
	// at the top when its rows outgrow the window.
	short := findTestViewer(t, []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "first prompt"},
		{Role: vault.RoleAssistant, Body: strings.Repeat("alpha beta ", 40)},
	}, 80, 20)
	require.Zero(t, short.vp.maxOffset())
	short = reflowed(t, short.setSize(20, 20))
	require.Positive(t, short.vp.maxOffset())
	assert.Zero(t, short.vp.YOffset)
}

// A focused marker the reader could see stays in the window when the rows
// above it wrap to more lines.
func TestViewerReflowKeepsFocusVisible(t *testing.T) {
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "prompt"},
		{Role: vault.RoleAssistant, Body: strings.Repeat("alpha beta gamma delta ", 30)},
		{Role: vault.RoleTool, Collapsed: true, Edit: true, ToolSummary: "Edit /p/a.go (+1 −1)", Body: "+after"},
		{Role: vault.RoleAssistant, Body: strings.Repeat("omega ", 300)},
	}
	v := findTestViewer(t, messages, 80, 12)
	v = findKey(t, v, "]")
	require.Equal(t, 2, v.active.markers[v.focusedMarker])
	marker := v.active.rowForMarker(v.focusedMarker)
	v.vp.SetYOffset(marker - v.vp.Height + 1)
	require.True(t, v.focusedMarkerVisible(), "on the last row of the window")
	top := v.active.placeAt(v.vp.YOffset)

	v = reflowed(t, v.setSize(30, 12))
	require.Equal(t, 29, v.wrapWidth)
	assert.Equal(t, 2, v.active.markers[v.focusedMarker])
	assert.True(t, v.focusedMarkerVisible(), "the answer above it has more rows now")
	assert.NotEqual(t, top, v.active.placeAt(v.vp.YOffset), "the window moved no further than the marker needs")
	assert.Equal(t, v.active.rowForMarker(v.focusedMarker), v.vp.YOffset+v.vp.Height-1)
}

// While the worker prepares the rows of a new filter, what the reader has
// just hidden takes no focus and no scroll step: ] and [ move among the
// markers still painted, and every j or k moves the window.
func TestViewerFindConcealedNavigation(t *testing.T) {
	sess, files := toolsSession(t)
	v := fullToolsViewer(80, 40)
	v = v.loadSession(sess, files)
	v.find.ctx = t.Context()
	v = searchViewer(t, reflowed(t, v), "All done")
	require.Equal(t, []int{4, 6, 8}, v.active.markers, "the collapsed result, the edit and the launch")
	v = findKey(t, v, "]")
	require.Equal(t, 4, v.active.markers[v.focusedMarker])

	v = v.setPrefs(readerPrefs{})
	v, prepared := held(t, v)
	require.True(t, v.rowsAwaitReader())
	assert.NotContains(t, ansi.Strip(v.View()), "▶", "the focused result is painted no longer")
	var cmd tea.Cmd
	for _, want := range []int{6, 8, 6} {
		v, cmd, _ = v.Update(keyMsg("]"))
		assert.Nil(t, cmd)
		require.Equal(t, want, v.active.markers[v.focusedMarker], "a marker the filter still shows")
		assert.Equal(t, 1, strings.Count(ansi.Strip(v.View()), "▶"), "and it is painted focused")
	}
	v, _, _ = v.Update(keyMsg("["))
	assert.Equal(t, 8, v.active.markers[v.focusedMarker], "backwards over the hidden result too")
	same, action := v.openFocusedMarker()
	assert.Equal(t, viewerNone, action)
	assert.Empty(t, same.parents, "nothing opens on rows that await the reader")

	v = settleViewerFind(t, v, prepared)
	require.False(t, v.rowsAwaitReader())
	assert.Equal(t, []int{6, 8}, v.active.markers)
	assert.Equal(t, 8, v.active.markers[v.focusedMarker], "the focus stays on its marker")

	// Scrolling steps over the rows of a hidden message in one key.
	s := newViewerModel(DefaultStyles(), 80, 8)
	s.prefs = readerPrefs{system: true}
	s = reflowed(t, s.loadSession(systemSession(t, 3), nil))
	s = searchViewer(t, s, "answer 2")
	note := rowNamed(t, s.active, "system note 0") - 1
	require.Contains(t, ansi.Strip(s.active.rows[note]), "▌ System")
	s.vp.SetYOffset(note - 1)
	s = s.setPrefs(readerPrefs{})
	s, prepared = held(t, s)
	top := func(v viewerModel) string { return strings.SplitN(ansi.Strip(v.View()), "\n", 3)[1] }
	before := top(s)
	s, _, _ = s.Update(keyMsg("j"))
	assert.Equal(t, note+3, s.vp.YOffset, "past the heading, the line and the separator of the note")
	assert.Contains(t, top(s), "▌ Claude")
	assert.NotEqual(t, before, top(s))
	s, _, _ = s.Update(keyMsg("k"))
	assert.Equal(t, note-1, s.vp.YOffset)
	assert.Equal(t, before, top(s))
	s = settleViewerFind(t, s, prepared)
	assert.Zero(t, rowsNamed(s.active, "system note"))
}

// T hides no row, so nothing is concealed for it. The headings of rows that
// still wait for the worker are painted without their times all the same, in
// a committed search and in a detail, also when another choice brings further
// headings into the window.
func TestViewerFindHidesTimesOnTheKey(t *testing.T) {
	clock := strings.TrimPrefix(fixtureClock, " · ")
	v := newViewerModel(DefaultStyles(), 80, 100)
	v.prefs = readerPrefs{system: true}
	v = reflowed(t, v.loadSession(systemSession(t, 2), nil))
	v = searchViewer(t, v, "answer 1")
	require.Contains(t, ansi.Strip(v.View()), "▌ Claude · "+clock)

	hidden := v.setPrefs(readerPrefs{system: true, hideTimes: true})
	hidden, prepared := held(t, hidden)
	require.True(t, hidden.rowsAwaitReader())
	during := ansi.Strip(hidden.View())
	assert.NotContains(t, during, clock, "no time is painted once the reader hid them")
	assert.Contains(t, during, "▌ Claude")
	assert.Contains(t, during, "▌ System")
	assert.Contains(t, during, "system note 0")

	result := findResult(t, prepared)
	both := hidden.setPrefs(readerPrefs{hideTimes: true})
	during = ansi.Strip(both.View())
	assert.NotContains(t, during, clock)
	assert.NotContains(t, during, "system note")
	assert.Contains(t, during, "answer 1")
	hidden, _, _ = hidden.Update(result)
	require.False(t, hidden.rowsAwaitReader())
	assert.NotContains(t, ansi.Strip(hidden.View()), clock)

	// Showing them again waits for the rows that have them.
	shown := hidden.setPrefs(readerPrefs{system: true})
	shown, prepared = held(t, shown)
	assert.NotContains(t, ansi.Strip(shown.View()), clock)
	shown = settleViewerFind(t, shown, prepared)
	assert.Contains(t, ansi.Strip(shown.View()), "▌ Claude · "+clock)

	// A marker row is no heading and stays what it is.
	sess, files := toolsSession(t)
	marked := fullToolsViewer(80, 60)
	marked = marked.loadSession(sess, files)
	marked.find.ctx = t.Context()
	marked = searchViewer(t, reflowed(t, marked), "All done")
	marked = marked.setPrefs(readerPrefs{tools: toolsFull, hideTimes: true})
	during = ansi.Strip(marked.View())
	assert.NotContains(t, during, clock)
	for _, row := range []string{"▸ tool result · enter to expand", "▸ subagent", "▌ Tool result", "▌ Claude"} {
		assert.Contains(t, during, row)
	}

	// A detail shows its message under every filter, and its heading follows T.
	detail := collapseSession(t, bigBody())
	detail = findKey(t, findKey(t, detail, "]"), "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	detail = findKey(t, searchViewer(t, detail, "line 3"), "g")
	require.Contains(t, ansi.Strip(detail.View()), "▌ Tool result · "+clock)
	detail = detail.setPrefs(readerPrefs{tools: toolsFull, hideTimes: true})
	detail, prepared = held(t, detail)
	assert.NotContains(t, ansi.Strip(detail.View()), clock)
	assert.Contains(t, ansi.Strip(detail.View()), "▌ Tool result")
	detail = settleViewerFind(t, detail, prepared)
	assert.NotContains(t, ansi.Strip(detail.View()), clock)
}

// The reader's row within an element survives a width change wherever that
// row is: on the separator below a closed group header as well.
func TestViewerReflowKeepsStructuralRow(t *testing.T) {
	sess, files := toolsSession(t)
	v := reflowed(t, groupedViewer(80, 4).loadSession(sess, files))
	header := v.active.rowForMarker(0)
	require.Contains(t, ansi.Strip(v.active.rows[header]), "▸ 2 tool calls")
	require.Empty(t, v.active.rows[header+1], "the header closes its entry")
	v.vp.SetYOffset(header + 1)

	v = reflowed(t, v.setSize(40, 4))
	require.Equal(t, 39, v.wrapWidth)
	header = v.active.rowForMarker(0)
	assert.Equal(t, header+1, v.vp.YOffset, "the separator below the same header")
	assert.Empty(t, v.active.rows[v.vp.YOffset])
}

// A frame's result never applies to another frame. A detail opened while the
// owner's job runs has its own worker, and the owner's rows are prepared again
// when the reader returns, at the width the window has then.
func TestViewerReflowStaleAcrossFrames(t *testing.T) {
	for _, order := range []string{"owner first", "detail first"} {
		t.Run(order, func(t *testing.T) {
			v := nestedTargetViewer(t)
			main := v.active
			v.vp.SetYOffset(3)
			v = v.setSize(70, 10)
			v, owner := held(t, v)

			v = v.openSubagent("xyz", 0)
			require.Equal(t, viewerTargetSidecar, v.target.kind)
			side := v.active.rows
			v = v.setSize(50, 10)
			v, detail := held(t, v)
			results := []findResultMsg{findResult(t, owner), findResult(t, detail)}
			if order == "detail first" {
				results[0], results[1] = results[1], results[0]
			}
			for _, result := range results {
				var cmd tea.Cmd
				v, cmd, _ = v.Update(result)
				assert.Nil(t, cmd)
				assert.Equal(t, viewerTargetSidecar, v.target.kind)
			}
			assert.Equal(t, 49, v.wrapWidth, "the detail's own result applied")
			assert.NotEqual(t, side, v.active.rows)
			assert.Equal(t, findWorkID{}, v.find.running)

			// The owner comes back with the rows it was suspended with.
			v, cmd, _ := v.Update(keyMsg("q"))
			require.Equal(t, viewerTargetMain, v.target.kind)
			assert.Equal(t, main.rows, v.active.rows)
			assert.Equal(t, 3, v.vp.YOffset)
			assert.LessOrEqual(t, displayWidth(v.View()), 50)
			require.NotNil(t, cmd, "its reflow is queued again")
			v = settleViewerFind(t, v, cmd)
			assert.Equal(t, 49, v.wrapWidth)
			assert.Equal(t, main.placeAt(3), v.active.placeAt(v.vp.YOffset), "on the element and row the reader left")
		})
	}
}

// A search started while a reflow runs supersedes it. The plain view is
// prepared at the current width, and leaving it brings the normal rows at
// that width too.
func TestViewerReflowThenFind(t *testing.T) {
	v := findTestViewer(t, reflowMessages(), 80, 10)
	v = v.setSize(50, 10)
	v, reflow := held(t, v)
	v, cmd, _ := v.Update(keyMsg("/"))
	assert.Nil(t, cmd, "the search waits for the worker")
	require.True(t, v.find.editing)
	v.find.input.Cursor.SetMode(cursor.CursorStatic)
	v = settleViewerFind(t, v, reflow)
	assert.Equal(t, 79, v.find.view.normalWidth, "the reflow the search superseded did not apply")
	v = findKey(t, v, "omega")
	v = findKey(t, v, "enter")
	require.True(t, v.find.view.plain)
	assert.Equal(t, 49, v.find.view.projection.width)
	require.Equal(t, 3, selectedFindPosition(t, v).message)

	v = findKey(t, v, "esc")
	require.False(t, v.find.view.plain)
	assert.Equal(t, 49, v.wrapWidth)
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, 3, v.active.placeAt(v.vp.YOffset).pos.message, "on the occurrence the reader had selected")
	assert.Nil(t, v.find.latest)

	// A draft cancelled over a reflow returns to the rows it started on and
	// the reflow is queued again.
	v = v.setSize(30, 10)
	v, reflow = held(t, v)
	v, _, _ = v.Update(keyMsg("/"))
	v, cancelled, _ := v.Update(keyMsg("esc"))
	assert.Nil(t, cancelled)
	assert.Equal(t, 49, v.wrapWidth)
	v = settleViewerFind(t, v, reflow)
	assert.Equal(t, 29, v.wrapWidth)
	assert.Equal(t, 3, v.active.placeAt(v.vp.YOffset).pos.message)
}

// A reflow that fails leaves the rows on screen and says so without the
// error's text, which could quote the transcript. It is not repeated until the
// width or the filter changes, and the reader can still leave.
func TestViewerReflowFailure(t *testing.T) {
	v := findTestViewer(t, reflowMessages(), 80, 10)
	wide := v.active
	v = v.setSize(50, 10)
	v, _ = held(t, v)
	v, cmd, _ := v.Update(findResultMsg{id: v.find.running, follow: true, err: errors.New("renderer broke on omega omega")})
	assert.Nil(t, cmd, "a failed reflow is not repeated")
	assert.Equal(t, wide.rows, v.active.rows)
	assert.Equal(t, findWorkID{}, v.find.running)
	screen := ansi.Strip(v.View())
	assert.Contains(t, screen, "layout failed")
	assert.NotContains(t, screen, "renderer broke")
	assert.NotContains(t, screen, "find error")
	assert.False(t, v.findShown(), "the reader stays in the transcript")
	for range 3 {
		v, cmd, _ = v.Update(keyMsg("j"))
		assert.Nil(t, cmd)
	}
	_, _, action := v.Update(keyMsg("esc"))
	assert.Equal(t, viewerBack, action)

	// Back at the width of the rows there is nothing left to lay out.
	same, cmd := v.setSize(80, 10).nextFindCommand()
	assert.Nil(t, cmd)
	assert.NotContains(t, ansi.Strip(same.View()), "layout failed")
	assert.False(t, same.layoutStale())

	// Another width is another attempt.
	v = reflowed(t, v.setSize(60, 10))
	assert.Equal(t, 59, v.wrapWidth)
	assert.NotContains(t, ansi.Strip(v.View()), "layout failed")
}

// A cancelled reflow, as on quit, reports nothing.
func TestViewerReflowCancelled(t *testing.T) {
	v := findTestViewer(t, reflowMessages(), 80, 10)
	v = v.setSize(50, 10)
	v, reflow := held(t, v)
	v = v.invalidateFind()
	result := findResult(t, reflow)
	require.Error(t, result.err, "the cancelled job stops before it lays anything out")
	v = v.applyFindResult(result, false)
	assert.Equal(t, findWorkID{}, v.find.running)
	assert.Equal(t, 79, v.wrapWidth)
	assert.NotContains(t, ansi.Strip(v.View()), "layout failed")
}

// concealCase is a committed search over rows that show something a choice of
// the reader's then hides.
type concealCase struct {
	name   string
	viewer func(t *testing.T) viewerModel
	query  string
	hide   func(t *testing.T, v viewerModel) viewerModel
	gone   []string // painted before the choice, and not after it
	kept   []string // painted before and after
}

func concealCases() []concealCase {
	tools := func(prefs readerPrefs) func(t *testing.T) viewerModel {
		return func(t *testing.T) viewerModel {
			sess, files := toolsSession(t)
			v := newViewerModel(DefaultStyles(), 80, 40)
			v.prefs = prefs
			v = v.loadSession(sess, files)
			v.find.ctx = t.Context()
			return reflowed(t, v)
		}
	}
	prefs := func(p readerPrefs) func(*testing.T, viewerModel) viewerModel {
		return func(_ *testing.T, v viewerModel) viewerModel { return v.setPrefs(p) }
	}
	return []concealCase{
		{
			name: "system messages",
			viewer: func(t *testing.T) viewerModel {
				v := newViewerModel(DefaultStyles(), 80, 100)
				v.prefs = readerPrefs{system: true}
				v = v.loadSession(systemSession(t, 2), nil)
				v.find.ctx = t.Context()
				return reflowed(t, v)
			},
			query: "answer 0", hide: prefs(readerPrefs{}),
			gone: []string{"system note 0", "system note 1", "▌ System"}, kept: []string{"answer 0", "answer 1", "first prompt"},
		},
		{
			name: "tool activity", viewer: tools(fullTools), query: "All done", hide: prefs(readerPrefs{}),
			gone: []string{"→ Bash go build", "build ok", "→ Read"}, kept: []string{"I will look.", "Asking for a review.", "▸ subagent", "▸ tool result"},
		},
		{
			name: "edit markers", viewer: tools(readerPrefs{}), query: "All done", hide: prefs(hiddenEdits),
			gone: []string{"▸ tool result", "Edit /p/a.go (+1"}, kept: []string{"Fixing it.", "Asking for a review."},
		},
		{
			name: "progress notes",
			viewer: func(t *testing.T) viewerModel {
				return progressViewer(t, fullTools, 80, 40)
			},
			query: progressAnswers[1], hide: prefs(readerPrefs{tools: toolsFull, hideProgress: true}),
			gone: progressCommentary, kept: append([]string{"exec grep -r validate"}, progressAnswers...),
		},
		{
			name: "group headers", viewer: tools(groupedTools), query: "All done", hide: prefs(readerPrefs{}),
			gone: []string{"2 tool calls", "1 tool call · 1 other"}, kept: []string{"I will look.", "Asking for a review.", "▸ tool result"},
		},
		{
			name: "a group the reader closes",
			viewer: func(t *testing.T) viewerModel {
				v := tools(groupedTools)(t)
				return findKey(t, focusGroup(t, v, 0), "enter")
			},
			query: "All done",
			hide: func(t *testing.T, v viewerModel) viewerModel {
				v, _ = focusGroup(t, v, 0).openFocusedMarker()
				return v
			},
			gone: []string{"Bash go build", "build ok"}, kept: []string{"I will look.", "Asking for a review."},
		},
	}
}

// During a committed search the worker prepares the rows of a new filter.
// Until it delivers, the rows on screen are painted without what the reader
// has just hidden, and nothing on them is copied or opened.
func TestViewerFindConcealsHiddenRows(t *testing.T) {
	for _, tc := range concealCases() {
		t.Run(tc.name, func(t *testing.T) {
			v := searchViewer(t, tc.viewer(t), tc.query)
			require.True(t, v.find.view.plain)
			before := ansi.Strip(v.View())
			for _, text := range append(tc.gone, tc.kept...) {
				require.Contains(t, before, text)
			}
			rows := v.active.rows

			v = tc.hide(t, v)
			v, prepared := held(t, v)
			assert.Equal(t, rows, v.active.rows, "the worker has not delivered")
			require.True(t, v.rowsAwaitReader())
			during := ansi.Strip(v.View())
			for _, text := range tc.gone {
				assert.NotContains(t, during, text, "hidden on the key")
			}
			for _, text := range tc.kept {
				assert.Contains(t, during, text, "what both filters show stays")
			}
			assert.False(t, v.showsTranscript(), "nothing on rows of an earlier filter is copied")
			assert.LessOrEqual(t, len(strings.Split(during, "\n")), v.height)

			v = settleViewerFind(t, v, prepared)
			require.False(t, v.rowsAwaitReader())
			after := ansi.Strip(v.View())
			for _, text := range tc.gone {
				assert.NotContains(t, after, text)
			}
			for _, text := range tc.kept {
				assert.Contains(t, after, text)
			}
		})
	}
}

// A selected occurrence inside text the new filter hides stays painted: the
// search reveals it again with the rows it prepares.
func TestViewerFindConcealKeepsSelection(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 80, 100)
	v.prefs = readerPrefs{system: true}
	v = reflowed(t, v.loadSession(systemSession(t, 2), nil))
	v = searchViewer(t, v, "system note 1")
	require.Equal(t, vault.RoleSystem, v.active.messages[selectedFindPosition(t, v).message].Role)
	v = v.setPrefs(readerPrefs{})
	v, prepared := held(t, v)
	during := ansi.Strip(v.View())
	assert.Contains(t, during, "system note 1 needle", "the occurrence the reader selected")
	assert.NotContains(t, during, "system note 0")
	v = settleViewerFind(t, v, prepared)
	assert.Contains(t, ansi.Strip(v.View()), "[system note 1]")
	assert.NotContains(t, ansi.Strip(v.View()), "system note 0")
}

// A search that ends without a selection retires its reveal. Where the normal
// rows must be prepared first, the plain rows still on screen lose the
// revealed text on the key.
func TestViewerClearConcealsRetiredReveal(t *testing.T) {
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 100).loadSession(systemSession(t, 2), nil))
	v = searchViewer(t, v, "system note 1")
	require.True(t, v.reveal.active)
	v = searchViewer(t, v, "no such text")
	require.Empty(t, v.find.view.hits)
	v = reflowed(t, v.setSize(70, 100))
	v = findKey(t, v, "g")
	require.Contains(t, ansi.Strip(v.View()), "system note 1", "a search without a selection keeps the reveal")

	v, clearing, _ := v.Update(keyMsg("esc"))
	require.True(t, v.find.view.plain, "the normal rows of the new width are being prepared")
	assert.Equal(t, reveal{}, v.reveal)
	assert.NotContains(t, ansi.Strip(v.View()), "system note", "the retired reveal is painted no longer")
	assert.Contains(t, ansi.Strip(v.View()), "answer 1")
	v = settleViewerFind(t, v, clearing)
	require.False(t, v.find.view.plain)
	assert.Zero(t, rowsNamed(v.active, "system note"))
}

// A frame suspended with its return to the normal view still pending shows
// its plain rows again when the reader comes back. A preference changed in
// the meantime applies to them at once.
func TestViewerRestoredFrameFollowsPreferences(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 80, 100)
	v.prefs = readerPrefs{system: true}
	v = reflowed(t, v.loadSession(systemSession(t, 2), nil))
	v = searchViewer(t, v, "answer 1")
	v = findKey(t, reflowed(t, v.setSize(70, 100)), "g")
	v, _, _ = v.Update(keyMsg("esc"))
	require.True(t, v.find.view.plain, "the clear waits for the normal rows of the new width")
	require.Contains(t, ansi.Strip(v.View()), "system note 0")

	suspended := v.suspendFind()
	frame := suspended.viewerTargetFrame
	require.NotNil(t, frame.find.latest, "the pending clear is kept with the frame")
	back := suspended.resetFind()
	back.prefs = readerPrefs{}
	back = back.restoreTarget(frame)
	back, restoring := held(t, back)
	assert.NotContains(t, ansi.Strip(back.View()), "system note", "the preference changed elsewhere applies on return")
	assert.Contains(t, ansi.Strip(back.View()), "answer 1")
	back = settleViewerFind(t, back, restoring)
	require.False(t, back.find.view.plain)
	assert.Zero(t, rowsNamed(back.active, "system note"))
	assert.Equal(t, 69, back.wrapWidth)

	// Normal rows are laid out under the new preference on the return itself.
	n := reflowed(t, newViewerModel(DefaultStyles(), 80, 60).loadSession(systemSession(t, 2), nil))
	n = n.setPrefs(readerPrefs{system: true})
	require.Equal(t, 2, rowsNamed(n.active, "system note"))
	kept := n.targetSnapshot().frame
	n.prefs = readerPrefs{}
	n = n.resetFind().setSize(60, 60).restoreTarget(kept)
	assert.Zero(t, rowsNamed(n.active, "system note"), "before any worker runs")
	assert.Equal(t, 79, n.wrapWidth, "at the width its rows have")
	n = reflowed(t, n)
	assert.Equal(t, 59, n.wrapWidth)
	assert.Zero(t, rowsNamed(n.active, "system note"))
}

// In grouped mode a search can reveal a call that an open group shows anyway.
// When the worker prepares the normal rows of a cleared search, that reveal is
// retired with them, so closing the group hides the call with the rest.
func TestViewerReflowRetiresRevealInOpenGroup(t *testing.T) {
	sess, files := toolsSession(t)
	v := reflowed(t, groupedViewer(80, 40).loadSession(sess, files))
	v = findKey(t, focusGroup(t, v, 0), "enter")
	require.Equal(t, 1, rowsNamed(v.active, "→ Bash go build"))
	v = searchViewer(t, v, "go build")
	position := selectedFindPosition(t, v)
	require.Equal(t, 1, position.message, "the call of the first answer")
	v, clearing, _ := v.Update(keyMsg("esc"))
	require.True(t, v.find.view.plain, "the worker prepares the normal rows with the reveal")
	v, cmd, _ := v.Update(findResult(t, clearing))
	require.False(t, v.find.view.plain)
	assert.Equal(t, reveal{}, v.reveal, "the open group shows the call")
	assert.Equal(t, v.wanted(), v.active.shown, "and the rows are laid out without the reveal")
	assert.Nil(t, cmd, "on the result itself, with no further work")
	assert.True(t, v.showsTranscript())
	v = findKey(t, focusGroup(t, v, 0), "enter")
	assert.Zero(t, rowsNamed(v.active, "→ Bash go build"), "closing the group hides it")
}

// The root retires every completion, also one that arrives after the reader
// quit or left for another screen, and installs none of them.
func TestAppReflowQuitAndLeave(t *testing.T) {
	open := func(t *testing.T) (Model, tea.Cmd) {
		m, _ := newTestApp(t, Options{Mode: "view", SessionID: "abcdef01"})
		next, cmd := m.Update(tea.WindowSizeMsg{Width: 60, Height: 8})
		m = next.(Model)
		require.NotNil(t, cmd)
		require.True(t, m.viewer.reflowing())
		require.Equal(t, 99, m.viewer.wrapWidth)
		return m, cmd
	}
	t.Run("quit", func(t *testing.T) {
		m, reflow := open(t)
		next, quit := m.Update(keyMsg("ctrl+c"))
		m = next.(Model)
		require.True(t, m.quitting)
		assert.IsType(t, tea.QuitMsg{}, quit())
		next, cmd := m.Update(findResult(t, reflow))
		m = next.(Model)
		assert.Nil(t, cmd, "no work starts after quit")
		assert.Equal(t, 99, m.viewer.wrapWidth)
		assert.Equal(t, findWorkID{}, m.viewer.find.running)
		assert.Nil(t, m.viewer.find.pending)
		assert.Empty(t, m.View())
	})
	t.Run("back to the list", func(t *testing.T) {
		m, reflow := open(t)
		next, _ := m.Update(keyMsg("q"))
		m = next.(Model)
		require.Equal(t, modeList, m.mode)
		next, cmd := m.Update(findResult(t, reflow))
		m = next.(Model)
		assert.Nil(t, cmd)
		assert.False(t, m.viewer.ready, "the released viewer takes no rows")
	})
	t.Run("raw view and return", func(t *testing.T) {
		m, reflow := open(t)
		m.viewer.vp.SetYOffset(2)
		require.Equal(t, 2, m.viewer.vp.YOffset)
		place := m.viewer.active.placeAt(2)
		m = openRaw(t, m)
		next, cmd := m.Update(findResult(t, reflow))
		m = next.(Model)
		assert.Nil(t, cmd, "a suspended frame installs nothing and starts nothing")
		assert.Equal(t, 99, m.viewer.wrapWidth)
		next, cmd = m.Update(keyMsg("esc"))
		m = next.(Model)
		require.Equal(t, modeView, m.mode)
		require.NotNil(t, cmd, "the reflow is issued again on return")
		m = settleAppFind(t, m, cmd)
		assert.Equal(t, 59, m.viewer.wrapWidth)
		assert.Equal(t, place, m.viewer.active.placeAt(m.viewer.vp.YOffset))
	})
}

// A preference changed inside a child session applies to the parent's rows on
// the return itself, at the width they have. A job the parent left running
// installs nothing in the child, and the parent's reflow is issued again.
func TestAppReflowChildPreferenceAndReturn(t *testing.T) {
	parent := codexParentSession(t, codexParentID, codexChildID, 30)
	child := codexChildSession(t, codexChildID, codexParentID)
	m, _ := codexFamilyApp(t, parent, child)
	m = press(t, m, "enter", "G", "]")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	const spawned = "spawn_agent review"
	require.Zero(t, rowsNamed(m.viewer.active, spawned), "tools start hidden")

	next, reflow := m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	m = next.(Model)
	require.NotNil(t, reflow)
	next, cmd := m.Update(keyMsg("enter"))
	m = next.(Model)
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	m = settleAppFind(t, m, cmd)
	m = cycleTools(t, m, toolsFull)
	next, cmd = m.Update(findResult(t, reflow))
	m = next.(Model)
	assert.Nil(t, cmd)
	assert.Equal(t, codexChildID, m.viewer.sess.UUID, "the parent's result installs nothing in the child")
	assert.Equal(t, 69, m.viewer.wrapWidth)

	next, cmd = m.Update(keyMsg("esc"))
	m = next.(Model)
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	assert.Equal(t, fullTools, m.viewer.active.shown.prefs, "the first frame after the return")
	assert.Equal(t, 1, rowsNamed(m.viewer.active, spawned))
	assert.Equal(t, 99, m.viewer.wrapWidth, "at the width the suspended rows have")
	require.NotNil(t, cmd)
	m = settleAppFind(t, m, cmd)
	assert.Equal(t, 69, m.viewer.wrapWidth)
	assert.Equal(t, 1, rowsNamed(m.viewer.active, spawned))

	// A return at the width of the suspended rows keeps the exact offset.
	m = press(t, m, "g")
	m = cycleTools(t, m, toolsHidden)
	m = press(t, m, "G", "]")
	offset := m.viewer.vp.YOffset
	m = press(t, m, "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	next, cmd = m.Update(keyMsg("esc"))
	m = next.(Model)
	assert.Equal(t, offset, m.viewer.vp.YOffset)
	assert.Nil(t, cmd, "current rows need no work")
}

// A session opened before the terminal reported its size is laid out at a
// fallback width. The first measured width lays it out again on Update, so
// the first frame the reader sees fits the window.
func TestViewerFirstMeasuredWidth(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 0, 0)
	v.prefs = readerPrefs{system: true}
	v = v.loadSession(systemSession(t, 2), nil)
	require.True(t, v.ready)
	require.Equal(t, 80, v.wrapWidth, "the fallback width")
	v, cmd := v.nextFindCommand()
	assert.Nil(t, cmd, "no layout is enriched before the width is measured")

	v = v.setSize(50, 12)
	assert.Equal(t, 49, v.wrapWidth, "laid out on the key")
	assert.Equal(t, 49, v.active.width)
	assert.LessOrEqual(t, displayWidth(v.View()), 50)
	assert.Equal(t, 2, rowsNamed(v.active, "system note"), "under the reader's preferences")
	v = reflowed(t, v)
	assert.Zero(t, v.active.drafts)
	assert.Equal(t, 49, v.wrapWidth)
}

// A result opened through the root resolves its jump against the first
// layout, and the reflow that follows keeps the reader on it.
func TestAppJumpResolvesOnFirstLayout(t *testing.T) {
	sess := systemSession(t, 3)
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 8})
	m = next.(Model)
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, sess.RawJSONL, nil)
	note := 4
	require.Equal(t, vault.RoleSystem, messages[note].Role)

	m, err = m.openSession(sess.UUID, modeSearch, &searchJump{line: messages[note].SourceLine})
	require.NoError(t, err)
	check := func(m Model) {
		t.Helper()
		v := m.viewer
		assert.Equal(t, reveal{message: note, active: true}, v.reveal)
		assert.Equal(t, v.active.msgRowStart[note], v.vp.YOffset)
		assert.Contains(t, ansi.Strip(m.View()), "system note 1 needle")
	}
	check(m)
	next, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 8})
	m = settleAppFind(t, next.(Model), cmd)
	assert.Zero(t, m.viewer.active.drafts)
	check(m)
}

// Hostile transcript text is inert on the first frame of an opening, which
// is a draft, on rows clipped during a reflow and on the rows the worker
// delivers.
func TestViewerReflowRowsEscapeControlSequences(t *testing.T) {
	raw := jsonlLines(t,
		userLine(hostileText),
		assistantLine("m1", []map[string]any{textBlock("# reply\n\n" + hostileText + " &#27;[2J"), bashUse("b1", hostileText)}),
		toolResultFor("b1", hostileText),
	)
	v := fullToolsViewer(80, 20).loadSession(vault.Session{Title: hostileText, RawJSONL: raw}, nil)
	requireInert(t, "first frame", v.View())
	assert.Contains(t, v.View(), "OVERWRITE", "the text stays readable")
	v = v.setSize(30, 20)
	requireInert(t, "clipped frame", v.View())
	v = reflowed(t, v)
	require.Equal(t, 29, v.wrapWidth)
	requireInert(t, "reflowed frame", v.View())
	requireInert(t, "reflowed rows", v.active.content())
	assert.Contains(t, ansi.Strip(v.active.content()), "OVERWRITE")
}
