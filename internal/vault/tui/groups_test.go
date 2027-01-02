package tui

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// groupedTools are the preferences of a reader that shows one header for each
// run of tool activity.
var groupedTools = readerPrefs{tools: toolsGrouped}

func groupedViewer(width, height int) viewerModel {
	v := newViewerModel(DefaultStyles(), width, height)
	v.prefs = groupedTools
	return v
}

const (
	expandHint   = "  (enter to expand)"
	collapseHint = "  (enter to collapse)"
)

// groupHeaders returns the header rows of a layout in display order.
func groupHeaders(rt renderedTranscript) []string {
	var rows []string
	for pos, marker := range rt.markers {
		if _, ok := markerGroup(marker); ok {
			rows = append(rows, ansi.Strip(rt.rows[rt.rowForMarker(pos)]))
		}
	}
	return rows
}

// focusGroup moves the focus to the header of the group at a position in
// groups, as ]/[ would.
func focusGroup(t *testing.T, v viewerModel, group int) viewerModel {
	t.Helper()
	v.focusedMarker = slices.Index(v.active.markers, groupMarker(group))
	require.GreaterOrEqual(t, v.focusedMarker, 0, "group %d has a header", group)
	return v
}

// rowNamed returns the first display row that contains text.
func rowNamed(t *testing.T, rt renderedTranscript, text string) int {
	t.Helper()
	for i, row := range rt.rows {
		if strings.Contains(ansi.Strip(row), text) {
			return i
		}
	}
	t.Fatalf("no row %q in\n%s", text, ansi.Strip(rt.content()))
	return -1
}

func namedUse(id, name string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

// requireInOrder checks that each text follows the one before it on a screen.
func requireInOrder(t *testing.T, screen string, texts ...string) {
	t.Helper()
	at := -1
	for _, text := range texts {
		next := strings.Index(screen[at+1:], text)
		require.GreaterOrEqual(t, next, 0, "%q follows in order in\n%s", text, screen)
		at += 1 + next
	}
}

// t cycles hidden, grouped and full. Grouped mode puts one header where each
// run of calls, inputs and results was, and shows none of them. Edits,
// launches and prose stay where they are and end a run.
func TestAppToolGroupsCycle(t *testing.T) {
	claude, _ := toolsSession(t)
	for _, tc := range []struct {
		name    string
		sess    vault.Session
		order   []string // the grouped screen, in source order
		headers []string
		tools   []string // tool activity, which a closed group does not show
	}{
		{"Claude", claude,
			[]string{"check the build", "I will look.", "▸ 2 tool calls · 1 read · 1 command", "Fixing it.", "▸ 1 tool call · 1 other",
				"▸ Edit /p/a.go (+1 −1)", "Asking for a review.", "subagent: review the fix", "All done."},
			[]string{"▸ 2 tool calls · 1 read · 1 command" + expandHint, "▸ 1 tool call · 1 other" + expandHint},
			[]string{"→", "build ok", "Read /p/a.go", "▌ Tool"}},
		// The patch output, the long input, its marker and its output are one
		// run: the linked input adds no call.
		{"Codex", codexToolsSession(t),
			[]string{"check the build", "I will look.", "▸ 1 tool call · 1 command", "Fixing it.", "▸ 1 tool call · 1 other",
				"1 file changed (+1 −0)", "▸ 1 tool call · 1 command", "Asking for a review.", "subagent ", "▸ 1 tool result", "All done."},
			[]string{"▸ 1 tool call · 1 command" + expandHint, "▸ 1 tool call · 1 other" + expandHint, "▸ 1 tool call · 1 command" + expandHint,
				"▸ 1 tool result" + expandHint}, // the output of the spawn call, which the launch separates from the rest
			[]string{"→", "make build", "build ok", "apply_patch", "exec · input", "script ok", "▌ Tool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := tc.sess.Platform.OrClaude()
			m := visibilityApp(t, tc.sess, 100, 60)
			hidden := ansi.Strip(m.View())
			require.Contains(t, hidden, "t tools off")
			require.Empty(t, groupHeaders(m.viewer.active), "hidden tools leave no header")

			m = appFindKey(t, m, "t")
			require.Equal(t, groupedTools, m.prefs)
			grouped := ansi.Strip(m.View())
			assert.Contains(t, grouped, "t tools grouped")
			requireInOrder(t, grouped, tc.order...)
			assert.Equal(t, tc.headers, groupHeaders(m.viewer.active))
			for _, text := range tc.tools {
				assert.NotContains(t, grouped, text)
			}
			assert.Equal(t, strings.Count(hidden, "▌"), strings.Count(grouped, "▌"), "a closed group heads no message")
			assert.Equal(t, renderTranscript(platform, m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: groupedTools}), m.viewer.active)

			m = appFindKey(t, m, "t")
			require.Equal(t, fullTools, m.prefs)
			full := ansi.Strip(m.View())
			assert.Contains(t, full, "t tools full")
			assert.Empty(t, groupHeaders(m.viewer.active), "full mode has no header")
			assert.NotContains(t, full, "tool call")
			assert.Equal(t, renderTranscript(platform, m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: fullTools}), m.viewer.active)

			for range 2 { // a repeated cycle gives the same rows
				m = appFindKey(t, m, "t")
				assert.Equal(t, hidden, ansi.Strip(m.View()))
				m = appFindKey(t, m, "t")
				assert.Equal(t, grouped, ansi.Strip(m.View()))
				m = appFindKey(t, m, "t")
				assert.Equal(t, full, ansi.Strip(m.View()))
			}
		})
	}

	// A printable toggle typed into a query is text, in this mode too.
	m := appFindKey(t, visibilityApp(t, claude, 100, 60), "t")
	typed := appFindKey(t, appFindKey(t, m, "/"), "t")
	assert.Equal(t, "t", typed.viewer.find.input.Value())
	assert.Equal(t, groupedTools, typed.prefs)
}

