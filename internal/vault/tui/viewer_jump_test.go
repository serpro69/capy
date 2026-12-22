package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// jumpSession records a collapsed Bash result on line 2, more than a window
// from either end, and on line 3 an attachment that the global index holds and
// the viewer does not show.
func jumpSession(t *testing.T) vault.Session {
	t.Helper()
	return vault.Session{UUID: "9a1b0000-0000-0000-0000-000000000000", Title: "Jump", RawJSONL: jsonlLines(t,
		userLine("run the tests\n\n"+strings.Repeat("context\n\n", 12)+"end"),
		assistantLine("m1", []map[string]any{textBlock("Running."), bashUseBlock()}),
		toolResultLine(bigBody()),
		map[string]any{"type": "attachment", "message": map[string]any{"role": "user", "content": "indexed attachment"}},
		userLine(strings.Repeat("later\n\n", 20)+"end"))}
}

func TestSourceGroup(t *testing.T) {
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, SourceLine: 2, Body: "old body"},
		{Role: vault.RoleSubagent, SourceLine: 2, Body: "old launch"},
		{Role: vault.RoleAssistant, SourceLine: 5, Body: "new owner", SourceAnchor: true},
		{Role: vault.RoleTool, SourceLine: 5, Body: "code", Collapsed: true},
		{Role: vault.RoleSubagent, SourceLine: 5, Body: "new launch"},
		{Role: vault.RoleAssistant, SourceLine: 9, Body: "later"},
	}
	for line, want := range map[int]sourceGroup{
		2: {first: 0, limit: 2, chosen: 1},
		5: {first: 2, limit: 5, chosen: 2},
		9: {first: 5, limit: 6, chosen: 5},
	} {
		t.Run(fmt.Sprint(line), func(t *testing.T) {
			got, ok := sourceGroupAt(messages, line)
			assert.True(t, ok)
			assert.Equal(t, want, got)
		})
	}
	// A line between or outside the recorded ones has no group of its own.
	for _, line := range []int{-1, 0, 4, 8, 99} {
		t.Run(fmt.Sprint(line), func(t *testing.T) {
			got, ok := sourceGroupAt(messages, line)
			assert.False(t, ok)
			assert.Equal(t, sourceGroup{}, got)
		})
	}
	_, ok := sourceGroupAt(nil, 0)
	assert.False(t, ok)

	// A group is a consecutive run only while messages keep their source
	// order, which both decoders give them.
	for _, platform := range []vault.Platform{vault.PlatformClaudeCode, vault.PlatformCodex} {
		decoded := vault.ParseTranscript(platform, readerFixture(t, platform), nil)
		require.NotEmpty(t, decoded)
		for i := 1; i < len(decoded); i++ {
			require.GreaterOrEqual(t, decoded[i].SourceLine, decoded[i-1].SourceLine, "%s message %d", platform, i)
		}
	}
}

