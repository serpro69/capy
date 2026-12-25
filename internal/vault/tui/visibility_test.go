package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// systemLine is a Claude record that decodes to a system message.
func systemLine(text string) map[string]any {
	return map[string]any{"type": "system", "subtype": "away_summary", "content": text, "timestamp": "2026-05-01T10:00:20Z"}
}

// systemSession alternates long answers with system messages, so each system
// message has visible neighbours more than a viewport away from the next one.
// Messages: user, then answer k at 1+2k and system k at 2+2k.
func systemSession(t *testing.T, turns int) vault.Session {
	t.Helper()
	lines := []map[string]any{userLine("first prompt")}
	for i := range turns {
		lines = append(lines,
			assistantLine(fmt.Sprintf("a%d", i), []map[string]any{textBlock(fmt.Sprintf("answer %d\n", i) + strings.Repeat("context\n\n", 12) + "end")}),
			systemLine(fmt.Sprintf("system note %d needle", i)))
	}
	return vault.Session{UUID: "5y5tem00-0000-0000-0000-000000000000", Title: "System notes", RawJSONL: jsonlLines(t, lines...)}
}

func visibilityApp(t *testing.T, sess vault.Session, width, height int) Model {
	t.Helper()
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
	m, err := newModel(t.Context(), st, Options{Mode: "view", SessionID: sess.UUID})
	require.NoError(t, err)
	next, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return settleAppFind(t, next.(Model), cmd)
}

func TestAppSystemPreference(t *testing.T) {
	m := visibilityApp(t, systemSession(t, 3), 80, 200)
	hidden := ansi.Strip(m.View())
	assert.NotContains(t, hidden, "system note", "system messages start hidden")
	assert.NotContains(t, hidden, "▌ System")
	assert.Contains(t, hidden, "s system off")
	require.Len(t, m.viewer.active.messages, 7, "the canonical scope stays complete")

	m = appFindKey(t, m, "s")
	shown := ansi.Strip(m.View())
	for i := range 3 {
		assert.Contains(t, shown, fmt.Sprintf("system note %d needle", i))
	}
	assert.Contains(t, shown, "s system on")
	a, note, b := strings.Index(shown, "answer 0"), strings.Index(shown, "system note 0"), strings.Index(shown, "answer 1")
	assert.True(t, a < note && note < b, "a shown message keeps its place")

	m = appFindKey(t, m, "s")
	assert.Equal(t, hidden, ansi.Strip(m.View()))
}

func setViewerPrefs(t *testing.T, v viewerModel, p readerPrefs) viewerModel {
	t.Helper()
	v = v.setPrefs(p)
	v, cmd := v.nextFindCommand()
	return settleViewerFind(t, v, cmd)
}

// rowsNamed counts the display rows that contain text.
func rowsNamed(rt renderedTranscript, text string) int {
	return strings.Count(ansi.Strip(rt.content()), text)
}

// A hidden message has no rows of its own. The reading position keeps its
// element and row delta across a toggle and falls back to the nearest visible
// row when that element disappears.
func TestViewerVisibilityAnchor(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 80, 8).loadSession(systemSession(t, 3), nil)
	hiddenRows := len(v.active.rows)
	require.Zero(t, rowsNamed(v.active, "system note"))
	for mi, msg := range v.active.messages {
		row := v.active.msgRowStart[mi]
		require.GreaterOrEqual(t, row, 0)
		if msg.Role == vault.RoleSystem {
			last := len(v.active.rows) - 1 // of the answer before it
			if mi+1 < len(v.active.messages) {
				last = v.active.msgRowStart[mi+1] - 1
			}
			assert.Equal(t, last, row, "message %d sits on the last row of the visible element before it", mi)
		}
	}
	e, ok := v.active.elementAt(v.active.msgRowStart[2])
	require.True(t, ok)
	assert.Equal(t, 1, e.message, "a shared row belongs to the visible element")

	top := func(v viewerModel) string { return ansi.Strip(v.active.rows[v.vp.YOffset]) }
	v.vp.SetYOffset(v.active.msgRowStart[3] + 5)
	want := top(v)
	shown := v.setPrefs(readerPrefs{system: true})
	assert.Equal(t, 3, rowsNamed(shown.active, "system note"))
	assert.Equal(t, hiddenRows+9, len(shown.active.rows), "a header, a body row and a separator each")
	assert.Equal(t, shown.active.msgRowStart[3]+5, shown.vp.YOffset)
	assert.Equal(t, want, top(shown))
	assert.Equal(t, v.vp.YOffset, shown.setPrefs(readerPrefs{}).vp.YOffset)

	// The top element disappears: its place is the end of the element before it.
	shown.vp.SetYOffset(shown.active.msgRowStart[2] + 1)
	require.Contains(t, top(shown), "system note 0")
	back := shown.setPrefs(readerPrefs{})
	assert.Equal(t, back.active.msgRowStart[3]-1, back.vp.YOffset)
	assert.Empty(t, top(back), "the separator that closes the preceding answer")

	// Nothing precedes a leading system message.
	lead := newViewerModel(DefaultStyles(), 80, 8)
	lead.prefs = readerPrefs{system: true}
	lead = lead.loadSession(vault.Session{RawJSONL: jsonlLines(t, systemLine("leading note"), userLine(strings.Repeat("prompt\n\n", 20)))}, nil)
	lead.vp.SetYOffset(1)
	require.Contains(t, top(lead), "leading note")
	lead = lead.setPrefs(readerPrefs{})
	assert.Zero(t, lead.vp.YOffset)
	assert.Contains(t, ansi.Strip(lead.View()), "╭─ You")

	// A transcript without system messages reads the same either way.
	plain := loadedViewer(t)
	rows := plain.active.rows
	plain = plain.setPrefs(readerPrefs{system: true})
	assert.Equal(t, rows, plain.active.rows)
	assert.Equal(t, readerPrefs{system: true}, plain.active.shown.prefs)
	assert.NotContains(t, ansi.Strip(plain.View()), "s system", "no hint without system messages")
}

func TestViewerVisibilityKeepsMarkerFocus(t *testing.T) {
	sess, files := sampleSession(t)
	sess.RawJSONL = append(jsonlLines(t, systemLine("leading note")), sess.RawJSONL...)
	v := newViewerModel(DefaultStyles(), 80, 20).loadSession(sess, files)
	v = findKey(t, v, "]")
	require.Equal(t, 0, v.focusedMarker)
	for _, system := range []bool{true, false} {
		v = v.setPrefs(readerPrefs{system: system})
		assert.Equal(t, 0, v.focusedMarker)
		assert.True(t, v.focusedMarkerVisible())
		assert.Contains(t, ansi.Strip(v.View()), "▶ subagent")
		opened, _ := v.openFocusedMarker()
		assert.Equal(t, "xyz", opened.target.source.subagent)
	}
}

// A transcript whose every message is hidden says so and stays usable.
func TestAppVisibilityEmptyState(t *testing.T) {
	sess := vault.Session{UUID: "5y5tem01-0000-0000-0000-000000000000",
		RawJSONL: jsonlLines(t, systemLine("only note needle"), systemLine("second note"))}
	m := visibilityApp(t, sess, 80, 12)
	screen := ansi.Strip(m.View())
	hiddenScreen := screen
	assert.Contains(t, screen, "no visible messages · s shows system messages")
	assert.NotContains(t, screen, "note")
	assert.Len(t, strings.Split(m.View(), "\n"), 12)
	next, cmd := m.Update(keyMsg("c"))
	require.Nil(t, cmd)
	assert.Equal(t, "nothing to copy", next.(Model).status)

	found := m
	found.viewer = searchViewer(t, found.viewer, "needle")
	assert.Contains(t, ansi.Strip(found.View()), "only note [needle]")
	assert.NotContains(t, ansi.Strip(found.View()), "second note")

	// Clearing a search that selected nothing reveals nothing.
	for name, keys := range map[string][]string{
		"no match":    {"/", "no such text", "enter", "esc"},
		"empty query": {"/", "enter"},
		"cancelled":   {"/", "needle", "esc"},
	} {
		none := m
		for _, key := range keys {
			none = appFindKey(t, none, key)
		}
		require.False(t, none.viewer.find.view.plain, name)
		assert.Equal(t, reveal{}, none.viewer.reveal, name)
		assert.Equal(t, hiddenScreen, ansi.Strip(none.View()), name)
		_, ok := none.viewer.copyText()
		assert.False(t, ok, name)
	}
	cleared := appFindKey(t, found, "esc")
	assert.Contains(t, ansi.Strip(cleared.View()), "only note needle", "a selected occurrence stays readable")
	assert.NotContains(t, ansi.Strip(cleared.View()), "second note")

	m = appFindKey(t, m, "s")
	screen = ansi.Strip(m.View())
	assert.Contains(t, screen, "only note needle")
	assert.Contains(t, screen, "second note")
	assert.NotContains(t, screen, "no visible messages")

	empty := visibilityApp(t, vault.Session{UUID: "5y5tem02-0000-0000-0000-000000000000"}, 80, 12)
	assert.NotContains(t, ansi.Strip(empty.View()), "no visible messages", "an empty transcript hides nothing")
}