// Enter on a header opens its group in place and enter again closes it. The
// header stays, keeps the focus and tells its state without color. An open
// group shows what full mode shows, and each group is opened on its own.
func TestViewerToolGroupExpands(t *testing.T) {
	sess, files := toolsSession(t)
	v := groupedViewer(100, 60).loadSession(sess, files)
	v.find.ctx = t.Context()
	require.Equal(t, []int{groupMarker(0), groupMarker(1), 6, 8}, v.active.markers, "two headers, the edit and the launch")
	for _, marker := range []int{-1, 0, 6} {
		_, isGroup := markerGroup(marker)
		assert.False(t, isGroup, "%d is no group: -1 stays the value for no marker", marker)
	}
	g, isGroup := markerGroup(groupMarker(1))
	assert.Equal(t, []any{1, true}, []any{g, isGroup})
	closedRows := len(v.active.rows)

	v = findKey(t, v, "]")
	require.Equal(t, 0, v.focusedMarker)
	assert.Contains(t, ansi.Strip(v.View()), "▶ 2 tool calls · 1 read · 1 command"+expandHint)
	assert.Equal(t, 1, strings.Count(v.View(), "▶"))

	header := v.active.rowForMarker(0)
	v = findKey(t, v, "enter")
	require.Equal(t, viewerTargetMain, v.target.kind, "a group opens in place")
	require.Empty(t, v.parents)
	assert.Equal(t, header, v.active.rowForMarker(0), "the header keeps its row")
	assert.Equal(t, []int{groupMarker(0), 4, groupMarker(1), 6, 8}, v.active.markers, "the collapsed result inside keeps its own marker")
	assert.Equal(t, 0, v.focusedMarker, "the focus stays on the header")
	screen := ansi.Strip(v.View())
	requireInOrder(t, screen, "I will look.", "▼ 2 tool calls · 1 read · 1 command"+collapseHint, "→ Bash go build ./...", "build ok",
		"→ Read /p/a.go", "▸ Read /p/a.go  ⋯ 1 line(s)", "Fixing it.", "▸ 1 tool call · 1 other"+expandHint, "▸ Edit /p/a.go (+1 −1)")
	assert.NotContains(t, screen, "→ Edit /p/a.go", "the other group stays closed")
	assert.Equal(t, v.wanted(), v.active.shown)
	assert.Equal(t, renderTranscript(vault.PlatformClaudeCode, v.active.messages, v.styles, v.contentWidth(), v.wanted()), v.active)
	// The frame names the group by its first and its last member: the Bash
	// call of the first answer and the collapsed Read result.
	require.NotNil(t, v.opened)
	assert.Equal(t, []groupKey{{first: elementKey{message: 1, first: 1, limit: 2}, last: elementKey{message: 4}}}, v.opened.keys)

	// A marker inside an open group opens and returns as it does in full mode.
	inner := findKey(t, v, "]")
	require.Equal(t, 4, inner.active.markers[inner.focusedMarker])
	detail := findKey(t, inner, "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Contains(t, ansi.Strip(detail.active.content()), "package a")
	assert.Empty(t, groupHeaders(detail.active), "a detail is one message and has no group")
	back := findKey(t, detail, "q")
	assert.Equal(t, inner.View(), back.View())
	assert.Equal(t, 4, back.active.markers[back.focusedMarker])

	// The second group opens without touching the first.
	both := findKey(t, findKey(t, inner, "]"), "enter")
	require.Equal(t, groupMarker(1), both.active.markers[both.focusedMarker])
	assert.Equal(t, []string{"▾ 2 tool calls · 1 read · 1 command" + collapseHint, "▼ 1 tool call · 1 other" + collapseHint},
		[]string{groupHeaders(both.active)[0], ansi.Strip(both.active.focusedRows[both.focusedMarker])})
	assert.Contains(t, ansi.Strip(both.View()), "→ Edit /p/a.go")
	assert.Contains(t, ansi.Strip(both.View()), "→ Bash go build ./...")

	// With every group open the rows are those of full mode, plus the headers.
	full := renderTranscript(vault.PlatformClaudeCode, both.active.messages, both.styles, both.contentWidth(), visibility{prefs: fullTools})
	var members []string
	for i, row := range both.active.rows {
		if e, _ := both.active.elementAt(i); !e.header {
			members = append(members, row)
		}
	}
	assert.Equal(t, full.rows, members)
	assert.Len(t, both.active.rows, len(full.rows)+2)

	// Closing one leaves the other open.
	second := both.active.rowForMarker(both.focusedMarker)
	first := findKey(t, both, "enter")
	assert.Equal(t, second, first.active.rowForMarker(first.focusedMarker), "closing leaves the header on its row")
	assert.Equal(t, []string{"▾ 2 tool calls · 1 read · 1 command" + collapseHint, "▸ 1 tool call · 1 other" + expandHint}, groupHeaders(first.active))
	assert.NotContains(t, ansi.Strip(first.active.content()), "→ Edit /p/a.go")
	assert.Contains(t, ansi.Strip(first.active.content()), "→ Bash go build ./...")
	assert.Equal(t, groupMarker(1), first.active.markers[first.focusedMarker])
	closed := findKey(t, focusGroup(t, first, 0), "enter")
	assert.Len(t, closed.active.rows, closedRows)
	assert.Nil(t, closed.opened, "no group is open")
	assert.Equal(t, visibility{prefs: groupedTools}, closed.active.shown)

	// The frame remembers its open groups through every tool mode. A header
	// that a mode removes loses the focus.
	cycled := first.setPrefs(fullTools)
	assert.Equal(t, full.rows, cycled.active.rows)
	assert.Equal(t, -1, cycled.focusedMarker)
	cycled = cycled.setPrefs(readerPrefs{})
	assert.NotContains(t, ansi.Strip(cycled.active.content()), "→")
	assert.Empty(t, groupHeaders(cycled.active))
	cycled = cycled.setPrefs(groupedTools)
	assert.Equal(t, first.active.rows, cycled.active.rows)
	assert.Equal(t, groupHeaders(first.active), groupHeaders(cycled.active))

	// Open groups belong to one frame: a sidecar starts with none and the
	// transcript gets its own back.
	side := first.focusMarker(1).focusMarker(1)
	require.Equal(t, 8, side.active.markers[side.focusedMarker], "the launch follows the second header and the edit")
	side = findKey(t, side, "enter")
	require.Equal(t, viewerTargetSidecar, side.target.kind)
	assert.Nil(t, side.opened)
	returned := findKey(t, side, "q")
	assert.Same(t, first.opened, returned.opened)
	assert.Equal(t, first.active.rows, returned.active.rows)
}

// The breakdown counts calls by their structured names in a fixed category
// order. A name outside the three lists, or none at all, is another call.
func TestToolGroupLabels(t *testing.T) {
	for name, want := range map[string]toolCategory{
		"Read": toolReads, "NotebookRead": toolReads,
		"Grep": toolSearches, "Glob": toolSearches, "WebSearch": toolSearches, "web_search": toolSearches,
		"Bash": toolCommands, "exec": toolCommands, "exec_command": toolCommands, "shell": toolCommands, "shell_command": toolCommands,
		"Edit": toolOther, "apply_patch": toolOther, "mcp__capy__capy_search": toolOther, "": toolOther,
		"read": toolOther, "bash": toolOther, "grep": toolOther, "Bash ": toolOther, "rg": toolOther,
	} {
		assert.Equal(t, want, categoryOf(name), "%q", name)
	}

	calls := func(reads, searches, commands, other int) toolGroup {
		return toolGroup{calls: [toolCategories]int{toolReads: reads, toolSearches: searches, toolCommands: commands, toolOther: other}}
	}
	for want, g := range map[string]toolGroup{
		"12 tool calls · 5 reads · 3 searches · 4 commands":      calls(5, 3, 4, 0),
		"1 tool call · 1 read":                                   calls(1, 0, 0, 0),
		"1 tool call · 1 search":                                 calls(0, 1, 0, 0),
		"1 tool call · 1 command":                                calls(0, 0, 1, 0),
		"1 tool call · 1 other":                                  calls(0, 0, 0, 1),
		"3 tool calls · 1 command · 2 other":                     calls(0, 0, 1, 2),
		"4 tool calls · 1 read · 1 search · 1 command · 1 other": calls(1, 1, 1, 1),
		"2 tool calls · 2 searches":                              calls(0, 2, 0, 0),
		"1 tool result":                                          {results: 1},
		"3 tool results":                                         {results: 3},
	} {
		assert.Equal(t, want, groupLabel(g, true))
	}
	mixed := calls(0, 0, 2, 0)
	mixed.results = 5
	assert.Equal(t, "2 tool calls · 2 commands", groupLabel(mixed, true), "a result adds no call")
	assert.Equal(t, "2 tool calls", groupLabel(mixed, false))
	assert.Equal(t, "3 tool results", groupLabel(toolGroup{results: 3}, false))

	// One row at every width: the hint goes first, then the breakdown.
	st := DefaultStyles()
	g := calls(5, 3, 4, 0)
	const label = "12 tool calls · 5 reads · 3 searches · 4 commands"
	whole := ansi.StringWidth("▸ " + label + expandHint)
	for width, want := range map[int]string{
		0:                              "▸ " + label + expandHint,
		whole:                          "▸ " + label + expandHint,
		whole - 1:                      "▸ " + label,
		ansi.StringWidth("▸ " + label): "▸ " + label,
		ansi.StringWidth(label) + 1:    "▸ 12 tool calls",
		5:                              "▸ 12 tool calls",
	} {
		row, focused := st.groupRows(g, width)
		assert.Equal(t, want, ansi.Strip(row), "width %d", width)
		assert.Equal(t, "▶"+strings.TrimPrefix(want, "▸"), ansi.Strip(focused), "width %d", width)
		assert.NotContains(t, row, "\n")
	}
	g.open = true
	row, focused := st.groupRows(g, 0)
	assert.Equal(t, "▾ "+label+collapseHint, ansi.Strip(row))
	assert.Equal(t, "▼ "+label+collapseHint, ansi.Strip(focused))
}

// A frame snapshot keeps the set it was taken with: a later change makes a
// new set and never writes into one that another frame may still hold.
func TestOpenGroupsAreImmutable(t *testing.T) {
	// No key is the zero value, which is what a slot cleared in place holds.
	key := func(i int) groupKey {
		return groupKey{first: elementKey{message: i + 1}, last: elementKey{message: i + 1}}
	}
	var none *openGroups
	assert.False(t, none.has(key(0)))
	three := none.toggled(key(0)).toggled(key(1)).toggled(key(2))
	// Two sets derived from one, each by its own key, and one by a removal.
	fourth, fifth, fewer := three.toggled(key(3)), three.toggled(key(4)), three.toggled(key(0))
	for set, want := range map[*openGroups][]int{three: {0, 1, 2}, fourth: {0, 1, 2, 3}, fifth: {0, 1, 2, 4}, fewer: {1, 2}} {
		for i := range 5 {
			assert.Equal(t, slices.Contains(want, i), set.has(key(i)), "set %v, key %d", want, i)
		}
	}
	assert.Nil(t, none.toggled(key(0)).toggled(key(0)), "the empty set is nil, so two frames without a group compare equal")
	assert.NotSame(t, three, three.toggled(key(3)).toggled(key(3)), "a set is never edited in place")
}

// Names are read from the decoded calls. A search run through a shell is a
// command: nothing is inferred from its arguments.
func TestViewerToolGroupNames(t *testing.T) {
	quiet := map[string]any{"type": "tool_use", "id": "quiet", "name": ""}
	claude := vault.Session{RawJSONL: jsonlLines(t,
		userLine("look around"),
		assistantLine("a1", []map[string]any{textBlock("Looking."),
			readUse("r1", "/p/a.go"),
			namedUse("n1", "NotebookRead", map[string]any{"notebook_path": "/p/n.ipynb"}),
			namedUse("g1", "Grep", map[string]any{"pattern": "needle"}),
			namedUse("g2", "Glob", map[string]any{"pattern": "**/*.go"}),
			namedUse("w1", "WebSearch", map[string]any{"query": "sqlite fts5"}),
			bashUse("b1", "grep -r needle src"),
			quiet, // no summary: no row in any mode, so no call to count
			namedUse("m1", "mcp__capy__capy_search", map[string]any{"queries": "needle"}),
			namedUse("u1", "Frobnicate", map[string]any{"depth": "3"}),
		}),
		assistantLine("a2", []map[string]any{textBlock("Done.")}))}
	v := groupedViewer(120, 30).loadSession(claude, nil)
	assert.Equal(t, []string{"▸ 8 tool calls · 2 reads · 3 searches · 1 command · 2 other" + expandHint}, groupHeaders(v.active))
	open := findKey(t, findKey(t, v, "]"), "enter")
	assert.Equal(t, 8, strings.Count(ansi.Strip(open.active.content()), "→"), "the open group shows as many calls as its header counts")

	shell := func(name, command string) map[string]any {
		return codexEnv("response_item", map[string]any{"type": "function_call", "name": name, "call_id": name + command,
			"arguments": fmt.Sprintf(`{"cmd":%q,"command":%q}`, command, command)})
	}
	codex := codexSession(t, codexParentID, "", "Names", codexHumanLine("look around"), codexAssistantLine("Looking."),
		shell("exec_command", "rg needle src"), shell("shell", "grep -r needle ."), shell("shell_command", "find . -name '*.go'"),
		codexExec("x", "cat a.go"),
		codexEnv("response_item", map[string]any{"type": "web_search_call", "action": map[string]any{"type": "search", "query": "sqlite fts5"}}),
		shell("read_file", "a.go"),
		codexAssistantLine("Done."))
	cv := groupedViewer(120, 30).loadSession(codex, nil)
	assert.Equal(t, []string{"▸ 6 tool calls · 1 search · 4 commands · 1 other" + expandHint}, groupHeaders(cv.active))
}

// A run ends at a prompt, prose, an edit, a system message or a launch, and
// at nothing else: it spans entries, and a boundary the reader hides still
// ends it.
func TestViewerToolGroupBoundaries(t *testing.T) {
	sess := vault.Session{RawJSONL: jsonlLines(t,
		userLine("go"),
		assistantLine("a1", []map[string]any{bashUse("c1", "one")}),
		toolResultFor("c1", "first output"),
		assistantLine("a2", []map[string]any{bashUse("c2", "two")}), // another entry, the same run
		systemLine("away note"),
		assistantLine("a3", []map[string]any{bashUse("c3", "three")}),
		toolResultFor("c3", "third output"),
		assistantLine("a4", []map[string]any{readUse("c4", "/p/a.go"), taskBlock("review"), readUse("c5", "/p/b.go")}),
		userLine("next"),
		toolResultFor("c4", "package a"),
		toolResultFor("c5", "package b"),
		assistantLine("a5", []map[string]any{textBlock("Done.")}))}
	v := groupedViewer(100, 40).loadSession(sess, nil)
	want := []string{
		"▸ 2 tool calls · 2 commands" + expandHint,         // c1, its result and c2
		"▸ 2 tool calls · 1 read · 1 command" + expandHint, // c3, its result and c4: the hidden note ended the run before
		"▸ 1 tool call · 1 read" + expandHint,              // c5, after the launch
		"▸ 2 tool results" + expandHint,                    // the results the prompt separates from their calls
	}
	require.Equal(t, want, groupHeaders(v.active))
	first, second := v.active.rowForMarker(0), v.active.rowForMarker(1)
	assert.Equal(t, first+1, second, "the hidden note paints nothing between the two headers")
	assert.Equal(t, []string{want[1], "▸ subagent: review", want[2], ""}, stripRows(v.active.rows[second:second+4]), "one blank row ends the activity, before the next prompt")
	screen := ansi.Strip(v.active.content())
	requireInOrder(t, screen, "╭─ You", want[0], want[1], "subagent: review", want[2], "╭─ You", "next", want[3], "Done.")
	assert.NotContains(t, screen, "away note")
	assert.NotContains(t, screen, "▌ Tool")

	// Showing the note puts it between the two groups it separates, and
	// changes neither.
	open := findKey(t, focusGroup(t, v, 1), "enter")
	noted := open.setPrefs(readerPrefs{system: true, tools: toolsGrouped})
	headers := groupHeaders(noted.active)
	assert.Equal(t, []string{want[0], "▾ 2 tool calls · 1 read · 1 command" + collapseHint, want[2], want[3]}, headers)
	requireInOrder(t, ansi.Strip(noted.active.content()), want[0], "▌ System", "away note", headers[1], "→ Bash three", "third output", "→ Read /p/a.go", "subagent: review")
	assert.Equal(t, groupMarker(1), noted.active.markers[noted.focusedMarker])
	assert.Equal(t, open.active.rows, noted.setPrefs(groupedTools).active.rows)

	// A reveal of the hidden note is no business of a group: opening or
	// closing one leaves the note readable.
	v.find.ctx = t.Context()
	revealed := findKey(t, searchViewer(t, v, "away note"), "esc")
	require.Equal(t, reveal{message: 4, active: true}, revealed.reveal)
	for range 2 {
		revealed = findKey(t, focusGroup(t, revealed, 1), "enter")
		assert.Equal(t, reveal{message: 4, active: true}, revealed.reveal)
		assert.Equal(t, 1, rowsNamed(revealed.active, "away note"))
	}

	// A search left without a selection, with the header of the result-only
	// group on top, reveals no result behind that header.
	behind := revealed.setSize(100, 4)
	behind = focusGroup(t, behind, 3)
	behind.vp.SetYOffset(behind.active.rowForMarker(behind.focusedMarker))
	require.Contains(t, ansi.Strip(behind.active.rows[behind.vp.YOffset]), "▸ 2 tool results")
	behind = findKey(t, searchViewer(t, behind, "no such text"), "esc")
	require.False(t, behind.find.view.plain)
	assert.Zero(t, rowsNamed(behind.active, "Read /p/a.go  ⋯"), "the first result stays behind its header")
	assert.Contains(t, ansi.Strip(behind.active.rows[behind.vp.YOffset]), "▸ 2 tool results")

	// A search started on that header begins with what the header stands
	// for: the summary of its first result, then its body, then the second.
	from := focusGroup(t, v.setSize(100, 4), 3)
	from.vp.SetYOffset(from.active.rowForMarker(from.focusedMarker))
	from = searchViewer(t, from, "/p/")
	require.Len(t, from.find.view.hits, 4, "the two Read calls and the summary of each result")
	for _, path := range []string{"/p/a.go", "/p/b.go"} {
		at := selectedFindPosition(t, from)
		msg := from.find.view.normal.messages[at.message]
		require.Equal(t, vault.RoleTool, msg.Role)
		assert.Equal(t, findSummary, at.field)
		assert.Contains(t, msg.ToolSummary, path)
		from = findKey(t, from, "n")
	}
	assert.True(t, from.find.wrapped, "both results lie after the header, the calls before it")

	// A result-only group opens like any other.
	results := findKey(t, focusGroup(t, v, 3), "enter")
	requireInOrder(t, ansi.Strip(results.active.content()), "▾ 2 tool results"+collapseHint, "▸ Read /p/a.go  ⋯ 1 line(s)", "▸ Read /p/b.go  ⋯ 1 line(s)", "Done.")
}

// A group whose first call leads an entry stands above the first text the
// entry shows: a blank row apart while it is closed, and directly above its
// call once it is open. An assistant entry has no heading in either state.
func TestViewerToolGroupBeforeProse(t *testing.T) {
	sess := vault.Session{RawJSONL: jsonlLines(t,
		userLine("go"),
		assistantLine("a1", []map[string]any{bashUse("c1", "prepare"), textBlock("Prepared."), bashUse("c2", "run")}),
		assistantLine("a2", []map[string]any{textBlock("Done.")}))}
	v := groupedViewer(80, 30).loadSession(sess, nil)
	command := "▸ 1 tool call · 1 command" + expandHint
	require.Equal(t, []string{command, command}, groupHeaders(v.active))
	first := v.active.rowForMarker(0)
	assert.Equal(t, []string{"", "Prepared."}, stripRows(v.active.rows[first+1:first+3]))
	assert.Equal(t, first+2, v.active.msgRowStart[1], "the entry starts on its first text")
	assert.NotContains(t, ansi.Strip(v.active.content()), "▌ Claude", "an assistant entry has no heading")
	assert.Equal(t, 2, strings.Count(ansi.Strip(v.View()), glyphAnswer), "one cue an entry")
	assert.Equal(t, first+3, v.active.rowForMarker(1), "the second header follows the text of its entry")
	assert.Empty(t, v.active.rows[first+4], "and a blank row ends its activity")

	// Both groups start in the same entry. A width change with the second
	// header on top returns to that header, not to the first.
	second := focusGroup(t, v.setSize(80, 4), 1)
	second.vp.SetYOffset(second.active.rowForMarker(second.focusedMarker))
	require.Equal(t, first+3, second.vp.YOffset)
	second = reflowed(t, second.setSize(60, 4))
	require.Equal(t, 59, second.wrapWidth)
	assert.Equal(t, second.active.rowForMarker(1), second.vp.YOffset)
	assert.Contains(t, ansi.Strip(second.active.rows[second.vp.YOffset]), "▸ 1 tool call · 1 command")
	assert.Greater(t, second.vp.YOffset, second.active.rowForMarker(0))

	open := findKey(t, findKey(t, v, "]"), "enter")
	assert.Equal(t, first, open.active.rowForMarker(0))
	assert.Equal(t, []string{"→ Bash prepare", "Prepared.", command}, stripRows(open.active.rows[first+1:first+4]), "the call stands directly under its header")
	assert.Equal(t, 2, strings.Count(ansi.Strip(open.View()), glyphAnswer), "the text keeps the cue of its entry below the call")
}

// A call without a summary has no row in any mode. It is no member of a
// group: it is not counted, starts none and does not split the prose around it.
func TestViewerToolGroupSilentCall(t *testing.T) {
	quiet := map[string]any{"type": "tool_use", "id": "quiet", "name": ""}
	sess := vault.Session{RawJSONL: jsonlLines(t,
		assistantLine("a1", []map[string]any{textBlock("Before."), quiet, textBlock("After.")}),
		assistantLine("a2", []map[string]any{quiet, bashUse("c1", "ls"), quiet}),
		toolResultFor("quiet", "orphan output"),
		assistantLine("a3", []map[string]any{textBlock("Done.")}))}
	v := groupedViewer(80, 30).loadSession(sess, nil)
	assert.Equal(t, []string{"▸ 1 tool call · 1 command" + expandHint}, groupHeaders(v.active))
	hidden := newViewerModel(DefaultStyles(), 80, 30).loadSession(sess, nil)
	header := v.active.rowForMarker(0)
	assert.Equal(t, hidden.active.rows[:header], v.active.rows[:header], "the prose around a silent call is one run in both modes")
	first := v.active.elements[v.active.groups[0].header+1]
	require.NotZero(t, first.limit, "the group starts on a call")
	assert.Equal(t, "Bash ls", v.active.messages[first.message].Parts[first.first].CallText(v.active.messages[first.message].Body), "one with a row")
	open := findKey(t, findKey(t, v, "]"), "enter").setSize(80, 3)
	require.Equal(t, open.active.rowForMarker(0), header)
	open.vp.SetYOffset(rowNamed(t, open.active, "→ Bash ls"))
	text, ok := open.copyText()
	require.True(t, ok)
	assert.Equal(t, "Bash ls", text)
}

// A hit inside a closed group shows the element it lies in, under the header
// and without opening the group. Header text is synthetic and never matches.
func TestViewerFindThroughClosedGroup(t *testing.T) {
	load := func(t *testing.T) viewerModel {
		t.Helper()
		v := groupedViewer(80, 10).loadSession(findToolsSession(t), nil)
		v.find.ctx = t.Context()
		require.Equal(t, []string{"▸ 1 tool call · 1 command" + expandHint, "▸ 1 tool call · 1 command" + expandHint}, groupHeaders(v.active),
			"the call between two paragraphs, and the last call with both results")
		return v
	}

	t.Run("group labels are not searched", func(t *testing.T) {
		for _, query := range []string{"tool call", "1 command", "enter to expand"} {
			v := searchViewer(t, load(t), query)
			assert.Empty(t, v.find.view.hits, query)
			assert.Len(t, groupHeaders(v.active), 2, "the plain view keeps the headers")
		}
	})

	t.Run("a call", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle-call")
		require.Len(t, v.find.view.hits, 2, "the call, and the summary above its result")
		position := selectedFindPosition(t, v)
		requireFindLanding(t, v, position)
		assert.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal)
		assert.Nil(t, v.opened, "a reveal opens no group")
		assert.Empty(t, v.parents)
		screen := ansi.Strip(v.active.content())
		requireInOrder(t, screen, "Looking now.", "▸ 1 tool call · 1 command", "→ Bash grep needle-call src", "Found it.", "▸ 1 tool call · 1 command")
		assert.NotContains(t, screen, "ls other")
		assert.NotContains(t, screen, "needle-result")

		// Cleared, it stays under its closed header until the reader leaves.
		v = findKey(t, v, "esc")
		require.False(t, v.find.view.plain)
		assert.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal)
		assert.Equal(t, v.wanted(), v.active.shown)
		normal := ansi.Strip(v.active.content())
		requireInOrder(t, normal, "Looking now.", "▸ 1 tool call · 1 command"+expandHint, "→ Bash grep needle-call src", "Found it.")
		text, ok := v.copyText()
		require.True(t, ok)
		assert.Equal(t, "Bash grep needle-call src", text)
		gone := findKey(t, v, "G")
		assert.Equal(t, reveal{}, gone.reveal)
		assert.Zero(t, rowsNamed(gone.active, "needle-call"))
		assert.Nil(t, gone.opened)

		// A search without a match keeps the reveal, and clearing it from a
		// row of other text retires it. Until the normal rows arrive the call
		// is still painted. It is no longer the reader's to copy or to open,
		// and a second clear on it reveals nothing.
		kept := searchViewer(t, v, "no such text")
		require.Equal(t, v.reveal, kept.reveal)
		kept.vp.SetYOffset(rowNamed(t, kept.active, "Looking now."))
		retired, cmd, _ := kept.Update(keyMsg("esc"))
		require.Equal(t, reveal{}, retired.reveal)
		require.True(t, retired.find.view.plain, "the normal rows are being prepared")
		retired.vp.SetYOffset(rowNamed(t, retired.active, "→ Bash grep needle-call"))
		assert.True(t, retired.rowsAwaitReader())
		assert.False(t, retired.showsTranscript(), "the call is not copied")
		again, more, _ := retired.Update(keyMsg("esc"))
		assert.Equal(t, reveal{}, again.reveal)
		for _, c := range []tea.Cmd{cmd, more} {
			again = settleViewerFind(t, again, c)
		}
		require.False(t, again.find.view.plain)
		assert.Zero(t, rowsNamed(again.active, "needle-call"))
		assert.True(t, again.showsTranscript())

		// Opening another group leaves the reveal alone.
		other := findKey(t, focusGroup(t, v, 1), "enter")
		assert.Equal(t, v.reveal, other.reveal)
		assert.Equal(t, 1, rowsNamed(other.active, "→ Bash grep needle-call"))
		other = findKey(t, other, "enter")
		assert.Equal(t, v.reveal, other.reveal, "nor does closing it")
		assert.Equal(t, 1, rowsNamed(other.active, "→ Bash grep needle-call"))

		// Opening its own group shows the call by the reader's choice. The
		// reveal is done, and closing the group hides the call with the rest.
		opened := findKey(t, focusGroup(t, v, 0), "enter")
		assert.Equal(t, reveal{}, opened.reveal)
		assert.Equal(t, opened.wanted(), opened.active.shown)
		assert.Equal(t, 1, rowsNamed(opened.active, "needle-call"))
		closed := findKey(t, opened, "enter")
		assert.Zero(t, rowsNamed(closed.active, "needle-call"), "a closed group shows none of its members")
		assert.Equal(t, visibility{prefs: groupedTools}, closed.active.shown)
	})

	t.Run("a short result", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle-result")
		require.Len(t, v.find.view.hits, 1)
		assert.Equal(t, reveal{message: 2, active: true}, v.reveal)
		screen := ansi.Strip(v.active.content())
		requireInOrder(t, screen, "Found it.", "▸ 1 tool call · 1 command", "▌ Tool result", "needle-result line")
		assert.NotContains(t, screen, "→ Bash", "the calls of its group stay hidden")
	})

	// A hit in a collapsed result opens its detail. Left behind, its marker is
	// shown under the closed header and holds the focus. When the reader
	// scrolls it away, the header that hides it again takes the focus.
	t.Run("a collapsed result", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle-deep")
		require.True(t, v.target.searchSelected)
		assert.Contains(t, ansi.Strip(v.View()), "[needle-deep]")
		v = findKey(t, v, "q")
		require.Equal(t, viewerTargetMain, v.target.kind)
		assert.Equal(t, reveal{message: 3, active: true}, v.reveal)
		assert.Equal(t, []int{groupMarker(0), groupMarker(1), 3}, v.active.markers)
		requireInOrder(t, ansi.Strip(v.active.content()), "Found it.", "▸ 1 tool call · 1 command", "▸ Bash ls other")
		v = v.focusMarker(1)
		require.Equal(t, 3, v.active.markers[v.focusedMarker])
		v = findKey(t, v, "g")
		assert.Equal(t, reveal{}, v.reveal, "scrolling away retires it")
		assert.Equal(t, []int{groupMarker(0), groupMarker(1)}, v.active.markers)
		assert.Equal(t, 1, v.focusedMarker, "the header of its group stands for the hidden marker")
		opened := findKey(t, v, "enter")
		assert.Contains(t, ansi.Strip(opened.active.content()), "▸ Bash ls other", "enter then opens the group that holds it")
	})

	t.Run("an open group needs no change", func(t *testing.T) {
		v := findKey(t, focusGroup(t, load(t), 1), "enter")
		open := v.opened
		require.NotNil(t, open)
		v = searchViewer(t, v, "needle-result")
		assert.Same(t, open, v.opened)
		assert.Same(t, open, v.appliedShown().opened, "the search rows keep the group open")
		screen := ansi.Strip(v.active.content())
		requireInOrder(t, screen, "▾ 1 tool call · 1 command", "→ Bash ls other", "needle-result line", "▸ tool result · enter to expand")
		// While the search stands, closing the group keeps the selected
		// occurrence readable and hides the other members.
		shut := findKey(t, focusGroup(t, v, 1), "enter")
		require.True(t, shut.find.view.plain)
		assert.Nil(t, shut.opened)
		assert.Equal(t, reveal{message: 2, active: true}, shut.reveal)
		assert.Contains(t, ansi.Strip(shut.active.content()), "needle-result line")
		assert.NotContains(t, ansi.Strip(shut.active.content()), "→ Bash ls other")

		v = findKey(t, v, "esc")
		assert.Same(t, open, v.opened)
		assert.Contains(t, ansi.Strip(v.active.content()), "→ Bash ls other")
		// The result was already shown by the reader's own group, so closing
		// that group hides it: the search left nothing revealed behind.
		shut = findKey(t, focusGroup(t, v, 1), "enter")
		assert.Equal(t, reveal{}, shut.reveal)
		assert.Zero(t, rowsNamed(shut.active, "needle-result"))
		assert.Equal(t, visibility{prefs: groupedTools}, shut.active.shown)

		// Leaving a detail that a search opened asks for its marker to be
		// revealed, and the transcript's rows are prepared again for it. Until
		// they arrive enter does nothing. The group already shows that marker,
		// so closing the group afterwards hides it too.
		left, returning, _ := searchViewer(t, v, "needle-deep").Update(keyMsg("q"))
		require.Equal(t, viewerTargetMain, left.target.kind)
		require.Equal(t, reveal{message: 3, active: true}, left.reveal)
		require.NotEqual(t, left.reveal, left.active.shown.reveal, "the rows on screen predate the reveal")
		early, _, _ := focusGroup(t, left, 1).Update(keyMsg("enter"))
		assert.Same(t, open, early.opened, "rows that await the frame's reveal toggle nothing")
		assert.Equal(t, left.reveal, early.reveal)
		left = settleViewerFind(t, left, returning)
		require.False(t, left.find.view.plain)
		require.Equal(t, left.reveal, left.active.shown.reveal)
		left = findKey(t, focusGroup(t, left, 1), "enter")
		assert.Equal(t, reveal{}, left.reveal)
		assert.Equal(t, visibility{prefs: groupedTools}, left.active.shown)
		assert.Zero(t, rowsNamed(left.active, "Bash ls other"))

		// A detail that a search opened and the reader kept is a frame of its
		// own, without groups. The transcript behind it keeps its own.
		selected := searchViewer(t, v, "needle-deep")
		require.True(t, selected.target.searchSelected)
		held, cmd, _ := selected.Update(keyMsg("esc"))
		require.True(t, held.find.view.plain, "its normal rows are still being prepared")
		assert.True(t, held.showsTranscript(), "the detail on screen is no row of the transcript's groups")
		// Nor of its preferences: the detail was prepared before a change of
		// mode, and it shows its message under every mode.
		moved, pending, _ := setViewerPrefs(t, selected, fullTools).Update(keyMsg("esc"))
		require.True(t, moved.find.view.plain)
		assert.True(t, moved.showsTranscript())
		text, ok := moved.copyText()
		require.True(t, ok)
		assert.Contains(t, text, "needle-deep")
		settleViewerFind(t, moved, pending)
		detail := settleViewerFind(t, held, cmd)
		require.Equal(t, viewerTargetTool, detail.target.kind)
		require.False(t, detail.target.searchSelected)
		assert.Nil(t, detail.opened)
		assert.Equal(t, visibility{prefs: groupedTools, detail: true}, detail.active.shown)
		back := findKey(t, detail, "q")
		require.Equal(t, viewerTargetMain, back.target.kind)
		assert.Same(t, open, back.opened)
		assert.Contains(t, ansi.Strip(back.active.content()), "→ Bash ls other")
	})
}

