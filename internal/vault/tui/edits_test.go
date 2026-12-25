package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hiddenEdits are the preferences of a reader that hid the edit markers.
var hiddenEdits = readerPrefs{hideEdits: true}

// An opening shows every edit marker. d hides them and shows them again in
// each tool mode, and changes nothing else: no other row, no group and no
// classification.
func TestAppEditsPreference(t *testing.T) {
	claude, files := toolsSession(t)
	for _, tc := range []struct {
		name   string
		sess   vault.Session
		marker string
	}{
		{"Claude", claude, "▸ Edit /p/a.go (+1 −1)"},
		{"Codex", codexToolsSession(t), "▸ 1 file changed (+1 −0)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := tc.sess.Platform.OrClaude()
			m := visibilityApp(t, tc.sess, 100, 60)
			for _, mode := range []toolMode{toolsHidden, toolsGrouped, toolsFull} {
				require.Equal(t, readerPrefs{tools: mode}, m.prefs)
				shown, layout := ansi.Strip(m.View()), m.viewer.active
				assert.Contains(t, shown, "t tools "+mode.label()+" · d edits on · ")
				assert.Equal(t, 1, strings.Count(shown, tc.marker))

				m = appFindKey(t, m, "d")
				require.Equal(t, readerPrefs{tools: mode, hideEdits: true}, m.prefs)
				hidden := ansi.Strip(m.View())
				assert.Contains(t, hidden, "t tools "+mode.label()+" · d edits off · ")
				assert.NotContains(t, hidden, tc.marker)
				rows := slices.DeleteFunc(slices.Clone(layout.rows), func(row string) bool { return strings.Contains(ansi.Strip(row), tc.marker) })
				require.Len(t, rows, len(layout.rows)-1, "a marker is one row and has no separator of its own")
				assert.Equal(t, rows, m.viewer.active.rows, "%s: no other row changes", mode.label())
				assert.Len(t, m.viewer.active.markers, len(layout.markers)-1)
				assert.Equal(t, groupHeaders(layout), groupHeaders(m.viewer.active), "a filter changes no group")
				assert.Equal(t, renderTranscript(platform, m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: m.prefs}), m.viewer.active)
				require.Len(t, m.viewer.active.msgRowStart, len(m.viewer.active.messages), "the canonical scope stays complete")

				m = appFindKey(t, m, "d")
				assert.Equal(t, shown, ansi.Strip(m.View()))
				assert.Equal(t, layout, m.viewer.active)
				m = appFindKey(t, m, "t")
			}
		})
	}

	// A printable toggle typed into a query or an editor is text.
	m := visibilityApp(t, claude, 100, 60)
	typed := appFindKey(t, appFindKey(t, m, "/"), "d")
	assert.Equal(t, "d", typed.viewer.find.input.Value())
	assert.Equal(t, readerPrefs{}, typed.prefs)
	picked := appFindKey(t, appFindKey(t, m, "ctrl+f"), "d")
	assert.Equal(t, "d", picked.viewer.find.input.Value(), "the fuzzy picker takes it as well")
	assert.Equal(t, readerPrefs{}, picked.prefs)
	renamed := appFindKey(t, appFindKey(t, m, "e"), "d")
	assert.True(t, strings.HasSuffix(renamed.renameInput.Value(), "d"))
	assert.Equal(t, readerPrefs{}, renamed.prefs)

	// The preference follows the reader out of a sidecar and into another
	// session.
	codex := codexToolsSession(t)
	st := &stubStore{sessions: []vault.Session{claude, codex}, files: map[string][]vault.File{claude.UUID: files}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	m = appFindKey(t, appFindResize(t, m, 100, 60), "enter")
	require.Equal(t, claude.UUID, m.viewer.sess.UUID)
	m = appFindKey(t, appFindKey(t, appFindKey(t, m, "]"), "]"), "enter")
	require.Equal(t, viewerTargetSidecar, m.viewer.target.kind)
	assert.NotContains(t, ansi.Strip(m.View()), "d edits", "a sidecar without an edit names no toggle")
	m = appFindKey(t, appFindKey(t, m, "d"), "q")
	require.Equal(t, viewerTargetMain, m.viewer.target.kind)
	assert.Equal(t, hiddenEdits, m.viewer.active.shown.prefs, "a suspended frame is refreshed on return")
	assert.NotContains(t, ansi.Strip(m.View()), "▸ Edit")
	assert.Contains(t, ansi.Strip(m.View()), "d edits off")
	m = appFindKey(t, m, "q")
	require.Equal(t, modeList, m.mode)
	m = appFindKey(t, appFindKey(t, m, "down"), "enter")
	require.Equal(t, codex.UUID, m.viewer.sess.UUID)
	assert.NotContains(t, ansi.Strip(m.View()), "file changed")
	assert.Contains(t, ansi.Strip(m.View()), "d edits off")
}

