package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	wheelUp   = tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp}
	wheelDown = tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown}
)

// roll sends wheel steps through the root, as the program does.
func roll(t *testing.T, m Model, steps ...tea.MouseMsg) Model {
	t.Helper()
	for _, step := range steps {
		next, cmd := m.Update(step)
		m = settleAppFind(t, next.(Model), cmd)
	}
	return m
}

// manyResults are results whose snippets name their position.
func manyResults(n int) []vault.SearchResult {
	results := make([]vault.SearchResult, n)
	for i := range results {
		results[i] = vault.SearchResult{SessionUUID: fmt.Sprintf("hit%05d", i), Role: "user", LineIndex: i, Snippet: fmt.Sprintf("result-%02d", i)}
	}
	return results
}

// resultsApp is the search screen over n results in a window.
func resultsApp(t *testing.T, n, width, height int) Model {
	t.Helper()
	m, err := newModel(t.Context(), &stubStore{results: manyResults(n)}, Options{Mode: "search", Query: "result"})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m = next.(Model)
	next, _ = m.Update(searchResultsMsg{seq: m.search.seq, results: manyResults(n)})
	return next.(Model)
}

// paintedResults are the positions of the results on screen, in order.
func paintedResults(m Model) []int {
	var out []int
	for _, row := range strings.Split(ansi.Strip(m.View()), "\n") {
		if _, at, ok := strings.Cut(row, "result-"); ok {
			var i int
			if _, err := fmt.Sscanf(at, "%02d", &i); err == nil {
				out = append(out, i)
			}
		}
	}
	return out
}