// A committed search keeps its plain view while the reader opens and closes a
// group in it. The rows are prepared again in the worker, and until they
// arrive nothing on the old ones is copied or opened.
func TestViewerFindGroupToggle(t *testing.T) {
	v := groupedViewer(80, 14).loadSession(findToolsSession(t), nil)
	v.find.ctx = t.Context()
	v = searchViewer(t, v, "Found it")
	require.True(t, v.find.view.plain)
	position := selectedFindPosition(t, v)
	v = focusGroup(t, v, 1)
	assert.Contains(t, ansi.Strip(v.View()), "▶ 1 tool call · 1 command")
	header := v.active.rowForMarker(v.focusedMarker)
	assert.Equal(t, []string{"", "▌ Claude" + fixtureClock}, []string{v.active.rows[header+1], ansi.Strip(v.active.rows[header+2])},
		"the plain view closes the entry below its header, as the normal view does")

	pending, cmd, action := v.Update(keyMsg("enter"))
	require.Equal(t, viewerNone, action)
	require.NotNil(t, cmd, "the rows are prepared off Update")
	require.NotNil(t, pending.opened)
	assert.True(t, pending.rowsAwaitReader())
	assert.False(t, pending.showsTranscript(), "nothing on the old rows is copied")
	same, _ := pending.openFocusedMarker()
	assert.Same(t, pending.opened, same.opened, "nor toggled twice")

	open := settleViewerFind(t, pending, cmd)
	require.True(t, open.find.view.plain)
	assert.False(t, open.rowsAwaitReader())
	assert.Equal(t, position, selectedFindPosition(t, open))
	assert.Equal(t, groupMarker(1), open.active.markers[open.focusedMarker])
	screen := ansi.Strip(open.View())
	requireInOrder(t, screen, "[Found it]", "▼ 1 tool call · 1 command"+collapseHint, "→ Bash ls other", "needle-result line")
	assert.Equal(t, 1, strings.Count(open.View(), "▼"))

	// A frame suspended before the rows arrived prepares them when it returns.
	suspended := pending.targetSnapshot().frame
	require.Same(t, pending.opened, suspended.opened)
	restored := pending.resetFind().restoreTarget(suspended)
	assert.True(t, restored.rowsAwaitReader())
	restored, restoredCmd := restored.nextFindCommand()
	restored = settleViewerFind(t, restored, restoredCmd)
	require.True(t, restored.find.view.plain)
	assert.False(t, restored.rowsAwaitReader())
	assert.Equal(t, position, selectedFindPosition(t, restored))
	assert.Contains(t, ansi.Strip(restored.active.content()), "→ Bash ls other")

	// With the header on top, as a ]/[ jump to it leaves it, the plain view
	// keeps it there through both changes.
	onTop := v
	onTop.vp.SetYOffset(onTop.active.rowForMarker(onTop.focusedMarker))
	row := onTop.vp.YOffset
	require.Contains(t, ansi.Strip(strings.Split(onTop.View(), "\n")[1]), "▶ 1 tool call · 1 command")
	for _, glyph := range []string{"▼", "▶"} {
		onTop = findKey(t, onTop, "enter")
		assert.Equal(t, row, onTop.vp.YOffset)
		assert.Contains(t, ansi.Strip(strings.Split(onTop.View(), "\n")[1]), glyph+" 1 tool call · 1 command")
	}

	// A search started on a header begins at the call the header stands for,
	// not at the start of the entry that holds it.
	entry := v.find.view.normal.messages[1]
	require.True(t, entry.Parts[3].Call, "the second group starts on the last call of the first answer")
	from := v
	from.vp.SetYOffset(from.active.rowForMarker(from.focusedMarker))
	from = searchViewer(t, from, "o")
	started := selectedFindPosition(t, from)
	assert.Equal(t, 1, started.message)
	assert.GreaterOrEqual(t, started.offset, entry.Parts[3].Start, "past the prose before the call")

	// The separator below a closed header is a row of that header. When the
	// group opens the separator moves below its members, and the reader is
	// left on the header, not pushed past it.
	below := searchViewer(t, v.setSize(80, 6), "find it")
	require.Len(t, below.find.view.hits, 1, "the prompt, far above")
	below = focusGroup(t, below, 1)
	closedHeader := below.active.rowForMarker(below.focusedMarker)
	below.vp.SetYOffset(closedHeader + 1)
	require.Empty(t, below.active.rows[below.vp.YOffset])
	below = findKey(t, below, "enter")
	require.NotNil(t, below.opened)
	assert.Equal(t, below.active.rowForMarker(below.focusedMarker), below.vp.YOffset)
	assert.Contains(t, ansi.Strip(below.active.rows[below.vp.YOffset]), "▾ 1 tool call · 1 command")

	// From the same separator, a change to full mode leaves no header. Its
	// first member stands for it, from that member's first row.
	away := searchViewer(t, v.setSize(80, 6), "find it")
	away.vp.SetYOffset(closedHeader + 1)
	require.Empty(t, away.active.rows[away.vp.YOffset])
	away = setViewerPrefs(t, away, fullTools)
	assert.Equal(t, rowNamed(t, away.active, "→ Bash ls other"), away.vp.YOffset)

	// The separator that closes an answer is a row of that answer's text. The
	// reader there stays there when the group of calls that lead the entry
	// opens, however many rows it puts above the text.
	led := groupedViewer(80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		userLine("find it"),
		assistantLine("a1", []map[string]any{bashUse("c1", "prepare"), bashUse("c2", "verify"), textBlock("a short answer")}),
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("closing\n\n", 12) + "done")}))}, nil)
	led.find.ctx = t.Context()
	led = focusGroup(t, searchViewer(t, led, "find it"), 0)
	// The heading of the entry is a row of the entry, whichever element it
	// heads: the answer while the group is closed, the first call once open.
	heading := led
	heading.vp.SetYOffset(rowNamed(t, heading.active, "a short answer") - 1)
	require.Contains(t, ansi.Strip(heading.active.rows[heading.vp.YOffset]), "▌ Claude")
	heading = findKey(t, heading, "enter")
	assert.Contains(t, ansi.Strip(heading.active.rows[heading.vp.YOffset]), "▌ Claude")
	assert.Equal(t, rowNamed(t, heading.active, "→ Bash prepare")-1, heading.vp.YOffset)
	for _, glyph := range []string{"▾", "▸"} {
		led.vp.SetYOffset(rowNamed(t, led.active, "a short answer") + 1)
		require.Empty(t, led.active.rows[led.vp.YOffset])
		led = findKey(t, led, "enter")
		require.Contains(t, ansi.Strip(led.active.content()), glyph+" 2 tool calls")
		assert.Equal(t, rowNamed(t, led.active, "a short answer")+1, led.vp.YOffset, "the separator below the answer, with the group "+glyph)
		assert.Empty(t, led.active.rows[led.vp.YOffset])
	}

	// A row of text keeps its exact place. Prose that hidden calls leave as
	// one run is three runs once the calls are shown, and the reader in the
	// last part stays on the line they read.
	split := newViewerModel(DefaultStyles(), 80, 6).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		userLine("find it"),
		assistantLine("m", []map[string]any{textBlock(strings.Repeat("first part\n\n", 6) + "end one"), bashUse("c1", "one"),
			textBlock(strings.Repeat("second part\n\n", 6) + "end two"), bashUse("c2", "two"), textBlock("third part\n\nthe line read\n\nend three")}),
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("closing\n\n", 12) + "done")}))}, nil)
	split.find.ctx = t.Context()
	split = searchViewer(t, split, "find it")
	split.vp.SetYOffset(rowNamed(t, split.active, "the line read"))
	split = setViewerPrefs(t, split, fullTools)
	require.Contains(t, ansi.Strip(split.active.content()), "→ Bash two")
	assert.Equal(t, rowNamed(t, split.active, "the line read"), split.vp.YOffset)

	// A draft opened over the pending change and cancelled still gets the
	// rows the reader asked for.
	closing, pendingCmd, _ := open.Update(keyMsg("enter"))
	closing, draft, _ := closing.Update(keyMsg("/"))
	closing, cancelled, _ := closing.Update(keyMsg("esc"))
	for _, cmd := range []tea.Cmd{pendingCmd, draft, cancelled} {
		closing = settleViewerFind(t, closing, cmd)
	}
	require.True(t, closing.find.view.plain)
	assert.Nil(t, closing.opened)
	assert.False(t, closing.rowsAwaitReader())
	assert.NotContains(t, ansi.Strip(closing.active.content()), "→ Bash ls other")

	// Clearing the search returns to the normal view with the group as the
	// reader left it.
	cleared := findKey(t, open, "esc")
	require.False(t, cleared.find.view.plain)
	assert.Same(t, open.opened, cleared.opened)
	assert.Equal(t, cleared.wanted(), cleared.active.shown)
	assert.Contains(t, ansi.Strip(cleared.active.content()), "→ Bash ls other")
}