// hiddenFindMessages has "needle" in a visible answer, a hidden system
// message, a collapsed edit's summary and body, a second system message and a
// last answer, in that canonical order. The edit keeps its marker while tools
// are hidden. Each answer is a run of paragraphs, so
// it spans more than a viewport under either renderer.
func hiddenFindMessages() ([]vault.TranscriptMessage, []findPosition) {
	output := strings.Repeat("output\n", 30)
	return []vault.TranscriptMessage{
			{Role: vault.RoleAssistant, SourceLine: 0, Body: "needle visible first\n\n" + strings.Repeat("context\n\n", 12) + "end"},
			{Role: vault.RoleSystem, SourceLine: 1, Body: "system needle one"},
			{Role: vault.RoleAssistant, SourceLine: 2, Body: strings.Repeat("middle\n\n", 12) + "end"},
			{Role: vault.RoleTool, SourceLine: 3, Collapsed: true, Edit: true, ToolSummary: "Read needle summary", Body: output + "needle body"},
			{Role: vault.RoleSystem, SourceLine: 4, Body: "system needle two"},
			{Role: vault.RoleAssistant, SourceLine: 5, Body: "needle visible last\n\n" + strings.Repeat("tail\n\n", 12) + "end"},
		}, []findPosition{
			{0, findBody, 0}, {1, findBody, 7}, {3, findSummary, 5}, {3, findBody, len(output)}, {4, findBody, 7}, {5, findBody, 0},
		}
}

func TestViewerFindHiddenSystem(t *testing.T) {
	messages, want := hiddenFindMessages()
	v := findTestViewer(t, messages, 70, 8)
	require.Zero(t, rowsNamed(v.active, "system needle"))
	v = searchViewer(t, v, "needle")
	corpus := v.find.view.corpus
	for cycle := range 2 {
		for i, position := range want {
			require.Len(t, v.find.view.hits, len(want), "hidden hits stay in the canonical corpus")
			requireFindLanding(t, v, position)
			assert.Same(t, corpus, v.find.view.corpus)
			assert.Contains(t, v.findCounter(), fmt.Sprintf("%d/6", i+1))
			owner := v.find.view.ownerProjection.transcript
			switch msg := messages[position.message]; {
			case msg.Role == vault.RoleSystem:
				assert.Equal(t, 1, rowsNamed(owner, "system needle"), "only the owner of the hit is revealed")
				assert.Equal(t, reveal{message: position.message, active: true}, v.active.shown.reveal)
				assert.Equal(t, 1, rowsNamed(owner, "▌ System"))
				assert.Empty(t, v.parents, "an inline reveal opens no detail")
				assert.False(t, v.target.searchSelected)
				starts := v.active.msgRowStart
				assert.Less(t, starts[position.message-1], starts[position.message], "revealed in context")
				assert.Less(t, starts[position.message], starts[position.message+1])
			case msg.Collapsed:
				require.Len(t, v.parents, 1, "summary and body share one replaceable detail")
				assert.True(t, v.target.searchSelected)
				assert.Equal(t, position, v.target.origin)
				assert.Zero(t, rowsNamed(owner, "system needle"), "the previous reveal is replaced")
			default:
				assert.Empty(t, v.parents)
				assert.Zero(t, rowsNamed(owner, "system needle"), "the previous reveal is replaced")
			}
			assert.Equal(t, readerPrefs{}, v.prefs, "a reveal never changes a preference")
			assert.Equal(t, v.active.shown.reveal, v.reveal, "the frame follows the applied rows")
			v = findKey(t, v, "n")
		}
		assert.True(t, v.find.wrapped, "cycle %d", cycle)
	}
	v = findKey(t, findKey(t, v, "N"), "N")
	requireFindLanding(t, v, want[4])
	for _, width := range []int{31, 55} {
		v = resizeTargetViewer(t, v, width)
		requireFindLanding(t, v, want[4])
		assert.Equal(t, 1, rowsNamed(v.active, "system needle"))
		assert.Contains(t, ansi.Strip(v.View()), "system [needle] two")
	}
}

func TestViewerFindHiddenSystemFuzzy(t *testing.T) {
	messages, want := hiddenFindMessages()
	v := findTestViewer(t, messages, 70, 8)
	v = findKey(t, v, "ctrl+f")
	v = findKey(t, v, "needletwo")
	require.Len(t, v.find.picker.results.hits, 1, "the picker lists a hidden line")
	assert.Contains(t, ansi.Strip(v.View()), "system m5:l1 body")
	assert.Zero(t, rowsNamed(v.active, "system needle"), "browsing reveals nothing")
	v = findKey(t, v, "enter")
	require.True(t, v.find.view.fuzzy)
	assert.Equal(t, want[4], selectedFindPosition(t, v))
	assert.Equal(t, 1, rowsNamed(v.active, "system"))
	assert.Contains(t, ansi.Strip(v.View()), "system [needle two]")
	assert.Empty(t, v.parents)

	// An empty query browses nonempty lines. Its point anchor has no matched span.
	v = findKey(t, findKey(t, v, "esc"), "g")
	require.Zero(t, rowsNamed(v.active, "system needle"))
	v = findKey(t, v, "ctrl+f")
	for range len(strings.Fields(messages[0].Body)) - 2 { // one word a line, but for the first
		v = findKey(t, v, "ctrl+n")
	}
	require.Contains(t, ansi.Strip(v.View()), "> system m2:l1 body · system needle one")
	v = findKey(t, v, "enter")
	hit := v.find.view.hits[v.find.view.selected]
	assert.Equal(t, hit.start, hit.end)
	assert.Equal(t, findPosition{1, findBody, 0}, selectedFindPosition(t, v))
	row := v.find.view.projection.rowForHit(hit)
	assert.True(t, row >= v.vp.YOffset && row < v.vp.YOffset+v.vp.Height)
	assert.Contains(t, ansi.Strip(v.View()), "system needle one")
	assert.Zero(t, rowsNamed(v.active, "system needle two"))
}

// Cancelling a draft restores the prior query, target, reveal and reading
// position, whether or not a search was committed before it.
func TestViewerFindHiddenSystemCancel(t *testing.T) {
	messages, want := hiddenFindMessages()
	for _, committed := range []bool{false, true} {
		for _, resize := range []bool{false, true} {
			t.Run(fmt.Sprintf("committed=%v/resize=%v", committed, resize), func(t *testing.T) {
				v := findTestViewer(t, messages, 70, 8)
				if committed {
					v = searchViewer(t, v, "needle one")
					requireFindLanding(t, v, want[1])
				}
				before, reading, shown := v.View(), v.findReadingAnchor(), v.active.shown
				v = findKey(t, v, "/")
				v = findKey(t, v, "ctrl+u")
				v = findKey(t, v, "needle two")
				require.Equal(t, reveal{message: 4, active: true}, v.active.shown.reveal)
				require.Zero(t, rowsNamed(v.active, "system needle one"), "the draft replaces the reveal")
				if resize {
					v = resizeTargetViewer(t, v, 44)
				}
				v = findKey(t, v, "esc")
				assert.Equal(t, shown, v.active.shown)
				assert.Equal(t, committed, v.find.view.plain)
				if !resize {
					assert.Equal(t, before, v.View())
					return
				}
				assert.Equal(t, reading, v.findReadingAnchor())
				assert.Equal(t, committed, rowsNamed(v.active, "system needle one") == 1)
				assert.Zero(t, rowsNamed(v.active, "system needle two"))
			})
		}
	}
}