func span(from, to int) []int {
	out := make([]int, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// The window over the global results follows the selection, whichever way it
// moves, and moves only as far as it has to.
func TestSearchResultsWindowFollowsTheSelection(t *testing.T) {
	m := resultsApp(t, 20, 120, 12) // eight results fit
	require.Equal(t, span(0, 8), paintedResults(m))
	m = press(t, m, "down", "down", "down", "down", "down", "down", "down")
	assert.Equal(t, 7, m.search.cursor)
	assert.Equal(t, span(0, 8), paintedResults(m), "the last row on screen needs no scroll")
	m = press(t, m, "down")
	assert.Equal(t, span(1, 9), paintedResults(m))
	for range 20 {
		m = press(t, m, "down")
	}
	assert.Equal(t, 19, m.search.cursor)
	assert.Equal(t, span(12, 20), paintedResults(m))
	m = press(t, m, "up", "up", "up")
	assert.Equal(t, 16, m.search.cursor)
	assert.Equal(t, span(12, 20), paintedResults(m), "the selection moves within the window")

	// The wheel goes three rows a step and stops at both ends.
	m = roll(t, m, wheelUp, wheelUp)
	assert.Equal(t, 10, m.search.cursor)
	assert.Equal(t, span(10, 18), paintedResults(m))
	m = roll(t, m, wheelUp, wheelUp, wheelUp, wheelUp)
	assert.Zero(t, m.search.cursor)
	assert.Equal(t, span(0, 8), paintedResults(m))
	m = roll(t, m, wheelDown, wheelDown, wheelDown)
	assert.Equal(t, 9, m.search.cursor)
	assert.Equal(t, span(2, 10), paintedResults(m))
	assert.Equal(t, "result", m.search.input.Value(), "no wheel step edits the query")

	// The selection stays on screen at every size, and with a status below.
	for height := 24; height >= 5; height-- {
		next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: height})
		m = next.(Model)
		for _, shown := range []Model{m, m.withStatus("copy requested")} {
			assert.Contains(t, paintedResults(shown), 9, "height %d, status %q", height, shown.status)
			assert.LessOrEqual(t, len(strings.Split(shown.View(), "\n")), height, "status %q", shown.status)
		}
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m = next.(Model)
	assert.Equal(t, span(0, 20), paintedResults(m), "a window that holds them all shows them all")

}

// Enter opens the highlighted result of a scrolled window on its line, and the
// reader returns to the same window.
func TestSearchResultsWindowOpensTheHighlightedResult(t *testing.T) {
	m := wheelViewerApp(t, 12)
	results := manyResults(20)
	for i := range results {
		results[i].SessionUUID, results[i].LineIndex = m.viewer.sess.UUID, 2*i
	}
	m = press(t, m, "q", "/")
	require.Equal(t, modeSearch, m.mode)
	m.search.input.SetValue("question")
	next, _ := m.Update(searchResultsMsg{seq: m.search.seq, results: results})
	m = roll(t, next.(Model), wheelDown, wheelDown, wheelDown, wheelDown)
	require.Equal(t, 12, m.search.cursor)
	require.Equal(t, span(5, 13), paintedResults(m))

	opened := appFindKey(t, m, "enter")
	require.Equal(t, modeView, opened.mode)
	top, ok := opened.viewer.currentMessage()
	require.True(t, ok)
	assert.Equal(t, "question 12 about timeouts", top.Body)
	assert.Equal(t, m.View(), appFindKey(t, opened, "q").View())
}

// New results start at the first one. A refresh after a metadata edit keeps
// the selection, and with it the window.
func TestSearchResultsWindowAfterNewResults(t *testing.T) {
	scrolled := roll(t, resultsApp(t, 20, 120, 12), wheelDown, wheelDown, wheelDown, wheelDown)
	require.Equal(t, 12, scrolled.search.cursor)
	require.Equal(t, span(5, 13), paintedResults(scrolled))

	typed, _ := scrolled.search.scheduleSearch()
	typed, _ = typed.Update(searchResultsMsg{seq: typed.seq, results: manyResults(20)})
	fresh := scrolled
	fresh.search = typed
	assert.Zero(t, fresh.search.cursor)
	assert.Equal(t, span(0, 8), paintedResults(fresh))

	refreshed, _ := scrolled.search.refresh("saved, refresh failed")
	refreshed, _ = refreshed.Update(searchResultsMsg{seq: refreshed.seq, results: manyResults(20)})
	kept := scrolled
	kept.search = refreshed
	assert.Equal(t, 12, kept.search.cursor)
	assert.Equal(t, span(5, 13), paintedResults(kept))

	// Fewer results than before, without the selected one.
	refreshed, _ = scrolled.search.refresh("saved, refresh failed")
	refreshed, _ = refreshed.Update(searchResultsMsg{seq: refreshed.seq, results: manyResults(3)})
	kept.search = refreshed
	assert.Equal(t, span(0, 3), paintedResults(kept))

	empty := roll(t, resultsApp(t, 0, 120, 12), wheelDown, wheelUp)
	assert.Zero(t, empty.search.cursor)
	_, ok := empty.search.selected()
	assert.False(t, ok)
}

// listApp is the session list over n sessions.
func listApp(t *testing.T, n int) Model {
	t.Helper()
	sessions := make([]vault.Session, n)
	for i := range sessions {
		sess, _ := sampleSession(t)
		sess.UUID, sess.Title = fmt.Sprintf("session-%05d", i), fmt.Sprintf("title-%02d", i)
		sessions[i] = sess
	}
	m, err := newModel(t.Context(), &stubStore{sessions: sessions}, Options{})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	return next.(Model)
}

// A wheel step moves the list by one session, which is three rows high, over
// its pages and also while the finder is edited.
func TestWheelMovesTheList(t *testing.T) {
	m := listApp(t, 12)
	selected := func(m Model) string {
		sess, ok := m.list.selected()
		require.True(t, ok)
		assert.Contains(t, ansi.Strip(m.View()), sess.Title, "the selection is on screen")
		return sess.Title
	}
	require.Equal(t, "title-00", selected(m))
	assert.Equal(t, "title-00", selected(roll(t, m, wheelUp)))
	for i := 1; i <= 14; i++ {
		m = roll(t, m, wheelDown)
		assert.Equal(t, fmt.Sprintf("title-%02d", min(i, 11)), selected(m))
	}
	assert.Equal(t, "title-10", selected(roll(t, m, wheelUp)))

	m = appFindKey(t, listApp(t, 12), "f")
	m = appFindKey(t, m, "1")
	require.True(t, m.list.filtering)
	before := selected(m)
	m = roll(t, m, wheelDown)
	assert.NotEqual(t, before, selected(m))
	assert.Equal(t, "1", m.list.filterValue())
}

func TestWheelScrollsRaw(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 10})
	m = openRaw(t, next.(Model))
	m = press(t, m, "l")
	pan := m.raw.xOffset
	m = roll(t, m, wheelDown, wheelDown)
	assert.Equal(t, 6, m.raw.vp.YOffset)
	m = roll(t, m, wheelUp)
	assert.Equal(t, 3, m.raw.vp.YOffset)
	m = roll(t, m, wheelUp, wheelUp)
	assert.Zero(t, m.raw.vp.YOffset)
	assert.Equal(t, pan, m.raw.xOffset)
	bottom := press(t, m, "G")
	assert.Equal(t, bottom.View(), roll(t, bottom, wheelDown).View())
}