// Search work can be pending over the normal view: a fuzzy row accepted and
// not yet prepared, or a draft cancelled after a resize. A group closed then,
// or a tool mode changed, takes its rows off the screen on that key. Nothing
// the reader has just hidden is left to copy or to open.
func TestViewerGroupToggleUnderPendingFind(t *testing.T) {
	load := func(t *testing.T) (viewerModel, groupKey) {
		t.Helper()
		v := groupedViewer(80, 40).loadSession(findToolsSession(t), nil)
		v.find.ctx = t.Context()
		v = findKey(t, focusGroup(t, v, 1), "enter")
		require.Contains(t, ansi.Strip(v.active.content()), "→ Bash ls other")
		v = findKey(t, v, "]") // the collapsed result inside the open group
		require.Equal(t, 3, v.active.markers[v.focusedMarker])
		v.vp.SetYOffset(rowNamed(t, v.active, "→ Bash ls other"))
		return v, v.active.groups[1].key
	}
	pendings := map[string]func(*testing.T, viewerModel) (viewerModel, []tea.Cmd){
		"an accepted fuzzy row": func(t *testing.T, v viewerModel) (viewerModel, []tea.Cmd) {
			v = findKey(t, findKey(t, v, "ctrl+f"), "closing")
			require.NotEmpty(t, v.find.picker.results.hits)
			v, accept, _ := v.Update(keyMsg("enter"))
			return v, []tea.Cmd{accept}
		},
		"a draft cancelled after a resize": func(t *testing.T, v viewerModel) (viewerModel, []tea.Cmd) {
			v = findKey(t, v, "/")
			v = v.setSize(60, 40)
			v, resized := v.nextFindCommand()
			v, cancelled, _ := v.Update(keyMsg("esc"))
			return v, []tea.Cmd{resized, cancelled}
		},
	}
	changes := map[string]func(viewerModel, groupKey) viewerModel{
		"closing the group": func(v viewerModel, key groupKey) viewerModel { return v.toggleGroup(key) },
		"hiding tools":      func(v viewerModel, _ groupKey) viewerModel { return v.setPrefs(readerPrefs{}) },
	}
	for pending, start := range pendings {
		for change, apply := range changes {
			t.Run(pending+", "+change, func(t *testing.T) {
				open, key := load(t)
				v, cmds := start(t, open)
				require.False(t, v.find.editing)
				require.False(t, v.find.view.plain, "the normal rows are on screen")
				require.NotNil(t, v.find.latest, "with search work pending")
				require.Contains(t, ansi.Strip(v.View()), "→ Bash ls other")
				text, ok := v.copyText()
				require.True(t, ok)
				require.Equal(t, "Bash ls other", text)

				v = apply(v, key)
				require.NotNil(t, v.find.latest, "the work is still pending")
				assert.False(t, v.rowsAwaitReader(), "the normal rows follow the reader at once")
				assert.Equal(t, v.wanted(), v.active.shown)
				screen := ansi.Strip(v.View())
				assert.NotContains(t, screen, "→ Bash ls other")
				assert.NotContains(t, screen, "▸ Bash ls other", "nor the marker of the collapsed result")
				assert.NotContains(t, v.View(), "▶ Bash", "which no longer has the focus")
				if text, ok := v.copyText(); ok {
					assert.NotContains(t, text, "ls other")
					assert.NotContains(t, text, "log line")
				}
				same, action := v.openFocusedMarker()
				assert.Equal(t, viewerNone, action)
				assert.Equal(t, viewerTargetMain, same.target.kind, "enter opens no hidden result")
				assert.Empty(t, same.parents)

				for _, cmd := range cmds {
					v = settleViewerFind(t, v, cmd)
				}
				v, last := v.nextFindCommand()
				v = settleViewerFind(t, v, last)
				assert.Nil(t, v.find.latest)
				assert.False(t, v.rowsAwaitReader())
				assert.NotContains(t, ansi.Strip(v.active.content()), "→ Bash ls other")
				assert.Equal(t, v.contentWidth(), v.wrapWidth)
			})
		}
	}
}