// Clearing an accepted search keeps the selected message readable in the
// normal view until the reader leaves it or shows its category.
func TestViewerFindHiddenSystemClear(t *testing.T) {
	messages, want := hiddenFindMessages()
	cleared := func(t *testing.T, width int) viewerModel {
		t.Helper()
		v := searchViewer(t, findTestViewer(t, messages, 70, 8), "needle one")
		requireFindLanding(t, v, want[1])
		if width != 70 {
			v = resizeTargetViewer(t, v, width) // the normal rows are now stale as well
		}
		v = findKey(t, v, "esc")
		require.False(t, v.find.view.plain)
		require.Empty(t, v.find.view.query)
		require.Equal(t, reveal{message: 1, active: true}, v.reveal)
		require.Equal(t, v.wanted(), v.active.shown)
		require.Equal(t, v.active.msgRowStart[1], v.vp.YOffset, "the cleared view lands on the selected message")
		screen := ansi.Strip(v.View())
		require.Contains(t, screen, "▌ System")
		require.Contains(t, screen, "system needle one")
		require.Zero(t, rowsNamed(v.active, "system needle two"))
		require.Equal(t, readerPrefs{}, v.prefs)
		return v
	}
	for _, width := range []int{70, 48} {
		t.Run(fmt.Sprintf("leaving/width=%d", width), func(t *testing.T) {
			v := cleared(t, width)
			following := v.active.msgRowStart[2] - v.active.msgRowStart[1]
			for range following - 1 {
				v = findKey(t, v, "j")
				require.Equal(t, 1, rowsNamed(v.active, "system needle one"), "a row of it is still on screen")
			}
			v = findKey(t, v, "j")
			assert.Zero(t, rowsNamed(v.active, "system needle"))
			assert.Equal(t, reveal{}, v.reveal)
			assert.Equal(t, v.active.msgRowStart[2], v.vp.YOffset, "the reader stays on the row they scrolled to")
			assert.Contains(t, ansi.Strip(v.active.rows[v.vp.YOffset]), "middle", "the first row of the answer that follows")
		})
	}
	t.Run("jumping away", func(t *testing.T) {
		v := findKey(t, cleared(t, 70), "G")
		assert.Zero(t, rowsNamed(v.active, "system needle"))
		assert.Equal(t, v.vp.maxOffset(), v.vp.YOffset)
		assert.Contains(t, ansi.Strip(v.View()), "end")
		// A marker beyond the window scrolls to it.
		v = findKey(t, cleared(t, 70), "]")
		assert.Zero(t, rowsNamed(v.active, "system needle"))
		assert.True(t, v.focusedMarkerVisible())
		assert.Equal(t, v.active.rowForMarker(0), v.vp.YOffset)
	})
	t.Run("resize and marker focus keep it", func(t *testing.T) {
		v := cleared(t, 70)
		for _, size := range [][2]int{{70, 5}, {52, 5}, {70, 60}} {
			v = reflowed(t, v.setSize(size[0], size[1]))
			require.Equal(t, size[0]-1, v.wrapWidth)
			assert.Equal(t, 1, rowsNamed(v.active, "system needle one"), "%v", size)
			assert.Equal(t, v.active.msgRowStart[1], v.vp.YOffset)
		}
		offset := v.vp.YOffset
		v = findKey(t, v, "]")
		require.Equal(t, offset, v.vp.YOffset, "the marker was already on screen")
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"))
		// A resize may push it off screen. Only a later scroll retires it.
		v = findKey(t, v, "g")
		require.Equal(t, 1, rowsNamed(v.active, "system needle one"))
		v = v.setSize(70, 8)
		require.False(t, v.active.onScreen(1, v.vp.YOffset, v.vp.Height))
		require.Equal(t, 1, rowsNamed(v.active, "system needle one"))
		v = findKey(t, v, "j")
		assert.Zero(t, rowsNamed(v.active, "system needle"))
		assert.Equal(t, 1, v.vp.YOffset)
	})
	t.Run("a restored frame keeps it", func(t *testing.T) {
		v := findKey(t, cleared(t, 70).setSize(70, 60), "g")
		v = v.setSize(70, 8)
		require.False(t, v.active.onScreen(1, v.vp.YOffset, v.vp.Height), "the resize left it below the window")
		before := v.View()
		// A draft moves the window. Cancelling it is no scroll of the reader's.
		v = findKey(t, findKey(t, v, "/"), "visible last")
		require.NotZero(t, v.vp.YOffset)
		v = findKey(t, v, "esc")
		assert.Equal(t, before, v.View())
		assert.Equal(t, reveal{message: 1, active: true}, v.reveal)
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"))
		// A wheel step that cannot move is no scroll either.
		wheel, _, _ := v.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
		assert.Equal(t, 1, rowsNamed(wheel.active, "system needle one"))
		wheel, _, _ = v.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
		assert.Zero(t, rowsNamed(wheel.active, "system needle"), "a wheel step that moves does")
		v = findKey(t, v, "j")
		assert.Zero(t, rowsNamed(v.active, "system needle"), "the reader's own scroll still retires it")
	})
	t.Run("shown explicitly", func(t *testing.T) {
		v := cleared(t, 70).setPrefs(readerPrefs{system: true})
		assert.Equal(t, reveal{}, v.reveal)
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"))
		assert.Equal(t, 1, rowsNamed(v.active, "system needle two"))
		assert.Equal(t, v.active.msgRowStart[1], v.vp.YOffset)
		v = v.setPrefs(readerPrefs{})
		assert.Zero(t, rowsNamed(v.active, "system needle"), "it now follows the preference")
	})
	t.Run("a new search replaces it", func(t *testing.T) {
		v := searchViewer(t, cleared(t, 70), "visible last")
		assert.Zero(t, rowsNamed(v.active, "system needle"))
		v = findKey(t, v, "esc")
		assert.Equal(t, reveal{}, v.reveal)
		assert.Zero(t, rowsNamed(v.active, "system needle"))
		assert.Equal(t, v.active.msgRowStart[5], v.vp.YOffset)
	})
	t.Run("a draft keeps it until an occurrence is selected", func(t *testing.T) {
		v := findKey(t, cleared(t, 70), "/")
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"), "an empty draft shows what the reader was reading")
		v = findKey(t, v, "no such text")
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"))
		v = findKey(t, findKey(t, v, "ctrl+u"), "visible first")
		assert.Zero(t, rowsNamed(v.active, "system needle"))
		v = findKey(t, findKey(t, v, "ctrl+u"), "no such text")
		assert.Zero(t, rowsNamed(v.active, "system needle"), "the selection replaced it for good")
		assert.Equal(t, reveal{}, v.reveal)
		v = findKey(t, v, "esc")
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"), "cancelling restores it")
		assert.Equal(t, reveal{message: 1, active: true}, v.reveal)
	})
	t.Run("a detail has no reveal of its own", func(t *testing.T) {
		v := searchViewer(t, cleared(t, 70), "needle body")
		require.True(t, v.target.searchSelected)
		assert.Equal(t, reveal{}, v.reveal)
		assert.Equal(t, reveal{message: 1, active: true}, v.parents[0].reveal, "the saved owner is as the reader left it")
		back := searchViewer(t, v, "needle")
		for range 2 { // from the tool's body past its summary
			if back.target.searchSelected {
				back = findKey(t, back, "N")
			}
		}
		require.False(t, back.target.searchSelected)
		assert.Equal(t, reveal{message: 1, active: true}, back.reveal, "stepping back onto the hidden message reveals it again")
		assert.Equal(t, back.reveal, back.active.shown.reveal)
		v = findKey(t, v, "q")
		assert.Equal(t, viewerTargetMain, v.target.kind)
		assert.Equal(t, reveal{}, v.reveal, "clearing the owner lands on the tool, which needs no reveal")
		assert.Zero(t, rowsNamed(v.active, "system needle"))
	})
}

