package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rows of crossedSession, in the order they were recorded.
const (
	crossedNote1  = "• look for callers"
	crossedCallA  = "→ exec grep before-edit"
	crossedEdit1  = "▸ 1 file changed (+1 −1)" + expandHint
	crossedCallB  = "→ exec rg after-edit"
	crossedNote2  = "Patching the second file."
	crossedEdit2  = "▸ Patch failed" + expandHint
	crossedCallC  = "→ exec go test ./..."
	crossedAnswer = "• both files are checked"
)

// crossedSession is a Codex turn with everything a filter can hide between
// its prompt and its answer: two notes, two edits and three runs of calls,
// where the first edit parts two calls of one assistant entry. Its prose holds
// lists, which tell rendered Markdown from its source.
func crossedSession(t *testing.T) vault.Session {
	t.Helper()
	change := func(id, status string) map[string]any {
		return codexEnv("event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
			"type": "FileChange", "id": id, "status": status,
			"changes": map[string]any{"/p/" + id: map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-before\n+after"}}}})
	}
	return codexSession(t, codexParentID, "", "Crossed",
		codexHumanLine("go"),
		codexPhaseLine("- look for callers", "commentary"),
		codexExec("a", "grep before-edit"), change("one", "completed"), codexExec("b", "rg after-edit"),
		codexOutput("a", "first output"), codexOutput("b", "second output"),
		codexPhaseLine(crossedNote2, "commentary"),
		change("two", "failed"),
		codexExec("c", "go test ./..."), codexOutput("c", "third output"),
		codexPhaseLine("- both files are checked", "final_answer"))
}

// crossedRows are the rows with text that the reader sees of crossedSession
// under some preferences, with the groups at the given positions open.
func crossedRows(prefs readerPrefs, open ...int) []string {
	rows := []string{promptTopRow("You"+fixtureClock, 99), "go", promptBottomRow(99)}
	show := func(shown bool, row string) {
		if shown {
			rows = append(rows, row)
		}
	}
	run := func(group int, header string, members ...string) {
		if prefs.tools == toolsGrouped {
			if !slices.Contains(open, group) {
				rows = append(rows, "▸ "+header+expandHint)
				return
			}
			rows = append(rows, "▾ "+header+collapseHint)
		}
		if prefs.tools != toolsHidden {
			rows = append(rows, members...)
		}
	}
	// A result repeats the summary of its call, without the arrow.
	output := func(call, text string) []string {
		return []string{"▌ Tool result" + fixtureClock, strings.TrimPrefix(call, "→ "), text}
	}
	show(!prefs.hideProgress, crossedNote1)
	run(0, "1 tool call · 1 command", crossedCallA)
	show(!prefs.hideEdits, crossedEdit1)
	run(1, "1 tool call · 1 command", slices.Concat([]string{crossedCallB}, output(crossedCallA, "first output"), output(crossedCallB, "second output"))...)
	show(!prefs.hideProgress, crossedNote2)
	show(!prefs.hideEdits, crossedEdit2)
	run(2, "1 tool call · 1 command", slices.Concat([]string{crossedCallC}, output(crossedCallC, "third output"))...)
	return append(rows, crossedAnswer)
}

// textRows are the rows of a layout that are not blank.
func textRows(rt renderedTranscript) []string {
	return slices.DeleteFunc(stripRows(rt.rows), func(row string) bool { return row == "" })
}

// crossedPrefs calls f for each tool mode with edits and progress shown and
// hidden.
func crossedPrefs(t *testing.T, f func(t *testing.T, prefs readerPrefs)) {
	for _, mode := range []toolMode{toolsHidden, toolsGrouped, toolsFull} {
		for _, edits := range []bool{false, true} {
			for _, progress := range []bool{false, true} {
				t.Run(fmt.Sprintf("tools %s, edits %s, progress %s", mode.label(), onOff(!edits), onOff(!progress)), func(t *testing.T) {
					f(t, readerPrefs{tools: mode, hideEdits: edits, hideProgress: progress})
				})
			}
		}
	}
}

func crossedViewer(t *testing.T, prefs readerPrefs, height int) viewerModel {
	t.Helper()
	v := newViewerModel(DefaultStyles(), 100, height)
	v.prefs = prefs
	v = v.loadSession(crossedSession(t), nil)
	v.find.ctx = t.Context()
	return reflowed(t, v)
}

// Each filter takes its own rows away and no others, in every combination of
// the three, in whatever order the reader sets them. A hidden note or edit
// still parts the runs of calls around it.
func TestReaderFiltersAreIndependent(t *testing.T) {
	opened := visibilityApp(t, crossedSession(t), 100, 60)
	require.Equal(t, crossedRows(readerPrefs{}), textRows(opened.viewer.active))
	crossedPrefs(t, func(t *testing.T, prefs readerPrefs) {
		keys := slices.Repeat([]string{"t"}, int(prefs.tools)) // from hidden, the first mode
		if prefs.hideEdits {
			keys = append(keys, "d")
		}
		if prefs.hideProgress {
			keys = append(keys, "p")
		}
		backwards := slices.Clone(keys)
		slices.Reverse(backwards)
		for _, order := range [][]string{keys, backwards} {
			m := opened
			for _, key := range order {
				m = appFindKey(t, m, key)
			}
			require.Equal(t, prefs, m.prefs)
			assert.Equal(t, crossedRows(prefs), textRows(m.viewer.active), "%v", order)
			fresh := renderTranscript(vault.PlatformCodex, m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: prefs})
			assert.Equal(t, fresh.rows, m.viewer.active.rows, "as if it had opened this way")
		}
	})
}

// A hit in the call after the first edit lands below that edit, hidden or
// not, in the plain rows of the search and in the rendered ones it returns
// to. A window of one row shows that call in both. So does a jump to either
// edit. Neither changes a preference.
func TestReaderSearchAndJumpsInEveryMode(t *testing.T) {
	crossedPrefs(t, func(t *testing.T, prefs readerPrefs) {
		v := crossedViewer(t, prefs, 60)
		rows := crossedRows(prefs)
		require.Equal(t, rows, textRows(v.active))

		found := searchViewer(t, v, crossedCallB)
		require.True(t, found.find.view.plain)
		plain := ansi.Strip(found.View())
		assert.Contains(t, plain, "["+crossedCallB+"]")
		assert.Contains(t, plain, "- both files are checked", "a search shows the source")
		returned := findKey(t, found, "esc")
		require.False(t, returned.find.view.plain)
		rendered := ansi.Strip(returned.active.content())
		assert.Contains(t, rendered, crossedAnswer)
		for _, screen := range []string{plain, rendered} {
			requireInOrder(t, screen, crossedCallB, "both files are checked")
			if !prefs.hideEdits {
				requireInOrder(t, screen, "1 file changed", crossedCallB, "Patch failed")
			}
			if prefs.tools == toolsFull {
				requireInOrder(t, screen, crossedCallA, crossedCallB, "first output")
			}
			assert.Equal(t, !prefs.hideProgress, strings.Contains(screen, crossedNote2))
			assert.Equal(t, prefs.tools == toolsFull, strings.Contains(screen, "first output"), "a hit shows its call and nothing beside it")
		}
		assert.Equal(t, prefs, returned.prefs)

		narrow := searchViewer(t, crossedViewer(t, prefs, 3), crossedCallB)
		require.Equal(t, 1, narrow.vp.Height)
		assert.Equal(t, "["+crossedCallB+"]", viewRows(narrow)[1])
		narrow = findKey(t, narrow, "esc")
		require.False(t, narrow.find.view.plain)
		assert.True(t, strings.HasPrefix(viewRows(narrow)[1], crossedCallB), "not the start of its entry, above the edit: %q", viewRows(narrow)[1])

		require.Len(t, v.targets.edits, 2)
		for i, marker := range []string{crossedEdit1, crossedEdit2} {
			jumped := v
			for range i + 1 {
				jumped = findKey(t, jumped, ")")
			}
			onTarget(t, jumped, jumpEdit, v.targets.edits[i])
			want := prefs
			want.hideEdits = false
			if prefs.hideEdits {
				// Only the target is revealed: the rows of both, less the other.
				other := []string{crossedEdit2, crossedEdit1}[i]
				assert.Equal(t, slices.DeleteFunc(crossedRows(want), func(row string) bool { return row == other }), textRows(jumped.active))
			} else {
				assert.Equal(t, rows, textRows(jumped.active))
			}
			assert.Contains(t, ansi.Strip(jumped.View()), "▶ "+strings.TrimPrefix(marker, "▸ "))
			assert.Equal(t, prefs, jumped.prefs)
			detail := findKey(t, jumped, "enter")
			require.Equal(t, viewerTargetTool, detail.target.kind)
			text, ok := detail.copyText()
			require.True(t, ok)
			assert.Equal(t, v.active.messages[v.targets.edits[i]].Body, text)
			assert.Equal(t, textRows(jumped.active), textRows(findKey(t, detail, "esc").active))
		}
	})
}

// The groups on either side of a hidden edit open on their own and stay open
// while a jump or a search shows that edit between them, through every filter
// and the cycle of the tool modes.
func TestReaderOpenGroupsAroundHiddenEdit(t *testing.T) {
	grouped := readerPrefs{tools: toolsGrouped, hideEdits: true, hideProgress: true}
	v := crossedViewer(t, grouped, 60)
	require.Equal(t, crossedRows(grouped), textRows(v.active))
	for _, group := range []int{1, 0} {
		v = findKey(t, focusGroup(t, v, group), "enter")
	}
	require.Equal(t, crossedRows(grouped, 0, 1), textRows(v.active))

	between := func(v viewerModel) {
		t.Helper()
		rows := textRows(v.active)
		at := slices.Index(rows, crossedEdit1)
		require.Positive(t, at)
		assert.Equal(t, crossedCallA, rows[at-1], "after the last row of the first group")
		assert.Equal(t, "▾ 1 tool call · 1 command"+collapseHint, rows[at+1], "and before the header of the second")
		assert.NotContains(t, rows, crossedEdit2)
		assert.Equal(t, crossedRows(grouped, 0, 1), slices.Delete(rows, at, at+1), "nothing else changed")
	}
	jumped := findKey(t, v, ")")
	onTarget(t, jumped, jumpEdit, v.targets.edits[0])
	between(jumped)
	between(findKey(t, searchViewer(t, v, "1 file changed"), "q"))

	// A hit inside an open group needs no reveal.
	inside := findKey(t, searchViewer(t, v, crossedCallB), "esc")
	assert.Equal(t, crossedRows(grouped, 0, 1), textRows(inside.active))

	for _, prefs := range []readerPrefs{
		{tools: toolsGrouped, hideProgress: true}, {tools: toolsGrouped}, {tools: toolsGrouped, hideEdits: true},
		{tools: toolsFull, hideEdits: true}, {hideEdits: true}, grouped,
	} {
		v = reflowed(t, v.setPrefs(prefs))
		assert.Equal(t, crossedRows(prefs, 0, 1), textRows(v.active), "%+v", prefs)
	}
}

// Preferences changed inside a detail reach the frame behind it, at the width
// it was left at: it is laid out again for them, keeps the groups it had open
// and the focus on the edit, whose reveal goes once edits are shown anyway.
func TestReaderReturnsWithChangedFilters(t *testing.T) {
	m := visibilityApp(t, crossedSession(t), 100, 60)
	for _, key := range []string{"t", "d", "p", "]", "enter", "]", "enter", ")"} {
		m = appFindKey(t, m, key)
	}
	grouped := readerPrefs{tools: toolsGrouped, hideEdits: true, hideProgress: true}
	require.Equal(t, grouped, m.prefs)
	edit := m.viewer.targets.edits[0]
	onTarget(t, m.viewer, jumpEdit, edit)
	require.Equal(t, reveal{message: edit, active: true}, m.viewer.reveal)
	width := m.viewer.wrapWidth
	detail := appFindKey(t, m, "enter")
	require.Equal(t, viewerTargetTool, detail.viewer.target.kind)

	for _, tc := range []struct {
		keys     []string
		prefs    readerPrefs
		revealed bool
	}{
		{nil, grouped, true},
		{[]string{"p"}, readerPrefs{tools: toolsGrouped, hideEdits: true}, true},
		{[]string{"d"}, readerPrefs{tools: toolsGrouped, hideProgress: true}, false},
		{[]string{"t", "p"}, readerPrefs{tools: toolsFull, hideEdits: true}, true},
		{[]string{"t", "t", "d"}, readerPrefs{hideProgress: true}, false},
		{[]string{"m"}, readerPrefs{tools: toolsGrouped, hideEdits: true, hideProgress: true, plainText: true}, true},
	} {
		t.Run(strings.Join(tc.keys, " "), func(t *testing.T) {
			back := detail
			for _, key := range append(slices.Clone(tc.keys), "esc") {
				back = appFindKey(t, back, key)
			}
			v := back.viewer
			require.Equal(t, viewerTargetMain, v.target.kind)
			require.Equal(t, width, v.wrapWidth)
			require.False(t, v.layoutStale())
			assert.Equal(t, tc.prefs, back.prefs)
			assert.Equal(t, tc.revealed, v.reveal.active)
			want := crossedRows(tc.prefs, 0, 1)
			if tc.prefs.plainText {
				want[len(want)-1] = "- both files are checked"
			}
			assert.Equal(t, want, slices.DeleteFunc(textRows(v.active), func(row string) bool { return tc.revealed && row == crossedEdit1 }))
			assert.Contains(t, ansi.Strip(v.View()), "▶ "+strings.TrimPrefix(crossedEdit1, "▸ "), "the edit keeps the focus")
		})
	}
}