// The hint and the empty state name the toggle only where it changes the rows.
func TestViewerEditsHintNeedsEdits(t *testing.T) {
	sess, files := sampleSession(t)
	prose := newViewerModel(DefaultStyles(), 120, 20).loadSession(sess, files)
	assert.NotContains(t, ansi.Strip(prose.View()), "d edits")
	assert.Equal(t, prose.active.rows, prose.setPrefs(hiddenEdits).active.rows)

	// Tool activity is no edit: a transcript of calls and results alone names
	// the tool toggle and not this one, also in its empty state.
	tools := newViewerModel(DefaultStyles(), 120, 20).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		assistantLine("a1", []map[string]any{bashUse("b1", "go build ./...")}), toolResultFor("b1", "build ok"))}, nil)
	for _, prefs := range []readerPrefs{{}, hiddenEdits} {
		screen := ansi.Strip(tools.setPrefs(prefs).View())
		assert.Contains(t, screen, "no visible messages · t shows tool calls")
		assert.NotContains(t, screen, "d edits")
		assert.NotContains(t, screen, "d shows edits")
	}

	// A transcript of one recorded change shows nothing once edits are hidden.
	only := codexChangesViewer(t)
	screen := ansi.Strip(only.View())
	assert.Contains(t, screen, "d edits on · ")
	assert.NotContains(t, screen, "t tools", "an edit is no tool activity")
	only = only.setPrefs(hiddenEdits)
	screen = ansi.Strip(only.View())
	assert.Contains(t, screen, "no visible messages · d shows edits")
	assert.Contains(t, screen, "d edits off · ")
	assert.NotContains(t, screen, "files changed")
	assert.Empty(t, only.active.rows)
	assert.Empty(t, only.active.markers)
	_, ok := only.copyText()
	assert.False(t, ok, "an empty view has nothing to copy")
	assert.Equal(t, screen, ansi.Strip(findKey(t, findKey(t, only, "]"), "enter").View()), "nor a marker to open")

	// Each toggle that would bring a row back is named, in the order of the hint.
	calls := vault.Session{RawJSONL: jsonlLines(t,
		assistantLine("a1", []map[string]any{{"type": "tool_use", "id": "e1", "name": "Edit",
			"input": map[string]any{"file_path": "/p/a.go", "old_string": "before", "new_string": "after"}}}),
		editResult("e1", "/p/a.go"))}
	both := newViewerModel(DefaultStyles(), 120, 20).loadSession(calls, nil)
	assert.Contains(t, ansi.Strip(both.View()), "t tools off · d edits on · ")
	assert.NotContains(t, ansi.Strip(both.View()), "no visible messages")
	both = both.setPrefs(hiddenEdits)
	assert.Contains(t, ansi.Strip(both.View()), "no visible messages · t shows tool calls · d shows edits")
	both = both.setPrefs(readerPrefs{tools: toolsFull, hideEdits: true})
	screen = ansi.Strip(both.View())
	assert.NotContains(t, screen, "no visible messages")
	assert.Contains(t, screen, "→ Edit /p/a.go", "the call is tool activity, whatever its name")
	assert.NotContains(t, screen, "▸ Edit")

	// An opened edit shows its message under every preference, so the toggle
	// changes nothing there.
	detail, _ := newViewerModel(DefaultStyles(), 120, 20).loadSession(calls, nil).focusMarker(1).openFocusedMarker()
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.NotContains(t, ansi.Strip(detail.View()), "d edits")
}