// A preference change while a search is committed filters the context, keeps
// the selected occurrence readable and keeps the plain presentation.
func TestViewerFindVisibilityChange(t *testing.T) {
	messages, want := hiddenFindMessages()
	v := findKey(t, searchViewer(t, findTestViewer(t, messages, 70, 8), "needle"), "n")
	requireFindLanding(t, v, want[1])
	v = findKey(t, v, "k") // the reading position is independent of the selection, which stays on screen
	for _, system := range []bool{true, false, true, false} {
		reading, layout := v.findReadingAnchor(), v.find.layout
		v = setViewerPrefs(t, v, readerPrefs{system: system})
		require.True(t, v.find.view.plain)
		assert.Equal(t, "needle", v.find.view.query)
		assert.Equal(t, want[1], selectedFindPosition(t, v))
		assert.Greater(t, v.find.layout, layout, "earlier results are stale")
		assert.Equal(t, readerPrefs{system: system}, v.appliedPrefs())
		assert.Equal(t, 1, rowsNamed(v.active, "system needle one"), "the selected occurrence stays readable")
		assert.Equal(t, system, rowsNamed(v.active, "system needle two") == 1)
		assert.Equal(t, reading, v.findReadingAnchor())
		assert.Contains(t, ansi.Strip(v.View()), "system [needle] one")
		assert.Contains(t, v.View(), "2/6")
	}

	// Three rows each. Showing the first note puts it between the answer and
	// the occurrence in the second.
	short := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Body: "top"},
		{Role: vault.RoleSystem, Body: "note a"},
		{Role: vault.RoleSystem, Body: "needle b"},
	}

	t.Run("a separator at the top stays at the top", func(t *testing.T) {
		p := v.find.view.projection
		separator := p.transcript.msgRowStart[1] - 1
		at := v
		at.vp.SetYOffset(separator)
		require.Greater(t, separator, at.vp.Height, "the first answer is longer than the window")
		require.Equal(t, -1, p.rows[separator].line, "its closing separator has no source bytes")
		require.Empty(t, at.active.rows[separator])
		for _, system := range []bool{true, false} {
			at = setViewerPrefs(t, at, readerPrefs{system: system})
			assert.Equal(t, separator, at.vp.YOffset, "system=%v", system)
			assert.Empty(t, at.active.rows[at.vp.YOffset])
		}
	})

	t.Run("an occurrence on screen stays on screen", func(t *testing.T) {
		// Showing the first note puts three rows between the top and the hit.
		s := searchViewer(t, findTestViewer(t, short, 70, 8), "needle")
		hit := s.find.view.hits[s.find.view.selected]
		row := func(v viewerModel) int { return v.find.view.projection.rowForHit(hit) }
		require.Equal(t, 6, s.vp.Height)
		require.Zero(t, s.vp.YOffset)
		require.Equal(t, 4, row(s))
		s = setViewerPrefs(t, s, readerPrefs{system: true})
		require.Equal(t, 7, row(s))
		assert.Equal(t, 2, s.vp.YOffset, "moved only as far as the occurrence needs")
		assert.Contains(t, ansi.Strip(s.View()), "[needle] b")
		s = setViewerPrefs(t, s, readerPrefs{})
		assert.Contains(t, ansi.Strip(s.View()), "[needle] b")

		// A reader who scrolled away from the occurrence stays where they are.
		away := findKey(t, v, "G")
		selected := away.find.view.projection.rowForHit(away.find.view.hits[away.find.view.selected])
		require.Less(t, selected, away.vp.YOffset)
		reading := away.findReadingAnchor()
		away = setViewerPrefs(t, away, readerPrefs{system: true})
		assert.Equal(t, reading, away.findReadingAnchor())
		assert.Less(t, away.find.view.projection.rowForHit(away.find.view.hits[away.find.view.selected]), away.vp.YOffset)
	})

	// A draft opened before the filtered rows arrive supersedes their request.
	// Cancelling it must not bring back the rows from before the change.
	for _, editor := range []string{"/", "ctrl+f"} {
		t.Run("cancelling "+editor+" opened over a pending change", func(t *testing.T) {
			shown := setViewerPrefs(t, v, readerPrefs{system: true})
			require.Equal(t, 2, rowsNamed(shown.active, "system needle"))
			// Read from the separator that closes the first answer, which only
			// the live place can restore.
			separator := shown.find.view.projection.transcript.msgRowStart[1] - 1
			shown.vp.SetYOffset(separator)
			reading := shown.findReadingAnchor()
			c := shown.setPrefs(readerPrefs{})
			c, pending := c.nextFindCommand()
			require.NotNil(t, pending)
			c, draft, _ := c.Update(keyMsg(editor))
			c, cancelled, _ := c.Update(keyMsg("esc"))
			for _, cmd := range []tea.Cmd{pending, draft, cancelled} {
				c = settleViewerFind(t, c, cmd)
			}
			require.False(t, c.find.editing)
			require.True(t, c.find.view.plain)
			assert.Equal(t, readerPrefs{}, c.appliedPrefs())
			assert.Equal(t, 1, rowsNamed(c.active, "system needle"), "only the selected occurrence's message")
			assert.Equal(t, want[1], selectedFindPosition(t, c))
			assert.Equal(t, reading, c.findReadingAnchor())
			assert.Equal(t, separator, c.vp.YOffset)
			assert.Equal(t, findWorkID{}, c.find.running)
		})
	}

	// The reader's place is read when the filtered rows apply, so whatever
	// happened while they were being prepared counts.
	held := func(t *testing.T) (viewerModel, tea.Cmd, findHit) {
		t.Helper()
		s := searchViewer(t, findTestViewer(t, short, 70, 8), "needle")
		hit := s.find.view.hits[s.find.view.selected]
		require.Equal(t, 4, s.find.view.projection.rowForHit(hit))
		s = s.setPrefs(readerPrefs{system: true})
		s, pending := s.nextFindCommand()
		require.NotNil(t, pending)
		return s, pending, hit
	}
	onScreen := func(t *testing.T, s viewerModel, hit findHit) {
		t.Helper()
		row := s.find.view.projection.rowForHit(hit)
		require.Equal(t, readerPrefs{system: true}, s.appliedPrefs())
		assert.Equal(t, 7, row)
		assert.True(t, row >= s.vp.YOffset && row < s.vp.YOffset+s.vp.Height, "row %d in [%d, %d)", row, s.vp.YOffset, s.vp.YOffset+s.vp.Height)
		assert.Contains(t, ansi.Strip(s.View()), "[needle] b")
	}
	t.Run("a height change while the rows are prepared", func(t *testing.T) {
		s, pending, hit := held(t)
		s = s.setSize(70, 7)
		require.Equal(t, 5, s.vp.Height)
		s = settleViewerFind(t, s, pending)
		onScreen(t, s, hit)
		assert.Equal(t, 3, s.vp.YOffset, "the occurrence is the last of five rows")
	})
	t.Run("the window shrinks past the occurrence while the rows are prepared", func(t *testing.T) {
		// A resize hid the occurrence. The reader did not scroll away from it.
		s, pending, hit := held(t)
		s = s.setSize(70, 6)
		require.Equal(t, 4, s.vp.Height)
		s = settleViewerFind(t, s, pending)
		onScreen(t, s, hit)
		assert.Equal(t, 4, s.vp.YOffset)
	})
	t.Run("a step while the rows are prepared", func(t *testing.T) {
		for key, position := range map[string]findPosition{"n": want[2], "N": want[0]} {
			c := v.setPrefs(readerPrefs{system: true})
			c, pending := c.nextFindCommand()
			require.NotNil(t, pending)
			c, step, _ := c.Update(keyMsg(key))
			c = settleViewerFind(t, settleViewerFind(t, c, pending), step)
			assert.Equal(t, position, selectedFindPosition(t, c), key)
			requireFindLanding(t, c, position)
			assert.Equal(t, findWorkID{}, c.find.running)
		}
	})
	t.Run("a width change while the rows are prepared", func(t *testing.T) {
		s, pending, hit := held(t)
		s = s.setSize(69, 8)
		s, resized := s.nextFindCommand()
		s = settleViewerFind(t, settleViewerFind(t, s, pending), resized)
		onScreen(t, s, hit)
		assert.Equal(t, s.contentWidth(), s.find.view.projection.width)
	})
	// The separator below a wrapped answer is many rows from its header at one
	// width and fewer at another. That distance must not carry over, whichever
	// of the two changes comes first: a resize follows the selected occurrence.
	for _, first := range []string{"resize", "preference"} {
		t.Run("a preference change and a resize overlap, "+first+" first", func(t *testing.T) {
			wrapped := []vault.TranscriptMessage{
				{Role: vault.RoleAssistant, Body: strings.Repeat("word ", 150)},
				{Role: vault.RoleSystem, Body: "note"},
				{Role: vault.RoleAssistant, Body: strings.Repeat("tail\n\n", 30) + "needle"},
			}
			s := searchViewer(t, findTestViewer(t, wrapped, 40, 8), "needle")
			p := s.find.view.projection
			separator := p.transcript.msgRowStart[2] - 1
			require.Greater(t, separator, 15)
			s.vp.SetYOffset(separator)
			require.Greater(t, p.rowForHit(s.find.view.hits[s.find.view.selected]), separator+s.vp.Height, "the occurrence is far below")
			var cmds [2]tea.Cmd
			for i := range cmds {
				if (i == 0) == (first == "resize") {
					s = s.setSize(120, 8)
				} else {
					s = s.setPrefs(readerPrefs{system: true})
				}
				// The first request holds the worker, so the second waits and
				// starts when the stale result retires.
				s, cmds[i] = s.nextFindCommand()
			}
			require.NotNil(t, cmds[0])
			require.Nil(t, cmds[1])
			s = settleViewerFind(t, s, cmds[0])
			require.Equal(t, readerPrefs{system: true}, s.appliedPrefs())
			require.Equal(t, s.contentWidth(), s.find.view.projection.width)
			hit := s.find.view.hits[s.find.view.selected]
			assert.Equal(t, min(s.find.view.projection.rowForHit(hit), s.vp.maxOffset()), s.vp.YOffset)
		})
	}
	t.Run("scrolling while the rows are prepared", func(t *testing.T) {
		at := findKey(t, v, "k")
		c := at.setPrefs(readerPrefs{system: true})
		c, pending := c.nextFindCommand()
		require.NotNil(t, pending)
		c, _, _ = c.Update(keyMsg("G"))
		require.Equal(t, c.vp.maxOffset(), c.vp.YOffset)
		reading := c.findReadingAnchor()
		c = settleViewerFind(t, c, pending)
		require.Equal(t, readerPrefs{system: true}, c.appliedPrefs())
		assert.Equal(t, reading, c.findReadingAnchor(), "the later scroll is where the reader is")
		assert.Equal(t, c.vp.maxOffset(), c.vp.YOffset)

		// A frame suspended meanwhile resumes from that scroll as well, even
		// when a resize rules out the live place on return.
		c = at.setPrefs(readerPrefs{system: true})
		c, pending = c.nextFindCommand()
		c, _, _ = c.Update(keyMsg("G"))
		reading = c.findReadingAnchor()
		require.Equal(t, 5, reading.message)
		suspended := c.targetSnapshot().frame
		c = settleViewerFind(t, c, pending)
		c = c.setSize(52, 8).restoreTarget(suspended)
		c, cmd := c.nextFindCommand()
		c = settleViewerFind(t, c, cmd)
		require.Equal(t, c.contentWidth(), c.find.view.projection.width)
		assert.Equal(t, 5, c.findReadingAnchor().message)

		// The same holds through a draft opened and cancelled meanwhile.
		c = at.setPrefs(readerPrefs{system: true})
		c, pending = c.nextFindCommand()
		c, _, _ = c.Update(keyMsg("G"))
		reading = c.findReadingAnchor()
		c, draft, _ := c.Update(keyMsg("/"))
		c, cancelled, _ := c.Update(keyMsg("esc"))
		for _, cmd := range []tea.Cmd{pending, draft, cancelled} {
			c = settleViewerFind(t, c, cmd)
		}
		require.Equal(t, readerPrefs{system: true}, c.appliedPrefs())
		assert.Equal(t, reading, c.findReadingAnchor())
	})

	// A restored frame is fitted to the window before its rows are replaced.
	// Its saved place must not be the casualty: four answers of three rows,
	// two hidden notes before the third and one after the last.
	saved := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Body: "alpha needle"}, {Role: vault.RoleAssistant, Body: "beta"},
		{Role: vault.RoleSystem, Body: "note one"}, {Role: vault.RoleSystem, Body: "note two"},
		{Role: vault.RoleAssistant, Body: "gamma"}, {Role: vault.RoleAssistant, Body: "delta"},
		{Role: vault.RoleSystem, Body: "note three"},
	}
	atGamma := func(t *testing.T) viewerModel {
		t.Helper()
		s := findKey(t, searchViewer(t, findTestViewer(t, saved, 70, 8), "needle"), "G")
		require.Equal(t, s.find.view.projection.transcript.msgRowStart[4], s.vp.YOffset, "the third answer leads the last page")
		return s
	}
	gammaOnTop := func(t *testing.T, s viewerModel) {
		t.Helper()
		require.Equal(t, readerPrefs{system: true}, s.appliedPrefs())
		assert.Equal(t, s.find.view.projection.transcript.msgRowStart[4], s.vp.YOffset)
		assert.Equal(t, 4, s.findReadingAnchor().message)
	}
	t.Run("a cancelled draft in a taller window", func(t *testing.T) {
		c := atGamma(t).setPrefs(readerPrefs{system: true})
		c, pending := c.nextFindCommand()
		c, draft, _ := c.Update(keyMsg("/"))
		c = c.setSize(70, 11)
		c, cancelled, _ := c.Update(keyMsg("esc"))
		for _, cmd := range []tea.Cmd{pending, draft, cancelled} {
			c = settleViewerFind(t, c, cmd)
		}
		require.Equal(t, 9, c.vp.Height)
		gammaOnTop(t, c)
	})
	t.Run("a frame restored in a taller window", func(t *testing.T) {
		at := atGamma(t)
		suspended := at.targetSnapshot().frame
		at.prefs = readerPrefs{system: true}
		c := at.setSize(70, 11).restoreTarget(suspended)
		c, cmd := c.nextFindCommand()
		gammaOnTop(t, settleViewerFind(t, c, cmd))
	})
	t.Run("a resize while a restored frame is prepared", func(t *testing.T) {
		at := atGamma(t)
		suspended := at.targetSnapshot().frame
		at.prefs = readerPrefs{system: true}
		c := at.restoreTarget(suspended)
		c, restored := c.nextFindCommand()
		require.NotNil(t, restored)
		c = c.setSize(52, 8)
		c, resized := c.nextFindCommand()
		c = settleViewerFind(t, settleViewerFind(t, c, restored), resized)
		require.Equal(t, c.contentWidth(), c.find.view.projection.width)
		gammaOnTop(t, c)
	})

	t.Run("a result prepared under the old preference is rejected", func(t *testing.T) {
		held, pending, _ := v.Update(keyMsg("n"))
		require.NotNil(t, pending)
		projection := held.find.view.projection
		held = held.setPrefs(readerPrefs{system: true})
		stale := pending()
		held, cmd, _ := held.Update(stale)
		assert.Same(t, projection, held.find.view.projection)
		assert.Equal(t, want[1], selectedFindPosition(t, held))
		held = settleViewerFind(t, held, cmd)
		assert.Equal(t, want[2], selectedFindPosition(t, held), "the requested step survives the change")
		assert.Equal(t, readerPrefs{system: true}, held.appliedPrefs())
		assert.Equal(t, findWorkID{}, held.find.running)
	})

	t.Run("the hidden selection is the detail", func(t *testing.T) {
		d := findKey(t, findKey(t, v, "n"), "n")
		requireFindLanding(t, d, want[3])
		target, offset := d.target, d.vp.YOffset
		d = setViewerPrefs(t, d, readerPrefs{system: true})
		assert.Equal(t, target, d.target)
		assert.Equal(t, offset, d.vp.YOffset)
		require.Len(t, d.parents, 1)
		d = findKey(t, d, "n")
		requireFindLanding(t, d, want[4])
		assert.Equal(t, 2, rowsNamed(d.active, "system needle"), "the owner rows follow the new preference")
	})

	t.Run("a clear still being prepared follows the change", func(t *testing.T) {
		c := resizeTargetViewer(t, v, 48) // the saved normal rows are stale, so the clear is prepared off Update
		c, pending, _ := c.Update(keyMsg("esc"))
		require.NotNil(t, pending)
		require.True(t, c.find.view.plain)
		require.Equal(t, reveal{message: 1, active: true}, c.reveal)
		c = c.setPrefs(readerPrefs{system: true})
		assert.Equal(t, reveal{}, c.reveal, "shown explicitly")
		c, cmd, _ := c.Update(pending())
		require.True(t, c.find.view.plain, "the clear prepared under the old preference is dropped")
		c = settleViewerFind(t, c, cmd)
		require.False(t, c.find.view.plain)
		assert.Equal(t, c.wanted(), c.active.shown)
		assert.Equal(t, 2, rowsNamed(c.active, "system needle"))
		assert.Equal(t, c.active.msgRowStart[1], c.vp.YOffset)
	})

	t.Run("clearing uses the new preference", func(t *testing.T) {
		c := findKey(t, setViewerPrefs(t, v, readerPrefs{system: true}), "esc")
		assert.Equal(t, reveal{}, c.reveal)
		assert.Equal(t, 2, rowsNamed(c.active, "system needle"))
		assert.Equal(t, c.active.msgRowStart[1], c.vp.YOffset)
	})
}

