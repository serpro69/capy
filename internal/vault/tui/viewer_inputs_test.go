package tui

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func codeInputSession(t *testing.T) (vault.Session, string) {
	t.Helper()
	code := "// @exec: {\"yield_time_ms\": 1000}\ntext(\"**literal**\\nquoted\\\"\");\n" +
		strings.Repeat("// context\n", 25) + "// needle hidden alpha\n// needle hidden beta\n"
	lines := []map[string]any{
		codexAssistantLine("needle visible early\n" + strings.Repeat("assistant context\n", 30)),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "call-code", "input": code}),
	}
	lines = append(lines, codexSpawnLines("spawn", codexChildID)...)
	lines = append(lines,
		codexEnv("response_item", map[string]any{"type": "custom_tool_call_output", "call_id": "call-code", "output": "wrapper output"}),
		codexAssistantLine("needle visible last\n"+strings.Repeat("tail context\n", 20)),
	)
	return codexSession(t, codexParentID, "", "Executable input", lines...), code
}

func codeInputViewer(t *testing.T) (viewerModel, string) {
	t.Helper()
	sess, code := codeInputSession(t)
	return reflowed(t, fullToolsViewer(80, 10).loadSession(sess, nil)), code
}

func TestReaderMixedCopy(t *testing.T) {
	m, _ := newTestApp(t, Options{Mode: "view", SessionID: "abcdef01"})
	m = showTools(m)
	raw := jsonlLines(t, assistantLine("mixed", []map[string]any{
		textBlock("→ literal 界"), textBlock("Second paragraph"),
		{"type": "tool_use", "id": "same", "name": "Bash", "input": map[string]any{"command": "echo **raw**"}},
		textBlock("Last paragraph"),
	}), userLine(strings.Repeat("tail\n\n", 30)))
	m.viewer = m.viewer.loadSession(vault.Session{RawJSONL: raw}, nil)
	const prose = "→ literal 界\n\nSecond paragraph\n\nLast paragraph"
	const canonical = "→ literal 界\nSecond paragraph\n→ Bash echo **raw**\nLast paragraph"
	require.Equal(t, canonical, m.viewer.active.messages[0].Body)
	var clipboard bytes.Buffer
	m.clipOut = &clipboard
	copyRow := func(v viewerModel, text, want string) {
		t.Helper()
		for i, row := range v.active.rows {
			if strings.Contains(ansi.Strip(row), text) {
				v.vp.SetYOffset(i)
				require.Equal(t, i, v.vp.YOffset)
				m.viewer = v
				clipboard.Reset()
				_, cmd := m.Update(keyMsg("c"))
				runCmds(cmd)
				assert.Equal(t, osc52Sequence(want), clipboard.String(), "row %q", text)
				return
			}
		}
		t.Fatalf("missing row %q", text)
	}
	for _, v := range []viewerModel{m.viewer, searchViewer(t, m.viewer, "Last paragraph")} {
		if v.find.view.plain {
			// Only a plain find view heads an assistant message.
			copyRow(v, "▌ Claude", prose)
		}
		copyRow(v, "→ literal", prose)
		copyRow(v, "echo **raw**", "Bash echo **raw**")
		copyRow(v, "Last paragraph", prose)
	}
	pos := selectedFindPosition(t, m.viewer)
	assert.Equal(t, findPosition{message: 0, field: findBody, offset: strings.Index(canonical, "Last paragraph")}, pos)
}

func TestReaderPhysicalCalls(t *testing.T) {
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
			v := fullToolsViewer(80, 16).loadSession(codexSession(t, codexParentID, "", "",
				call("before-edit"), event, call("after-edit")), nil)
			screen := ansi.Strip(v.View())
			a, edit, b := strings.Index(screen, "before-edit"), strings.Index(screen, "1 file changed"), strings.Index(screen, "after-edit")
			require.True(t, a >= 0 && a < edit && edit < b, "%s", screen)
			require.Len(t, v.active.messages, 2)
			assert.Contains(t, v.active.messages[0].Body, "after-edit")
			v = searchViewer(t, v.setSize(80, 3), "after-edit")
			assert.Greater(t, v.vp.YOffset, v.active.rowForMarker(0))
			// The structural separator after B still belongs to B when a
			// resized find draft restores the committed presentation.
			saved := findKey(t, v, "j")
			require.Empty(t, saved.active.rows[saved.vp.YOffset])
			saved = resizeTargetViewer(t, findKey(t, saved, "/"), 47)
			saved = findKey(t, saved, "esc")
			text, ok := saved.copyText()
			require.True(t, ok)
			assert.Contains(t, text, "after-edit")
			v = findKey(t, v, "esc")
			assert.Contains(t, ansi.Strip(v.View()), "after-edit")
			v = reflowed(t, v.setSize(45, 3))
			assert.Contains(t, ansi.Strip(v.View()), "after-edit")
		})
	}
}

