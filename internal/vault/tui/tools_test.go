package tui

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// editResult is a Claude Edit result whose toolUseResult carries a patch.
func editResult(id, path string) map[string]any {
	out := toolResultFor(id, "Updated "+path)
	out["toolUseResult"] = map[string]any{"filePath": path, "structuredPatch": []map[string]any{{
		"oldStart": 1, "oldLines": 1, "newStart": 1, "newLines": 1, "lines": []string{"-before", "+after"},
	}}}
	return out
}

func readUse(id, path string) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": path}}
}

// toolsSession is a Claude conversation with every kind of activity around its
// prose. Canonical messages: 0 prompt, 1 answer with a Bash call, 2 its short
// result, 3 a call-only entry, 4 its collapsed Read result, 5 an answer with
// an Edit call, 6 the edit, 7 an answer that launches a subagent, 8 the launch
// and 9 the closing answer.
func toolsSession(t *testing.T) (vault.Session, []vault.File) {
	t.Helper()
	main := jsonlLines(t,
		userLine("check the build"),
		assistantLine("a1", []map[string]any{textBlock("I will look."), bashUse("b1", "go build ./...")}),
		toolResultFor("b1", "build ok"),
		assistantLine("a2", []map[string]any{readUse("r1", "/p/a.go")}),
		toolResultFor("r1", "package a"),
		assistantLine("a3", []map[string]any{textBlock("Fixing it."),
			{"type": "tool_use", "id": "e1", "name": "Edit", "input": map[string]any{"file_path": "/p/a.go", "old_string": "before", "new_string": "after"}}}),
		editResult("e1", "/p/a.go"),
		assistantLine("a4", []map[string]any{textBlock("Asking for a review."), taskBlock("review the fix")}),
		assistantLine("a5", []map[string]any{textBlock("All done.")}),
	)
	sub := jsonlLines(t, userLine("subagent prompt"), assistantLine("s1", []map[string]any{textBlock("subagent findings")}))
	return vault.Session{UUID: "70015000-0000-0000-0000-000000000000", Title: "Tools", RawJSONL: main},
		[]vault.File{{RelativePath: "subagents/agent-xyz.jsonl", RawContent: sub}}
}

const codexAddPatch = "*** Begin Patch\n*** Add File: /home/u/codexproj/a.go\n+package a\n*** End Patch"

func codexExec(id, input string) map[string]any {
	return codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": id, "input": input})
}

func codexOutput(id, output string) map[string]any {
	return codexEnv("response_item", map[string]any{"type": "custom_tool_call_output", "call_id": id, "output": output})
}

// codexToolsSession is the Codex counterpart of toolsSession: a short command
// with its output, a recorded patch with its call and output, an executable
// input long enough to collapse, a launch and a closing answer.
func codexToolsSession(t *testing.T) vault.Session {
	t.Helper()
	lines := []map[string]any{
		codexHumanLine("check the build"),
		codexAssistantLine("I will look."),
		codexExec("run", "make build"),
		codexOutput("run", "build ok"),
		codexAssistantLine("Fixing it."),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "apply_patch", "call_id": "patch", "input": codexAddPatch}),
		codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "patch", "success": true, "status": "completed",
			"changes": map[string]any{"/home/u/codexproj/a.go": map[string]any{"type": "add", "content": "package a\n"}}}),
		codexOutput("patch", `{"output":"Success. Updated the following files:\nA /home/u/codexproj/a.go\n","metadata":{"exit_code":0}}`),
		codexExec("code", strings.Repeat("// step\n", 25)+"run();"),
		codexOutput("code", "script ok"),
		codexAssistantLine("Asking for a review."),
	}
	lines = append(lines, codexSpawnLines("spawn", codexChildID)...)
	lines = append(lines, codexAssistantLine("All done."))
	return codexSession(t, codexParentID, "", "Codex tools", lines...)
}

// cycleTools presses t until the reader is in a tool mode, as a reader would.
func cycleTools(t *testing.T, m Model, want toolMode) Model {
	t.Helper()
	for range 3 {
		if m = appFindKey(t, m, "t"); m.prefs.tools == want {
			return m
		}
	}
	t.Fatalf("t never selects tool mode %q", want.label())
	return m
}

// An opening shows the conversation, its edits and its launches, and no call,
// input or result. t shows them in their recorded place and hides them again.
// The grouped mode between the two has tests of its own (groups_test.go).
func TestAppToolsPreference(t *testing.T) {
	claude, _ := toolsSession(t)
	for _, tc := range []struct {
		name     string
		sess     vault.Session
		always   []string // in source order
		full     []string // tool activity, shown only in full mode
		cues     int      // assistant entries with prose, in either mode
		toolRows bool     // full mode heads an inline result
	}{
		{"Claude", claude,
			[]string{"check the build", "I will look.", "Fixing it.", "Edit /p/a.go (+1 −1)", "Asking for a review.", "subagent: review the fix", "All done."},
			[]string{"→ Bash go build ./...", "build ok", "→ Read /p/a.go", "Read /p/a.go  ⋯ 1 line(s)", "→ Edit /p/a.go"},
			4, true},
		{"Codex", codexToolsSession(t),
			[]string{"check the build", "I will look.", "Fixing it.", "1 file changed (+1 −0)", "Asking for a review.", "subagent ", "All done."},
			[]string{"make build", "build ok", "→ apply_patch", "apply_patch · output", "→ exec · input", "exec · input  ⋯ 26 line(s)", "script ok"},
			4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := visibilityApp(t, tc.sess, 100, 60)
			hidden := ansi.Strip(m.View())
			at := -1
			for _, text := range tc.always {
				next := strings.Index(hidden, text)
				require.Greater(t, next, at, "%q keeps its place", text)
				at = next
			}
			for _, text := range tc.full {
				assert.NotContains(t, hidden, text)
			}
			assert.NotContains(t, hidden, "→", "no call summary or placeholder")
			assert.NotContains(t, hidden, "▌ Tool", "no result or input header")
			assert.NotContains(t, hidden, "▌ "+tc.sess.Platform.OrClaude().DisplayName(), "an assistant entry has no heading")
			assert.Equal(t, tc.cues, strings.Count(hidden, glyphAnswer), "a cue for each entry that shows prose, and nothing of an entry of calls alone")
			assert.Contains(t, hidden, "t tools off")
			assert.Equal(t, renderTranscript(tc.sess.Platform.OrClaude(), m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{}), m.viewer.active)

			m = cycleTools(t, m, toolsFull)
			full := ansi.Strip(m.View())
			assert.Contains(t, full, "t tools full")
			for _, text := range append(slices.Clone(tc.always), tc.full...) {
				assert.Contains(t, full, text)
			}
			assert.NotContains(t, full, "▌ "+tc.sess.Platform.OrClaude().DisplayName())
			assert.Equal(t, tc.cues, strings.Count(full, glyphAnswer), "a call is no prose: an entry of calls alone has no cue")
			assert.Equal(t, tc.toolRows, strings.Contains(full, "▌ Tool result"))
			assert.Equal(t, renderTranscript(tc.sess.Platform.OrClaude(), m.viewer.active.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: fullTools}), m.viewer.active)
			require.Equal(t, len(m.viewer.active.messages), len(m.viewer.active.msgRowStart), "the canonical scope stays complete")

			for range 2 { // a repeated cycle gives the same rows
				m = appFindKey(t, m, "t")
				assert.Equal(t, hidden, ansi.Strip(m.View()))
				m = cycleTools(t, m, toolsFull)
				assert.Equal(t, full, ansi.Strip(m.View()))
			}
		})
	}

	// Full mode keeps the physical order: the call, its result, then the next.
	m := cycleTools(t, visibilityApp(t, claude, 100, 60), toolsFull)
	full := ansi.Strip(m.View())
	at := -1
	for _, text := range []string{"I will look.", "→ Bash go build ./...", "build ok", "→ Read /p/a.go", "Read /p/a.go  ⋯", "Fixing it.", "→ Edit /p/a.go", "Edit /p/a.go (+1", "Asking for a review.", "subagent", "All done."} {
		next := strings.Index(full[at+1:], text)
		require.GreaterOrEqual(t, next, 0, "%q follows in order", text)
		at += 1 + next
	}
}