// wheelViewerApp opens a transcript of more rows than the window holds.
func wheelViewerApp(t *testing.T, height int) Model {
	t.Helper()
	sess, files := sampleSession(t)
	var lines []map[string]any
	for i := range 30 {
		lines = append(lines, userLine(fmt.Sprintf("question %02d about timeouts", i)),
			assistantLine(fmt.Sprintf("m%d", i), []map[string]any{textBlock(fmt.Sprintf("answer %02d", i))}))
	}
	sess.RawJSONL = jsonlLines(t, lines...)
	m, err := newModel(t.Context(), &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{sess.UUID: files}},
		Options{Mode: "view", SessionID: sess.UUID})
	require.NoError(t, err)
	return appFindResize(t, m, 100, height)
}

// The wheel belongs to what stands on top in the viewer: the transcript, a
// committed search, the picker or an overlay. Nothing behind it moves.
func TestWheelInTheViewer(t *testing.T) {
	m := wheelViewerApp(t, 12)
	require.Equal(t, 3, roll(t, m, wheelDown).viewer.vp.YOffset)
	m = roll(t, m, wheelDown, wheelDown, wheelUp)
	require.Equal(t, 3, m.viewer.vp.YOffset)

	t.Run("committed search", func(t *testing.T) {
		found := m
		found.viewer = searchViewer(t, m.viewer, "answer")
		at, selected := found.viewer.vp.YOffset, found.viewer.find.view.selected
		got := roll(t, found, wheelDown)
		assert.Equal(t, at+3, got.viewer.vp.YOffset)
		assert.Equal(t, selected, got.viewer.find.view.selected)
	})
	t.Run("search draft", func(t *testing.T) {
		draft := m
		draft.viewer = typeKeys(t, findKey(t, m.viewer, "/"), "answer")
		got := roll(t, draft, wheelDown, wheelUp, wheelUp)
		assert.Equal(t, draft.View(), got.View())
		assert.Equal(t, "answer", got.viewer.find.input.Value())
		assert.Equal(t, m.View(), appFindKey(t, got, "esc").View())
	})
	t.Run("picker", func(t *testing.T) {
		picking := m
		picking.viewer = typeKeys(t, findKey(t, m.viewer, "ctrl+f"), "answer")
		got := roll(t, picking, wheelDown, wheelDown, wheelDown, wheelDown)
		assert.Equal(t, 12, got.viewer.find.picker.cursor)
		assert.Regexp(t, `(?m)^> .*answer 12`, ansi.Strip(got.View()))
		got = roll(t, got, wheelUp)
		assert.Equal(t, 9, got.viewer.find.picker.cursor)
		assert.Equal(t, "answer", got.viewer.find.input.Value())
		assert.Equal(t, m.View(), appFindKey(t, got, "esc").View())

		// The rows of an earlier query take no step, as they take no arrow.
		held := findKeyHeld(t, picking.viewer, "x")
		require.NotEqual(t, held.find.id(), held.find.applied)
		stepped, _, _ := held.Update(wheelDown)
		assert.Zero(t, stepped.find.picker.cursor)
	})
	t.Run("outline", func(t *testing.T) {
		open := appFindKey(t, m, "o")
		first := open.viewer.outline.cursor
		got := roll(t, open, wheelDown, wheelDown, wheelDown, wheelDown)
		assert.Equal(t, first+12, got.viewer.outline.cursor)
		assert.Regexp(t, fmt.Sprintf(`(?m)^> %d  question %02d`, first+13, first+12), ansi.Strip(got.View()))
		assert.Equal(t, m.viewer.vp, got.viewer.vp)
		assert.Equal(t, m.View(), appFindKey(t, got, "esc").View())
		end := roll(t, got, wheelDown, wheelDown, wheelDown, wheelDown, wheelDown, wheelDown, wheelDown)
		assert.Equal(t, 29, end.viewer.outline.cursor)
		// The step is the reader's choice, which a query keeps.
		chosen := appFindKey(t, appFindKey(t, got, "q"), "backspace")
		assert.Equal(t, got.viewer.outline.cursor, chosen.viewer.outline.cursor)
		onTarget(t, appFindKey(t, got, "enter").viewer, jumpPrompt, m.viewer.targets.prompts[first+12])
	})
	t.Run("help", func(t *testing.T) {
		open := appFindKey(t, m, "?")
		got := roll(t, open, wheelDown, wheelDown, wheelUp)
		assert.Equal(t, 3, got.viewer.helpTop)
		assert.Equal(t, appFindKey(t, appFindKey(t, appFindKey(t, open, "j"), "j"), "j").View(), got.View())
		assert.Equal(t, open.View(), roll(t, got, wheelUp, wheelUp).View())
		end := appFindKey(t, open, "G")
		assert.Equal(t, end.View(), roll(t, end, wheelDown).View())
		assert.Equal(t, m.viewer.vp, got.viewer.vp)
		assert.Equal(t, m.View(), appFindKey(t, got, "esc").View())
	})
}