func TestReaderLinkedInputs(t *testing.T) {
	for _, id := range []string{"duplicate", ""} {
		t.Run("id="+id, func(t *testing.T) {
			input := func(text string) map[string]any {
				return codexEnv("response_item", map[string]any{"type": "custom_tool_call", "call_id": id, "name": "exec", "input": text})
			}
			a, b := strings.Repeat("a\n", 21), strings.Repeat("b\n", 21)
			event := codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "edit",
				"success": false, "status": "failed", "changes": map[string]any{}})
			v := fullToolsViewer(80, 3).loadSession(codexSession(t, codexParentID, "", "",
				input(a), event, input(b)), nil)
			require.Equal(t, []int{1, 3, 2}, v.active.markers)
			for _, view := range []viewerModel{v, searchViewer(t, v, "exec")} {
				for i, want := range []string{a, v.active.messages[3].Body, b} {
					view.vp.SetYOffset(view.active.rowForMarker(i))
					text, ok := view.copyText()
					require.True(t, ok)
					assert.Equal(t, want, text)
					view.focusedMarker = i
					detail, _ := view.openFocusedMarker()
					text, ok = detail.copyText()
					require.True(t, ok)
					assert.Equal(t, want, text)
				}
				n := 0
				for row, line := range view.active.rows {
					if strings.Contains(line, "→ exec · input") {
						view.vp.SetYOffset(row)
						text, ok := view.copyText()
						require.True(t, ok)
						assert.Equal(t, []string{a, b}[n], text)
						n++
					}
				}
				assert.Equal(t, 2, n)
			}
		})
	}
}

func TestReaderLaunchOnly(t *testing.T) {
	lines := codexSpawnLines("first", codexChildID)
	other := codexSpawnLines("second", codexGrandchildID)
	event := codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "edit",
		"success": false, "status": "failed", "changes": map[string]any{}})
	v := newViewerModel(DefaultStyles(), 80, 12).loadSession(codexSession(t, codexParentID, "", "",
		lines[0], event, other[0], lines[1], other[1]), nil)
	require.Equal(t, []int{0, 2, 1}, v.active.markers)
	assert.NotContains(t, v.active.content(), "▌ Codex")
	v.focusedMarker = 2
	_, action := v.openFocusedMarker()
	assert.Equal(t, openChildAction(codexGrandchildID), action)
}

func TestReaderProseAfterCall(t *testing.T) {
	raw := jsonlLines(t, assistantLine("m", []map[string]any{
		bashUse("before", "echo **literal**"), textBlock("**answer**"), bashUse("after", "ls"),
	}))
	v := reflowed(t, fullToolsViewer(80, 10).loadSession(vault.Session{RawJSONL: raw}, nil))
	assert.Contains(t, v.active.content(), "echo **literal**")
	want := renderBody(vault.RoleAssistant, "**answer**", v.styles, v.contentWidth())
	assert.Contains(t, v.active.content(), strings.Join(want, "\n"))
}

func TestReaderProse(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parts []string
		want  string
	}{
		{"paragraphs", []string{"one\ncontinued", "two"}, "one\ncontinued\n\ntwo"},
		{"list", []string{"- first", "- second", "continuation"}, "- first\n- second\ncontinuation"},
		{"tab list", []string{"-\tfirst", "continued"}, "-\tfirst\ncontinued"},
		{"ordered list", []string{"1)\tfirst", "continued"}, "1)\tfirst\ncontinued"},
		{"table", []string{"a | b", "--- | ---", "1 | 2"}, "a | b\n--- | ---\n1 | 2"},
		{"fence", []string{"````go", "first", "```", "second", "````"}, "````go\nfirst\n```\nsecond\n````"},
		{"indented literal fence", []string{"```\n    ```\ncode a", "code b\n```"}, "```\n    ```\ncode a\ncode b\n```"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var blocks []map[string]any
			for _, text := range tc.parts {
				blocks = append(blocks, textBlock(text))
			}
			v := reflowed(t, newViewerModel(DefaultStyles(), 80, 12).loadSession(vault.Session{RawJSONL: jsonlLines(t, assistantLine("m", blocks))}, nil))
			text, ok := v.copyText()
			require.True(t, ok)
			assert.Equal(t, tc.want, text)
			assert.Equal(t, strings.Join(tc.parts, "\n"), v.active.messages[0].Body)
			assert.Equal(t, renderBody(vault.RoleAssistant, tc.want, v.styles, v.contentWidth()), v.active.rows[:len(v.active.rows)-1])
		})
	}
}