// The hint names a toggle only where it changes the rows.
func TestViewerToolsHintNeedsTools(t *testing.T) {
	sess, files := sampleSession(t)
	prose := newViewerModel(DefaultStyles(), 120, 20).loadSession(sess, files)
	require.Len(t, prose.active.markers, 1, "a launch is no tool activity")
	assert.NotContains(t, ansi.Strip(prose.View()), "t tools")
	assert.Equal(t, prose.active.rows, prose.setPrefs(fullTools).active.rows)

	tools, _ := toolsSession(t)
	assert.Contains(t, ansi.Strip(newViewerModel(DefaultStyles(), 120, 20).loadSession(tools, nil).View()), "t tools off · ")
}

// A byte of the canonical body belongs to one part. The newline between two
// parts belongs to neither, and a part without bytes owns nothing.
func TestPartAt(t *testing.T) {
	// "ab", a launch, "→ cd", a call without a summary, "ef"
	parts := []vault.TranscriptPart{{Start: 0, End: 2}, {Start: 2, End: 2, Call: true, Detail: 1},
		{Start: 3, End: 7, Call: true}, {Start: 7, End: 7, Call: true}, {Start: 8, End: 10}}
	for offset, want := range map[int]int{-1: -1, 0: 0, 1: 0, 2: 0, 3: 2, 6: 2, 7: 2, 8: 4, 10: 4, 11: -1} {
		assert.Equal(t, want, partAt(parts, offset), "offset %d", offset)
	}
	assert.Equal(t, -1, partAt(nil, 0))
	assert.Equal(t, -1, partAt(parts[1:2], 2), "a part without bytes")
}

// Prose that no shown call splits is the same element in both modes, so a
// change of mode keeps its rows instead of rendering it again.
func TestToolsKeepProseIdentity(t *testing.T) {
	claude, _ := toolsSession(t)
	for _, sess := range []vault.Session{claude, codexToolsSession(t)} {
		platform := sess.Platform.OrClaude()
		messages := vault.ParseTranscript(platform, sess.RawJSONL, nil)
		prose := func(shown visibility) []elementKey {
			var keys []elementKey
			for _, e := range newTranscriptLayout(platform, messages, shown).elements {
				if e.limit != 0 && !messages[e.message].Parts[e.first].Call {
					require.False(t, e.hidden)
					require.False(t, messages[e.message].Parts[e.limit-1].Call, "a run ends on prose")
					keys = append(keys, e.key())
				}
			}
			return keys
		}
		hidden := prose(visibility{})
		assert.Len(t, hidden, 4, platform)
		assert.Equal(t, hidden, prose(visibility{prefs: fullTools}), platform)
	}
}

// A transcript of calls alone opens empty. Everything but the rows still works.
func TestAppToolsOnlyTranscript(t *testing.T) {
	for name, sess := range map[string]vault.Session{
		"Claude": {UUID: "70015001-0000-0000-0000-000000000000", RawJSONL: jsonlLines(t,
			assistantLine("a1", []map[string]any{bashUse("b1", "go build ./...")}), toolResultFor("b1", "build ok needle"),
			assistantLine("a2", []map[string]any{readUse("r1", "/p/a.go")}), toolResultFor("r1", "package a"))},
		"Codex": codexSession(t, codexParentID, "", "Calls only", codexExec("run", "make build"), codexOutput("run", "build ok needle"),
			codexExec("code", strings.Repeat("// step\n", 25)+"run();"), codexOutput("code", "script ok")),
	} {
		t.Run(name, func(t *testing.T) {
			m := visibilityApp(t, sess, 80, 14)
			empty := ansi.Strip(m.View())
			assert.Contains(t, empty, "no visible messages · t shows tool calls")
			assert.Contains(t, empty, "t tools off")
			assert.NotContains(t, empty, "build")
			assert.NotContains(t, empty, "▌")
			assert.Empty(t, m.viewer.active.rows)
			assert.Empty(t, m.viewer.active.markers)
			assert.Len(t, strings.Split(m.View(), "\n"), 14)
			next, cmd := m.Update(keyMsg("c"))
			require.Nil(t, cmd)
			assert.Equal(t, "nothing to copy", next.(Model).status)
			for _, key := range []string{"j", "G", "]", "enter"} {
				assert.Equal(t, empty, ansi.Strip(appFindKey(t, m, key).View()), key)
			}

			// Find reaches the hidden result and shows it alone.
			found := m
			found.viewer = searchViewer(t, found.viewer, "ok needle")
			require.Len(t, found.viewer.find.view.hits, 1)
			assert.Contains(t, ansi.Strip(found.View()), "build [ok needle]")
			assert.Contains(t, ansi.Strip(found.View()), "▌ Tool result")
			assert.NotContains(t, ansi.Strip(found.View()), "→", "its call stays hidden")
			assert.Equal(t, 1, strings.Count(ansi.Strip(found.View()), "▌"), "and so does every other result")
			cleared := appFindKey(t, found, "esc")
			assert.Contains(t, ansi.Strip(cleared.View()), "build ok needle", "the selected result stays readable")
			assert.NotContains(t, ansi.Strip(cleared.View()), "no visible messages")

			// The raw view and its return do not depend on a visible row.
			raw := openRaw(t, m)
			assert.Equal(t, empty, ansi.Strip(appFindKey(t, raw, "esc").View()))

			m = cycleTools(t, m, toolsFull)
			full := ansi.Strip(m.View())
			assert.Contains(t, full, "build ok needle")
			assert.Contains(t, full, "t tools full")
			assert.NotContains(t, full, "no visible messages")
			assert.Equal(t, empty, ansi.Strip(appFindKey(t, m, "t").View()))
			_, _, action := m.viewer.Update(keyMsg("q"))
			assert.Equal(t, viewerBack, action)
		})
	}
}