// The reader's place follows a header: it stays on top while its group is
// toggled, its first member takes its place where the mode has no header, and
// a member that closes under the reader gives its place to the header.
func TestViewerToolGroupKeepsReadingPlace(t *testing.T) {
	var lines []map[string]any
	for i := range 6 {
		id := fmt.Sprintf("c%d", i)
		lines = append(lines,
			assistantLine("a"+id, []map[string]any{textBlock(fmt.Sprintf("answer %d\n\n", i) + strings.Repeat("paragraph\n\n", 6) + "end"),
				bashUse(id, "run "+id), bashUse("x"+id, "check "+id)}),
			toolResultFor(id, "output of "+id),
			toolResultFor("x"+id, "checked "+id))
	}
	v := reflowed(t, groupedViewer(80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t, lines...)}, nil))
	top := func(v viewerModel) string { return ansi.Strip(v.active.rows[v.vp.YOffset]) }
	require.Len(t, v.active.groups, 6)

	// On the header: opening and closing its group moves nothing.
	v = focusGroup(t, v, 3)
	header := v.active.rowForMarker(v.focusedMarker)
	v.vp.SetYOffset(header)
	open := findKey(t, v, "enter")
	assert.Equal(t, header, open.vp.YOffset)
	assert.Contains(t, top(open), "▾ 2 tool calls · 2 commands")
	closed := findKey(t, open, "enter")
	assert.Equal(t, header, closed.vp.YOffset)
	assert.Equal(t, v.active.rows, closed.active.rows)
	// So does the separator that follows a closed header.
	closed.vp.SetYOffset(header + 1)
	require.Empty(t, top(closed))
	noted := closed.setPrefs(readerPrefs{system: true, tools: toolsGrouped})
	assert.Equal(t, header+1, noted.vp.YOffset)

	// Leaving grouped mode: the first member stands for the header.
	for name, from := range map[string]viewerModel{"closed": v, "open": open} {
		full := from.setPrefs(fullTools)
		assert.Contains(t, top(full), "→ Bash run c3", name)
		assert.Equal(t, rowNamed(t, full.active, "→ Bash run c3"), full.vp.YOffset, name)
		hidden := from.setPrefs(readerPrefs{})
		assert.Empty(t, top(hidden), "%s: the blank row that follows the answer before it", name)
		assert.Equal(t, rowNamed(t, hidden.active, "answer 4")-1, hidden.vp.YOffset, name)
	}
	led := groupedViewer(80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		userLine("go\n\n"+strings.Repeat("context\n\n", 8)+"end"),
		assistantLine("a1", []map[string]any{bashUse("c1", "first")}),
		toolResultFor("c1", "output"),
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("closing\n\n", 12) + "end")}))}, nil)
	led.vp.SetYOffset(led.active.rowForMarker(0))
	require.Contains(t, top(led), "▸ 1 tool call · 1 command")
	full := led.setPrefs(fullTools)
	assert.Contains(t, top(full), "→ Bash first", "its first call, which leads its entry")

	// A member that closes under the reader gives its place to its header.
	inside := open
	inside.vp.SetYOffset(rowNamed(t, inside.active, "output of c3"))
	require.Contains(t, top(inside), "output of c3")
	shut := findKey(t, inside, "enter")
	assert.Equal(t, header, shut.vp.YOffset, "the header of the group that closed under the reader")
	assert.Contains(t, top(shut), "▸ 2 tool calls · 2 commands")
	assert.Equal(t, v.active.rows, shut.active.rows)

	// A width change, a frame restored at another width and a draft cancelled
	// after a resize all lay the rows out again. The header the reader was on
	// is still on top, whether its group is open or closed.
	for name, at := range map[string]viewerModel{"closed": v, "open": open} {
		glyph := map[string]string{"closed": "▸", "open": "▾"}[name]
		onTop := func(t *testing.T, got viewerModel) {
			t.Helper()
			require.Equal(t, got.contentWidth(), got.wrapWidth, name)
			assert.Contains(t, top(got), glyph+" 2 tool calls · 2 commands", name)
			assert.Equal(t, got.active.rowForMarker(got.focusedMarker), got.vp.YOffset, name)
			assert.Equal(t, groupMarker(3), got.active.markers[got.focusedMarker], name)
		}
		require.Equal(t, at.active.rowForMarker(at.focusedMarker), at.vp.YOffset)
		onTop(t, reflowed(t, at.setSize(60, 8)))
		onTop(t, reflowed(t, at.setSize(60, 8).restoreTarget(at.targetSnapshot().frame)))
		draft := resizeTargetViewer(t, findKey(t, at, "/"), 60)
		cancelled := findKey(t, draft, "esc")
		require.False(t, cancelled.find.view.plain, name)
		onTop(t, cancelled)
		// A search started there and cleared without a selection returns to it
		// and reveals nothing of the group.
		cleared := findKey(t, searchViewer(t, at, "no such text"), "esc")
		require.False(t, cleared.find.view.plain, name)
		assert.Equal(t, reveal{}, cleared.reveal, name)
		assert.Contains(t, top(cleared), glyph+" 2 tool calls · 2 commands", name)
	}

	// A group opened above the window leaves the reader on the row they read.
	below := focusGroup(t, v, 0)
	below.vp.SetYOffset(rowNamed(t, below.active, "answer 3") + 3)
	want := top(below)
	opened := findKey(t, below, "enter")
	assert.Equal(t, want, top(opened))
	assert.Equal(t, below.vp.YOffset+len(opened.active.rows)-len(below.active.rows), opened.vp.YOffset)
}

