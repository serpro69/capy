package tui

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hiddenProgress are the preferences of a reader that hid the commentary.
var hiddenProgress = readerPrefs{hideProgress: true}

// codexPhaseLine is a Codex assistant message with an explicit phase.
func codexPhaseLine(text string, phase any) map[string]any {
	line := codexAssistantLine(text)
	line["payload"].(map[string]any)["phase"] = phase
	return line
}

// The texts of progressSession, by what the reader may hide.
var (
	progressCommentary = []string{"Checking the handlers.", "Now the tests."}
	progressAnswers    = []string{"Planning ahead.", "The handlers share one check.", "Anything else?"}
	progressCalls      = []string{"→ exec grep -r validate", "→ exec go test ./..."}
)

// progressSession is a Codex session with two commentary messages that each
// run a command, and three answers: one of an unknown phase, a final one and
// one that records no phase. Messages: the prompt at 0, the commentary entries
// at 1 and 3, their results at 2 and 4, the answers from 5.
func progressSession(t *testing.T) vault.Session {
	t.Helper()
	return codexSession(t, codexParentID, "", "Progress",
		codexHumanLine("simplify the middleware"),
		codexPhaseLine(progressCommentary[0], "commentary"),
		codexExec("a", "grep -r validate"), codexOutput("a", "first output"),
		codexPhaseLine(progressCommentary[1], "commentary"),
		codexExec("b", "go test ./..."), codexOutput("b", "second output"),
		codexPhaseLine(progressAnswers[0], "planning"),
		codexPhaseLine(progressAnswers[1], "final_answer"),
		codexAssistantLine(progressAnswers[2]))
}

func progressViewer(t *testing.T, prefs readerPrefs, width, height int) viewerModel {
	t.Helper()
	v := newViewerModel(DefaultStyles(), width, height)
	v.prefs = prefs
	v = v.loadSession(progressSession(t), nil)
	v.find.ctx = t.Context()
	return reflowed(t, v)
}

// withoutProgress removes from the rows of a layout that shows commentary what
// p removes in a tool mode. Where a call keeps its entry on screen, that is the
// note alone. Where nothing else of the entry is shown, the blank row that
// separated it from the next message goes with it. Where a group header stands
// below the note, the blank row between that note and a header above it goes:
// the two headers then follow one another.
func withoutProgress(t *testing.T, rows []string, mode toolMode) []string {
	t.Helper()
	var out []string
	removed := 0
	for i := 0; i < len(rows); i++ {
		if !slices.Contains(progressCommentary, rows[i]) {
			out = append(out, rows[i])
			continue
		}
		removed++
		switch last := len(out) - 1; {
		case mode == toolsHidden:
			require.Empty(t, rows[i+1])
			i++
		case mode == toolsGrouped && last > 0 && out[last] == "" && strings.HasPrefix(out[last-1], "▸"):
			out = out[:last]
		}
	}
	require.Equal(t, len(progressCommentary), removed)
	return out
}

// An opening shows commentary. p hides its prose and shows it again in each
// tool mode, and nothing else: no call, no result, no answer of another phase
// and no group.
func TestAppProgressPreference(t *testing.T) {
	m := visibilityApp(t, progressSession(t), 100, 60)
	for _, mode := range []toolMode{toolsHidden, toolsGrouped, toolsFull} {
		require.Equal(t, readerPrefs{tools: mode}, m.prefs)
		shown, layout := ansi.Strip(m.View()), m.viewer.active
		assert.Contains(t, shown, "t tools "+mode.label()+" · p progress on · ")
		for _, text := range slices.Concat(progressCommentary, progressAnswers) {
			assert.Equal(t, 1, strings.Count(shown, text), "%q", text)
		}

		m = appFindKey(t, m, "p")
		require.Equal(t, readerPrefs{tools: mode, hideProgress: true}, m.prefs)
		hidden := ansi.Strip(m.View())
		assert.Contains(t, hidden, "t tools "+mode.label()+" · p progress off · ")
		for _, text := range progressCommentary {
			assert.NotContains(t, hidden, text)
		}
		for _, text := range progressAnswers {
			assert.Equal(t, 1, strings.Count(hidden, text), "only explicit commentary is progress: %q", text)
		}
		for _, call := range progressCalls {
			assert.Equal(t, strings.Count(shown, call), strings.Count(hidden, call), "%s: hiding commentary hides no call", mode.label())
		}
		assert.Equal(t, withoutProgress(t, stripRows(layout.rows), mode), stripRows(m.viewer.active.rows), "%s: no other row changes", mode.label())
		assert.Equal(t, layout.markers, m.viewer.active.markers)
		assert.Equal(t, groupHeaders(layout), groupHeaders(m.viewer.active), "a filter changes no group")
		// The rows are those of a fresh layout. The hidden notes keep theirs
		// aside for the next p.
		assert.Equal(t, renderTranscript(vault.PlatformCodex, m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: m.prefs}), withoutKept(m.viewer.active))
		require.Len(t, m.viewer.active.msgRowStart, len(m.viewer.active.messages), "the canonical scope stays complete")

		m = appFindKey(t, m, "p")
		assert.Equal(t, shown, ansi.Strip(m.View()))
		assert.Equal(t, layout, m.viewer.active)
		m = appFindKey(t, m, "t")
	}

	// A printable toggle typed into a query or an editor is text. That holds
	// for the rendering mode's key too, where the build binds it.
	for _, key := range []string{"p", "T", "m"} {
		typed := appFindKey(t, appFindKey(t, m, "/"), key)
		assert.Equal(t, key, typed.viewer.find.input.Value())
		assert.Equal(t, readerPrefs{}, typed.prefs)
		picked := appFindKey(t, appFindKey(t, m, "ctrl+f"), key)
		assert.Equal(t, key, picked.viewer.find.input.Value(), "the fuzzy picker takes it as well")
		assert.Equal(t, readerPrefs{}, picked.prefs)
		renamed := appFindKey(t, appFindKey(t, m, "e"), key)
		assert.True(t, strings.HasSuffix(renamed.renameInput.Value(), key))
		assert.Equal(t, readerPrefs{}, renamed.prefs)
	}
}