// With calls hidden the prose of a message renders once and whole, so a fence
// or a reference definition that a call split is one construct again. A marker
// that stays visible between two parts keeps them apart, in source order.
func TestReaderJoinedProse(t *testing.T) {
	blocks := []map[string]any{
		textBlock("Intro.\n\n```go\nfirst()"), bashUse("c1", "echo **raw**"),
		textBlock("second()\n```\n\nSee [the docs][ref]."), bashUse("c2", "ls"),
		textBlock("Closing.\n\n[ref]: https://example.com/docs"),
	}
	const joined = "Intro.\n\n```go\nfirst()\nsecond()\n```\n\nSee [the docs][ref].\n\nClosing.\n\n[ref]: https://example.com/docs"
	sess := vault.Session{RawJSONL: jsonlLines(t, assistantLine("m", blocks))}
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 30).loadSession(sess, nil))
	msg := v.active.messages[0]
	require.Len(t, msg.Parts, 5)
	whole := append(renderBody(vault.RoleAssistant, joined, v.styles, v.contentWidth()), "")
	assert.Equal(t, whole, v.active.rows, "the complete prose and one separator")
	text, ok := v.copyText()
	require.True(t, ok)
	assert.Equal(t, joined, text)
	// The Codex decoder gives every assistant message an entry of its own, text
	// first (TestCodexEntriesPutProseFirst), so it decodes no split prose. Its
	// display order runs through the same layout.
	codex := renderTranscript(vault.PlatformCodex, v.active.messages, v.styles, v.contentWidth(), visibility{})
	assert.Equal(t, whole, codex.rows)

	// Shown calls interrupt it: every fragment is literal and in its place.
	// Prose leaves the gutter and a call starts in the first cell.
	full := v.setPrefs(fullTools)
	var split []string
	for i, part := range msg.Parts {
		wrap := wrapProse
		if part.Call {
			wrap = wrapBody
		}
		split = append(split, wrap(msg.Body[part.Start:part.End], full.styles.Body, full.contentWidth())...)
		assert.Equal(t, i%2 == 1, part.Call)
	}
	assert.Equal(t, append(split, ""), full.active.rows)
	content := ansi.Strip(full.active.content())
	assert.Contains(t, content, "→ Bash echo **raw**", "a call never passes through Markdown")
	assert.Contains(t, content, "```go")
	assert.Equal(t, whole, reflowed(t, full.setPrefs(readerPrefs{})).active.rows)

	// One revealed call splits the prose around it and leaves the rest joined.
	revealed := renderTranscript(vault.PlatformClaudeCode, v.active.messages, v.styles, v.contentWidth(), visibility{reveal: reveal{message: 0, part: 4, active: true}})
	content = ansi.Strip(revealed.content())
	assert.Contains(t, content, "→ Bash ls")
	assert.NotContains(t, content, "echo **raw**")
	head := assistantProse(msg.Body, msg.Parts[:3])
	want := wrapProse(head, v.styles.Body, v.contentWidth())
	assert.Equal(t, want, revealed.rows[:len(want)], "the parts before it stay one run")

	// A change of mode keeps the reader inside the run they were reading,
	// which is shorter once the calls split the prose again.
	deep := v.setSize(80, 4)
	deep.vp.SetYOffset(len(deep.active.rows) - 2)
	require.Greater(t, deep.vp.YOffset, 5, "below every row the first part has on its own")
	deep = deep.setPrefs(fullTools)
	first, ok := deep.active.elementAt(deep.vp.YOffset)
	require.True(t, ok)
	assert.Equal(t, elementKey{message: 0, first: 0, limit: 1}, first.key())
	assert.Equal(t, deep.active.end(0)-1, deep.vp.YOffset, "its last row")

	// A call that disappears inside the prose is no part of the run that now
	// spans it: its place is the end of that run, not a row counted from its
	// start.
	onCall := full.setSize(80, 4)
	for i, row := range onCall.active.rows {
		if strings.Contains(ansi.Strip(row), "→ Bash ls") {
			onCall.vp.SetYOffset(i)
		}
	}
	require.Contains(t, ansi.Strip(onCall.active.rows[onCall.vp.YOffset]), "→ Bash ls")
	call := findPosition{message: 0, field: findBody, offset: msg.Parts[3].Start}
	require.True(t, onCall.active.showsPosition(call))
	onCall = onCall.setPrefs(readerPrefs{})
	assert.False(t, onCall.active.showsPosition(call))
	assert.True(t, onCall.active.showsPosition(findPosition{message: 0, field: findBody, offset: msg.Parts[4].Start}))
	assert.Equal(t, onCall.vp.maxOffset(), onCall.vp.YOffset, "the last rows of the joined prose")

	// A launch is no tool activity and keeps its place between the parts.
	launch := newViewerModel(DefaultStyles(), 80, 30).loadSession(vault.Session{RawJSONL: jsonlLines(t, assistantLine("m", []map[string]any{
		textBlock("```go\nfirst()"), bashUse("c1", "hidden-call"), taskBlock("review"), textBlock("second()\n```"),
	}))}, nil)
	content = ansi.Strip(launch.active.content())
	at := -1
	for _, row := range []string{"```go", "first()", "subagent: review", "second()", "```"} {
		next := strings.Index(content[at+1:], row)
		require.GreaterOrEqual(t, next, 0, "%q in source order", row)
		at += 1 + next
	}
	assert.NotContains(t, content, "hidden-call")
	assert.Equal(t, 1, strings.Count(ansi.Strip(launch.View()), glyphAnswer), "the text after the launch continues its message without a cue")
}

// findToolsSession puts one searchable word in each kind of hidden place.
// Canonical messages: 0 prompt, 1 an answer with two calls around its prose,
// 2 a short result, which repeats its call's summary above its output, 3 a
// collapsed result, 4 a long closing answer.
func findToolsSession(t *testing.T) vault.Session {
	t.Helper()
	return vault.Session{UUID: "70015002-0000-0000-0000-000000000000", RawJSONL: jsonlLines(t,
		userLine("find it\n\n"+strings.Repeat("context\n\n", 12)+"end"),
		assistantLine("a1", []map[string]any{textBlock("Looking now."), bashUse("c1", "grep needle-call src"),
			textBlock("Found it."), bashUse("c2", "ls other")}),
		toolResultFor("c1", "needle-result line"),
		toolResultFor("c2", bigBody()+"\nneedle-deep"),
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("closing\n\n", 20) + "end")}))}
}