// editCase is one way an archive records an edit, between a prompt and an
// answer that each span more than a window.
type editCase struct {
	name   string
	sess   vault.Session
	marker string
	body   string   // a line of the detail
	tools  []string // tool activity recorded beside the edit, which follows t
}

func editCases(t *testing.T) []editCase {
	t.Helper()
	long := func(word string) string { return strings.Repeat(word+"\n\n", 14) + "end" }
	codex := func(lines ...map[string]any) vault.Session {
		all := append([]map[string]any{codexHumanLine(long("context")), codexAssistantLine("Changing.")}, lines...)
		return codexSession(t, codexParentID, "", "Edit outcome", append(all, codexAssistantLine(long("later")))...)
	}
	patchCall := codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "apply_patch", "call_id": "patch", "input": codexAddPatch})
	cases := []editCase{
		{"Claude Edit", vault.Session{UUID: "ed175000-0000-0000-0000-000000000000", RawJSONL: jsonlLines(t,
			userLine(long("context")),
			assistantLine("a1", []map[string]any{textBlock("Changing."), {"type": "tool_use", "id": "e1", "name": "Edit",
				"input": map[string]any{"file_path": "/p/a.go", "old_string": "before", "new_string": "after"}}}),
			editResult("e1", "/p/a.go"),
			assistantLine("a2", []map[string]any{textBlock(long("later"))}))},
			"Edit /p/a.go (+1 −1)", "+after", []string{"→ Edit /p/a.go"}},
		// The patch succeeded and no event recorded it: the decoder rebuilds
		// the diff from the call's input.
		{"Codex eventless success", codex(patchCall,
			codexOutput("patch", `{"output":"Success. Updated the following files:\nA /home/u/codexproj/a.go\n","metadata":{"exit_code":0}}`)),
			"apply_patch /home/u/codexproj/a.go (+1 −0)", "+package a", []string{"→ apply_patch"}},
		// A recorded failure has its own marker. The call and its ordinary
		// failure output stay tool activity beside it.
		{"Codex failed patch beside its call and output", codex(patchCall,
			codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "patch", "success": false, "status": "failed",
				"changes": map[string]any{"/home/u/codexproj/a.go": map[string]any{"type": "add", "content": "recorded content\n"}}}),
			codexOutput("patch", `{"output":"patch error text","metadata":{"exit_code":1}}`)),
			"Patch failed", "Patch ", []string{"→ apply_patch", "patch error text"}},
	}
	for _, outcome := range editOutcomes() {
		cases = append(cases, editCase{"Codex " + outcome.name, codex(outcome.event()), outcome.marker, "Patch ", nil})
	}
	return cases
}