// p and T are the invocation's preferences: set inside a child session, they
// reach the suspended parent on return and the next session the reader opens.
func TestAppProgressAndTimesFollowReader(t *testing.T) {
	lines := append([]map[string]any{codexHumanLine("please review"), codexPhaseLine("Spawning a reviewer.", "commentary")},
		codexSpawnLines("spawn", codexChildID)...)
	parent := codexSession(t, codexParentID, "", "Parent review", append(lines, codexAssistantLine("Reviewed."))...)
	child := codexSession(t, codexChildID, codexParentID, "Boole · code-reviewer",
		codexPhaseLine("Reading the commit.", "commentary"), codexAssistantLine("child findings"))
	m, _ := codexFamilyApp(t, parent, child)
	m = appFindKey(t, appFindResize(t, m, 100, 40), "enter")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	screen := ansi.Strip(m.View())
	requireInOrder(t, screen, glyphProgress+" Spawning a reviewer.", fixtureTime)
	assert.Contains(t, screen, "p progress on · ")

	m = appFindKey(t, appFindKey(t, m, "]"), "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	requireInOrder(t, ansi.Strip(m.View()), glyphProgress+" Reading the commit.", fixtureTime, glyphAnswer+" child findings", fixtureTime)
	m = appFindKey(t, appFindKey(t, m, "p"), "T")
	want := readerPrefs{hideProgress: true, hideTimes: true}
	require.Equal(t, want, m.prefs)
	hidden := func(m Model, commentary, answer string) {
		t.Helper()
		screen := ansi.Strip(m.View())
		assert.NotContains(t, screen, commentary)
		assert.NotContains(t, screen, fixtureTime)
		assert.Contains(t, screen, answer)
		assert.Contains(t, screen, "p progress off · ")
		assert.Equal(t, want, m.viewer.active.shown.prefs)
	}
	hidden(m, "Reading the commit.", "child findings")

	// A suspended frame is refreshed on return.
	m = appFindKey(t, m, "q")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	hidden(m, "Spawning a reviewer.", "Reviewed.")

	// Back in the list, the next opening is laid out under them.
	m = appFindKey(t, appFindKey(t, m, "q"), "enter")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	hidden(m, "Spawning a reviewer.", "Reviewed.")
	m = appFindKey(t, appFindKey(t, m, "T"), "p")
	assert.Equal(t, readerPrefs{}, m.prefs)
	requireInOrder(t, ansi.Strip(m.View()), glyphProgress+" Spawning a reviewer.", fixtureTime)
}

// The hint and the empty state name p only where it changes the rows.
func TestViewerProgressHintNeedsCommentary(t *testing.T) {
	// Claude records no phase: its prose is never progress.
	sess, files := sampleSession(t)
	prose := newViewerModel(DefaultStyles(), 120, 20).loadSession(sess, files)
	assert.NotContains(t, ansi.Strip(prose.View()), "p progress")
	assert.False(t, prose.active.hasProgress)
	assert.Equal(t, prose.active.rows, prose.setPrefs(hiddenProgress).active.rows)
	tools := newViewerModel(DefaultStyles(), 120, 20).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		assistantLine("a1", []map[string]any{bashUse("b1", "go build ./...")}), toolResultFor("b1", "build ok"))}, nil)
	screen := ansi.Strip(tools.setPrefs(hiddenProgress).View())
	assert.Contains(t, screen, "no visible messages · t shows tool calls")
	assert.NotContains(t, screen, "p shows progress", "p brings no row back here")

	// A transcript of commentary and its call shows nothing once both are
	// hidden. Each toggle that brings a row back is named, in the order of the
	// hint.
	only := codexSession(t, codexParentID, "", "", codexPhaseLine("Checking.", "commentary"), codexExec("a", "ls"), codexOutput("a", "listing"))
	v := newViewerModel(DefaultStyles(), 120, 20).loadSession(only, nil)
	assert.Contains(t, ansi.Strip(v.View()), "t tools off · p progress on · ")
	assert.NotContains(t, ansi.Strip(v.View()), "no visible messages")
	v = v.setPrefs(hiddenProgress)
	screen = ansi.Strip(v.View())
	assert.Contains(t, screen, "no visible messages · t shows tool calls · p shows progress")
	assert.Contains(t, screen, "t tools off · p progress off · ")
	assert.Empty(t, v.active.rows)
	_, ok := v.copyText()
	assert.False(t, ok, "an empty view has nothing to copy")
	v = v.setPrefs(readerPrefs{tools: toolsFull, hideProgress: true})
	screen = ansi.Strip(v.View())
	assert.NotContains(t, screen, "no visible messages")
	assert.NotContains(t, screen, "Checking.")
	assert.Equal(t, []string{"→ exec ls", "", "▌ Tool result" + fixtureClock}, stripRows(v.active.rows[:3]), "the call leads its entry in place of the hidden prose")
}