// A hit in hidden tool activity is reached without changing the preference: a
// call of a mixed message is shown alone, a short result as a whole, and a
// collapsed result as its detail.
func TestViewerFindHiddenTools(t *testing.T) {
	load := func(t *testing.T) viewerModel {
		t.Helper()
		v := newViewerModel(DefaultStyles(), 80, 10).loadSession(findToolsSession(t), nil)
		require.Len(t, v.active.messages, 5)
		require.Empty(t, v.active.markers)
		v.find.ctx = t.Context()
		return v
	}

	t.Run("a call of a mixed message", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle-call")
		require.Len(t, v.find.view.hits, 2, "the call, and the summary above its result")
		position := selectedFindPosition(t, v)
		assert.Equal(t, findPosition{message: 1, field: findBody, offset: strings.Index(v.active.messages[1].Body, "needle-call")}, position)
		requireFindLanding(t, v, position)
		assert.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal)
		assert.Equal(t, v.reveal, v.active.shown.reveal)
		assert.Empty(t, v.parents, "an inline reveal opens no detail")
		screen := ansi.Strip(v.active.content())
		assert.Contains(t, screen, "→ Bash grep needle-call src")
		assert.NotContains(t, screen, "ls other", "the other call stays hidden")
		assert.NotContains(t, screen, "needle-result")
		assert.Equal(t, 1, strings.Count(screen, "▌ Claude"+fixtureClock+"\nLooking now."))
		assert.Equal(t, readerPrefs{}, v.prefs)
		text, ok := v.copyText()
		require.True(t, ok)
		assert.Equal(t, "Bash grep needle-call src", text, "the revealed row copies its call")

		// Clearing keeps it readable in the normal view until the reader leaves.
		v = findKey(t, v, "esc")
		require.False(t, v.find.view.plain)
		assert.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal)
		assert.Equal(t, v.wanted(), v.active.shown)
		normal := ansi.Strip(v.View())
		assert.Contains(t, normal, "→ Bash grep needle-call src")
		assert.Contains(t, normal, "Found it.")
		assert.Zero(t, rowsNamed(v.active, "ls other"))
		resized := reflowed(t, v.setSize(60, 10))
		require.Equal(t, 59, resized.wrapWidth)
		assert.Equal(t, 1, rowsNamed(resized.active, "needle-call"), "a resize does not dismiss it")
		other := v.setPrefs(readerPrefs{system: true})
		assert.Equal(t, v.reveal, other.reveal, "nor does a preference that still hides it")
		assert.Equal(t, 1, rowsNamed(other.active, "needle-call"))
		// It stays with its message: the prose around it would otherwise join
		// again under the reader's eyes.
		require.Contains(t, ansi.Strip(v.active.rows[v.vp.YOffset]), "→ Bash grep needle-call src")
		below := findKey(t, v, "j")
		require.Contains(t, ansi.Strip(below.active.rows[below.vp.YOffset]), "Found it.")
		assert.Equal(t, v.reveal, below.reveal, "the call left the window, its message did not")
		assert.Equal(t, 1, rowsNamed(below.active, "needle-call"))
		v = findKey(t, v, "G")
		assert.Equal(t, reveal{}, v.reveal)
		assert.Zero(t, rowsNamed(v.active, "needle-call"))
		assert.Equal(t, 1, rowsNamed(v.active, "Found it."))
		rendered := renderBody(vault.RoleAssistant, "Looking now.\n\nFound it.", v.styles, v.contentWidth())
		assert.Equal(t, rendered, v.active.rows[v.active.msgRowStart[1]:v.active.msgRowStart[1]+len(rendered)], "the prose is one run again")
	})

	t.Run("a short result", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle-result")
		require.Len(t, v.find.view.hits, 1)
		assert.Equal(t, reveal{message: 2, active: true}, v.reveal)
		assert.Empty(t, v.parents)
		screen := ansi.Strip(v.active.content())
		assert.Contains(t, screen, "Found it.\n\n▌ Tool result", "a separator closes the answer whose last call is hidden")
		assert.NotContains(t, screen, "→ Bash", "its call stays hidden")
		v = findKey(t, v, "esc")
		assert.Equal(t, v.active.msgRowStart[2], v.vp.YOffset)
		assert.Contains(t, ansi.Strip(v.View()), "needle-result line")
	})

	// Both ways out of the detail leave its marker readable behind it, as a
	// global result on the same message does.
	for _, leave := range []string{"q", "esc then q"} {
		t.Run("a collapsed result, "+leave, func(t *testing.T) {
			v := searchViewer(t, load(t), "needle-deep")
			require.Len(t, v.find.view.hits, 1)
			require.True(t, v.target.searchSelected)
			require.Len(t, v.parents, 1)
			assert.Equal(t, 3, v.target.origin.message)
			assert.Contains(t, ansi.Strip(v.View()), "[needle-deep]")
			assert.Equal(t, reveal{}, v.reveal, "a detail hides nothing")
			if leave != "q" {
				v = findKey(t, v, "esc")
				require.Equal(t, viewerTargetTool, v.target.kind, "the detail stays open")
				require.False(t, v.target.searchSelected)
				assert.Contains(t, ansi.Strip(v.active.content()), "needle-deep")
				assert.Equal(t, visibility{detail: true}, v.active.shown)
			}
			v = findKey(t, v, "q")
			require.Equal(t, viewerTargetMain, v.target.kind)
			require.False(t, v.find.view.plain)
			assert.Equal(t, reveal{message: 3, active: true}, v.reveal)
			assert.Equal(t, v.wanted(), v.active.shown)
			assert.Equal(t, []int{3}, v.active.markers)
			assert.Equal(t, min(v.active.msgRowStart[3], v.vp.maxOffset()), v.vp.YOffset)
			assert.Contains(t, ansi.Strip(v.View()), "▸ Bash ls other")
			assert.Zero(t, rowsNamed(v.active, "needle-result"))
			v = findKey(t, v, "g")
			assert.Equal(t, reveal{}, v.reveal, "scrolling away retires it")
			assert.Empty(t, v.active.markers)
		})
	}

	t.Run("stepping replaces the reveal", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle")
		require.Len(t, v.find.view.hits, 4)
		for cycle := range 2 {
			assert.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal, "cycle %d", cycle)
			for range 2 { // the summary above the result, then its output
				v = findKey(t, v, "n")
				assert.Equal(t, reveal{message: 2, active: true}, v.reveal)
				assert.Zero(t, rowsNamed(v.active, "→ Bash"))
				assert.Empty(t, v.parents)
			}
			v = findKey(t, v, "n")
			require.True(t, v.target.searchSelected)
			assert.Zero(t, rowsNamed(v.find.view.ownerProjection.transcript, "needle"))
			v = findKey(t, v, "n")
			require.False(t, v.target.searchSelected)
			assert.Empty(t, v.parents)
		}
	})

	// Scrolling down through a revealed call never moves the reader back up,
	// although its message joins into one run again once the reveal retires.
	t.Run("scrolling through a revealed call", func(t *testing.T) {
		long := func(word string) string { return strings.Repeat(word+" paragraph\n\n", 14) + word + " end" }
		v := newViewerModel(DefaultStyles(), 80, 10).loadSession(vault.Session{RawJSONL: jsonlLines(t,
			userLine(long("prompt")),
			assistantLine("a1", []map[string]any{textBlock(long("before")), bashUse("c1", "grep needle-call src"), textBlock(long("after"))}),
			assistantLine("a2", []map[string]any{textBlock(long("closing"))}))}, nil)
		v = findKey(t, searchViewer(t, v, "needle-call"), "esc")
		require.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal)
		require.Contains(t, ansi.Strip(v.active.rows[v.vp.YOffset]), "→ Bash grep needle-call src")
		words := map[string]int{"→ Bash": 0, "after": 1, "closing": 2} // the order the reader meets them in
		rank := 0
		for step := 0; v.vp.YOffset < v.vp.maxOffset(); step++ {
			require.Less(t, step, 200)
			text := ansi.Strip(v.active.rows[v.vp.YOffset])
			for word, at := range words {
				if strings.Contains(text, word) {
					require.GreaterOrEqual(t, at, rank, "step %d went back to %q", step, text)
					rank = at
				}
			}
			top, ok := v.active.elementAt(v.vp.YOffset)
			require.True(t, ok)
			assert.Equal(t, top.message == 1, v.reveal.active, "step %d: revealed while its message is the one read", step)
			v = findKey(t, v, "j")
		}
		assert.Equal(t, 2, rank, "the reader reached the closing answer")
		assert.Equal(t, reveal{}, v.reveal)
		assert.Zero(t, rowsNamed(v.active, "needle-call"))
	})

	// Until the worker delivers the rows of a new preference, the old ones are
	// still on screen, painted without what the reader has just hidden. They
	// must not keep it revealed either.
	t.Run("a clear over rows being replaced", func(t *testing.T) {
		full := load(t).setPrefs(fullTools)
		unmatched := searchViewer(t, full, "no such text")
		require.Empty(t, unmatched.find.view.hits)
		unmatched.vp.SetYOffset(unmatched.find.view.projection.transcript.msgRowStart[2])
		require.Contains(t, ansi.Strip(unmatched.View()), "needle-result line")
		pending := unmatched.setPrefs(readerPrefs{})
		require.Equal(t, fullTools, pending.appliedPrefs(), "the replacement has not been delivered")
		pending, cmd, _ := pending.Update(keyMsg("esc"))
		cleared := settleViewerFind(t, pending, cmd)
		require.False(t, cleared.find.view.plain)
		assert.Equal(t, reveal{}, cleared.reveal, "no occurrence was selected")
		assert.Equal(t, visibility{}, cleared.active.shown)
		assert.Zero(t, rowsNamed(cleared.active, "needle-result"))

		// The stale rows themselves offer nothing to copy or to open, and the
		// keys work again on the rows that replace them.
		marked := findKey(t, searchViewer(t, full, "Looking now"), "]")
		require.Equal(t, 3, marked.active.markers[marked.focusedMarker], "the collapsed result")
		require.True(t, marked.showsTranscript())
		pending = marked.setPrefs(readerPrefs{})
		require.Equal(t, fullTools, pending.appliedPrefs(), "the replacement has not been delivered")
		assert.NotContains(t, ansi.Strip(pending.View()), "▶", "the marker the reader has just hidden is painted no longer")
		assert.Contains(t, ansi.Strip(pending.View()), "Looking now", "what both filters show stays")
		assert.False(t, pending.showsTranscript(), "nothing on the old rows is copied")
		same, action := pending.openFocusedMarker()
		assert.Equal(t, viewerNone, action)
		assert.Equal(t, viewerTargetMain, same.target.kind)
		assert.Empty(t, same.parents, "a marker the reader has just hidden does not open")
		_, cmd = pending.nextFindCommand()
		settled := settleViewerFind(t, pending, cmd)
		assert.True(t, settled.showsTranscript())
		assert.Equal(t, -1, settled.focusedMarker)
		assert.NotContains(t, settled.View(), "▶")
		text, ok := settled.copyText()
		require.True(t, ok)
		assert.NotContains(t, text, "log line")

		// A selected occurrence is what the reader asked for, and stays.
		selected := searchViewer(t, full, "needle-result line")
		require.Equal(t, 2, selectedFindPosition(t, selected).message)
		pending, cmd, _ = selected.setPrefs(readerPrefs{}).Update(keyMsg("esc"))
		cleared = settleViewerFind(t, pending, cmd)
		assert.Equal(t, reveal{message: 2, active: true}, cleared.reveal)
		assert.Equal(t, 1, rowsNamed(cleared.active, "needle-result line"))
		assert.Zero(t, rowsNamed(cleared.active, "→ Bash"))
	})

	t.Run("a preference change keeps the occurrence", func(t *testing.T) {
		v := searchViewer(t, load(t), "needle-call")
		position := selectedFindPosition(t, v)
		v = setViewerPrefs(t, v, fullTools)
		assert.Equal(t, position, selectedFindPosition(t, v))
		assert.Equal(t, reveal{}, v.reveal, "what the preferences show needs no reveal")
		assert.Equal(t, 1, rowsNamed(v.active, "→ Bash ls other"))
		assert.Contains(t, ansi.Strip(v.View()), "[needle-call]")
		v = setViewerPrefs(t, v, readerPrefs{})
		assert.Equal(t, position, selectedFindPosition(t, v))
		assert.Equal(t, reveal{message: 1, part: 2, active: true}, v.reveal)
		assert.Zero(t, rowsNamed(v.active, "ls other"))
		assert.Contains(t, ansi.Strip(v.View()), "[needle-call]")
	})
}