func TestAppVisibilityFollowsReader(t *testing.T) {
	sess, files := sampleSession(t)
	sess.RawJSONL = append(jsonlLines(t, systemLine("main note")), sess.RawJSONL...)
	files[0].RawContent = append(files[0].RawContent, jsonlLines(t, systemLine("sidecar note"))...)
	other := systemSession(t, 1)
	st := &stubStore{sessions: []vault.Session{sess, other}, files: map[string][]vault.File{sess.UUID: files}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	m = appFindResize(t, m, 100, 40)
	m = appFindKey(t, m, "enter")
	require.Equal(t, sess.UUID, m.viewer.sess.UUID)
	require.NotContains(t, ansi.Strip(m.View()), "main note")

	// A sidecar opens under the same preference, and a change made inside it
	// reaches the suspended parent on return.
	m = appFindKey(t, appFindKey(t, m, "]"), "enter")
	require.Equal(t, viewerTargetSidecar, m.viewer.target.kind)
	assert.NotContains(t, ansi.Strip(m.View()), "sidecar note")
	m = appFindKey(t, m, "s")
	assert.Contains(t, ansi.Strip(m.View()), "sidecar note")
	assert.Equal(t, readerPrefs{}, m.viewer.parents[0].active.shown.prefs, "a suspended frame is refreshed on return")
	m = appFindKey(t, m, "q")
	require.Equal(t, viewerTargetMain, m.viewer.target.kind)
	assert.Contains(t, ansi.Strip(m.View()), "main note")
	assert.Equal(t, readerPrefs{system: true}, m.viewer.active.shown.prefs)

	// A parent suspended with a committed search is prepared again as well.
	m.viewer = searchViewer(t, m.viewer, "answer one")
	position := selectedFindPosition(t, m.viewer)
	m = appFindKey(t, appFindKey(t, m, "]"), "enter")
	require.Equal(t, viewerTargetSidecar, m.viewer.target.kind)
	m = appFindKey(t, appFindKey(t, m, "s"), "q")
	require.True(t, m.viewer.find.view.plain)
	assert.Equal(t, position, selectedFindPosition(t, m.viewer))
	assert.Equal(t, readerPrefs{}, m.viewer.appliedPrefs())
	assert.Zero(t, rowsNamed(m.viewer.active, "main note"))
	m = appFindKey(t, appFindKey(t, m, "esc"), "s")
	require.Contains(t, ansi.Strip(m.View()), "main note")

	// It survives leaving the viewer and opening another session.
	m = appFindKey(t, m, "q")
	require.Equal(t, modeList, m.mode)
	m = appFindKey(t, appFindKey(t, m, "down"), "enter")
	require.Equal(t, other.UUID, m.viewer.sess.UUID)
	assert.Contains(t, ansi.Strip(m.View()), "system note 0 needle")
	assert.Contains(t, ansi.Strip(m.View()), "s system on")

	// The list keeps its own binding for the same key.
	m = appFindKey(t, m, "q")
	listed := appFindKey(t, m, "s")
	assert.True(t, listed.list.listOptions.IncludeChildren)
	assert.Equal(t, readerPrefs{system: true}, listed.prefs)
}

// A printable toggle typed into a query or an editor is text.
func TestAppVisibilityKeyIsTextInInputs(t *testing.T) {
	m := visibilityApp(t, systemSession(t, 2), 80, 12)
	typed := appFindKey(t, appFindKey(t, m, "/"), "s")
	assert.Equal(t, "s", typed.viewer.find.input.Value())
	assert.Equal(t, readerPrefs{}, typed.prefs)
	renamed := appFindKey(t, appFindKey(t, m, "e"), "s")
	assert.True(t, strings.HasSuffix(renamed.renameInput.Value(), "s"))
	assert.Equal(t, readerPrefs{}, renamed.prefs)
}

// Raw inspection and a child session suspend the frame. Its reveal and the
// selected occurrence come back, under whatever preference now applies.
func TestAppVisibilityReturns(t *testing.T) {
	t.Run("raw return keeps the hidden selection and the reveal", func(t *testing.T) {
		m := visibilityApp(t, systemSession(t, 3), 80, 12)
		m.viewer = searchViewer(t, m.viewer, "note 1")
		position := selectedFindPosition(t, m.viewer)
		require.Equal(t, vault.RoleSystem, m.viewer.find.view.normal.messages[position.message].Role)
		for _, resize := range []string{"none", "height", "width"} {
			before := m.viewer
			m = openRaw(t, m)
			switch resize {
			case "height":
				m = appFindResize(t, m, m.width, 10)
			case "width":
				m = appFindResize(t, m, 61, 10)
			}
			m = appFindKey(t, m, "esc")
			require.Equal(t, modeView, m.mode)
			assert.Equal(t, position, selectedFindPosition(t, m.viewer))
			requireFindLanding(t, m.viewer, position)
			assert.Equal(t, 1, rowsNamed(m.viewer.active, "system note"))
			assert.Contains(t, ansi.Strip(m.View()), "system [note 1] needle")
			if resize == "none" {
				assert.Equal(t, before.View(), m.viewer.View())
			}
		}
		m = appFindKey(t, m, "esc")
		require.Equal(t, reveal{message: position.message, active: true}, m.viewer.reveal)
		before := m.viewer.View()
		m = appFindKey(t, openRaw(t, m), "esc")
		assert.Equal(t, before, m.viewer.View())
		m = appFindKey(t, appFindResize(t, openRaw(t, m), 55, 12), "esc")
		assert.Equal(t, 1, rowsNamed(m.viewer.active, "system note 1"))
		assert.Equal(t, m.viewer.active.msgRowStart[position.message], m.viewer.vp.YOffset)
	})

	t.Run("a child keeps the preference set in its parent and returns it", func(t *testing.T) {
		parent := codexParentSession(t, codexParentID, codexChildID, 3)
		child := codexChildSession(t, codexChildID, codexParentID)
		m, _ := codexFamilyApp(t, parent, child)
		m = appFindKey(t, m, "enter")
		m = appFindKey(t, appFindKey(t, m, "]"), "enter")
		require.Equal(t, codexChildID, m.viewer.sess.UUID)
		m = appFindKey(t, m, "s")
		assert.Equal(t, readerPrefs{system: true}, m.viewer.prefs)
		m = appFindKey(t, m, "q")
		require.Equal(t, codexParentID, m.viewer.sess.UUID)
		assert.Equal(t, readerPrefs{system: true}, m.viewer.prefs)
		assert.Equal(t, readerPrefs{system: true}, m.viewer.active.shown.prefs)
	})
}

// Reusing prepared rows must give exactly the layout a fresh render gives,
// from and to every filter: each preference, a revealed message, a revealed
// call of a mixed message and a revealed group, over markers, results, edits
// and entries whose prose a call splits, leads or follows, in both display
// orders. Grouped mode adds each tool group opened alone, all of them opened,
// and the reveals inside closed groups. Hidden edits add a revealed edit.
// Hidden commentary adds a revealed run of its prose and its revealed message,
// also where a call splits that prose, and hidden times change every heading.
func TestRefilteredMatchesFreshLayout(t *testing.T) {
	sess, _ := sampleSession(t)
	raw := append(jsonlLines(t, systemLine("leading note")), sess.RawJSONL...)
	raw = append(raw, jsonlLines(t,
		assistantLine("mixed", []map[string]any{textBlock("before the call"), bashUse("t1", "go test ./..."), textBlock("after the call")}),
		toolResultLine(bigBody()),
		systemLine("middle note"),
		assistantLine("led", []map[string]any{bashUse("t2", "ls"), textBlock("after a leading call"), bashUse("t3", "pwd")}),
		toolResultFor("t2", "short result"),
		assistantLine("calls", []map[string]any{bashUse("t4", "true")}),
		assistantLine("fix", []map[string]any{textBlock("fixing it"), {"type": "tool_use", "id": "t5", "name": "Edit",
			"input": map[string]any{"file_path": "/p/a.go", "old_string": "before", "new_string": "after"}}}),
		editResult("t5", "/p/a.go"),
		assistantLine("tail", []map[string]any{textBlock("closing answer")}),
		systemLine("trailing note"))...)
	// Codex shows calls on their own physical lines, around the edit recorded
	// between them, so its elements are not in canonical order.
	codex := codexSession(t, codexParentID, "", "", codexHumanLine("go"), codexPhaseLine("Working.", "commentary"),
		codexExec("a", "before-edit"),
		codexEnv("event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
			"type": "FileChange", "id": "change", "status": "completed",
			"changes": map[string]any{"/p/a": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-before\n+after"}}}}),
		codexExec("b", "after-edit"), codexOutput("a", "first"), codexOutput("b", bigBody()),
		codexExec("code", strings.Repeat("// step\n", 25)+"run();"), codexOutput("code", "script ok"),
		codexAssistantLine("Done."))
	// No decoder gives commentary whose prose a call splits. The layout must
	// hold for it all the same.
	commentary := vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil)
	for i := range commentary {
		commentary[i].Progress = commentary[i].Role == vault.RoleAssistant
	}
	for _, tc := range []struct {
		name     string
		platform vault.Platform
		messages []vault.TranscriptMessage
		calls    int // parts that are calls, the launch included
		groups   int // runs of tool activity
		filters  int
	}{
		{"Claude order", vault.PlatformClaudeCode, vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil), 6, 5, 54},
		{"Claude messages in Codex order", vault.PlatformCodex, vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil), 6, 5, 54},
		{"Codex", vault.PlatformCodex, vault.ParseTranscript(vault.PlatformCodex, codex.RawJSONL, nil), 3, 2, 44},
		{"Claude messages as commentary", vault.PlatformClaudeCode, commentary, 6, 5, 75},
	} {
		platform, messages := tc.platform, tc.messages
		var filters []visibility
		groupedNoEdits := readerPrefs{tools: toolsGrouped, hideEdits: true}
		groupedNoProgress := readerPrefs{tools: toolsGrouped, hideProgress: true}
		for _, prefs := range []readerPrefs{{}, {system: true}, fullTools, {system: true, tools: toolsFull}, groupedTools, {system: true, tools: toolsGrouped},
			hiddenEdits, groupedNoEdits, {system: true, tools: toolsFull, hideEdits: true},
			hiddenProgress, groupedNoProgress, {tools: toolsFull, hideProgress: true, hideTimes: true}, {hideTimes: true}} {
			filters = append(filters, visibility{prefs: prefs})
		}
		calls, edits := 0, 0
		for i, m := range messages {
			if m.Role == vault.RoleSystem || m.Role == vault.RoleTool {
				filters = append(filters, visibility{reveal: reveal{message: i, active: true}})
			}
			if m.Role == vault.RoleTool {
				filters = append(filters, visibility{prefs: groupedTools, reveal: reveal{message: i, active: true}})
			}
			if m.Edit {
				edits++
				filters = append(filters, visibility{prefs: hiddenEdits, reveal: reveal{message: i, active: true}},
					visibility{prefs: groupedNoEdits, reveal: reveal{message: i, active: true}})
			}
			if m.Progress {
				filters = append(filters, visibility{prefs: hiddenProgress, reveal: reveal{message: i, active: true}})
			}
			for part := range m.Parts {
				if m.Parts[part].Call {
					calls++
					filters = append(filters, visibility{reveal: reveal{message: i, part: part + 1, active: true}},
						visibility{prefs: readerPrefs{system: true}, reveal: reveal{message: i, part: part + 1, active: true}},
						visibility{prefs: groupedTools, reveal: reveal{message: i, part: part + 1, active: true}})
				} else if m.Progress {
					filters = append(filters, visibility{prefs: hiddenProgress, reveal: reveal{message: i, part: part + 1, active: true}},
						visibility{prefs: groupedNoProgress, reveal: reveal{message: i, part: part + 1, active: true}})
				}
			}
			if i%3 == 0 && i+2 < len(messages) {
				filters = append(filters, visibility{reveal: reveal{message: i, more: 2, active: true}})
			}
		}
		groups := newTranscriptLayout(platform, messages, visibility{prefs: groupedTools}).groups
		var all *openGroups
		for _, g := range groups {
			all = all.toggled(g.key)
			filters = append(filters, visibility{prefs: groupedTools, opened: (*openGroups)(nil).toggled(g.key)})
		}
		filters = append(filters, visibility{prefs: groupedTools, opened: all},
			visibility{prefs: readerPrefs{system: true}, opened: all}) // remembered and not applied while tools are hidden
		require.Equal(t, tc.calls, calls, tc.name)
		require.Equal(t, 1, edits, tc.name)
		require.Len(t, groups, tc.groups, tc.name)
		require.Len(t, filters, tc.filters, tc.name)
		st := DefaultStyles()
		for _, from := range filters {
			prev := renderTranscript(platform, messages, st, 60, from)
			for _, to := range filters {
				// A layout made from another one paints what a fresh one
				// paints. It also keeps the rows of what it hides, which
				// TestLayoutKeepsHiddenRows checks.
				assert.Equal(t, renderTranscript(platform, messages, st, 60, to), withoutKept(prev.refiltered(st, to)),
					"%s: %+v to %+v", tc.name, from, to)
			}
		}
	}
}