// No decoder gives one transcript both commentary and system messages: Codex
// decodes no system message and Claude no phase. The order of their hints is
// fixed all the same: tools, edits, progress, system.
func TestViewerProgressHintOrder(t *testing.T) {
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Progress: true, Body: "Checking.\n→ Bash ls", Parts: []vault.TranscriptPart{{Start: 0, End: 9}, {Start: 10, End: 21, Call: true, Name: "Bash"}}},
		{Role: vault.RoleTool, Edit: true, Collapsed: true, ToolSummary: "Edit /p/a.go (+1 −1)", Body: "+after"},
		{Role: vault.RoleSystem, Body: "away note"},
	}
	v := newViewerModel(DefaultStyles(), 160, 12)
	v.ready = true
	v = v.setActive(renderTranscript(vault.PlatformClaudeCode, messages, v.styles, 159, visibility{}), 0)
	assert.Contains(t, ansi.Strip(v.View()), "t tools off · d edits on · p progress on · s system off · ")
	v = v.setPrefs(readerPrefs{hideEdits: true, hideProgress: true})
	screen := ansi.Strip(v.View())
	assert.Contains(t, screen, "t tools off · d edits off · p progress off · s system off · ")
	assert.Contains(t, screen, "no visible messages · t shows tool calls · d shows edits · p shows progress · s shows system messages")
}

// Hidden commentary still ends a run of tool activity. In grouped mode the
// headers of two runs then follow one another, and each opens on its own
// members.
func TestViewerHiddenProgressBetweenGroups(t *testing.T) {
	v := progressViewer(t, groupedTools, 80, 30)
	header := "▸ 1 tool call · 1 command" + expandHint
	require.Equal(t, []string{header, header}, groupHeaders(v.active))
	requireInOrder(t, ansi.Strip(v.active.content()), progressCommentary[0], header, progressCommentary[1], header, progressAnswers[0])

	hidden := v.setPrefs(readerPrefs{tools: toolsGrouped, hideProgress: true})
	assert.Equal(t, []string{header, header}, groupHeaders(hidden.active), "the hidden commentary still ends the first run")
	first := hidden.active.rowForMarker(0)
	assert.Equal(t, []string{"", header, header, "", progressAnswers[0]}, stripRows(hidden.active.rows[first-1:first+4]),
		"nothing of the commentary is painted between the two headers, and a blank row ends the activity")

	for group, call := range progressCalls {
		open := findKey(t, focusGroup(t, hidden, group), "enter")
		content := ansi.Strip(open.active.content())
		assert.Contains(t, content, call)
		assert.NotContains(t, content, progressCalls[1-group])
		assert.NotContains(t, content, progressCommentary[group], "an open group shows its members, not the prose of their entry")
		assert.Equal(t, hidden.active.rowForMarker(group), open.active.rowForMarker(open.focusedMarker), "the header keeps its row")
	}
}