// A long input shows a placeholder in its entry and a marker beside it. A hit
// on the placeholder shows both, and the marker still opens the whole input.
func TestViewerFindHiddenInputPlaceholder(t *testing.T) {
	sess, code := codeInputSession(t)
	v := newViewerModel(DefaultStyles(), 80, 10).loadSession(sess, nil)
	require.NotContains(t, ansi.Strip(v.active.content()), "exec")
	v = searchViewer(t, v, "exec · input")
	require.Len(t, v.find.view.hits, 2, "the placeholder and the summary of the linked input")
	position := selectedFindPosition(t, v)
	require.Equal(t, 0, position.message)
	part := partAt(v.find.view.normal.messages[0].Parts, position.offset)
	require.GreaterOrEqual(t, part, 0)
	assert.Equal(t, reveal{message: 0, part: part + 1, active: true}, v.reveal)
	assert.Empty(t, v.parents)
	screen := ansi.Strip(v.View())
	assert.Contains(t, screen, "→ [exec · input]", "the placeholder is its original plain field")
	require.Equal(t, []int{1, 2}, v.active.markers, "the linked input is shown beside its call, the launch as ever")
	assert.NotContains(t, ansi.Strip(v.active.content()), "exec · output")

	v = findKey(t, findKey(t, v, "esc"), "]")
	require.Equal(t, 0, v.focusedMarker)
	v = findKey(t, v, "enter")
	require.Equal(t, viewerTargetTool, v.target.kind)
	msg, ok := v.currentMessage()
	require.True(t, ok)
	assert.Equal(t, code, msg.Body)
	back := findKey(t, v, "q")
	assert.Equal(t, 0, back.focusedMarker)
	assert.Contains(t, ansi.Strip(back.View()), "▶ exec · input")
}

// An opened detail shows its message under every preference, whether the
// reader, a search or a global result opened it.
func TestViewerToolDetailIgnoresPreference(t *testing.T) {
	sess, files := toolsSession(t)
	full := fullToolsViewer(80, 12).loadSession(sess, files)
	full.find.ctx = t.Context()
	require.Equal(t, []int{4, 6, 8}, full.active.markers)

	detail, _ := full.focusMarker(1).openFocusedMarker()
	require.Equal(t, viewerTargetTool, detail.target.kind)
	rows := detail.active.rows
	require.Contains(t, ansi.Strip(detail.active.content()), "package a")
	assert.NotContains(t, ansi.Strip(detail.View()), "t tools", "the toggle changes nothing here")
	grouped := detail.setPrefs(groupedTools)
	assert.Equal(t, rows, grouped.active.rows, "one message has no group")
	assert.Empty(t, grouped.active.markers)
	hidden := grouped.setPrefs(readerPrefs{})
	assert.Equal(t, rows, hidden.active.rows)
	assert.Equal(t, visibility{detail: true}, hidden.active.shown)
	for _, width := range []int{60, 80} {
		hidden = reflowed(t, hidden.setSize(width, 12))
		require.Equal(t, width-1, hidden.wrapWidth)
		assert.Contains(t, ansi.Strip(hidden.active.content()), "package a", "width %d", width)
	}
	found := searchViewer(t, hidden, "package")
	require.Len(t, found.find.view.hits, 1)
	assert.Contains(t, ansi.Strip(found.View()), "[package] a")
	assert.Equal(t, visibility{detail: true}, found.active.shown, "a hit inside a detail reveals nothing")
	found = findKey(t, found, "esc")
	assert.Equal(t, reveal{}, found.reveal)
	assert.Contains(t, ansi.Strip(found.View()), "package a")

	// Its marker is hidden on return. The reader keeps their place.
	back := findKey(t, found, "q")
	require.Equal(t, viewerTargetMain, back.target.kind)
	assert.Equal(t, []int{6, 8}, back.active.markers)
	assert.Equal(t, -1, back.focusedMarker, "the focus does not move to another marker")
	assert.Equal(t, visibility{}, back.active.shown)
	assert.NotContains(t, ansi.Strip(back.active.content()), "Read /p/a.go")

	// Opening under hidden tools: an edit by its marker, a result by a search.
	opened := newViewerModel(DefaultStyles(), 80, 12).loadSession(sess, files)
	opened.find.ctx = t.Context()
	edit, _ := opened.focusMarker(1).openFocusedMarker()
	require.Equal(t, viewerTargetTool, edit.target.kind)
	assert.Contains(t, ansi.Strip(edit.active.content()), "+after")
	searched := searchViewer(t, opened, "package a")
	require.True(t, searched.target.searchSelected)
	assert.Contains(t, ansi.Strip(searched.View()), "[package a]")
	assert.Equal(t, visibility{detail: true}, searched.active.shown)
}