// Every recorded edit is hidden by d in each tool mode, whatever its outcome,
// and nothing else is: the call that made it and an ordinary output beside it
// follow t. The edit stays within reach: a search opens its detail, a global
// result does, and a detail that is open stays readable.
func TestViewerHiddenEditOutcomes(t *testing.T) {
	for _, tc := range editCases(t) {
		for _, mode := range []toolMode{toolsHidden, toolsGrouped, toolsFull} {
			t.Run(tc.name+"/tools "+mode.label(), func(t *testing.T) {
				shown, hiding := readerPrefs{tools: mode}, readerPrefs{tools: mode, hideEdits: true}
				v := newViewerModel(DefaultStyles(), 100, 12)
				v.prefs = shown
				v = v.loadSession(tc.sess, nil)
				v.find.ctx = t.Context()
				v = reflowed(t, v)
				edit := slices.IndexFunc(v.active.messages, func(m vault.TranscriptMessage) bool { return m.Edit })
				require.GreaterOrEqual(t, edit, 0)
				at := v.active.markerOf(edit)
				require.GreaterOrEqual(t, at, 0, "an edit has a marker in every tool mode")
				require.Equal(t, "▸ "+tc.marker+"  (enter to expand)", ansi.Strip(v.active.rows[v.active.rowForMarker(at)]))
				focused := v
				focused.focusedMarker = at

				hidden := focused.setPrefs(hiding)
				rows := slices.DeleteFunc(slices.Clone(v.active.rows), func(row string) bool { return strings.Contains(ansi.Strip(row), "▸ "+tc.marker) })
				require.Len(t, rows, len(v.active.rows)-1)
				assert.Equal(t, rows, hidden.active.rows, "no other row changes")
				assert.Len(t, hidden.active.markers, len(v.active.markers)-1)
				assert.NotContains(t, hidden.active.markers, edit)
				assert.Equal(t, groupHeaders(v.active), groupHeaders(hidden.active), "a filter changes no group")
				assert.Equal(t, -1, hidden.focusedMarker, "a hidden marker loses the focus")
				assert.True(t, hidden.active.messages[edit].Edit, "a filter reclassifies nothing")
				for _, text := range tc.tools {
					assert.Equal(t, mode == toolsFull, strings.Contains(ansi.Strip(hidden.active.content()), text), "%q follows the tool mode", text)
				}

				// A search finds the summary no row shows and opens the detail.
				found := searchViewer(t, hidden, tc.marker)
				require.True(t, found.target.searchSelected)
				assert.Equal(t, findPosition{message: edit, field: findSummary}, selectedFindPosition(t, found))
				assert.Equal(t, edit, found.target.origin.message)
				assert.Equal(t, tc.marker, found.target.label)
				assert.Equal(t, visibility{prefs: hiding, detail: true}, found.active.shown)
				assert.Contains(t, ansi.Strip(found.active.content()), tc.body)
				assert.NotContains(t, found.find.view.ownerProjection.transcript.markers, edit, "the owner's rows keep it hidden")
				assert.Equal(t, hiding, found.prefs, "a search never changes a preference")

				// The frame behind the detail keeps its marker readable until the
				// reader leaves it or shows edits again.
				back := findKey(t, found, "q")
				require.Equal(t, viewerTargetMain, back.target.kind)
				require.False(t, back.find.view.plain)
				assert.Equal(t, reveal{message: edit, active: true}, back.reveal)
				assert.Equal(t, back.wanted(), back.active.shown)
				assert.Contains(t, back.active.markers, edit)
				assert.Contains(t, ansi.Strip(back.View()), "▸ "+tc.marker)
				again := back.setPrefs(shown)
				assert.Equal(t, reveal{}, again.reveal, "what the preferences show needs no reveal")
				assert.Equal(t, v.active.rows, again.active.rows)
				gone := findKey(t, back, "G")
				assert.Equal(t, reveal{}, gone.reveal, "scrolling away retires it")
				assert.NotContains(t, gone.active.markers, edit)
				assert.Equal(t, hidden.active.rows, gone.active.rows)

				// A global result on the edit's line opens the same detail.
				jumped := hidden.jumpTo("", hidden.active.messages[edit].SourceLine)
				require.Equal(t, viewerTargetTool, jumped.target.kind)
				assert.Equal(t, edit, jumped.target.origin.message)
				assert.Contains(t, ansi.Strip(jumped.active.content()), tc.body)
				behind := findKey(t, jumped, "q")
				require.Equal(t, viewerTargetMain, behind.target.kind)
				assert.True(t, behind.reveal.covers(edit))
				require.GreaterOrEqual(t, behind.focusedMarker, 0)
				assert.Equal(t, edit, behind.active.markers[behind.focusedMarker])
				assert.Contains(t, ansi.Strip(behind.View()), "▶ "+tc.marker)
				assert.Equal(t, hidden.active.rows, reflowed(t, hidden.loadSession(tc.sess, nil)).active.rows, "an ordinary opening reveals nothing")

				// A detail the reader opened stays as it is when d is pressed inside
				// it. Its marker is hidden on return.
				detail, _ := focused.openFocusedMarker()
				require.Equal(t, viewerTargetTool, detail.target.kind)
				require.True(t, detail.active.messages[0].Edit)
				kept := detail.setPrefs(hiding)
				assert.Equal(t, detail.active.rows, kept.active.rows)
				assert.Equal(t, visibility{prefs: hiding, detail: true}, kept.active.shown)
				narrow := reflowed(t, kept.setSize(60, 12))
				require.Equal(t, 59, narrow.wrapWidth)
				assert.Contains(t, ansi.Strip(narrow.active.content()), tc.body, "a new width lays the detail out again")
				text, ok := kept.copyText()
				require.True(t, ok)
				assert.Equal(t, v.active.messages[edit].Body, text)
				returned := findKey(t, kept, "q")
				require.Equal(t, viewerTargetMain, returned.target.kind)
				assert.NotContains(t, returned.active.markers, edit)
				assert.Equal(t, -1, returned.focusedMarker)
				assert.Equal(t, hidden.active.rows, returned.active.rows)
			})
		}
	}
}