// A hit inside hidden commentary shows that prose in its place, and nothing
// else the reader hid. The reveal stays until the reader leaves it or shows
// progress again, and a group is no business of it.
func TestViewerFindHiddenProgress(t *testing.T) {
	for _, mode := range []toolMode{toolsHidden, toolsGrouped, toolsFull} {
		t.Run("tools "+mode.label(), func(t *testing.T) {
			hiding := readerPrefs{tools: mode, hideProgress: true}
			hidden := progressViewer(t, hiding, 80, 6)
			found := searchViewer(t, hidden, "Checking the")
			require.True(t, found.find.view.plain)
			require.Len(t, found.find.view.hits, 1)
			position := selectedFindPosition(t, found)
			assert.Equal(t, findPosition{message: 1, field: findBody}, position)
			requireFindLanding(t, found, position)
			assert.Equal(t, reveal{message: 1, part: 1, active: true}, found.reveal)
			assert.Equal(t, viewerTargetMain, found.target.kind, "an inline reveal opens no detail")
			assert.Contains(t, ansi.Strip(found.View()), "[Checking the] handlers.")
			assert.Equal(t, 1, rowsNamed(found.active, progressCommentary[0]))
			assert.Zero(t, rowsNamed(found.active, progressCommentary[1]), "the other commentary stays hidden")
			assert.Equal(t, mode == toolsFull, rowsNamed(found.active, progressCalls[0]) > 0, "the call of the same entry follows the tool mode")
			assert.Equal(t, hiding, found.prefs, "a search never changes a preference")

			// Clearing keeps the selected prose readable in the normal view.
			cleared := findKey(t, found, "esc")
			require.False(t, cleared.find.view.plain)
			assert.Equal(t, reveal{message: 1, part: 1, active: true}, cleared.reveal)
			assert.Equal(t, cleared.wanted(), cleared.active.shown)
			assert.Equal(t, 1, rowsNamed(cleared.active, progressCommentary[0]))
			assert.Zero(t, rowsNamed(cleared.active, progressCommentary[1]))
			// Clearing again with no selected occurrence keeps the note the
			// reader is on: an empty query committed over it, and a query that
			// matched nothing.
			for name, again := range map[string]viewerModel{
				"an empty query": findKey(t, findKey(t, cleared, "/"), "enter"),
				"no match":       findKey(t, searchViewer(t, cleared, "no such text"), "esc"),
			} {
				assert.False(t, again.find.view.plain, name)
				assert.Equal(t, reveal{message: 1, part: 1, active: true}, again.reveal, name)
				assert.Equal(t, 1, rowsNamed(again.active, progressCommentary[0]), name)
				assert.Equal(t, cleared.vp.YOffset, again.vp.YOffset, name)
			}
			cleared.vp.SetYOffset(rowNamed(t, cleared.active, progressCommentary[0]))
			text, ok := cleared.copyText()
			require.True(t, ok)
			assert.Equal(t, progressCommentary[0], text)

			// Another preference leaves it alone, and so does a group opened or
			// closed elsewhere.
			untimed := cleared.setPrefs(readerPrefs{tools: mode, hideProgress: true, hideTimes: true})
			assert.Equal(t, cleared.reveal, untimed.reveal)
			assert.Equal(t, 1, rowsNamed(untimed.active, progressCommentary[0]))
			if mode == toolsGrouped {
				for range 2 {
					cleared = findKey(t, focusGroup(t, cleared, 1), "enter")
					assert.Equal(t, reveal{message: 1, part: 1, active: true}, cleared.reveal)
					assert.Equal(t, 1, rowsNamed(cleared.active, progressCommentary[0]))
				}
			}

			again := reflowed(t, cleared.setPrefs(readerPrefs{tools: mode}))
			assert.Equal(t, reveal{}, again.reveal, "what the preferences show needs no reveal")
			assert.Equal(t, progressViewer(t, readerPrefs{tools: mode}, 80, 6).active.rows, again.active.rows)
			gone := findKey(t, cleared, "G")
			assert.Equal(t, reveal{}, gone.reveal, "scrolling away retires it")
			assert.Equal(t, hidden.active.rows, gone.active.rows)

			// A global result names a line: everything recorded on it is shown.
			line := hidden.active.messages[1].SourceLine
			jumped := hidden.jumpTo("", line)
			assert.Equal(t, reveal{message: 1, active: true}, jumped.reveal)
			assert.Equal(t, 1, rowsNamed(jumped.active, progressCommentary[0]))
			assert.Equal(t, 1, rowsNamed(jumped.active, progressCalls[0]))
			assert.Zero(t, rowsNamed(jumped.active, progressCommentary[1]))
			assert.Contains(t, ansi.Strip(jumped.active.rows[jumped.vp.YOffset]), progressCommentary[0], "the note leads the window")
			assert.Equal(t, hidden.active.rows, progressViewer(t, hiding, 80, 6).active.rows, "an ordinary opening reveals nothing")
		})
	}
}

// A reveal goes once the reader's own choices show all it covers: the one part
// it names, whatever else of its message the preferences hide, or everything a
// global result revealed. Commentary the reader hid is shown by no tool group.
func TestViewerProgressRevealRetires(t *testing.T) {
	// A revealed call of a commentary entry: showing calls retires it while
	// the prose of its entry stays hidden, and showing that prose does not.
	call := findKey(t, searchViewer(t, progressViewer(t, hiddenProgress, 80, 6), "grep -r"), "esc")
	require.Equal(t, reveal{message: 1, part: 2, active: true}, call.reveal)
	assert.Equal(t, call.reveal, call.setPrefs(readerPrefs{}).reveal)
	shown := call.setPrefs(readerPrefs{tools: toolsFull, hideProgress: true})
	assert.Equal(t, reveal{}, shown.reveal)
	assert.Zero(t, rowsNamed(shown.setPrefs(hiddenProgress).active, progressCalls[0]), "a later change hides the call with the rest")

	// A global result reveals its whole line: the commentary and its call.
	open := func(prefs readerPrefs) viewerModel {
		v := progressViewer(t, prefs, 80, 6)
		v = v.jumpTo("", v.active.messages[1].SourceLine)
		require.Equal(t, reveal{message: 1, active: true}, v.reveal)
		return findKey(t, focusGroup(t, v, 0), "enter")
	}
	assert.Equal(t, reveal{}, open(groupedTools).reveal, "the open group shows the call and the preferences the prose")
	kept := open(readerPrefs{tools: toolsGrouped, hideProgress: true})
	assert.Equal(t, reveal{message: 1, active: true}, kept.reveal, "no group shows hidden commentary")
	assert.Equal(t, 1, rowsNamed(kept.active, progressCommentary[0]))

	// Showing progress then leaves the reveal nothing to add: the next p hides
	// the note with the rest, and the group the reader opened stays open.
	shown = kept.setPrefs(groupedTools)
	assert.Equal(t, reveal{}, shown.reveal)
	assert.Equal(t, shown.wanted(), shown.active.shown)
	again := shown.setPrefs(readerPrefs{tools: toolsGrouped, hideProgress: true})
	assert.Zero(t, rowsNamed(again.active, progressCommentary[0]))
	assert.Equal(t, 1, rowsNamed(again.active, progressCalls[0]))
	assert.True(t, again.opened.has(again.active.groups[0].key))

	// The rows that retire it are laid out on the key, in the rendering mode
	// the rows on screen have: the other mode, when one is pending, is the
	// worker's to lay out.
	pending := kept.setPrefs(readerPrefs{tools: toolsGrouped, hideProgress: true, plainText: true}).setPrefs(readerPrefs{tools: toolsGrouped, plainText: true})
	assert.Equal(t, reveal{}, pending.reveal)
	assert.False(t, pending.active.shown.prefs.plainText)
	assert.Equal(t, shown.active.rows, pending.active.rows)
	assert.True(t, pending.layoutStale(), "the mode is still to come")
}