// The focus belongs to a marker, not to its position among the markers shown.
func TestViewerToolsKeepMarkerFocus(t *testing.T) {
	sess, files := toolsSession(t)
	v := fullToolsViewer(80, 40).loadSession(sess, files)
	require.Equal(t, []int{4, 6, 8}, v.active.markers)

	edit := v.focusMarker(1).focusMarker(1)
	require.Equal(t, 1, edit.focusedMarker)
	edit = edit.setPrefs(readerPrefs{})
	require.Equal(t, []int{6, 8}, edit.active.markers)
	assert.Equal(t, 0, edit.focusedMarker)
	assert.Contains(t, ansi.Strip(edit.View()), "▶ Edit /p/a.go")
	assert.Equal(t, 1, strings.Count(edit.View(), "▶"))
	opened, _ := edit.openFocusedMarker()
	assert.Contains(t, ansi.Strip(opened.active.content()), "+after")
	edit = edit.setPrefs(fullTools)
	assert.Equal(t, 1, edit.focusedMarker)
	assert.Contains(t, ansi.Strip(edit.View()), "▶ Edit /p/a.go")
	launch, _ := edit.focusMarker(1).setPrefs(readerPrefs{}).openFocusedMarker()
	assert.Equal(t, "xyz", launch.target.source.subagent)

	result := v.focusMarker(1)
	require.Equal(t, 0, result.focusedMarker)
	result = result.setPrefs(readerPrefs{})
	assert.Equal(t, -1, result.focusedMarker, "a hidden marker loses the focus")
	assert.NotContains(t, result.View(), "▶")
	same, action := result.openFocusedMarker()
	assert.Equal(t, viewerNone, action)
	assert.Equal(t, viewerTargetMain, same.target.kind)
	assert.Equal(t, 0, result.focusMarker(1).focusedMarker, "navigation starts again from the viewport")

	// A search that opens a detail and leaves it again returns the focus to
	// its marker, although the owner's rows changed behind the detail.
	owner := searchViewer(t, v.setPrefs(readerPrefs{}).focusMarker(1).focusMarker(1), "a.go")
	require.Equal(t, 8, owner.active.markers[owner.focusedMarker], "the launch")
	owner = findKey(t, owner, "n")
	require.True(t, owner.target.searchSelected, "the summary of the collapsed result")
	owner = findKey(t, setViewerPrefs(t, owner, fullTools), "n")
	require.False(t, owner.target.searchSelected)
	require.Equal(t, []int{4, 6, 8}, owner.active.markers)
	assert.Equal(t, 2, owner.focusedMarker)

	// A committed search paints the same focus on its own rows.
	found := searchViewer(t, v.focusMarker(1).focusMarker(1), "All done")
	require.Equal(t, 1, found.focusedMarker)
	found = setViewerPrefs(t, found, readerPrefs{})
	assert.Equal(t, 0, found.focusedMarker)
	assert.Equal(t, 6, found.active.markers[found.focusedMarker])
	found = findKey(t, found, "esc")
	assert.Equal(t, 0, found.focusedMarker)
	assert.Contains(t, ansi.Strip(found.View()), "▶ Edit /p/a.go")
}