// A header has no text. c on it says so and tells how to reach the calls.
func TestAppToolGroupCopy(t *testing.T) {
	sess, _ := toolsSession(t)
	m := appFindKey(t, visibilityApp(t, sess, 100, 12), "t")
	var clipboard bytes.Buffer
	m.clipOut = &clipboard
	m.viewer.vp.SetYOffset(m.viewer.active.rowForMarker(0))
	open, onHeader := m.viewer.groupOnTop()
	require.True(t, onHeader)
	require.False(t, open)
	_, ok := m.viewer.currentMessage()
	assert.False(t, ok, "a synthetic row has no message")
	next, cmd := m.Update(keyMsg("c"))
	runCmds(cmd)
	assert.Empty(t, clipboard.String())
	assert.Equal(t, "a tool group has no text to copy · ]/[ and enter expand it", next.(Model).status)

	// An open group has nothing left to expand: its header points below.
	m = appFindKey(t, appFindKey(t, m, "]"), "enter")
	next, cmd = m.Update(keyMsg("c"))
	runCmds(cmd)
	assert.Empty(t, clipboard.String())
	assert.Equal(t, "a tool group has no text to copy · its rows are below it", next.(Model).status)

	// The rows of an open group copy what they copy in full mode.
	m.viewer.vp.SetYOffset(rowNamed(t, m.viewer.active, "→ Bash go build ./..."))
	_, onHeader = m.viewer.groupOnTop()
	require.False(t, onHeader)
	_, cmd = m.Update(keyMsg("c"))
	runCmds(cmd)
	assert.Equal(t, osc52Sequence("Bash go build ./..."), clipboard.String())
}