// The heading of a detail follows T however the detail was opened. A detail
// that a search opened is prepared again, and a draft cancelled while that is
// pending does not bring the old heading back.
func TestViewerDetailTimesFollowReader(t *testing.T) {
	sess := codexSession(t, codexParentID, "", "", codexHumanLine("go"), codexExec("run", "make"), codexOutput("run", bigBody()))
	heading := func(v viewerModel) string { return ansi.Strip(v.active.rows[0]) }

	v := newViewerModel(DefaultStyles(), 80, 12).loadSession(sess, nil)
	v.find.ctx = t.Context()
	found := searchViewer(t, v, "log line 7")
	require.True(t, found.target.searchSelected)
	position := selectedFindPosition(t, found)
	require.Equal(t, "▌ Tool result"+fixtureClock, heading(found))
	hidden := setViewerPrefs(t, found, readerPrefs{hideTimes: true})
	require.True(t, hidden.target.searchSelected)
	assert.Equal(t, "▌ Tool result", heading(hidden))
	assert.Equal(t, position, selectedFindPosition(t, hidden))
	assert.True(t, hidden.rowsFollowReader())
	assert.Equal(t, "▌ Tool result"+fixtureClock, heading(setViewerPrefs(t, hidden, readerPrefs{})))
	// Another preference changes nothing a detail shows.
	assert.Same(t, found.find.view.projection, setViewerPrefs(t, found, hiddenProgress).find.view.projection)

	full := fullToolsViewer(80, 12).loadSession(sess, nil)
	full.find.ctx = t.Context()
	detail, _ := full.focusMarker(1).openFocusedMarker()
	require.Equal(t, viewerTargetTool, detail.target.kind)
	committed := searchViewer(t, detail, "log line 7")
	require.True(t, committed.find.view.plain)
	require.Equal(t, "▌ Tool result"+fixtureClock, heading(committed))
	for _, other := range []readerPrefs{{}, {tools: toolsFull, system: true, hideEdits: true, hideProgress: true}} {
		assert.True(t, committed.setPrefs(other).rowsFollowReader(), "a detail shows its message under every filter")
	}
	pending := committed.setPrefs(readerPrefs{tools: toolsFull, hideTimes: true})
	assert.False(t, pending.rowsFollowReader(), "the heading on screen still shows the time")
	cancelled := findKey(t, findKey(t, pending, "/"), "esc")
	require.True(t, cancelled.find.view.plain)
	assert.Equal(t, "▌ Tool result", heading(cancelled))
	assert.True(t, cancelled.rowsFollowReader())
}

// p during a committed search filters the context and keeps the selected
// occurrence. Until the worker delivers, the old rows offer nothing to copy.
func TestViewerFindProgressPreference(t *testing.T) {
	v := searchViewer(t, progressViewer(t, readerPrefs{}, 80, 12), "share one")
	position := selectedFindPosition(t, v)
	require.Equal(t, 1, rowsNamed(v.active, progressCommentary[0]))

	pending := v.setPrefs(hiddenProgress)
	require.Equal(t, readerPrefs{}, pending.appliedPrefs(), "the replacement has not been delivered")
	assert.False(t, pending.showsTranscript())

	hidden := setViewerPrefs(t, v, hiddenProgress)
	require.True(t, hidden.find.view.plain)
	assert.Equal(t, hiddenProgress, hidden.appliedPrefs())
	assert.Equal(t, position, selectedFindPosition(t, hidden))
	for _, text := range progressCommentary {
		assert.Zero(t, rowsNamed(hidden.active, text))
	}
	assert.Contains(t, ansi.Strip(hidden.View()), "[share one]")
	assert.Equal(t, v.active.rows, setViewerPrefs(t, hidden, readerPrefs{}).active.rows)

	// A selection inside commentary stays readable when p hides the rest.
	inside := setViewerPrefs(t, searchViewer(t, v, "Now the"), hiddenProgress)
	assert.Equal(t, reveal{message: 3, part: 1, active: true}, inside.reveal)
	assert.Contains(t, ansi.Strip(inside.View()), "[Now the] tests.")
	assert.Zero(t, rowsNamed(inside.active, progressCommentary[0]))
}