// A call without a summary paints no row and leaves the prose around it as
// one paragraph-separated run, wherever it sits in the entry.
func TestReaderSilentCall(t *testing.T) {
	quiet := map[string]any{"type": "tool_use", "id": "quiet", "name": ""}
	raw := jsonlLines(t, assistantLine("m", []map[string]any{
		quiet, textBlock("Before."), quiet, textBlock("After."), bashUse("visible", "ls"), quiet,
	}))
	v := reflowed(t, fullToolsViewer(80, 3).loadSession(vault.Session{RawJSONL: raw}, nil))
	require.Len(t, v.active.messages, 1)
	msg := v.active.messages[0]
	require.Equal(t, "Before.\nAfter.\n→ Bash ls", msg.Body)
	require.Len(t, msg.Parts, 6)
	for _, i := range []int{0, 2, 5} {
		assert.True(t, msg.Parts[i].Silent(), "part %d", i)
	}
	require.Len(t, v.active.elements, 2, "one prose run and one visible call")
	const prose = "Before.\n\nAfter."
	text, ok := v.copyText()
	require.True(t, ok)
	assert.Equal(t, prose, text)
	want := renderBody(vault.RoleAssistant, prose, v.styles, v.contentWidth())
	assert.Equal(t, append(want, wrapBody("→ Bash ls", v.styles.Body, v.contentWidth())...), v.active.rows[:len(v.active.rows)-1])
	v.vp.SetYOffset(len(v.active.rows) - 2)
	require.Contains(t, v.active.rows[v.vp.YOffset], "→ Bash ls")
	text, ok = v.copyText()
	require.True(t, ok)
	assert.Equal(t, "Bash ls", text)
	v = searchViewer(t, v, "After")
	assert.Equal(t, findPosition{message: 0, field: findBody, offset: 8}, selectedFindPosition(t, v))
}

func TestViewerCodeInputSourceJump(t *testing.T) {
	v, _ := codeInputViewer(t)
	require.Len(t, v.active.markers, 2)
	cued := 0
	for _, e := range v.active.elements {
		if e.cue != cueNone {
			cued++
		}
	}
	assert.Equal(t, 2, cued, "the owning entry has one cue; the trailing separate entry has one")
	assert.NotContains(t, ansi.Strip(v.active.content()), "▌ Codex")
	assert.True(t, v.active.messages[0].SourceAnchor)
	assert.Greater(t, v.active.msgRowStart[1], v.vp.Height)
	for _, line := range []int{1, 2, 3, 4} {
		v = v.jumpTo("", line)
		assert.Contains(t, ansi.Strip(v.View()), glyphAnswer+" needle visible early", "source line %d", line)
	}
	// Local marker return and rewrap use ordinals, so SourceAnchor cannot pull
	// a detail return back up to the assistant's header.
	v = v.focusMarker(1)
	before := v.vp.YOffset
	v = findKey(t, v, "enter")
	v = findKey(t, v, "esc")
	assert.Equal(t, before, v.vp.YOffset)
	v = findKey(t, v, "enter")
	v = resizeTargetViewer(t, v, 37)
	v = findKey(t, v, "esc")
	assert.Equal(t, 1, v.findReadingAnchor().message)
	assert.Equal(t, 0, v.focusedMarker)
}

func TestViewerCodeInputSourceTieFallback(t *testing.T) {
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, SourceLine: 2, Body: "old body"},
		{Role: vault.RoleSubagent, SourceLine: 2, Body: "old launch"},
		{Role: vault.RoleAssistant, SourceLine: 5, Body: "new owner", SourceAnchor: true},
		{Role: vault.RoleTool, SourceLine: 5, Body: "code", Collapsed: true},
		{Role: vault.RoleSubagent, SourceLine: 5, Body: "new launch"},
		{Role: vault.RoleAssistant, SourceLine: 9, Body: "later"},
		{Role: vault.RoleSubagent, SourceLine: 9, Body: "later launch"},
	}
	r := renderTranscript(vault.PlatformCodex, messages, DefaultStyles(), 80, visibility{})
	for _, tc := range []struct{ line, message int }{{-1, 0}, {2, 1}, {4, 1}, {5, 2}, {8, 2}, {9, 6}, {99, 6}} {
		t.Run(fmt.Sprint(tc.line), func(t *testing.T) {
			assert.Equal(t, r.msgRowStart[tc.message], r.rowForLine(tc.line))
		})
	}
}