// The editors of a title and of a project stand over every screen, which
// keeps its place and its selection while one is open.
func TestWheelStopsAtTheMetadataEditor(t *testing.T) {
	screens := map[string]struct {
		app  Model
		keys []string
	}{
		"list":   {listApp(t, 12), []string{"e", "ctrl+g"}},
		"search": {resultsApp(t, 20, 120, 12), []string{"ctrl+e"}},
		"view":   {wheelViewerApp(t, 12), []string{"e", "ctrl+g"}},
	}
	// Without styling a highlighted result looks like any other, so the places
	// are compared as well as the frames.
	place := func(m Model) [4]int {
		return [4]int{m.list.list.Index(), m.search.cursor, m.search.top, m.viewer.vp.YOffset}
	}
	for name, screen := range screens {
		for _, key := range screen.keys {
			t.Run(name+" "+key, func(t *testing.T) {
				require.NotEqual(t, place(screen.app), place(roll(t, screen.app, wheelDown)), "the wheel moves the screen itself")
				open := appFindKey(t, screen.app, key)
				require.True(t, open.renaming)
				before, text := open.View(), open.renameInput.Value()
				got := roll(t, open, wheelDown, wheelDown, wheelUp)
				assert.Equal(t, before, got.View())
				assert.Equal(t, place(open), place(got))
				assert.Equal(t, text, got.renameInput.Value())
				got.renamePending = true
				assert.Equal(t, place(open), place(roll(t, got, wheelDown)), "also while the edit is being saved")
			})
		}
	}
}