// A global result names a source line. The message recorded on exactly that
// line is shown even when the preferences hide it, by the same reveal a local
// hit gets. An ordinary opening reveals nothing, also at line zero.
func TestViewerJumpRevealsSystemLine(t *testing.T) {
	sess := systemSession(t, 3)
	v := newViewerModel(DefaultStyles(), 80, 8).loadSession(sess, nil)
	line := v.active.messages[4].SourceLine
	require.Equal(t, vault.RoleSystem, v.active.messages[4].Role)
	jumped := v.jumpTo("", line)
	assert.Equal(t, reveal{message: 4, active: true}, jumped.reveal)
	assert.Equal(t, jumped.wanted(), jumped.active.shown)
	assert.Equal(t, 1, rowsNamed(jumped.active, "system note"))
	assert.Equal(t, jumped.active.msgRowStart[4], jumped.vp.YOffset)
	assert.Contains(t, ansi.Strip(jumped.View()), "system note 1 needle")
	assert.Equal(t, readerPrefs{}, jumped.prefs)
	assert.Zero(t, rowsNamed(findKey(t, jumped, "g").active, "system note"), "scrolling away retires it")
	visible := v.jumpTo("", v.active.messages[3].SourceLine)
	assert.Equal(t, reveal{}, visible.reveal)
	assert.Equal(t, visible.active.msgRowStart[3], visible.vp.YOffset)

	// The global index holds a generic attachment that the viewer does not
	// show. A result on its line resolves to the hidden note before it, which
	// is not what the result matched.
	omitted := newViewerModel(DefaultStyles(), 80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		userLine("prompt"), systemLine("unrelated note"),
		map[string]any{"type": "attachment", "message": map[string]any{"role": "user", "content": "indexed attachment"}},
		userLine(strings.Repeat("later\n\n", 20)))}, nil)
	require.Len(t, omitted.active.messages, 3)
	require.Equal(t, 3, omitted.active.messages[2].SourceLine)
	omitted = omitted.jumpTo("", 2)
	assert.Equal(t, reveal{}, omitted.reveal)
	assert.Zero(t, rowsNamed(omitted.active, "unrelated note"))
	assert.Equal(t, omitted.active.msgRowStart[1], omitted.vp.YOffset)

	// Line zero is a line like any other for a result.
	leading := vault.Session{RawJSONL: jsonlLines(t, systemLine("first note"), userLine("prompt"))}
	first := newViewerModel(DefaultStyles(), 80, 8).loadSession(leading, nil)
	assert.Zero(t, rowsNamed(first.active, "first note"), "an ordinary opening")
	first = first.jumpTo("", 0)
	assert.Equal(t, reveal{message: 0, active: true}, first.reveal)
	assert.Contains(t, ansi.Strip(first.View()), "first note")

	// A sidecar result opens its own frame with the same reveal.
	main, files := sampleSession(t)
	files[0].RawContent = append(append(jsonlLines(t, systemLine("sidecar first")), files[0].RawContent...), jsonlLines(t, systemLine("sidecar note"))...)
	side := newViewerModel(DefaultStyles(), 80, 8).loadSession(main, files)
	for line, note := range map[int]string{0: "sidecar first", 3: "sidecar note"} {
		hit := side.jumpTo("xyz", line)
		require.Equal(t, viewerTargetSidecar, hit.target.kind)
		assert.Equal(t, reveal{message: line, active: true}, hit.reveal)
		assert.Equal(t, 1, rowsNamed(hit.active, "sidecar"))
		assert.Contains(t, ansi.Strip(hit.View()), note)
		assert.Equal(t, reveal{}, hit.parents[0].reveal)
	}
	opened := side.openSubagent("xyz", 0)
	assert.Equal(t, reveal{}, opened.reveal, "a marker opens the sidecar without a reveal")
	assert.Zero(t, rowsNamed(opened.active, "sidecar"))
}