// Codex records a call on its own line. A patch recorded between two calls of
// one entry separates their groups, in the order the archive has them: the
// ordering internal/vault's TestCodexFileChangeLegacy_AnchorsAndWarnings pins
// for the decoder.
func TestViewerToolGroupsAroundCodexEdit(t *testing.T) {
	event := codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "edit",
		"success": true, "status": "completed", "changes": map[string]any{"a": map[string]any{"type": "add", "content": "added\n"}}})
	for _, kind := range []string{"function_call", "custom_tool_call"} {
		t.Run(kind, func(t *testing.T) {
			call := func(label string) map[string]any {
				if kind == "function_call" {
					return codexEnv("response_item", map[string]any{"type": kind, "name": "exec_command", "arguments": fmt.Sprintf(`{"cmd":%q}`, label)})
				}
				return codexEnv("response_item", map[string]any{"type": kind, "name": "exec", "input": label})
			}
			sess := codexSession(t, codexParentID, "", "", call("grep before-edit"), event, call("rg after-edit"))
			v := groupedViewer(80, 16).loadSession(sess, nil)
			v.find.ctx = t.Context()
			require.Len(t, v.active.messages, 2, "both calls belong to one entry")
			command := "▸ 1 tool call · 1 command" + expandHint
			assert.Equal(t, []string{command, command}, groupHeaders(v.active), "a search run through a shell is a command")
			assert.Equal(t, []int{groupMarker(0), 1, groupMarker(1)}, v.active.markers)
			screen := ansi.Strip(v.active.content())
			requireInOrder(t, screen, command, "1 file changed (+1 −0)", command)
			assert.NotContains(t, screen, "-edit")
			assert.NotContains(t, screen, "▌ Codex", "an entry of calls alone has no header while they are hidden")

			// Each group opens on its own call.
			for group, label := range []string{"before-edit", "after-edit"} {
				open := findKey(t, focusGroup(t, v, group), "enter")
				content := ansi.Strip(open.active.content())
				assert.Contains(t, content, label)
				assert.NotContains(t, content, []string{"after-edit", "before-edit"}[group])
			}
			both := findKey(t, focusGroup(t, findKey(t, focusGroup(t, v, 0), "enter"), 1), "enter")
			requireInOrder(t, ansi.Strip(both.active.content()), "▾ 1 tool call", "before-edit", "1 file changed", "▾ 1 tool call", "after-edit")

			// A search for the second call lands on it, below the patch.
			found := searchViewer(t, v.setSize(80, 4), "after-edit")
			require.Len(t, found.find.view.hits, 1)
			assert.Greater(t, found.vp.YOffset, found.active.rowForMarker(1), "below the edit")
			assert.Contains(t, ansi.Strip(found.View()), "[after-edit]")
			assert.Zero(t, rowsNamed(found.active, "before-edit"))
			assert.Nil(t, found.opened)

			// Full mode shows both calls in the same physical order.
			requireInOrder(t, ansi.Strip(v.setPrefs(fullTools).active.content()), "before-edit", "1 file changed", "after-edit")
		})
	}

	// The patch call, the recorded change and the failed output of that test:
	// the call and its output are tool activity on either side of the edit.
	sess := codexSession(t, codexParentID, "", "", codexHumanLine("Edit the example."),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "apply_patch", "call_id": "private-id", "input": codexAddPatch}),
		codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "private-id", "success": true, "status": "completed",
			"changes": map[string]any{"/p/a": map[string]any{"type": "add", "content": "recorded content\n"}}}),
		codexOutput("private-id", `{"output":"private-error","metadata":{"exit_code":1}}`))
	v := groupedViewer(80, 16).loadSession(sess, nil)
	headers := groupHeaders(v.active)
	require.Len(t, headers, 2)
	assert.Equal(t, "▸ 1 tool call · 1 other"+expandHint, headers[0], "a patch call is no command")
	assert.Equal(t, "▸ 1 tool result"+expandHint, headers[1])
	require.Len(t, v.active.markers, 3)
	edit := v.active.messages[v.active.markers[1]]
	assert.True(t, edit.Edit, "the recorded change keeps its own marker between them")
	assert.Less(t, v.active.rowForMarker(0), v.active.rowForMarker(1))
	assert.Less(t, v.active.rowForMarker(1), v.active.rowForMarker(2))
}