// A change of mode keeps the reader on the text they were reading.
func TestViewerToolsKeepReadingPlace(t *testing.T) {
	var lines []map[string]any
	for i := range 6 {
		id := fmt.Sprintf("c%d", i)
		lines = append(lines,
			assistantLine("a"+id, []map[string]any{bashUse("pre"+id, "prepare "+id),
				textBlock(fmt.Sprintf("answer %d\n\n", i) + strings.Repeat("paragraph\n\n", 6) + "end"), bashUse(id, "run "+id)}),
			toolResultFor("pre"+id, "prepared"),
			toolResultFor(id, "output of "+id))
	}
	v := fullToolsViewer(80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t, lines...)}, nil)
	top := func(v viewerModel) string { return ansi.Strip(v.active.rows[v.vp.YOffset]) }
	row := func(v viewerModel, text string) int {
		t.Helper()
		for i, line := range v.active.rows {
			if strings.Contains(ansi.Strip(line), text) {
				return i
			}
		}
		t.Fatalf("no row %q", text)
		return -1
	}

	// Inside prose: the same row of the same answer, although the call that
	// led the message is gone and the answer now does, after a blank row.
	v.vp.SetYOffset(row(v, "answer 3") + 4)
	want := top(v)
	hidden := v.setPrefs(readerPrefs{})
	assert.Equal(t, row(hidden, "answer 3")+4, hidden.vp.YOffset)
	assert.Equal(t, want, top(hidden))
	assert.Equal(t, hidden.active.msgRowStart[9], row(hidden, "answer 3"))
	assert.Empty(t, stripRows(hidden.active.rows)[row(hidden, "answer 3")-1])
	shown := hidden.setPrefs(fullTools)
	assert.Equal(t, v.vp.YOffset, shown.vp.YOffset)
	assert.Equal(t, v.active.rows, shown.active.rows)

	// On a row that disappears: the end of the text before it.
	v.vp.SetYOffset(row(v, "output of c2"))
	hidden = v.setPrefs(readerPrefs{})
	assert.Equal(t, row(hidden, "answer 3")-1, hidden.vp.YOffset, "the blank row that follows answer 2")
	assert.Empty(t, top(hidden))
	v.vp.SetYOffset(row(v, "→ Bash prepare c0"))
	assert.Zero(t, v.setPrefs(readerPrefs{}).vp.YOffset, "nothing precedes the first call")

	// On the call that leads an entry, which the answer then does.
	v.vp.SetYOffset(row(v, "→ Bash prepare c4"))
	require.Equal(t, v.active.msgRowStart[12], v.vp.YOffset)
	hidden = v.setPrefs(readerPrefs{})
	assert.Equal(t, row(hidden, "answer 4")-1, hidden.vp.YOffset)
	assert.Empty(t, top(hidden))

	// Codex shows its calls on their own lines, around the edits recorded
	// between them. The same rules hold in that order.
	var turns []map[string]any
	for i := range 6 {
		id := fmt.Sprintf("c%d", i)
		turns = append(turns, codexHumanLine("turn "+id),
			codexAssistantLine(fmt.Sprintf("answer %d\n\n", i)+strings.Repeat("paragraph\n\n", 6)+"end"),
			codexExec("a"+id, "before "+id),
			codexEnv("event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
				"type": "FileChange", "id": "change-" + id, "status": "completed",
				"changes": map[string]any{"/p/" + id: map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-before\n+after"}}}}),
			codexExec("b"+id, "after "+id),
			codexOutput("a"+id, "first output"), codexOutput("b"+id, "second output"))
	}
	codex := fullToolsViewer(80, 8).loadSession(codexSession(t, codexParentID, "", "Turns", turns...), nil)
	codex.vp.SetYOffset(row(codex, "answer 3") + 4)
	want, reading := top(codex), codex.findReadingAnchor()
	hidden = codex.setPrefs(readerPrefs{})
	assert.Equal(t, want, top(hidden))
	assert.Equal(t, reading, hidden.findReadingAnchor())
	assert.Equal(t, row(hidden, "answer 3")+4, hidden.vp.YOffset)
	shown = hidden.setPrefs(fullTools)
	assert.Equal(t, codex.vp.YOffset, shown.vp.YOffset)
	assert.Equal(t, codex.active, shown.active)
	// The second call disappears below the edit it follows: the reader stays
	// at the end of that edit, on the blank row after its marker.
	codex.vp.SetYOffset(row(codex, "→ exec after c2"))
	hidden = codex.setPrefs(readerPrefs{})
	assert.Empty(t, top(hidden))
	assert.Contains(t, ansi.Strip(hidden.active.rows[hidden.vp.YOffset-1]), "1 file changed")
	assert.Greater(t, hidden.vp.YOffset, row(hidden, "answer 2"))
	assert.Less(t, hidden.vp.YOffset, row(hidden, "answer 3"))
}

// A global result names a line. Hidden calls and results recorded there are
// shown with the rest of it, from the first row of the line's messages.
func TestViewerJumpRevealsToolGroup(t *testing.T) {
	results := toolResultFor("c1", "short output")
	content := results["message"].(map[string]any)["content"].([]map[string]any)
	results["message"].(map[string]any)["content"] = append(content,
		map[string]any{"type": "tool_result", "tool_use_id": "c2", "content": bigBody()})
	sess := vault.Session{UUID: "70015003-0000-0000-0000-000000000000", RawJSONL: jsonlLines(t,
		userLine("build both\n\n"+strings.Repeat("context\n\n", 12)+"end"),
		assistantLine("a1", []map[string]any{textBlock("Building."), bashUse("c1", "make first"), bashUse("c2", "make second"), taskBlock("review")}),
		results,
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("later\n\n", 20) + "end")}))}
	v := newViewerModel(DefaultStyles(), 80, 8).loadSession(sess, nil)
	require.Len(t, v.active.messages, 6)
	for i := 1; i < len(v.active.messages); i++ {
		require.GreaterOrEqual(t, v.active.messages[i].SourceLine, v.active.messages[i-1].SourceLine, "a group is a consecutive run")
	}
	require.Zero(t, rowsNamed(v.active, "make"))

	// The entry and its launch share line 1. The launch stands for the line,
	// and the entry's hidden calls must not open above the window.
	entry := v.jumpTo("", 1)
	assert.Equal(t, reveal{message: 1, more: 1, active: true}, entry.reveal)
	assert.Equal(t, entry.wanted(), entry.active.shown)
	assert.Equal(t, entry.active.msgRowStart[1], entry.vp.YOffset)
	screen := ansi.Strip(entry.View())
	for _, text := range []string{glyphAnswer + " Building.", "→ Bash make first", "→ Bash make second", "subagent: review"} {
		assert.Contains(t, screen, text)
	}
	assert.Zero(t, rowsNamed(entry.active, "short output"), "another line stays hidden")
	assert.Equal(t, viewerTargetMain, entry.target.kind)
	assert.Zero(t, rowsNamed(findKey(t, entry, "G").active, "make"), "scrolling away retires it")
	shown := fullToolsViewer(80, 8).loadSession(sess, nil).jumpTo("", 1)
	assert.Equal(t, reveal{}, shown.reveal)
	assert.Equal(t, shown.active.rowForLine(1), shown.vp.YOffset, "nothing hidden: the launch stands for the line")
	assert.Contains(t, ansi.Strip(shown.active.rows[shown.vp.YOffset]), "subagent: review")

	// A launch is displayed where its call was. When that is before the text
	// of its entry, the group starts on the launch.
	first := newViewerModel(DefaultStyles(), 80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		userLine("delegate\n\n"+strings.Repeat("context\n\n", 12)+"end"),
		assistantLine("a1", []map[string]any{taskBlock("review"), textBlock("Delegated."), bashUse("c1", "make first")}),
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("later\n\n", 20) + "end")}))}, nil)
	require.Equal(t, vault.RoleSubagent, first.active.messages[2].Role)
	require.Less(t, first.active.msgRowStart[2], first.active.msgRowStart[1], "the launch is shown above its entry")
	first = first.jumpTo("", 1)
	assert.Equal(t, reveal{message: 1, more: 1, active: true}, first.reveal)
	assert.Equal(t, first.active.msgRowStart[2], first.vp.YOffset)
	screen = ansi.Strip(first.View())
	assert.Less(t, strings.Index(screen, "subagent: review"), strings.Index(screen, "→ Bash make first"))

	// Two results share line 2. The collapsed one stands for it and opens,
	// and the frame behind it shows both, from the first.
	result := v.jumpTo("", 2)
	require.Equal(t, viewerTargetTool, result.target.kind)
	assert.Equal(t, 4, result.target.origin.message)
	assert.Contains(t, ansi.Strip(result.View()), "log line 0")
	back := findKey(t, result, "q")
	require.Equal(t, viewerTargetMain, back.target.kind)
	assert.Equal(t, reveal{message: 3, more: 1, active: true}, back.reveal)
	assert.Equal(t, back.active.msgRowStart[3], back.vp.YOffset)
	require.Equal(t, []int{4}, back.active.markers)
	assert.Equal(t, 0, back.focusedMarker)
	screen = ansi.Strip(back.View())
	assert.Contains(t, screen, "short output")
	assert.Contains(t, screen, "▶ Bash make second")
	assert.Zero(t, rowsNamed(back.active, "→ Bash"), "the calls are on another line")
	gone := findKey(t, back, "g")
	assert.Equal(t, reveal{}, gone.reveal)
	assert.Empty(t, gone.active.markers)
	assert.Equal(t, -1, gone.focusedMarker)

	// When the results before the collapsed one fill the window, the frame
	// behind the detail still shows the marker the reader returns to.
	tall := toolResultFor("c1", strings.TrimSuffix(strings.Repeat("output row\n", 15), "\n"))
	content = tall["message"].(map[string]any)["content"].([]map[string]any)
	tall["message"].(map[string]any)["content"] = append(content,
		map[string]any{"type": "tool_result", "tool_use_id": "c2", "content": bigBody()})
	high := newViewerModel(DefaultStyles(), 80, 8).loadSession(vault.Session{RawJSONL: jsonlLines(t,
		userLine("build both\n\n"+strings.Repeat("context\n\n", 12)+"end"),
		assistantLine("a1", []map[string]any{textBlock("Building."), bashUse("c1", "make first"), bashUse("c2", "make second")}),
		tall,
		assistantLine("a2", []map[string]any{textBlock(strings.Repeat("later\n\n", 20) + "end")}))}, nil)
	high = findKey(t, high.jumpTo("", 2), "q")
	require.Equal(t, viewerTargetMain, high.target.kind)
	require.Equal(t, reveal{message: 2, more: 1, active: true}, high.reveal)
	marker := high.active.rowForMarker(high.focusedMarker)
	require.Greater(t, marker-high.active.msgRowStart[2], high.vp.Height, "the first result alone is taller than the window")
	assert.Equal(t, marker-high.vp.Height+1, high.vp.YOffset, "moved only as far as the marker needs")
	assert.Contains(t, ansi.Strip(high.View()), "▶ Bash make second")

	// A sidecar result does the same in the sidecar's own frame.
	side := nestedTargetViewer(t).setPrefs(readerPrefs{}).jumpTo("xyz", 2)
	require.Equal(t, viewerTargetTool, side.target.kind)
	side = findKey(t, side, "q")
	require.Equal(t, viewerTargetSidecar, side.target.kind)
	assert.Equal(t, reveal{message: 2, active: true}, side.reveal)
	assert.Contains(t, ansi.Strip(side.View()), "▶ Bash go test")
	assert.Zero(t, rowsNamed(side.active, "→ Bash"))
}