// c never copies prose the reader hid: on a call of a commentary entry it
// copies the call.
func TestViewerCopySkipsHiddenProgress(t *testing.T) {
	// A window of one row, so that every row can be the top one.
	v := progressViewer(t, readerPrefs{tools: toolsFull, hideProgress: true}, 80, 3)
	copied := map[string]bool{}
	for row := range v.active.rows {
		v.vp.SetYOffset(row)
		text, ok := v.copyText()
		require.True(t, ok, "row %d", row)
		for _, hidden := range progressCommentary {
			assert.NotContains(t, text, hidden, "row %d", row)
		}
		copied[text] = true
	}
	assert.True(t, copied["exec grep -r validate"], "the call that leads its entry")
	assert.True(t, copied[progressAnswers[1]])

	// A message whose prose a shown call splits: the run a search revealed is
	// copied without the hidden run beside it.
	messages := []vault.TranscriptMessage{{Role: vault.RoleAssistant, Progress: true, Body: "before\n→ Bash ls\nafter", Parts: []vault.TranscriptPart{
		{Start: 0, End: 6}, {Start: 7, End: 18, Call: true, Name: "Bash"}, {Start: 19, End: 24, Paragraph: true},
	}}}
	shown := visibility{prefs: readerPrefs{tools: toolsFull, hideProgress: true}, reveal: reveal{message: 0, part: 3, active: true}}
	split := newViewerModel(DefaultStyles(), 80, 3)
	split.prefs, split.ready = shown.prefs, true
	split = split.setActive(renderTranscript(vault.PlatformClaudeCode, messages, split.styles, 79, shown), 0)
	require.Equal(t, []string{"→ Bash ls", "after", ""}, stripRows(split.active.rows))
	split.vp.SetYOffset(1)
	text, ok := split.copyText()
	require.True(t, ok)
	assert.Equal(t, "after", text)
	for name, whole := range map[string]viewerModel{
		"a result that revealed its whole message": split.setActive(renderTranscript(vault.PlatformClaudeCode, messages, split.styles, 79,
			visibility{prefs: shown.prefs, reveal: reveal{message: 0, active: true}}), 0),
		"prose the reader shows": split.setPrefs(readerPrefs{tools: toolsFull}),
	} {
		whole.vp.SetYOffset(rowNamed(t, whole.active, "after"))
		text, _ = whole.copyText()
		assert.Equal(t, "before\n\nafter", text, name)
	}
}

// A reveal that names one part shows that part: the call alone, or the run of
// prose the part belongs to, which spans the calls that paint nothing.
func TestProgressRevealNamesOnePart(t *testing.T) {
	messages := []vault.TranscriptMessage{{Role: vault.RoleAssistant, Progress: true, Body: "before\n→ Bash ls\nafter", Parts: []vault.TranscriptPart{
		{Start: 0, End: 6}, {Start: 7, End: 18, Call: true, Name: "Bash"}, {Start: 19, End: 24, Paragraph: true},
	}}}
	rows := func(part int) []string {
		shown := visibility{prefs: hiddenProgress, reveal: reveal{message: 0, part: part, active: true}}
		return stripRows(renderTranscript(vault.PlatformClaudeCode, messages, DefaultStyles(), 79, shown).rows)
	}
	assert.Equal(t, []string{"→ Bash ls", ""}, rows(2), "a revealed call brings no prose with it, before or after")
	for _, part := range []int{1, 3} {
		assert.Equal(t, []string{"before", "", "after", ""}, rows(part), "the hidden call joins the prose into one run: part %d", part)
	}
	assert.Empty(t, renderTranscript(vault.PlatformClaudeCode, messages, DefaultStyles(), 79, visibility{prefs: hiddenProgress}).rows)
}

// The reader keeps their place: on a row that p removes, the end of the text
// before it, and on any other row the same text.
func TestViewerProgressKeepsPlace(t *testing.T) {
	v := progressViewer(t, readerPrefs{tools: toolsFull}, 80, 5)
	top := func(v viewerModel) string { return strings.TrimSpace(ansi.Strip(v.active.rows[v.vp.YOffset])) }

	v.vp.SetYOffset(rowNamed(t, v.active, progressCommentary[1]))
	hidden := v.setPrefs(readerPrefs{tools: toolsFull, hideProgress: true})
	assert.Equal(t, rowNamed(t, hidden.active, "first output")+1, hidden.vp.YOffset, "the separator that closes the result before it")
	assert.Empty(t, top(hidden))

	v.vp.SetYOffset(rowNamed(t, v.active, progressAnswers[1]))
	reading := v.findReadingAnchor()
	hidden = v.setPrefs(readerPrefs{tools: toolsFull, hideProgress: true})
	assert.Equal(t, progressAnswers[1], top(hidden))
	assert.Equal(t, reading, hidden.findReadingAnchor())
	shown := reflowed(t, hidden.setPrefs(readerPrefs{tools: toolsFull}))
	assert.Equal(t, v.vp.YOffset, shown.vp.YOffset)
	assert.Equal(t, v.active, shown.active)
}

// localClock is what a header shows for a recorded time.
func localClock(t *testing.T, ts string) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339, ts)
	require.NoError(t, err)
	return " · " + at.Local().Format("15:04")
}