// A result on a line that several messages share shows all of them when the
// preferences hide any: the line does not say which one it matched. No decoder
// records a hidden message beside another one yet, so these are built by hand.
func TestViewerJumpRevealsSourceGroup(t *testing.T) {
	v := findTestViewer(t, []vault.TranscriptMessage{
		{Role: vault.RoleUser, SourceLine: 0, Body: strings.Repeat("prompt\n\n", 12) + "end"},
		{Role: vault.RoleAssistant, SourceLine: 1, Body: "anchored answer", SourceAnchor: true},
		{Role: vault.RoleSystem, SourceLine: 1, Body: "same-line note"},
		{Role: vault.RoleSystem, SourceLine: 2, Body: "other note"},
		{Role: vault.RoleUser, SourceLine: 3, Body: strings.Repeat("later\n\n", 20) + "end"},
		{Role: vault.RoleTool, SourceLine: 4, Body: "tool body", ToolSummary: "Bash ls", Collapsed: true},
	}, 80, 8)
	require.Zero(t, rowsNamed(v.active, "note"))

	hit := v.jumpTo("", 1)
	assert.Equal(t, reveal{message: 1, more: 1, active: true}, hit.reveal)
	assert.Equal(t, hit.wanted(), hit.active.shown)
	assert.Equal(t, hit.active.msgRowStart[1], hit.vp.YOffset)
	screen := ansi.Strip(hit.View())
	assert.Contains(t, screen, "anchored answer")
	assert.Contains(t, screen, "same-line note")
	assert.Zero(t, rowsNamed(hit.active, "other note"), "another line stays hidden")
	assert.Equal(t, readerPrefs{}, hit.prefs)

	// It lasts while any of the group is on screen.
	note := hit
	for range hit.active.msgRowStart[2] - hit.vp.YOffset {
		note = findKey(t, note, "j")
	}
	require.Equal(t, hit.active.msgRowStart[2], note.vp.YOffset)
	require.False(t, note.active.onScreen(1, note.vp.YOffset, note.vp.Height))
	assert.Equal(t, hit.reveal, note.reveal)
	assert.Equal(t, 1, rowsNamed(note.active, "same-line note"))
	gone := findKey(t, note, "G")
	assert.Equal(t, reveal{}, gone.reveal)
	assert.Zero(t, rowsNamed(gone.active, "note"))

	// A return keeps it: the preferences still hide one of the group.
	back := findKey(t, hit.openInlineContent(5), "q")
	require.Equal(t, viewerTargetMain, back.target.kind)
	assert.Equal(t, hit.reveal, back.reveal)
	assert.Equal(t, 1, rowsNamed(back.active, "same-line note"))

	// Showing the category retires it, so hiding again hides the group too.
	shown := hit.setPrefs(readerPrefs{system: true})
	assert.Equal(t, reveal{}, shown.reveal)
	assert.Zero(t, rowsNamed(shown.setPrefs(readerPrefs{}).active, "note"))

	assert.Equal(t, reveal{message: 3, active: true}, v.jumpTo("", 2).reveal, "a message alone on its line")
	assert.Equal(t, reveal{}, v.jumpTo("", 3).reveal, "a group the preferences show")
}

// A global result names a line, not the text it matched. When that line is a
// collapsed result, its marker shows only a summary, so the result opens the
// detail as enter on the marker would and leaves the transcript behind it.
func TestViewerJumpOpensCollapsedResult(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 80, 8).loadSession(jumpSession(t), nil)
	require.Len(t, v.active.messages, 4)
	require.Equal(t, []int{2}, v.active.markers)
	require.Equal(t, 2, v.active.messages[2].SourceLine)
	marker := v.active.rowForMarker(0)
	require.Greater(t, marker, v.vp.Height, "the marker starts below the first window")
	require.Less(t, marker, v.vp.maxOffset(), "and can reach the top row")

	hit := v.jumpTo("", 2)
	require.Equal(t, viewerTargetTool, hit.target.kind)
	assert.Equal(t, findPosition{message: 2, field: findBody}, hit.target.origin)
	assert.False(t, hit.target.searchSelected, "no search owns this detail")
	assert.Zero(t, hit.vp.YOffset)
	assert.Contains(t, ansi.Strip(hit.View()), "log line 0")
	assert.Contains(t, ansi.Strip(hit.View()), "return to session")
	require.Len(t, hit.parents, 1)

	back := findKey(t, hit, "q")
	require.Equal(t, viewerTargetMain, back.target.kind)
	assert.Empty(t, back.parents)
	assert.Equal(t, marker, back.vp.YOffset)
	assert.Equal(t, 0, back.focusedMarker)
	assert.Contains(t, ansi.Strip(back.View()), "▶ Bash go test")
	_, _, action := back.Update(keyMsg("q"))
	assert.Equal(t, viewerBack, action)

	// The attachment's line resolves to the result before it, which is not
	// what the result matched: scroll there and open nothing.
	omitted := v.jumpTo("", 3)
	assert.Equal(t, viewerTargetMain, omitted.target.kind)
	assert.Empty(t, omitted.parents)
	assert.Equal(t, marker, omitted.vp.YOffset)
	assert.Equal(t, -1, omitted.focusedMarker)
	assert.Equal(t, reveal{}, omitted.reveal)

	// Line zero is a line like any other for a result, and only for a result.
	first := newViewerModel(DefaultStyles(), 80, 8).loadSession(
		vault.Session{RawJSONL: jsonlLines(t, toolResultLine(bigBody()), userLine("prompt"))}, nil)
	require.Equal(t, []int{0}, first.active.markers)
	assert.Equal(t, viewerTargetMain, first.target.kind, "an ordinary opening")
	assert.Empty(t, first.parents)
	first = first.jumpTo("", 0)
	require.Equal(t, viewerTargetTool, first.target.kind)
	assert.Contains(t, ansi.Strip(first.View()), "log line 0")
}