// The Codex decoder keeps an entry open across an edit event. Its messages
// still follow the source lines, which a source group relies on.
func TestCodexCallsAroundEditKeepSourceOrder(t *testing.T) {
	event := codexEnv("event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
		"type": "FileChange", "id": "change", "status": "completed",
		"changes": map[string]any{"/p/a": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-before\n+after"}}}})
	sess := codexSession(t, codexParentID, "", "", codexHumanLine("go"), codexAssistantLine("Working."),
		codexExec("a", "before-edit"), event, codexExec("b", "after-edit"), codexOutput("a", "first"), codexOutput("b", "second"),
		codexAssistantLine("Done."))
	messages := vault.ParseTranscript(vault.PlatformCodex, sess.RawJSONL, nil)
	require.Len(t, messages, 6)
	require.Contains(t, messages[1].Body, "after-edit", "both calls belong to the entry before the edit")
	for i := 1; i < len(messages); i++ {
		assert.GreaterOrEqual(t, messages[i].SourceLine, messages[i-1].SourceLine, "message %d", i)
	}

	// The edit stays visible between the two hidden calls, and a result on
	// the entry's line shows both around it.
	v := newViewerModel(DefaultStyles(), 80, 20).loadSession(sess, nil)
	hidden := ansi.Strip(v.active.content())
	assert.Contains(t, hidden, "1 file changed")
	assert.NotContains(t, hidden, "-edit")
	hit := v.jumpTo("", messages[1].SourceLine)
	assert.Equal(t, reveal{message: 1, active: true}, hit.reveal)
	screen := ansi.Strip(hit.active.content())
	a, edit, b := strings.Index(screen, "before-edit"), strings.Index(screen, "1 file changed"), strings.Index(screen, "after-edit")
	assert.True(t, a >= 0 && a < edit && edit < b, "%s", screen)
	found := searchViewer(t, v.setSize(80, 3), "after-edit")
	assert.Equal(t, reveal{message: 1, part: 3, active: true}, found.reveal)
	assert.Greater(t, found.vp.YOffset, found.active.rowForMarker(0), "the hit lands after the edit")
	assert.Zero(t, rowsNamed(found.active, "before-edit"))

	// The revealed calls lie on both sides of the edit. One row at a time,
	// the edit alone fills the window, and the second call must still be
	// there when the reader reaches it.
	walk := hit.setSize(80, 3)
	require.Equal(t, 1, walk.vp.Height)
	walk.vp.SetYOffset(walk.active.msgRowStart[1])
	seen := ""
	for range 8 {
		seen += ansi.Strip(walk.active.rows[walk.vp.YOffset]) + "\n"
		if strings.Contains(seen, "after-edit") {
			break
		}
		require.Equal(t, hit.reveal, walk.reveal, "still inside the group:\n%s", seen)
		walk = findKey(t, walk, "j")
	}
	a, edit, b = strings.Index(seen, "before-edit"), strings.Index(seen, "1 file changed"), strings.Index(seen, "after-edit")
	assert.True(t, a >= 0 && a < edit && edit < b, "%s", seen)
	walk = findKey(t, findKey(t, walk, "j"), "j")
	assert.Equal(t, reveal{}, walk.reveal, "below its last row")
	assert.Zero(t, rowsNamed(walk.active, "-edit"))

	// Reading the second call in a committed search, then hiding tools: the
	// reader stays below the edit instead of going back to the entry's start.
	full := searchViewer(t, v.setPrefs(fullTools).setSize(80, 3), "Done.")
	require.Len(t, full.find.view.hits, 1)
	for i, row := range full.active.rows {
		if strings.Contains(ansi.Strip(row), "→ exec after-edit") {
			full.vp.SetYOffset(i)
		}
	}
	require.Contains(t, ansi.Strip(full.active.rows[full.vp.YOffset]), "→ exec after-edit")
	hiddenAgain := setViewerPrefs(t, full, readerPrefs{})
	require.Zero(t, rowsNamed(hiddenAgain.active, "-edit"))
	assert.Greater(t, hiddenAgain.vp.YOffset, hiddenAgain.active.rowForMarker(0), "not above the edit")
	assert.Less(t, hiddenAgain.vp.YOffset, hiddenAgain.active.msgRowStart[5], "nor past the next answer")
}

// The Codex decoder opens an entry for every assistant message and attaches
// the calls that follow to it. Its entries therefore never have prose after a
// call, which is the only shape whose prose a call can split.
func TestCodexEntriesPutProseFirst(t *testing.T) {
	for _, raw := range [][]byte{codexToolsSession(t).RawJSONL, readerFixture(t, vault.PlatformCodex)} {
		prose := 0
		for _, msg := range vault.ParseTranscript(vault.PlatformCodex, raw, nil) {
			for i, part := range msg.Parts {
				if !part.Call {
					prose++
					require.Zero(t, i, "prose is the first part of its entry")
				}
			}
		}
		require.Positive(t, prose)
	}
}

// The preference follows the reader into a sidecar and back, and a printable
// toggle typed into a query or an editor is text.
func TestAppToolsFollowReader(t *testing.T) {
	sess, files := toolsSession(t)
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{sess.UUID: files}}
	m, err := newModel(t.Context(), st, Options{Mode: "view", SessionID: sess.UUID})
	require.NoError(t, err)
	m = appFindResize(t, m, 100, 40)
	require.Equal(t, []int{6, 8}, m.viewer.active.markers)

	typed := appFindKey(t, appFindKey(t, m, "/"), "t")
	assert.Equal(t, "t", typed.viewer.find.input.Value())
	assert.Equal(t, readerPrefs{}, typed.prefs)
	renamed := appFindKey(t, appFindKey(t, m, "e"), "t")
	assert.True(t, strings.HasSuffix(renamed.renameInput.Value(), "t"))
	assert.Equal(t, readerPrefs{}, renamed.prefs)

	m = appFindKey(t, appFindKey(t, appFindKey(t, m, "]"), "]"), "enter")
	require.Equal(t, viewerTargetSidecar, m.viewer.target.kind)
	m = cycleTools(t, m, toolsFull)
	assert.Equal(t, fullTools, m.prefs)
	assert.Equal(t, readerPrefs{}, m.viewer.parents[0].active.shown.prefs, "a suspended frame is refreshed on return")
	m = appFindKey(t, m, "q")
	require.Equal(t, viewerTargetMain, m.viewer.target.kind)
	assert.Equal(t, fullTools, m.viewer.active.shown.prefs)
	assert.Equal(t, []int{4, 6, 8}, m.viewer.active.markers)
	assert.Equal(t, 2, m.viewer.focusedMarker, "the launch it was opened from")
	assert.Contains(t, ansi.Strip(m.View()), "t tools full")

	// A raw round trip keeps the mode and the rows.
	before := m.View()
	m = appFindKey(t, openRaw(t, m), "esc")
	assert.Equal(t, before, m.View())

	var clipboard bytes.Buffer
	m.clipOut = &clipboard
	m = appFindKey(t, appFindKey(t, m, "t"), "g")
	_, cmd := m.Update(keyMsg("c"))
	runCmds(cmd)
	assert.Equal(t, osc52Sequence("check the build"), clipboard.String())
}

// Hidden tool text reaches the screen by a reveal, a preference or rows kept
// across a change of either. Each leaves hostile text inert.
func TestToolRowsEscapeControlSequences(t *testing.T) {
	raw := jsonlLines(t,
		assistantLine("m", []map[string]any{textBlock("before " + hostileText), bashUse("c1", "echo "+hostileText), textBlock("after")}),
		toolResultFor("c1", "result "+hostileText))
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil)
	require.Len(t, messages, 2)
	st := DefaultStyles()
	filters := []visibility{{}, {prefs: fullTools}, {reveal: reveal{message: 0, part: 2, active: true}}, {reveal: reveal{message: 0, more: 1, active: true}}}
	for _, width := range []int{0, 40} {
		for _, from := range filters {
			prev := renderTranscript(vault.PlatformClaudeCode, messages, st, width, from)
			requireInert(t, "tool rows", prev.content())
			for _, to := range filters {
				requireInert(t, "rows kept across a filter change", prev.refiltered(st, to).content())
			}
		}
	}
	v := newViewerModel(DefaultStyles(), 60, 12).loadSession(vault.Session{RawJSONL: raw}, nil)
	v.find.ctx = t.Context()
	for _, query := range []string{"echo", "result"} {
		found := searchViewer(t, v, query)
		require.True(t, found.reveal.active, query)
		requireInert(t, "revealed find rows", found.View())
		assert.Contains(t, found.View(), `\u001b]52`, "the sequence stays readable as text")
		found = findKey(t, found, "esc")
		require.True(t, found.reveal.active, query)
		requireInert(t, "revealed normal rows", found.View())
		assert.Contains(t, found.View(), `\x1b]52`)
	}
}