func TestAppGlobalResultOnSystemLine(t *testing.T) {
	sess := systemSession(t, 3)
	leading := vault.Session{UUID: "5y5tem04-0000-0000-0000-000000000000",
		RawJSONL: jsonlLines(t, systemLine("first note"), userLine("prompt"))}
	st := &stubStore{sessions: []vault.Session{sess, leading}, files: map[string][]vault.File{},
		results: []vault.SearchResult{
			{SessionUUID: sess.UUID, LineIndex: 4, Role: "system", Snippet: "system [note] 1"},
			{SessionUUID: leading.UUID, LineIndex: 0, Role: "system", Snippet: "first [note]"},
		}}
	m, err := newModel(t.Context(), st, Options{Mode: "search", Query: "note"})
	require.NoError(t, err)
	m = appFindResize(t, m, 80, 12)
	m.search, _ = m.search.Update(searchResultsMsg{seq: m.search.seq, results: st.results})
	found := appFindKey(t, m, "enter")
	require.Equal(t, modeView, found.mode)
	assert.Contains(t, ansi.Strip(found.View()), "system note 1 needle")
	assert.Equal(t, 1, rowsNamed(found.viewer.active, "system note"))
	assert.Equal(t, readerPrefs{}, found.prefs)

	// A result on the first line of its transcript is still a result.
	zero := appFindKey(t, appFindKey(t, m, "down"), "enter")
	require.Equal(t, leading.UUID, zero.viewer.sess.UUID)
	assert.Contains(t, ansi.Strip(zero.View()), "first note")

	// Opening the same sessions from the list reveals nothing.
	listed := appFindKey(t, appFindKey(t, found, "q"), "esc")
	require.Equal(t, modeList, listed.mode)
	for _, keys := range [][]string{{"enter"}, {"down", "enter"}} {
		opened := listed
		for _, key := range keys {
			opened = appFindKey(t, opened, key)
		}
		require.Equal(t, modeView, opened.mode)
		assert.Zero(t, rowsNamed(opened.viewer.active, "note"), opened.viewer.sess.UUID)
	}
}