// The time an entry recorded is shown once, as local HH:MM: in the border of a
// prompt, in the heading of a tool result or a system message, and at the end
// of the row an assistant message starts on. A record without a time shows
// none. T hides the times and changes no other row.
func TestViewerHeaderTimes(t *testing.T) {
	stamped := func(line map[string]any, ts string) map[string]any {
		line["timestamp"] = ts
		return line
	}
	queued := func(prompt string) map[string]any {
		return map[string]any{"type": "attachment", "attachment": map[string]any{"type": "queued_command", "commandMode": "prompt", "prompt": prompt}}
	}
	untimed := assistantLine("a2", []map[string]any{textBlock("No time was recorded.")})
	delete(untimed, "timestamp")
	sess := vault.Session{RawJSONL: jsonlLines(t,
		stamped(userLine("first prompt"), "2026-05-01T10:01:00Z"),
		stamped(assistantLine("a1", []map[string]any{textBlock("Looking."), bashUse("b1", "ls")}), "2026-05-01T10:02:00Z"),
		stamped(assistantLine("a1", []map[string]any{textBlock("Looking."), bashUse("b1", "ls"), textBlock("Found it.")}), "2026-05-01T10:03:00Z"),
		stamped(toolResultFor("b1", "listing"), "2026-05-01T10:04:00Z"),
		stamped(queued("also the tests"), "2026-05-01T10:05:00Z"),
		queued("and the docs"),
		untimed,
		stamped(systemLine("away note"), "2026-05-01T10:06:00Z"),
	)}
	prefs := readerPrefs{system: true, tools: toolsFull}
	v := newViewerModel(DefaultStyles(), 80, 40)
	v.prefs = prefs
	v = v.loadSession(sess, nil)
	v.find.ctx = t.Context()
	clock := func(minute string) string { return localClock(t, "2026-05-01T10:"+minute+":00Z") }
	// A prompt's label stands in its top border, before the rule that fills it.
	isHeader := func(row string) bool { return strings.HasPrefix(row, "▌") || strings.HasPrefix(row, "╭") }
	headers := func(rt renderedTranscript) []string {
		var out []string
		for _, row := range stripRows(rt.rows) {
			if isHeader(row) {
				out = append(out, strings.TrimRight(row, " ─╮"))
			}
		}
		return out
	}
	timed := []string{
		"╭─ You" + clock("01"),
		"▌ Tool result" + clock("04"),
		"╭─ You · queued" + clock("05"),
		"╭─ You · queued",
		"▌ System" + clock("06"),
	}
	require.Equal(t, timed, headers(v.active))
	// An assistant message has no heading. Its time ends the row of its cue,
	// in the last cells of the content width, and is no part of any row.
	painted := func(v viewerModel, text string) string {
		t.Helper()
		for _, row := range strings.Split(ansi.Strip(v.View()), "\n") {
			if strings.Contains(row, text) {
				return strings.TrimRight(row, " ")
			}
		}
		t.Fatalf("no row %q on screen", text)
		return ""
	}
	bare := strings.TrimPrefix(clock("02"), " · ") // a merged snapshot keeps its first line's time
	looking := glyphAnswer + " Looking."
	assert.Equal(t, looking+strings.Repeat(" ", v.contentWidth()-lipgloss.Width(looking+bare))+bare, painted(v, "Looking."))
	assert.Equal(t, "Found it.", strings.TrimSpace(painted(v, "Found it.")), "a later run of the same message has neither cue nor time")
	assert.Equal(t, glyphAnswer+" No time was recorded.", painted(v, "No time was recorded."))
	assert.NotContains(t, ansi.Strip(v.active.content()), bare)
	assert.NotContains(t, ansi.Strip(v.View()), "T times", "the help line stays as compact as the design shows it")

	untimedHeaders := []string{"╭─ You", "▌ Tool result", "╭─ You · queued", "╭─ You · queued", "▌ System"}
	hidden := v.setPrefs(readerPrefs{system: true, tools: toolsFull, hideTimes: true})
	assert.Equal(t, untimedHeaders, headers(hidden.active))
	assert.Equal(t, slices.DeleteFunc(stripRows(v.active.rows), isHeader), slices.DeleteFunc(stripRows(hidden.active.rows), isHeader), "no other row changes")
	assert.Len(t, hidden.active.rows, len(v.active.rows))
	assert.Equal(t, looking, painted(hidden, "Looking."))
	assert.Equal(t, v.active, hidden.setPrefs(prefs).active)

	// A time is dropped where the width cannot hold it, and never clipped.
	// Rows that are not wrapped have room for it.
	assert.Equal(t, timed, headers(renderTranscript(vault.PlatformClaudeCode, v.active.messages, v.styles, 0, visibility{prefs: prefs})))
	narrow := reflowed(t, v.setSize(lipgloss.Width("╭─ You · 10:01 ╮")+1, 40))
	got := headers(narrow.active)
	assert.Equal(t, "╭─ You"+clock("01"), got[0], "it fits exactly")
	assert.Equal(t, "▌ Tool result", got[1])
	assert.Equal(t, "╭─ You · queued", got[2])
	assert.Equal(t, looking, painted(narrow, "Looking."), "fewer than two cells would separate the text from its time")

	// A time is chrome: the plain find view shows it and no search matches it.
	found := searchViewer(t, v, "Found it")
	require.True(t, found.find.view.plain)
	assert.Contains(t, ansi.Strip(found.View()), "▌ Claude"+clock("02"))
	found = setViewerPrefs(t, found, readerPrefs{system: true, tools: toolsFull, hideTimes: true})
	assert.NotContains(t, ansi.Strip(found.View()), clock("02"))
	assert.Contains(t, ansi.Strip(found.View()), "[Found it]")
	assert.Empty(t, searchViewer(t, v, strings.TrimPrefix(clock("02"), " · ")).find.view.hits)

	// An opened result keeps the time of its entry. An input is a marker
	// appended for a call: the entry's time belongs to its message alone.
	codex := codexSession(t, codexParentID, "", "", codexHumanLine("go"), codexExec("code", strings.Repeat("// step\n", 25)+"run();"), codexOutput("code", bigBody()))
	c := newViewerModel(DefaultStyles(), 80, 40)
	c.prefs = fullTools
	c = c.loadSession(codex, nil)
	require.Len(t, c.active.markers, 2)
	input, _ := c.focusMarker(1).openFocusedMarker()
	require.Equal(t, viewerTargetTool, input.target.kind)
	assert.Equal(t, "▌ Tool input", ansi.Strip(input.active.rows[0]))
	output, _ := c.focusMarker(1).focusMarker(1).openFocusedMarker()
	require.Equal(t, viewerTargetTool, output.target.kind)
	assert.Equal(t, "▌ Tool result"+fixtureClock, ansi.Strip(output.active.rows[0]))
}