// Several messages can share a line. The one that already stands for the line
// when scrolling decides whether a detail opens: an anchored entry, or else
// the last message recorded there.
func TestViewerJumpSameLineAnchors(t *testing.T) {
	open := func(first, second string) viewerModel {
		t.Helper()
		results := toolResultFor("t1", first)
		content := results["message"].(map[string]any)["content"].([]map[string]any)
		results["message"].(map[string]any)["content"] = append(content,
			map[string]any{"type": "tool_result", "tool_use_id": "t2", "content": second})
		v := newViewerModel(DefaultStyles(), 80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t,
			userLine("build both"),
			assistantLine("m1", []map[string]any{bashUse("t1", "make first"), bashUse("t2", "make second")}),
			results,
			userLine(strings.Repeat("later\n\n", 20)+"end"))}, nil)
		require.Len(t, v.active.messages, 5)
		require.Equal(t, 2, v.active.messages[2].SourceLine)
		require.Equal(t, 2, v.active.messages[3].SourceLine)
		return v.jumpTo("", 2)
	}
	last := open("short output", bigBody())
	require.Equal(t, viewerTargetTool, last.target.kind)
	assert.Equal(t, 3, last.target.origin.message)
	assert.Contains(t, last.target.label, "make second")
	assert.Equal(t, 0, last.parents[0].focusedMarker)

	inline := open(bigBody(), "short output")
	assert.Equal(t, viewerTargetMain, inline.target.kind, "the collapsed result does not stand for the line")
	assert.Empty(t, inline.parents)
	assert.Equal(t, min(inline.active.msgRowStart[3], inline.vp.maxOffset()), inline.vp.YOffset)
	assert.Equal(t, -1, inline.focusedMarker)

	// An anchored assistant entry stands for its line, although the collapsed
	// input appended to it is recorded there too: in the middle of the line's
	// messages when a launch follows it, and as the last of them otherwise.
	withLaunch, _ := codeInputViewer(t)
	require.Equal(t, vault.RoleSubagent, withLaunch.active.messages[2].Role)
	code := strings.Repeat("// context\n", 25) + "run();"
	inputLast := newViewerModel(DefaultStyles(), 80, 10).loadSession(codexSession(t, codexParentID, "", "Executable input",
		codexAssistantLine("needle visible early\n\n"+strings.Repeat("assistant context\n\n", 12)+"end"),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "call-code", "input": code}),
		codexAssistantLine(strings.Repeat("tail context\n\n", 20)+"end")), nil)
	require.Len(t, inputLast.active.messages, 3)
	for name, v := range map[string]viewerModel{"launch last": withLaunch, "input last": inputLast} {
		t.Run(name, func(t *testing.T) {
			owner, input := v.active.messages[0], v.active.messages[1]
			require.True(t, owner.SourceAnchor)
			require.True(t, input.Role == vault.RoleTool && input.Collapsed)
			require.Equal(t, owner.SourceLine, input.SourceLine)
			group, ok := sourceGroupAt(v.active.messages, owner.SourceLine)
			require.True(t, ok)
			require.Equal(t, name == "input last", group.limit == 2)
			anchored := v.jumpTo("", owner.SourceLine)
			assert.Equal(t, viewerTargetMain, anchored.target.kind)
			assert.Empty(t, anchored.parents)
			assert.Equal(t, anchored.active.msgRowStart[0], anchored.vp.YOffset)
			assert.Equal(t, -1, anchored.focusedMarker)
		})
	}
}

// A sidecar result opens the sidecar first, so each back key leaves one level:
// the detail, the sidecar, then the viewer.
func TestViewerJumpOpensSidecarResult(t *testing.T) {
	hit := nestedTargetViewer(t).jumpTo("xyz", 2)
	require.Equal(t, viewerTargetTool, hit.target.kind)
	assert.Equal(t, "xyz", hit.target.source.subagent, "the raw view opens the sidecar")
	assert.Contains(t, ansi.Strip(hit.View()), "log line 0")
	assert.Contains(t, ansi.Strip(hit.View()), "return to subagent")
	require.Len(t, hit.parents, 2)
	assert.Equal(t, viewerTargetMain, hit.parents[0].target.kind)
	assert.Equal(t, viewerTargetSidecar, hit.parents[1].target.kind)

	side := findKey(t, hit, "q")
	require.Equal(t, viewerTargetSidecar, side.target.kind)
	assert.Equal(t, 0, side.focusedMarker)
	// The tagged build folds the tail onto fewer rows than a window below the marker.
	assert.Equal(t, min(side.active.rowForMarker(0), side.vp.maxOffset()), side.vp.YOffset)
	assert.Contains(t, ansi.Strip(side.View()), "▶ Bash go test")
	main := findKey(t, side, "q")
	require.Equal(t, viewerTargetMain, main.target.kind)
	assert.Zero(t, main.vp.YOffset)
	_, _, action := main.Update(keyMsg("q"))
	assert.Equal(t, viewerBack, action)
}