// The deletion review scrolls its preview. The list behind it keeps its
// selection, and a step neither confirms nor cancels anything.
func TestWheelInTheDeletionReview(t *testing.T) {
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = fmt.Sprintf("delete%02d-aaaa-4000-8000-000000000001", i)
	}
	m, st := deletionApp(t, true, ids...)
	m = press(t, m, "a")
	selected, _ := m.list.selected()
	preparing, prepare := deleteStep(m, keyMsg("x"))
	require.Equal(t, deletePreparing, preparing.deletion.phase)
	assert.Equal(t, preparing.View(), roll(t, preparing, wheelDown).View())

	m, _ = deleteStep(preparing, prepare())
	require.Equal(t, deleteReady, m.deletion.phase)
	m, _ = deleteStep(m, tea.WindowSizeMsg{Width: 90, Height: 10})
	down := roll(t, m, wheelDown, wheelDown)
	assert.Equal(t, 6, down.deletion.vp.YOffset)
	assert.Equal(t, press(t, m, "down", "down", "down").View(), roll(t, down, wheelUp).View())
	assert.Equal(t, deleteReady, down.deletion.phase)
	behind, _ := down.list.selected()
	assert.Equal(t, selected.UUID, behind.UUID)

	applying, apply := deleteStep(down, keyMsg("y"))
	require.Equal(t, deleteApplying, applying.deletion.phase)
	assert.Equal(t, 6, roll(t, applying, wheelDown).deletion.vp.YOffset)
	require.NotNil(t, apply)
	assert.Zero(t, st.applies)
}

// Only a plain vertical wheel step means anything yet: a click, a drag, a
// horizontal step and a shifted one leave every screen as it is.
func TestOtherMouseEventsDoNothing(t *testing.T) {
	m := wheelViewerApp(t, 12)
	screens := map[string]Model{
		"list": listApp(t, 12), "search": resultsApp(t, 20, 120, 12), "view": m,
		"outline": appFindKey(t, m, "o"), "help": appFindKey(t, m, "?"),
	}
	events := map[string]tea.MouseMsg{
		"press":       {X: 3, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft},
		"release":     {X: 3, Y: 4, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft},
		"drag":        {X: 3, Y: 5, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft},
		"wheel right": {Action: tea.MouseActionPress, Button: tea.MouseButtonWheelRight},
		"wheel end":   {Action: tea.MouseActionRelease, Button: tea.MouseButtonWheelDown},
		"shift":       {Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown, Shift: true},
	}
	for name, screen := range screens {
		for event, msg := range events {
			next, cmd := screen.Update(msg)
			assert.Nil(t, cmd, "%s: %s", name, event)
			assert.Equal(t, screen.View(), next.View(), "%s: %s", name, event)
			assert.Equal(t, screen.search.cursor, next.(Model).search.cursor, "%s: %s", name, event)
		}
	}
}

// Mouse reporting is a program option. Until the mouse milestone is complete
// no invocation asks for it, and --no-mouse keeps it off when one does. The
// terminal is given back as it was found.
func TestProgramMouseReporting(t *testing.T) {
	const on, off = "\x1b[?1002h", "\x1b[?1002l"
	run := func(t *testing.T, mode string, opts Options, capture bool) string {
		t.Helper()
		sess, files := sampleSession(t)
		opts.Mode, opts.SessionID, opts.Query = mode, sess.UUID, "timeouts"
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		m, err := newModel(ctx, &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{sess.UUID: files}}, opts)
		require.NoError(t, err)
		screen, err := os.CreateTemp(t.TempDir(), "screen")
		require.NoError(t, err)
		defer screen.Close()
		m.deleteOutput.File = screen
		options := append(programOptions(ctx, m, opts, capture), tea.WithInput(nil), tea.WithoutSignalHandler())
		program := tea.NewProgram(m, options...)
		go program.Send(keyMsg("ctrl+c"))
		_, err = program.Run()
		require.NoError(t, err)
		written, err := os.ReadFile(screen.Name())
		require.NoError(t, err)
		return string(written)
	}
	for _, mode := range []string{"list", "search", "view"} {
		t.Run(mode, func(t *testing.T) {
			captured := run(t, mode, Options{}, true)
			require.Contains(t, captured, on)
			assert.Greater(t, strings.LastIndex(captured, off), strings.LastIndex(captured, on), "the terminal gets its mouse back")
			assert.NotContains(t, run(t, mode, Options{NoMouse: true}, true), on)
			assert.NotContains(t, run(t, mode, Options{}, captureMouse), on, "reserved for Task 22")
		})
	}
}