// The focus belongs to a marker, and the reader keeps their place: on a row
// that d removes, the end of the text before it.
func TestViewerEditsKeepFocusAndPlace(t *testing.T) {
	sess, files := toolsSession(t)
	v := newViewerModel(DefaultStyles(), 80, 4).loadSession(sess, files)
	require.Equal(t, []int{6, 8}, v.active.markers, "the edit and the launch")
	top := func(v viewerModel) string { return ansi.Strip(v.active.rows[v.vp.YOffset]) }

	launch := v.focusMarker(1).focusMarker(1)
	require.Equal(t, 1, launch.focusedMarker)
	launch = launch.setPrefs(hiddenEdits)
	require.Equal(t, []int{8}, launch.active.markers)
	assert.Equal(t, 0, launch.focusedMarker)
	opened, _ := launch.openFocusedMarker()
	assert.Equal(t, "xyz", opened.target.source.subagent)
	assert.Equal(t, 1, launch.setPrefs(readerPrefs{}).focusedMarker)

	edit := v.focusMarker(1).setPrefs(hiddenEdits)
	assert.Equal(t, -1, edit.focusedMarker, "a hidden marker loses the focus")
	assert.NotContains(t, edit.View(), "▶")
	same, action := edit.openFocusedMarker()
	assert.Equal(t, viewerNone, action)
	assert.Equal(t, viewerTargetMain, same.target.kind)
	assert.Equal(t, 8, edit.active.markers[edit.focusMarker(1).focusedMarker], "navigation starts again from the viewport")

	// On the marker: the blank row that now follows the answer before it.
	v.vp.SetYOffset(rowNamed(t, v.active, "▸ Edit /p/a.go"))
	hidden := v.setPrefs(hiddenEdits)
	assert.Equal(t, rowNamed(t, hidden.active, "Fixing it.")+1, hidden.vp.YOffset)
	assert.Empty(t, top(hidden))
	assert.Equal(t, "Asking for a review.", stripRows(hidden.active.rows)[hidden.vp.YOffset+1], "the next answer follows it directly")

	// Below it: the same row of the same text.
	v.vp.SetYOffset(rowNamed(t, v.active, "Asking for a review."))
	reading := v.findReadingAnchor()
	hidden = v.setPrefs(hiddenEdits)
	assert.Equal(t, v.vp.YOffset-1, hidden.vp.YOffset)
	assert.Contains(t, top(hidden), "Asking for a review.")
	assert.Equal(t, reading, hidden.findReadingAnchor())
	shown := hidden.setPrefs(readerPrefs{})
	assert.Equal(t, v.vp.YOffset, shown.vp.YOffset)
	assert.Equal(t, v.active, shown.active)
}