func TestAppGlobalResultOnCollapsedLine(t *testing.T) {
	sess := jumpSession(t)
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{},
		results: []vault.SearchResult{{SessionUUID: sess.UUID, LineIndex: 2, Role: "tool", Snippet: "log [line] 17"}}}
	m, err := newModel(t.Context(), st, Options{Mode: "search", Query: "line"})
	require.NoError(t, err)
	m = appFindResize(t, m, 80, 12)
	m.search, _ = m.search.Update(searchResultsMsg{seq: m.search.seq, results: st.results})
	found := appFindKey(t, m, "enter")
	require.Equal(t, modeView, found.mode)
	require.Equal(t, viewerTargetTool, found.viewer.target.kind)
	assert.Contains(t, ansi.Strip(found.View()), "log line 0")

	back := appFindKey(t, found, "q")
	require.Equal(t, modeView, back.mode)
	require.Equal(t, viewerTargetMain, back.viewer.target.kind)
	assert.Contains(t, ansi.Strip(back.View()), "▶ Bash go test")
	results := appFindKey(t, back, "q")
	require.Equal(t, modeSearch, results.mode)

	// Opening the same session from the list opens no detail.
	listed := appFindKey(t, results, "esc")
	require.Equal(t, modeList, listed.mode)
	opened := appFindKey(t, listed, "enter")
	require.Equal(t, modeView, opened.mode)
	assert.Equal(t, viewerTargetMain, opened.viewer.target.kind)
	assert.Empty(t, opened.viewer.parents)
	assert.Zero(t, opened.viewer.vp.YOffset)
}

// The transcript a result left behind its detail is an ordinary frame: a child
// session opened from it returns to it, and the chain still ends in the search.
func TestAppGlobalResultChildReturn(t *testing.T) {
	lines := []map[string]any{
		codexHumanLine("run the checks"),
		codexAssistantLine("running"),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "run", "input": "make test"}),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call_output", "call_id": "run", "output": bigBody()}),
		codexAssistantLine(strings.Repeat("review context\n\n", 20) + "spawning a reviewer"),
	}
	parent := codexSession(t, codexParentID, "", "Parent review", append(lines, codexSpawnLines("spawn", codexChildID)...)...)
	messages := vault.ParseTranscript(vault.PlatformCodex, parent.RawJSONL, nil)
	line := -1
	for _, msg := range messages {
		if msg.Role == vault.RoleTool && msg.Collapsed {
			line = msg.SourceLine
		}
	}
	require.GreaterOrEqual(t, line, 0, "the output collapses")
	st := &stubStore{sessions: []vault.Session{parent, codexChildSession(t, codexChildID, codexParentID)}, files: map[string][]vault.File{},
		results: []vault.SearchResult{{SessionUUID: parent.UUID, LineIndex: line, Role: "tool", Snippet: "log [line] 17"}}}
	m, err := newModel(t.Context(), st, Options{Mode: "search", Query: "line"})
	require.NoError(t, err)
	m = appFindResize(t, m, 80, 12)
	m.search, _ = m.search.Update(searchResultsMsg{seq: m.search.seq, results: st.results})

	m = appFindKey(t, m, "enter")
	require.Equal(t, viewerTargetTool, m.viewer.target.kind)
	m = appFindKey(t, m, "q")
	require.Equal(t, viewerTargetMain, m.viewer.target.kind)
	require.Len(t, m.viewer.active.markers, 2)
	require.Equal(t, 0, m.viewer.focusedMarker)
	m = appFindKey(t, m, "]")
	require.Equal(t, 1, m.viewer.focusedMarker)
	offset := m.viewer.vp.YOffset

	m = appFindKey(t, m, "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	m = appFindKey(t, m, "q")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	assert.Equal(t, viewerTargetMain, m.viewer.target.kind)
	assert.Equal(t, offset, m.viewer.vp.YOffset)
	assert.Equal(t, 1, m.viewer.focusedMarker)
	assert.Equal(t, modeSearch, appFindKey(t, m, "q").mode)
}