// A suspended plain frame is prepared again when the preference changed while
// the reader was elsewhere. It comes back on the row they left, even when that
// row is a separator with no source position of its own, and moves only as far
// as an occurrence that was on screen needs.
func TestViewerRestoreKeepsReadingPlace(t *testing.T) {
	_, files := sampleSession(t)
	sess := vault.Session{UUID: "5y5tem03-0000-0000-0000-000000000000", RawJSONL: jsonlLines(t,
		userLine("first prompt"),
		assistantLine("m1", []map[string]any{textBlock(strings.Repeat("context\n\n", 12) + "end"), taskBlock("explore code")}),
		systemLine("main note"),
		userLine("second needle"))}
	for _, tc := range []struct {
		query    string
		onScreen bool // the selected occurrence, from the separator
	}{{"first prompt", false}, {"second needle", true}} {
		t.Run(tc.query, func(t *testing.T) {
			v := searchViewer(t, newViewerModel(DefaultStyles(), 80, 8).loadSession(sess, files), tc.query)
			p := v.find.view.projection
			separator := -1
			for row := v.vp.Height; row < len(p.rows) && separator < 0; row++ {
				if p.rows[row].line < 0 && p.transcript.rows[row] == "" {
					separator = row
				}
			}
			require.Greater(t, separator, 0, "the long answer ends below the first window")
			v.vp.SetYOffset(separator)
			require.Equal(t, separator, v.vp.YOffset)
			hit := v.find.view.hits[v.find.view.selected]
			before := p.rowForHit(hit)
			require.Equal(t, tc.onScreen, before >= separator && before < separator+v.vp.Height)

			side := v.openSubagent("xyz", 0).setPrefs(readerPrefs{system: true})
			require.Equal(t, viewerTargetSidecar, side.target.kind)
			back := findKey(t, side, "q")
			require.Equal(t, viewerTargetMain, back.target.kind)
			require.True(t, back.find.view.plain)
			assert.Equal(t, readerPrefs{system: true}, back.appliedPrefs())
			assert.Equal(t, 1, rowsNamed(back.active, "main note"))
			if !tc.onScreen {
				assert.Equal(t, separator, back.vp.YOffset)
				assert.Empty(t, back.active.rows[back.vp.YOffset])
				return
			}
			after := back.find.view.projection.rowForHit(hit)
			require.Equal(t, before+3, after, "the note now sits between the separator and the occurrence")
			assert.Equal(t, after-back.vp.Height+1, back.vp.YOffset, "the occurrence is the last row on screen")
		})
	}
}