// An edit ends a run of tool activity whether or not it is shown. Hiding it
// removes its row alone: the groups around it stay two, and a search for the
// call after it still lands on that call.
func TestViewerHiddenEditBetweenGroups(t *testing.T) {
	change := codexEnv("event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
		"type": "FileChange", "id": "change", "status": "completed",
		"changes": map[string]any{"/p/a": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-before\n+after"}}}})
	sess := codexSession(t, codexParentID, "", "", codexHumanLine("go"), codexAssistantLine("Working."),
		codexExec("a", "grep before-edit"), change, codexExec("b", "rg after-edit"),
		codexOutput("a", "first output"), codexOutput("b", "second output"), codexAssistantLine("Done."))
	grouped := readerPrefs{tools: toolsGrouped, hideEdits: true}
	shown := groupedViewer(80, 16).loadSession(sess, nil)
	shown.find.ctx = t.Context()
	headers := []string{"▸ 1 tool call · 1 command" + expandHint, "▸ 1 tool call · 1 command" + expandHint}
	require.Equal(t, headers, groupHeaders(shown.active))
	edit := slices.IndexFunc(shown.active.messages, func(m vault.TranscriptMessage) bool { return m.Edit })
	require.Equal(t, []int{groupMarker(0), edit, groupMarker(1)}, shown.active.markers)
	requireInOrder(t, ansi.Strip(shown.active.content()), "Working.", headers[0], "▸ 1 file changed (+1 −1)", headers[1], "Done.")

	v := shown.setPrefs(grouped)
	assert.Equal(t, headers, groupHeaders(v.active), "the hidden edit still ends the first run")
	assert.Equal(t, []int{groupMarker(0), groupMarker(1)}, v.active.markers)
	assert.Zero(t, rowsNamed(v.active, "file changed"))
	first := v.active.rowForMarker(0)
	assert.Equal(t, []string{"Working.", headers[0], headers[1], "", "Done."}, stripRows(v.active.rows[first-1:first+4]),
		"nothing is painted between the two headers, and a blank row ends the activity")

	// Each group opens on its own members, and its header keeps its row. A
	// result repeats the summary of its call, so the calls are told apart by
	// their arrow.
	calls := []string{"→ exec grep before-edit", "→ exec rg after-edit"}
	for group, call := range calls {
		open := findKey(t, focusGroup(t, v, group), "enter")
		content := ansi.Strip(open.active.content())
		assert.Contains(t, content, call)
		assert.NotContains(t, content, calls[1-group])
		assert.NotContains(t, content, "file changed")
		assert.Equal(t, v.active.rowForMarker(group), open.active.rowForMarker(open.focusedMarker))
	}

	// A reveal of the hidden edit is no business of a group: opening or
	// closing one leaves its marker readable between the two headers.
	revealed := findKey(t, searchViewer(t, v, "1 file changed"), "q")
	require.Equal(t, reveal{message: edit, active: true}, revealed.reveal)
	for range 2 {
		revealed = findKey(t, focusGroup(t, revealed, 1), "enter")
		assert.Equal(t, reveal{message: edit, active: true}, revealed.reveal)
		assert.Equal(t, []int{groupMarker(0), edit, groupMarker(1)}, revealed.active.markers)
	}

	// A search for the second call shows it below its closed header.
	found := searchViewer(t, v.setSize(80, 5), calls[1])
	require.Len(t, found.find.view.hits, 1)
	assert.Contains(t, ansi.Strip(found.View()), "["+calls[1]+"]")
	assert.Greater(t, found.vp.YOffset, found.active.rowForMarker(1), "below the header of the second group")
	assert.Zero(t, rowsNamed(found.active, "before-edit"))
	assert.Zero(t, rowsNamed(found.active, "▸ tool result"), "the edit between them stays hidden")
	assert.Nil(t, found.opened)

	// Full mode keeps the physical order without the patch, and hidden mode
	// leaves the prose alone.
	full := ansi.Strip(v.setPrefs(readerPrefs{tools: toolsFull, hideEdits: true}).active.content())
	requireInOrder(t, full, "Working.", calls[0], calls[1], "first output", "second output", "Done.")
	assert.NotContains(t, full, "file changed")
	prose := v.setPrefs(hiddenEdits)
	assert.Empty(t, prose.active.markers)
	assert.Equal(t, []string{promptTopRow("You"+fixtureClock, 79), "go", promptBottomRow(79), "", "Working.", "", "Done.", ""}, stripRows(prose.active.rows))

	// Claude records the edit as the result of a call. Its marker follows the
	// header of that call's group, and the blank row that ends the activity
	// follows whichever of the two is last, so no row but the marker changes
	// around a hidden edit.
	claude, _ := toolsSession(t)
	c := groupedViewer(80, 40).loadSession(claude, nil)
	at := rowNamed(t, c.active, "Fixing it.")
	assert.Equal(t, []string{"Fixing it.", "▸ 1 tool call · 1 other" + expandHint, "▸ Edit /p/a.go (+1 −1)" + expandHint, "", "Asking for a review."},
		stripRows(c.active.rows[at:at+5]))
	c = c.setPrefs(grouped)
	assert.Equal(t, []string{"Fixing it.", "▸ 1 tool call · 1 other" + expandHint, "", "Asking for a review."}, stripRows(c.active.rows[at:at+4]))
	open := findKey(t, focusGroup(t, c, 1), "enter")
	assert.Equal(t, []string{"Fixing it.", "▾ 1 tool call · 1 other" + collapseHint, "→ Edit /p/a.go", "", "Asking for a review."}, stripRows(open.active.rows[at:at+5]))
}

// stripRows returns display rows without styling or the padding a renderer
// adds around them.
func stripRows(rows []string) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = strings.TrimSpace(ansi.Strip(row))
	}
	return out
}