func TestViewerCodeInputDetail(t *testing.T) {
	v, code := codeInputViewer(t)
	assert.Contains(t, v.active.content(), "→ exec · input")
	assert.Contains(t, v.active.content(), "exec · output")
	assert.NotContains(t, v.active.content(), "yield_time_ms")
	v = findKey(t, v, "]")
	v = findKey(t, v, "enter")
	require.Equal(t, viewerTargetTool, v.target.kind)
	assert.Equal(t, "exec · input", v.target.label)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ Tool input")
	assert.Contains(t, ansi.Strip(v.active.content()), `**literal**\nquoted\"`, "Markdown is bypassed")
	msg, ok := v.currentMessage()
	require.True(t, ok)
	assert.Equal(t, code, msg.Body)
	for _, row := range v.active.rows {
		assert.NotContains(t, row, "\n")
	}
	v = searchViewer(t, v, "needle")
	assert.Len(t, v.find.view.hits, 2, "manual detail has exactly the complete input")
	assert.Equal(t, v.target.scope, v.find.view.corpus.scope)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ Tool input")
	v = findKey(t, v, "q")
	assert.Equal(t, viewerTargetMain, v.target.kind)
	assert.Empty(t, v.parents)
}

func TestViewerCodeInputFind(t *testing.T) {
	v, _ := codeInputViewer(t)
	v = searchViewer(t, v, "needle")
	require.Len(t, v.find.view.hits, 4)
	corpus := v.find.view.corpus
	for range 3 {
		for i, ordinal := range []int{0, 1, 1, 5} {
			position := selectedFindPosition(t, v)
			assert.Equal(t, ordinal, position.message)
			requireFindLanding(t, v, position)
			assert.Same(t, corpus, v.find.view.corpus)
			if i == 1 || i == 2 {
				assert.Len(t, v.parents, 1)
				assert.Equal(t, viewerTargetTool, v.target.kind)
				assert.Contains(t, ansi.Strip(v.active.content()), "▌ Tool input")
			} else {
				assert.Empty(t, v.parents)
			}
			v = findKey(t, v, "n")
		}
	}
	v = findKey(t, v, "ctrl+f")
	v = findKey(t, v, "ndlha")
	require.NotEmpty(t, v.find.picker.results.hits)
	v = findKey(t, v, "enter")
	assert.True(t, v.find.view.fuzzy)
	assert.Equal(t, 1, selectedFindPosition(t, v).message)
	assert.Same(t, corpus, v.find.view.corpus)
	assert.Len(t, v.parents, 1)
	requireFindLanding(t, v, selectedFindPosition(t, v))
}

func TestViewerCodeInputPending(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%v", cancel), func(t *testing.T) {
			v, _ := codeInputViewer(t)
			v = searchViewer(t, v, "needle")
			v = findKey(t, v, "n")
			before := selectedFindPosition(t, v)
			v, pending, _ := v.Update(keyMsg("n"))
			require.NotNil(t, pending)
			if cancel {
				v, _, _ = v.Update(keyMsg("/"))
			}
			v = v.setSize(37, 10)
			if cancel {
				v, _, _ = v.Update(keyMsg("esc"))
			}
			v = settleViewerFind(t, v, pending)
			assert.Len(t, v.parents, 1)
			if cancel {
				assert.Equal(t, before, selectedFindPosition(t, v))
			} else {
				assert.Greater(t, selectedFindPosition(t, v).offset, before.offset)
			}
			requireFindLanding(t, v, selectedFindPosition(t, v))
			assert.Equal(t, findWorkID{}, v.find.running)
		})
	}
}

func TestViewerCodeInputCopyRawChildReturn(t *testing.T) {
	parent, code := codeInputSession(t)
	child := codexChildSession(t, codexChildID, codexParentID)
	m, st := codexFamilyApp(t, parent, child)
	m = showTools(m)
	m = appFindKey(t, m, "enter")
	m = appFindKey(t, m, "]")
	m = appFindKey(t, m, "enter")
	require.Equal(t, viewerTargetTool, m.viewer.target.kind)
	var clipboard bytes.Buffer
	m.clipOut = &clipboard
	next, cmd := m.Update(keyMsg("c"))
	m = next.(Model)
	runCmds(cmd)
	assert.Equal(t, osc52Sequence(code), clipboard.String())
	before := m.viewer.target
	m = openRaw(t, m)
	m.raw.vp.Width, m.raw.vp.Height = 8000, m.raw.vp.TotalLineCount()
	assert.Contains(t, m.raw.vp.View(), "custom_tool_call")
	assert.Contains(t, m.raw.vp.View(), "yield_time_ms")
	m = appFindKey(t, m, "esc")
	assert.Equal(t, before, m.viewer.target)
	msg, ok := m.viewer.currentMessage()
	require.True(t, ok)
	assert.Equal(t, code, msg.Body)
	m = appFindKey(t, m, "esc")
	m = appFindKey(t, m, "]")
	parentOffset := m.viewer.vp.YOffset
	m = appFindKey(t, m, "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	m = appFindKey(t, m, "esc")
	assert.Equal(t, codexParentID, m.viewer.sess.UUID)
	assert.Equal(t, parentOffset, m.viewer.vp.YOffset)
	assert.Equal(t, 1, m.viewer.focusedMarker)
	assert.Empty(t, m.viewerStack)
	assert.Zero(t, st.searchCalls)
}