// A long executable input is a placeholder in its entry and a marker beside
// it. The group counts the call once, and the marker opens from inside it.
func TestViewerToolGroupLinkedInput(t *testing.T) {
	sess, code := codeInputSession(t)
	v := groupedViewer(80, 40).loadSession(sess, nil)
	require.Equal(t, []string{"▸ 1 tool call · 1 command" + expandHint, "▸ 2 tool results" + expandHint}, groupHeaders(v.active),
		"the launch separates the output of the spawn call and of the input from their calls")
	open := findKey(t, focusGroup(t, v, 0), "enter")
	requireInOrder(t, ansi.Strip(open.active.content()), "▾ 1 tool call · 1 command", "→ exec · input", "▸ exec · input  ⋯", "subagent ", "▸ 2 tool results")
	input := findKey(t, open, "]")
	msg := input.active.messages[input.active.markers[input.focusedMarker]]
	require.Equal(t, "exec · input", msg.ToolSummary)
	detail := findKey(t, input, "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	text, ok := detail.copyText()
	require.True(t, ok)
	assert.Equal(t, code, text)
	back := findKey(t, detail, "q")
	assert.Equal(t, input.View(), back.View())
}

// A global result on a collapsed result inside a closed group opens its
// detail. The frame behind it shows the marker under the closed header, and
// the header takes the focus once the marker is hidden again.
func TestViewerJumpIntoClosedGroup(t *testing.T) {
	sess := vault.Session{UUID: "9r0up500-0000-0000-0000-000000000000", RawJSONL: jsonlLines(t,
		userLine("build\n\n"+strings.Repeat("context\n\n", 12)+"end"),
		assistantLine("a1", []map[string]any{textBlock("Building."), bashUse("c1", "make all")}),
		toolResultFor("c1", bigBody()),
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("later\n\n", 20) + "end")}))}
	v := groupedViewer(80, 8).loadSession(sess, nil)
	require.Equal(t, []int{groupMarker(0)}, v.active.markers)

	// Without a reveal the marker has no row: the header stands for it.
	assert.Equal(t, 0, v.active.markerOf(2))
	assert.Equal(t, -1, v.active.markerOf(1), "an answer has no marker")

	result := v.jumpTo("", 2)
	require.Equal(t, viewerTargetTool, result.target.kind)
	assert.Contains(t, ansi.Strip(result.View()), "log line 0")
	back := findKey(t, result, "q")
	require.Equal(t, viewerTargetMain, back.target.kind)
	assert.Equal(t, reveal{message: 2, active: true}, back.reveal)
	assert.Nil(t, back.opened)
	assert.Equal(t, []int{groupMarker(0), 2}, back.active.markers)
	assert.Equal(t, 1, back.focusedMarker)
	requireInOrder(t, ansi.Strip(back.active.content()), "Building.", "▸ 1 tool call · 1 command", "▸ Bash make all")
	assert.Contains(t, ansi.Strip(back.View()), "▶ Bash make all")
	gone := findKey(t, back, "G")
	assert.Equal(t, reveal{}, gone.reveal)
	assert.Equal(t, []int{groupMarker(0)}, gone.active.markers)
	assert.Equal(t, 0, gone.focusedMarker, "the focus lands on the group header")
}

// Tool names come from the archive and decide only a count. Nothing of them
// reaches a header, in either view.
func TestToolGroupRowsEscapeControlSequences(t *testing.T) {
	raw := jsonlLines(t,
		assistantLine("m", []map[string]any{textBlock("before"), namedUse("c1", hostileText, map[string]any{"x": hostileText}), textBlock("after")}),
		toolResultFor("c1", "result "+hostileText))
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil)
	require.Len(t, messages, 2)
	st := DefaultStyles()
	closed := renderTranscript(vault.PlatformClaudeCode, messages, st, 60, visibility{prefs: groupedTools})
	require.Equal(t, []string{"▸ 1 tool call · 1 other" + expandHint, "▸ 1 tool result" + expandHint}, groupHeaders(closed))
	var open *openGroups
	for _, g := range closed.groups {
		open = open.toggled(g.key)
	}
	filters := []visibility{{prefs: groupedTools}, {prefs: groupedTools, opened: open}, {prefs: fullTools}, {},
		{prefs: groupedTools, reveal: reveal{message: 0, part: 2, active: true}}}
	for _, width := range []int{0, 40} {
		for _, from := range filters {
			prev := renderTranscript(vault.PlatformClaudeCode, messages, st, width, from)
			requireInert(t, "group rows", prev.content())
			requireInert(t, "focused group rows", strings.Join(prev.focusedRows, "\n"))
			for _, to := range filters {
				requireInert(t, "rows kept across a filter change", prev.refiltered(st, to).content())
			}
		}
	}
	v := groupedViewer(60, 12).loadSession(vault.Session{RawJSONL: raw}, nil)
	v.find.ctx = t.Context()
	found := searchViewer(t, v, "result")
	require.True(t, found.reveal.active)
	requireInert(t, "find rows with group headers", found.View())
	assert.Len(t, groupHeaders(found.active), 2)
}