// d during a committed search filters the context, keeps the selected
// occurrence and the plain view, and leaves a detail the search opened alone.
func TestViewerFindEditsPreference(t *testing.T) {
	sess, files := toolsSession(t)
	v := newViewerModel(DefaultStyles(), 100, 12).loadSession(sess, files)
	v.find.ctx = t.Context()
	v = findKey(t, searchViewer(t, v, "Fixing it"), "]")
	position := selectedFindPosition(t, v)
	require.Equal(t, 6, v.active.markers[v.focusedMarker])
	require.Equal(t, 1, rowsNamed(v.active, "▸ tool result"), "the edit marker of the plain view")

	// Until the worker delivers, the old rows offer nothing to copy or to open.
	pending := v.setPrefs(hiddenEdits)
	require.Equal(t, readerPrefs{}, pending.appliedPrefs(), "the replacement has not been delivered")
	assert.False(t, pending.showsTranscript())
	same, action := pending.openFocusedMarker()
	assert.Equal(t, viewerNone, action)
	assert.Empty(t, same.parents, "a marker the reader has just hidden does not open")

	hidden := setViewerPrefs(t, v, hiddenEdits)
	require.True(t, hidden.find.view.plain)
	assert.Equal(t, hiddenEdits, hidden.appliedPrefs())
	assert.Equal(t, position, selectedFindPosition(t, hidden))
	assert.Zero(t, rowsNamed(hidden.active, "▸ tool result"))
	assert.Equal(t, -1, hidden.focusedMarker)
	assert.Contains(t, ansi.Strip(hidden.View()), "[Fixing it]")
	assert.Equal(t, v.active.rows, setViewerPrefs(t, hidden, readerPrefs{}).active.rows)

	// The fuzzy picker lists a line of the hidden edit, and accepting it opens
	// the detail as an exact hit does.
	picked := findKey(t, findKey(t, hidden, "ctrl+f"), "+after")
	require.Len(t, picked.find.picker.results.hits, 1)
	picked = findKey(t, picked, "enter")
	require.True(t, picked.find.view.fuzzy)
	assert.Equal(t, 6, selectedFindPosition(t, picked).message)
	require.Equal(t, viewerTargetTool, picked.target.kind)
	assert.Equal(t, 6, picked.target.origin.message)
	assert.Contains(t, ansi.Strip(picked.active.content()), "+after")
	assert.Equal(t, hiddenEdits, picked.prefs)

	// A hit inside the hidden edit opens its detail. d pressed there changes
	// the preference and nothing on screen.
	found := searchViewer(t, hidden, "+after")
	require.True(t, found.target.searchSelected)
	require.Equal(t, 6, found.target.origin.message)
	for _, prefs := range []readerPrefs{{}, hiddenEdits} {
		found = setViewerPrefs(t, found, prefs)
		require.True(t, found.target.searchSelected)
		assert.Equal(t, 6, selectedFindPosition(t, found).message)
		assert.Contains(t, ansi.Strip(found.View()), "[+after]")
		assert.Equal(t, prefs, found.find.view.ownerProjection.transcript.shown.prefs, "the owner's rows follow the preference")
	}

	// Clearing the search leaves the detail open. Its marker is readable
	// behind it and hidden again once the reader has left.
	cleared := findKey(t, found, "esc")
	require.Equal(t, viewerTargetTool, cleared.target.kind)
	require.False(t, cleared.target.searchSelected)
	assert.Contains(t, ansi.Strip(cleared.active.content()), "+after")
	back := findKey(t, cleared, "q")
	require.Equal(t, viewerTargetMain, back.target.kind)
	assert.Equal(t, reveal{message: 6, active: true}, back.reveal)
	assert.Contains(t, ansi.Strip(back.View()), "▸ Edit /p/a.go (+1 −1)")
	assert.Equal(t, reveal{}, findKey(t, back.setSize(100, 4), "g").reveal)
}