// testFaint is a dimming style for a terminal that takes styling, or for one
// that takes none, whatever terminal the test binary itself runs on. The
// package's default renderer settles its own color profile first, so that the
// environment set here changes the styles of no other test.
func testFaint(t *testing.T, styled bool) lipgloss.Style {
	t.Helper()
	lipgloss.ColorProfile()
	want := "x"
	if styled {
		t.Setenv("NO_COLOR", "")
		t.Setenv("CLICOLOR_FORCE", "1")
		want = "\x1b[2mx" + sgrReset
	} else {
		t.Setenv("NO_COLOR", "1")
		t.Setenv("CLICOLOR_FORCE", "")
	}
	style := lipgloss.NewRenderer(io.Discard).NewStyle().Faint(true)
	require.Equal(t, want, style.Render("x"), "the test renderer reads its profile from the environment")
	return style
}

// Explicit commentary is dimmed, on top of whatever styling its rows have.
// Prose of any other phase, calls and headings keep their own.
func TestProgressRowsAreSubdued(t *testing.T) {
	plain := DefaultStyles()
	assert.True(t, plain.Progress.GetFaint(), "the standard style dims")
	plain.Progress = testFaint(t, false)
	rows := []string{"text", ""}
	assert.Equal(t, rows, plain.subdued(rows), "a terminal that takes no styling gets the rows as they are")

	st := DefaultStyles()
	st.Progress = testFaint(t, true)
	const faint = "\x1b[2m"

	styled := []string{"plain", "\x1b[32mgreen" + sgrReset + " tail \x1b[1mbold" + sgrReset, ""}
	want := []string{
		faint + "plain" + sgrReset,
		faint + "\x1b[32mgreen" + sgrReset + faint + " tail \x1b[1mbold" + sgrReset + faint + sgrReset,
		faint + sgrReset,
	}
	assert.Equal(t, want, st.subdued(styled), "the dimming is applied again after each reset inside a row")
	assert.Equal(t, "\x1b[32mgreen"+sgrReset+" tail \x1b[1mbold"+sgrReset, styled[1], "prepared rows are never modified")

	messages := vault.ParseTranscript(vault.PlatformCodex, progressSession(t).RawJSONL, nil)
	rt := renderTranscript(vault.PlatformCodex, messages, st, 60, visibility{prefs: fullTools})
	var dimmed []string
	for _, row := range rt.rows {
		if strings.Contains(row, faint) {
			assert.True(t, strings.HasPrefix(row, faint) && strings.HasSuffix(row, sgrReset), "%q", row)
			dimmed = append(dimmed, strings.TrimSpace(ansi.Strip(row)))
		}
	}
	assert.Equal(t, progressCommentary, dimmed, "only the prose of explicit commentary")
	assert.Equal(t, ansi.Strip(renderTranscript(vault.PlatformCodex, messages, plain, 60, visibility{prefs: fullTools}).content()), ansi.Strip(rt.content()),
		"dimming changes no text")
}

// Dimming runs over rows that are already escaped and adds the application's
// own sequence around them, nothing else. Commentary that carries terminal
// sequences, a dimming sequence and a reset of its own among them, reaches the
// screen as text, whether it is laid out whole or split by a call.
func TestProgressRowsEscapeControlSequences(t *testing.T) {
	const faint = "\x1b[2m"
	hostile := hostileText + " " + faint + "not dim" + sgrReset + " end"
	mixed := "before " + hostile + "\n→ Bash ls\nafter " + hostile
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Progress: true, Body: "# note\n\n" + hostile, Parts: []vault.TranscriptPart{{Start: 0, End: len("# note\n\n" + hostile)}}},
		{Role: vault.RoleAssistant, Progress: true, Body: mixed, Parts: []vault.TranscriptPart{
			{Start: 0, End: len("before " + hostile)},
			{Start: len("before "+hostile) + 1, End: len("before "+hostile) + 1 + len("→ Bash ls"), Call: true, Name: "Bash"},
			{Start: len(mixed) - len("after "+hostile), End: len(mixed), Paragraph: true},
		}},
	}
	plain, styled := DefaultStyles(), DefaultStyles()
	plain.Progress, styled.Progress = testFaint(t, false), testFaint(t, true)
	for name, st := range map[string]Styles{"styled": styled, "plain": plain} {
		for _, width := range []int{0, 40, 120} {
			for _, prefs := range []readerPrefs{{}, fullTools} {
				rt := renderTranscript(vault.PlatformClaudeCode, messages, st, width, visibility{prefs: prefs})
				dimmed := 0
				for _, row := range rt.rows {
					// A dimmed row is the application's sequence, an inert row and
					// the reset. Every other row holds no sequence at all.
					if inner, ok := strings.CutPrefix(row, faint); ok {
						inner, ok = strings.CutSuffix(inner, sgrReset)
						require.True(t, ok, "%s: a dimmed row ends in the reset: %q", name, row)
						row = inner
						dimmed++
					}
					requireInert(t, name+" commentary row", row)
				}
				assert.Equal(t, name == "styled", dimmed > 0, "%s width %d", name, width)
				content := rt.content()
				assert.Contains(t, content, `\x1b]52;c;ZXZpbA==\a`, "the sequence stays readable as text")
				assert.Contains(t, content, `\x1b[2mnot dim\x1b[0m`, "a dimming sequence in the text is text")
			}
		}
	}
}