// A committed search over a transcript that shows no row names the keys that
// bring rows back, as the normal view does. A draft takes those keys as text.
func TestViewerFindEmptyState(t *testing.T) {
	v := codexChangesViewer(t).setPrefs(hiddenEdits)
	v.find.ctx = t.Context()
	draft := findKey(t, findKey(t, v, "/"), "no such text")
	assert.NotContains(t, ansi.Strip(draft.View()), "no visible messages", "a query is being typed")
	found := findKey(t, draft, "enter")
	require.True(t, found.find.view.plain)
	require.Empty(t, found.find.view.hits)
	require.Empty(t, found.active.rows)
	screen := ansi.Strip(found.View())
	assert.Contains(t, screen, "no visible messages · d shows edits")
	assert.Contains(t, screen, "no matches", "the search keeps its footer")
	assert.Len(t, strings.Split(found.View(), "\n"), 24)
	_, ok := found.copyText()
	assert.False(t, ok, "the hint is no transcript row")

	shown := setViewerPrefs(t, found, readerPrefs{})
	screen = ansi.Strip(shown.View())
	assert.NotContains(t, screen, "no visible messages")
	assert.Contains(t, screen, "▸ tool result")
	assert.Equal(t, found.View(), setViewerPrefs(t, shown, hiddenEdits).View())

	// The other toggles get the same hint, and an empty transcript none.
	tools := newViewerModel(DefaultStyles(), 80, 14).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		assistantLine("a1", []map[string]any{bashUse("b1", "go build ./...")}), toolResultFor("b1", "build ok"))}, nil)
	tools.find.ctx = t.Context()
	assert.Contains(t, ansi.Strip(searchViewer(t, tools, "no such text").View()), "no visible messages · t shows tool calls")
	empty := newViewerModel(DefaultStyles(), 80, 14).loadSession(vault.Session{}, nil)
	empty.find.ctx = t.Context()
	assert.NotContains(t, ansi.Strip(searchViewer(t, empty, "no such text").View()), "no visible messages")
}
