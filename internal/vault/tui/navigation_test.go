package tui

import (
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

// paragraphs is text of n short paragraphs, which has at least 2n-1 rows in
// both builds and at every width a test uses.
func paragraphs(word string, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%s %d", word, i)
	}
	return strings.Join(parts, "\n\n")
}

func prompt(text string) vault.TranscriptMessage {
	return vault.TranscriptMessage{Role: vault.RoleUser, Body: text}
}

func answer(word string, n int) vault.TranscriptMessage {
	return vault.TranscriptMessage{Role: vault.RoleAssistant, Body: paragraphs(word, n)}
}

// editMarker is a recorded edit as a decoder leaves it: a collapsed tool
// message with its outcome as the summary.
func editMarker(summary string) vault.TranscriptMessage {
	return vault.TranscriptMessage{Role: vault.RoleTool, Edit: true, Diff: true, Collapsed: true,
		ToolSummary: summary, Body: "@@ -1 +1 @@\n-old\n+new"}
}

// position is what the header says of the reader's place, at its right edge.
func position(v viewerModel) string {
	header := strings.TrimRight(ansi.Strip(v.header()), " ")
	for _, start := range []string{"Turn ", "Preamble "} {
		if at := strings.LastIndex(header, start); at >= 0 {
			return header[at:]
		}
	}
	return header[strings.LastIndex(header, " ")+1:]
}

// headerRow is the viewer's header in a window of a width, as a row without
// styling shows it: the title and where the viewer is on the left, and the
// reader's place at the right edge of the content width.
func headerRow(left, position string, width int) string {
	return left + strings.Repeat(" ", width-1-ansi.StringWidth(left+position)) + position
}

// onTarget checks that a jump reached a target: the frame remembers it and the
// window starts on its first row, or as near as the last page allows.
func onTarget(t *testing.T, v viewerModel, kind jumpKind, message int) {
	t.Helper()
	require.Equal(t, jumpTarget{kind: kind, message: message}, v.goal)
	assert.Equal(t, min(v.active.msgRowStart[message], v.vp.maxOffset()), v.vp.YOffset)
	if kind == jumpEdit {
		require.GreaterOrEqual(t, v.focusedMarker, 0, "an edit jump focuses the edit's marker")
		assert.Equal(t, message, v.active.markers[v.focusedMarker])
	}
}

func TestNavIndex(t *testing.T) {
	failed := editMarker("Patch failed")
	failed.Diff, failed.Body = false, "Patch failed"
	messages := []vault.TranscriptMessage{
		answer("preamble", 1),
		prompt("same"),
		prompt("same"),
		{Role: vault.RoleTool, ToolSummary: "Bash ls", Body: "listing"},
		editMarker("Edit /p/a.go (+1 −1)"),
		{Role: vault.RoleUser, Body: "later", Queued: true},
		failed,
		{Role: vault.RoleSubagent, Body: "review"},
		{Role: vault.RoleSystem, Body: "note"},
	}
	index := indexTargets(messages)
	assert.Equal(t, []int{1, 2, 5}, index.prompts, "every human entry starts a turn: identical, consecutive and queued ones too")
	assert.Equal(t, []int{4, 6}, index.edits, "an edit is a recorded outcome, with or without hunks, and never tool activity")
	assert.Equal(t, index.prompts, index.of(jumpPrompt))
	assert.Equal(t, index.edits, index.of(jumpEdit))
	assert.Empty(t, index.of(jumpNone))

	var none *navIndex
	assert.Empty(t, none.of(jumpPrompt))
	assert.Empty(t, none.of(jumpEdit))

	// The targets of a decoded transcript are those its messages classify.
	claude, _ := toolsSession(t)
	for _, sess := range []vault.Session{claude, codexToolsSession(t)} {
		v := newViewerModel(DefaultStyles(), 100, 20).loadSession(sess, nil)
		var prompts, edits []int
		for i, m := range v.active.messages {
			switch {
			case m.Role == vault.RoleUser:
				prompts = append(prompts, i)
			case m.Edit:
				edits = append(edits, i)
			}
		}
		require.Len(t, prompts, 1)
		require.Len(t, edits, 1)
		assert.Equal(t, &navIndex{prompts: prompts, edits: edits}, v.targets)
	}
}

// turnMessages is a transcript with a preamble and four prompts: two of them
// identical and consecutive, and the last one queued. Every turn but the one
// the identical prompts share is taller than a window of a few rows.
func turnMessages() []vault.TranscriptMessage {
	return []vault.TranscriptMessage{
		answer("preamble", 12), // 0
		prompt("first"),        // 1
		answer("alpha", 12),    // 2
		prompt("again"),        // 3
		prompt("again"),        // 4
		answer("beta", 12),     // 5
		{Role: vault.RoleUser, Body: "one more", Queued: true}, // 6
		answer("gamma", 12), // 7
	}
}

// { and } go to the previous and the next prompt, from the frame's last target
// or from the top row, and wrap. The header counts the turn the reader is in.
func TestViewerPromptJumps(t *testing.T) {
	v := findTestViewer(t, turnMessages(), 80, 10)
	row := func(message int) int { return v.active.msgRowStart[message] }
	require.Equal(t, &navIndex{prompts: []int{1, 3, 4, 6}}, v.targets)
	assert.Equal(t, "Preamble · 0%", position(v), "text before the first prompt belongs to no turn")

	// Forward from the preamble, through the identical prompts, and around.
	for _, step := range []struct {
		message int
		turn    string
	}{{1, "Turn 1/4"}, {3, "Turn 2/4"}, {4, "Turn 3/4"}, {6, "Turn 4/4"}, {1, "Turn 1/4"}} {
		var cmd tea.Cmd
		v, cmd, _ = v.Update(keyMsg("}"))
		assert.Nil(t, cmd, "a jump on current rows schedules no work")
		onTarget(t, v, jumpPrompt, step.message)
		assert.Equal(t, row(step.message), v.vp.YOffset, "prompt %d starts the window", step.message)
		assert.True(t, strings.HasPrefix(position(v), step.turn+" · "), "%q", position(v))
	}
	assert.Contains(t, viewRows(findKey(t, findKey(t, findKey(t, v, "}"), "}"), "}"))[1], "You · queued", "a queued prompt starts a turn")

	// Backward, around the start: never to the preamble, which is no target.
	for _, message := range []int{6, 4, 3, 1, 6} {
		v = findKey(t, v, "{")
		onTarget(t, v, jumpPrompt, message)
	}

	// The reader's own scroll gives the target up. The counter then follows
	// the top row, and the next jump starts from it.
	on := findKey(t, findKey(t, v, "{"), "j")
	require.Equal(t, row(4)+1, on.vp.YOffset)
	assert.Equal(t, jumpTarget{}, on.goal)
	assert.True(t, strings.HasPrefix(position(on), "Turn 3/4 · "), "%q", position(on))
	onTarget(t, findKey(t, on, "{"), jumpPrompt, 4)
	onTarget(t, findKey(t, on, "}"), jumpPrompt, 6)

	// From the text of a turn: its own prompt is the previous one.
	inside := v
	inside.goal = jumpTarget{}
	inside.vp.SetYOffset(row(5) + 3)
	onTarget(t, findKey(t, inside, "{"), jumpPrompt, 4)
	onTarget(t, findKey(t, inside, "}"), jumpPrompt, 6)

	// From the first row of a prompt: the one before it and the one after it.
	inside.vp.SetYOffset(row(3))
	onTarget(t, findKey(t, inside, "{"), jumpPrompt, 1)
	onTarget(t, findKey(t, inside, "}"), jumpPrompt, 4)

	// From the preamble backward: around to the last prompt.
	inside.vp.SetYOffset(0)
	onTarget(t, findKey(t, inside, "{"), jumpPrompt, 6)
	onTarget(t, findKey(t, inside, "}"), jumpPrompt, 1)

	// A prompt jump leaves the marker focus alone, and there is no edit.
	assert.Equal(t, -1, v.focusedMarker)
	still := findKey(t, findKey(t, v, ")"), "(")
	assert.Equal(t, v.goal, still.goal)
	assert.Equal(t, v.vp, still.vp, "an empty category leaves the reader where they are")
}

// A transcript without a prompt has no turn to count and none to jump to, and
// one without an edit ignores the edit keys, also under a committed search.
func TestViewerJumpsWithoutTargets(t *testing.T) {
	v := findTestViewer(t, []vault.TranscriptMessage{answer("alpha", 12), answer("beta", 12)}, 80, 8)
	require.Equal(t, &navIndex{}, v.targets)
	v.vp.SetYOffset(5)
	assert.NotContains(t, ansi.Strip(v.header()), "Turn")
	assert.NotContains(t, ansi.Strip(v.header()), "Preamble")
	assert.Regexp(t, `  \d+%$`, strings.TrimRight(ansi.Strip(v.header()), " "), "the progress stands alone")
	for _, key := range []string{"{", "}", "(", ")"} {
		moved := findKey(t, v, key)
		assert.Equal(t, v.vp, moved.vp, key)
		assert.Equal(t, jumpTarget{}, moved.goal, key)
	}

	found := searchViewer(t, v, "beta 3")
	require.True(t, found.find.view.plain)
	for _, key := range []string{"{", "}", "(", ")"} {
		kept := findKey(t, found, key)
		assert.True(t, kept.find.view.plain, "%s ends no search it cannot leave for a target", key)
		assert.Equal(t, found.find.view.selected, kept.find.view.selected)
		assert.Equal(t, found.vp, kept.vp)
	}

	// Prompts and no edit: the edit keys alone do nothing.
	turns := searchViewer(t, findTestViewer(t, turnMessages(), 80, 10), "alpha 3")
	require.True(t, turns.find.view.plain)
	for _, key := range []string{"(", ")"} {
		kept := findKey(t, turns, key)
		assert.True(t, kept.find.view.plain)
		assert.Equal(t, turns.vp, kept.vp)
	}
}

// The last page holds several prompts that the window cannot put on its first
// row. The frame remembers the one the reader jumped to, so the next jump
// goes on from it, the header counts its turn and its border is marked.
func TestViewerPromptJumpsOnTheLastPage(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("one"), answer("alpha", 20), // 0 1
		prompt("two"), answer("b", 1), // 2 3
		prompt("three"), answer("c", 1), // 4 5
		prompt("four"), answer("d", 1), // 6 7
	}
	for _, styled := range []bool{false, true} {
		t.Run(fmt.Sprintf("styled=%t", styled), func(t *testing.T) {
			v := messagesViewer(t, terminalStyles(t, styled), readerPrefs{}, messages, 60, 26)
			row := func(message int) int { return v.active.msgRowStart[message] }
			bottom := v.vp.maxOffset()
			require.Greater(t, row(2), bottom, "the last page holds the last three prompts")
			// marked are the prompts whose border names them as the target.
			marked := func(v viewerModel) []string {
				var texts []string
				rows := viewRows(v)
				for i, text := range rows {
					if strings.HasPrefix(text, "╭▶ ") {
						texts = append(texts, strings.Trim(rows[i+1], "│ "))
					}
				}
				return texts
			}
			assert.Empty(t, marked(v))

			for _, step := range []struct {
				message int
				text    string
			}{{2, "two"}, {4, "three"}, {6, "four"}} {
				v = findKey(t, v, "}")
				onTarget(t, v, jumpPrompt, step.message)
				assert.Equal(t, bottom, v.vp.YOffset, "the last page does not move")
				assert.Equal(t, fmt.Sprintf("Turn %d/4 · 100%%", step.message/2+1), position(v), "the counter names the target, not the top row")
				assert.Equal(t, []string{step.text}, marked(v), "the border of the target says where the jump went")
				assert.Equal(t, 3, strings.Count(ansi.Strip(v.View()), "╭"), "three prompts are on the page")
			}
			if styled {
				requirePalette(t, v.View())
				assert.Contains(t, v.View(), "\x1b[36m╭▶\x1b[0m", "the mark is part of the border")
			}

			// Around to the first prompt, which the window can start on: no mark.
			first := findKey(t, v, "}")
			onTarget(t, first, jumpPrompt, 0)
			assert.Equal(t, 0, first.vp.YOffset)
			assert.Equal(t, "Turn 1/4 · 0%", position(first))
			assert.Empty(t, marked(first))
			assert.Equal(t, jumpTarget{}, findKey(t, first, "g").goal, "g names the start as the reader's place, also from there")

			// Backward from it, around, and on through the page.
			back := findKey(t, first, "{")
			onTarget(t, back, jumpPrompt, 6)
			assert.Equal(t, []string{"four"}, marked(back))
			back = findKey(t, back, "{")
			onTarget(t, back, jumpPrompt, 4)
			assert.Equal(t, []string{"three"}, marked(back))

			// A scroll that cannot move the window leaves the target standing.
			stuck := findKey(t, back, "j")
			assert.Equal(t, back.goal, stuck.goal)
			onTarget(t, findKey(t, stuck, "}"), jumpPrompt, 6)

			// G names the end as the reader's place, also where the window is
			// there already: the target is given up.
			ended := findKey(t, back, "G")
			require.Equal(t, back.vp, ended.vp)
			assert.Equal(t, jumpTarget{}, ended.goal)
			assert.True(t, strings.HasPrefix(position(ended), "Turn 1/4 · 100%"), "%q", position(ended))
			assert.Empty(t, marked(ended))

			// The reader's own scroll returns the counter to the top row, which
			// is in the first turn, and the next jump starts there.
			up := findKey(t, back, "k")
			require.Equal(t, bottom-1, up.vp.YOffset)
			assert.Equal(t, jumpTarget{}, up.goal)
			assert.True(t, strings.HasPrefix(position(up), "Turn 1/4 · "), "%q", position(up))
			assert.Empty(t, marked(up))
			onTarget(t, findKey(t, up, "}"), jumpPrompt, 2)
		})
	}
}

// editMessages is one turn with three edits, the last of which failed and has
// no hunks. Each is more than a window below the one before it.
func editMessages() []vault.TranscriptMessage {
	failed := editMarker("Patch failed")
	failed.Diff, failed.Body = false, "Patch failed\nthe reason"
	return []vault.TranscriptMessage{
		prompt("ask"),                      // 0
		answer("alpha", 12),                // 1
		editMarker("Edit /p/a.go (+1 −1)"), // 2
		answer("beta", 12),                 // 3
		editMarker("Edit /p/b.go (+1 −1)"), // 4
		answer("gamma", 12),                // 5
		failed,                             // 6
		answer("tail", 12),                 // 7
	}
}

// ( and ) go to the previous and the next recorded edit and focus its marker,
// so that enter opens it. The visible-marker keys keep their own cycle.
func TestViewerEditJumps(t *testing.T) {
	v := findTestViewer(t, editMessages(), 80, 10)
	require.Equal(t, &navIndex{prompts: []int{0}, edits: []int{2, 4, 6}}, v.targets)

	v = findKey(t, v, ")")
	onTarget(t, v, jumpEdit, 2)
	assert.True(t, strings.HasPrefix(viewRows(v)[1], "▶ Edit /p/a.go (+1 −1)"), "the focused marker starts the window: %q", viewRows(v)[1])
	assert.True(t, strings.HasPrefix(position(v), "Turn 1/1 · "), "%q", position(v))

	// Enter opens the target. A tool detail has no turns: the jump keys do
	// nothing there, and the frame behind it keeps its target.
	detail := findKey(t, v, "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Contains(t, ansi.Strip(detail.View()), "+new")
	assert.NotContains(t, ansi.Strip(detail.header()), "Turn")
	assert.Regexp(t, `  \d+%$`, strings.TrimRight(ansi.Strip(detail.header()), " "))
	for _, key := range []string{"{", "}", "(", ")"} {
		same := findKey(t, detail, key)
		assert.Equal(t, viewerTargetTool, same.target.kind, key)
		assert.Equal(t, detail.vp, same.vp, key)
		assert.Equal(t, jumpTarget{}, same.goal, key)
		assert.Len(t, same.parents, 1, key)
	}
	back := findKey(t, detail, "esc")
	require.Equal(t, viewerTargetMain, back.target.kind)
	onTarget(t, back, jumpEdit, 2)
	assert.Equal(t, v.vp, back.vp)

	// On through the edits, the one without hunks too, and around.
	for _, message := range []int{4, 6, 2} {
		back = findKey(t, back, ")")
		onTarget(t, back, jumpEdit, message)
	}
	for _, message := range []int{6, 4} {
		back = findKey(t, back, "(")
		onTarget(t, back, jumpEdit, message)
	}
	failed := findKey(t, findKey(t, back, ")"), "enter")
	require.Equal(t, viewerTargetTool, failed.target.kind)
	assert.Contains(t, ansi.Strip(failed.View()), "the reason", "an outcome without hunks opens like any other")

	// ] steps from the visible focus as before, and gives the target up: the
	// next edit jump starts from the top row, which is that marker's.
	next := findKey(t, back, "]")
	assert.Equal(t, 6, next.active.markers[next.focusedMarker])
	assert.Equal(t, jumpTarget{}, next.goal)
	require.Equal(t, next.active.msgRowStart[6], next.vp.YOffset)
	onTarget(t, findKey(t, next, "("), jumpEdit, 4)
	onTarget(t, findKey(t, next, ")"), jumpEdit, 2)

	// A focus the reader scrolled away from does not decide where a jump
	// starts. An edit jump moves it, and a prompt jump leaves it where enter
	// still finds it.
	away := v
	away.goal, away.focusedMarker = jumpTarget{}, away.active.markerOf(2)
	away.vp.SetYOffset(away.active.msgRowStart[5] + 2)
	require.False(t, away.focusedMarkerVisible())
	onTarget(t, findKey(t, away, ")"), jumpEdit, 6)
	onTarget(t, findKey(t, away, "("), jumpEdit, 4)
	asked := findKey(t, away, "{")
	onTarget(t, asked, jumpPrompt, 0)
	assert.Equal(t, 2, asked.active.markers[asked.focusedMarker])
	opened := findKey(t, asked, "enter")
	require.Equal(t, viewerTargetTool, opened.target.kind)
	assert.Equal(t, "Edit /p/a.go (+1 −1)", opened.target.label)
}

// Two edits on the last page: the window cannot start on either. The focus
// says which one a jump reached, and enter opens it.
func TestViewerEditJumpsOnTheLastPage(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("ask"), answer("alpha", 20), // 0 1
		editMarker("Edit /p/a.go (+1 −1)"), answer("b", 1), // 2 3
		editMarker("Edit /p/b.go (+1 −1)"), answer("c", 1), // 4 5
	}
	v := findTestViewer(t, messages, 80, 20)
	bottom := v.vp.maxOffset()
	require.Greater(t, v.active.msgRowStart[2], bottom)
	for _, step := range []struct {
		message int
		marker  string
	}{{2, "▶ Edit /p/a.go"}, {4, "▶ Edit /p/b.go"}} {
		v = findKey(t, v, ")")
		onTarget(t, v, jumpEdit, step.message)
		assert.Equal(t, bottom, v.vp.YOffset, "the last page does not move")
		screen := ansi.Strip(v.View())
		assert.Contains(t, screen, step.marker)
		assert.Equal(t, 1, strings.Count(screen, "▶"), "one marker has the focus, and no prompt is marked")
		detail := findKey(t, v, "enter")
		require.Equal(t, viewerTargetTool, detail.target.kind)
		assert.Equal(t, v.active.messages[step.message].ToolSummary, detail.target.label, "enter opens the edit the jump reached")
	}
	onTarget(t, findKey(t, v, ")"), jumpEdit, 2)
	onTarget(t, findKey(t, v, "("), jumpEdit, 2)

	// ] moves the focus to a marker the window shows, without a scroll, and
	// gives the target up all the same: the next jump starts from the top
	// row, above both edits.
	first := findKey(t, v, ")")
	next := findKey(t, first, "]")
	require.Equal(t, first.vp, next.vp)
	assert.Equal(t, 4, next.active.markers[next.focusedMarker])
	assert.Equal(t, jumpTarget{}, next.goal)
	onTarget(t, findKey(t, next, ")"), jumpEdit, 2)
}

// Enter on a group header opens the group in place. A jump target that stood
// is given up, so the rows the toggle lays out do not land on it and the
// header keeps its row in the window.
func TestViewerGroupToggleGivesUpTheTarget(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("one"), answer("alpha", 20), // 0 1
		entry("Looking.", "→ Bash ls"),                                             // 2
		{Role: vault.RoleTool, ToolSummary: "Bash ls", Body: paragraphs("row", 4)}, // 3
		prompt("two"), answer("b", 1), // 4 5
	}
	v := messagesViewer(t, DefaultStyles(), groupedTools, messages, 60, 18)
	require.Len(t, v.active.groups, 1)
	v = findKey(t, focusGroup(t, v, 0), "g")
	header := v.focusedMarker
	v = findKey(t, v, "}")
	onTarget(t, v, jumpPrompt, 4)
	require.Greater(t, v.active.msgRowStart[4], v.vp.YOffset, "the last page holds the prompt below its first row")
	require.Equal(t, header, v.focusedMarker, "a prompt jump leaves the focus on the header")
	at := v.active.rowForMarker(header) - v.vp.YOffset
	require.GreaterOrEqual(t, at, 0, "and the header is on that page")

	open := findKey(t, v, "enter")
	require.True(t, open.active.groups[0].open)
	require.Greater(t, len(open.active.rows), len(v.active.rows))
	assert.Equal(t, jumpTarget{}, open.goal)
	assert.Equal(t, at, open.active.rowForMarker(open.focusedMarker)-open.vp.YOffset, "the header keeps its row in the window")
	shut := findKey(t, open, "enter")
	assert.Equal(t, at, shut.active.rowForMarker(shut.focusedMarker)-shut.vp.YOffset)
}

// A Codex call is displayed where it was recorded, which can be below an edit
// that follows its entry in the canonical order. A jump from its row goes by
// what the reader sees: the edit above it is the previous one.
func TestViewerEditJumpsFollowDisplayOrder(t *testing.T) {
	change := func(id string) map[string]any {
		return codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": id,
			"success": true, "status": "completed", "changes": map[string]any{"a": map[string]any{"type": "add", "content": "added\n"}}})
	}
	call := func(label string) map[string]any {
		return codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "exec", "input": label})
	}
	sess := codexSession(t, codexParentID, "", "Order",
		call("grep before-edit"), change("first"), call("rg after-edit"),
		codexHumanLine("and then"), codexAssistantLine("More."), change("second"))
	v := fullToolsViewer(80, 6).loadSession(sess, nil)
	v.find.ctx = t.Context()
	v = reflowed(t, v)
	require.Len(t, v.targets.edits, 2)
	first, second := v.targets.edits[0], v.targets.edits[1]
	require.Less(t, slices.IndexFunc(v.active.messages, func(m vault.TranscriptMessage) bool { return strings.Contains(m.Body, "after-edit") }), first,
		"the entry of both calls precedes the first edit in the canonical order")
	after := rowNamed(t, v.active, "after-edit")
	require.Greater(t, after, v.active.msgRowStart[first], "and its second call is displayed below that edit")

	v.vp.SetYOffset(after)
	require.Equal(t, after, v.vp.YOffset)
	onTarget(t, findKey(t, v, "("), jumpEdit, first)
	onTarget(t, findKey(t, v, ")"), jumpEdit, second)

	// The preamble of calls before the first prompt belongs to no turn.
	assert.True(t, strings.HasPrefix(position(v), "Preamble · "), "%q", position(v))
	assert.True(t, strings.HasPrefix(position(findKey(t, v, "(")), "Preamble · "), "an edit before the first prompt is in no turn")
	assert.True(t, strings.HasPrefix(position(findKey(t, v, ")")), "Turn 1/1 · "))
}

// jumpEditsSession is a Codex transcript with two edits a reader can hide: a
// patch that succeeded without a recorded event, whose diff the decoder
// rebuilds from the call, and a recorded failure.
func jumpEditsSession(t *testing.T) vault.Session {
	t.Helper()
	patch := func(id string) map[string]any {
		return codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "apply_patch", "call_id": id, "input": codexAddPatch})
	}
	return codexSession(t, codexParentID, "", "Edits",
		codexHumanLine("first"),
		codexAssistantLine(paragraphs("alpha", 12)),
		patch("p1"),
		codexOutput("p1", `{"output":"Success. Updated the following files:\nA /home/u/codexproj/a.go\n","metadata":{"exit_code":0}}`),
		codexAssistantLine(paragraphs("beta", 12)),
		patch("p2"),
		codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "p2", "success": false, "status": "failed",
			"changes": map[string]any{"/home/u/codexproj/a.go": map[string]any{"type": "add", "content": "recorded content\n"}}}),
		codexOutput("p2", `{"output":"patch error text","metadata":{"exit_code":1}}`),
		codexAssistantLine(paragraphs("gamma", 12)),
		codexHumanLine("second"),
		codexAssistantLine(paragraphs("delta", 12)))
}

// With edits hidden an edit has no row and no marker. A jump shows its target
// by the frame's one reveal, which the next jump moves and the reader's own
// scroll or d retires. No preference changes.
func TestViewerEditJumpsRevealHiddenEdits(t *testing.T) {
	v := newViewerModel(DefaultStyles(), 100, 12)
	v.prefs = hiddenEdits
	v = v.loadSession(jumpEditsSession(t), nil)
	v.find.ctx = t.Context()
	v = reflowed(t, v)
	require.Len(t, v.targets.edits, 2)
	eventless, failed := v.targets.edits[0], v.targets.edits[1]
	hidden := v.active.rows
	require.Empty(t, v.active.markers, "tools and edits are hidden")

	// To the eventless fallback diff.
	v = findKey(t, v, ")")
	onTarget(t, v, jumpEdit, eventless)
	assert.Equal(t, reveal{message: eventless, active: true}, v.reveal)
	assert.Equal(t, v.wanted(), v.active.shown)
	assert.Len(t, v.active.rows, len(hidden)+1, "one marker row, and nothing else")
	assert.Equal(t, []int{eventless}, v.active.markers)
	assert.True(t, strings.HasPrefix(viewRows(v)[1], "▶ apply_patch /home/u/codexproj/a.go (+1 −0)"), "%q", viewRows(v)[1])
	assert.Equal(t, hiddenEdits, v.prefs, "a jump changes no preference")
	detail := findKey(t, v, "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Contains(t, ansi.Strip(detail.View()), "+package a")
	v = findKey(t, detail, "esc")
	onTarget(t, v, jumpEdit, eventless)

	// From it to the failure: the reveal moves.
	v = findKey(t, v, ")")
	onTarget(t, v, jumpEdit, failed)
	assert.Equal(t, reveal{message: failed, active: true}, v.reveal)
	assert.Equal(t, []int{failed}, v.active.markers, "the frame has one reveal")
	assert.Len(t, v.active.rows, len(hidden)+1)
	assert.True(t, strings.HasPrefix(viewRows(v)[1], "▶ Patch failed"), "%q", viewRows(v)[1])
	assert.True(t, strings.HasPrefix(position(v), "Turn 1/2 · "), "%q", position(v))

	// And back to the fallback diff, in both directions around the ends.
	onTarget(t, findKey(t, v, "("), jumpEdit, eventless)
	onTarget(t, findKey(t, v, ")"), jumpEdit, eventless)

	// The reader's own scroll retires the reveal once it is off screen.
	gone := findKey(t, v, "g")
	assert.Equal(t, reveal{}, gone.reveal)
	assert.Equal(t, jumpTarget{}, gone.goal)
	assert.Equal(t, hidden, gone.active.rows)
	assert.Empty(t, gone.active.markers)

	// Showing edits retires it too. The target and its focus stand.
	shown := reflowed(t, v.setPrefs(readerPrefs{}))
	assert.Equal(t, reveal{}, shown.reveal)
	assert.Len(t, shown.active.markers, 2)
	onTarget(t, shown, jumpEdit, failed)

	// A prompt jump leaves the reveal behind.
	asked := findKey(t, v, "}")
	onTarget(t, asked, jumpPrompt, v.targets.prompts[1])
	assert.Equal(t, reveal{}, asked.reveal, "a reveal the jump left is retired")
	assert.Empty(t, asked.active.markers)
}

// Every recorded outcome is an edit target, in each tool mode, also where the
// reader hid the edits.
func TestViewerEditJumpReachesHiddenOutcomes(t *testing.T) {
	for _, tc := range editCases(t) {
		for _, mode := range []toolMode{toolsHidden, toolsGrouped, toolsFull} {
			t.Run(tc.name+"/tools "+mode.label(), func(t *testing.T) {
				hiding := readerPrefs{tools: mode, hideEdits: true}
				v := newViewerModel(DefaultStyles(), 100, 12)
				v.prefs = hiding
				v = v.loadSession(tc.sess, nil)
				v.find.ctx = t.Context()
				v = reflowed(t, v)
				edit := slices.IndexFunc(v.active.messages, func(m vault.TranscriptMessage) bool { return m.Edit })
				require.Equal(t, []int{edit}, v.targets.edits)
				require.NotContains(t, v.active.markers, edit)
				groups := groupHeaders(v.active)

				for _, key := range []string{")", "("} {
					jumped := findKey(t, v, key)
					onTarget(t, jumped, jumpEdit, edit)
					assert.Equal(t, reveal{message: edit, active: true}, jumped.reveal)
					assert.Len(t, jumped.active.rows, len(v.active.rows)+1)
					assert.Contains(t, ansi.Strip(jumped.View()), "▶ "+tc.marker)
					assert.Equal(t, groups, groupHeaders(jumped.active), "a jump changes no group")
					assert.Equal(t, hiding, jumped.prefs)
					detail := findKey(t, jumped, "enter")
					require.Equal(t, viewerTargetTool, detail.target.kind)
					assert.Equal(t, tc.marker, detail.target.label)
					assert.Contains(t, ansi.Strip(detail.active.content()), tc.body)
				}
			})
		}
	}
}

// A prompt or edit jump from a committed search clears it and lands on the
// target, whose reveal the normal rows are prepared with.
func TestViewerJumpClearsCommittedFind(t *testing.T) {
	v := searchViewer(t, findTestViewer(t, turnMessages(), 80, 10), "beta 3")
	require.True(t, v.find.view.plain)
	require.Equal(t, 5, selectedFindPosition(t, v).message)

	for key, message := range map[string]int{"}": 6, "{": 4} {
		cleared := findKey(t, v, key)
		assert.False(t, cleared.find.view.plain, key)
		assert.False(t, cleared.findShown(), key)
		assert.Empty(t, cleared.find.view.query, key)
		assert.Empty(t, cleared.find.view.hits, key)
		onTarget(t, cleared, jumpPrompt, message)
		assert.Equal(t, cleared.find.id(), cleared.find.applied, "the frame on screen is the one the controller holds: %s", key)
		assert.Contains(t, firstLine(ansi.Strip(cleared.View())), "Turn ", "the normal view is back: %s", key)
		_, _, action := cleared.Update(keyMsg("esc"))
		assert.Equal(t, viewerBack, action, "no search is left to clear")
	}

	// A search takes the reader to its occurrences and the target of an
	// earlier jump is given up: clearing the search returns to what it had
	// selected. A draft that is cancelled restores the target with the rest.
	jumped := findKey(t, findTestViewer(t, turnMessages(), 80, 10), "}")
	onTarget(t, jumped, jumpPrompt, 1)
	searched := searchViewer(t, jumped, "beta 3")
	assert.Equal(t, jumpTarget{}, searched.goal)
	left := findKey(t, searched, "esc")
	require.False(t, left.find.view.plain)
	assert.Equal(t, jumpTarget{}, left.goal)
	assert.Equal(t, 5, left.active.placeAt(left.vp.YOffset).pos.message)
	draft := findKey(t, findKey(t, jumped, "/"), "beta 3")
	require.Equal(t, jumpTarget{}, draft.goal)
	onTarget(t, findKey(t, draft, "esc"), jumpPrompt, 1)

	// A search that failed owns the screen with its error. A jump ends it.
	failed := left
	failed.find.err = "find error: the worker failed"
	require.True(t, failed.findShown())
	ended := findKey(t, failed, "}")
	assert.False(t, ended.findShown())
	assert.Empty(t, ended.find.err)
	onTarget(t, ended, jumpPrompt, 6)

	// A hidden edit: the normal rows are back with its reveal and its focus.
	edits := prefsFindViewer(t, hiddenEdits, editMessages(), 80, 10)
	found := searchViewer(t, edits, "gamma 3")
	require.True(t, found.find.view.plain)
	for key, message := range map[string]int{")": 6, "(": 4} {
		cleared := findKey(t, found, key)
		assert.False(t, cleared.find.view.plain, key)
		onTarget(t, cleared, jumpEdit, message)
		assert.Equal(t, reveal{message: message, active: true}, cleared.reveal, key)
		assert.Len(t, cleared.active.rows, len(edits.active.rows)+1, key)
	}
}

// A clear that waits for its normal rows lands on the occurrence it cleared.
// A jump made meanwhile does not wait with it: the normal rows are back on
// the key, as they are, with the window on the jump's target. The clear's
// result is stale when it arrives, and the reflow that follows lands on the
// target, or where the reader has gone since.
func TestViewerJumpOverridesPendingClear(t *testing.T) {
	v := searchViewer(t, findTestViewer(t, turnMessages(), 80, 10), "alpha 3")
	require.Equal(t, 2, selectedFindPosition(t, v).message)
	// The normal rows are of another width, so the clear must wait for them.
	v = settleViewerFind(t, v.setSize(60, 10), nil)
	v = reflowed(t, v)
	require.True(t, v.find.view.plain)
	v, clear, _ := v.Update(keyMsg("esc"))
	require.NotNil(t, clear)
	require.True(t, v.find.view.plain, "the plain rows stay until the normal ones arrive")
	require.True(t, v.find.latest.normal)
	require.Equal(t, 2, v.find.latest.anchor.message)

	v, cmd, _ := v.Update(keyMsg("}"))
	assert.Nil(t, cmd, "the worker is busy with the clear")
	require.False(t, v.find.view.plain, "the normal rows are back on the key")
	require.False(t, v.findShown())
	require.Equal(t, 79, v.wrapWidth, "as they are: the reflow has not run")
	onTarget(t, v, jumpPrompt, 3)
	assert.Contains(t, ansi.Strip(v.header()), "laying out…")
	assert.True(t, strings.HasPrefix(viewRows(v)[1], "╭─ You"), "%q", viewRows(v)[1])
	assert.LessOrEqual(t, displayWidth(v.View()), 60)
	stale := findResult(t, clear)

	// The clear's own result is stale. It retires the worker, and the reflow
	// to the window's width starts and lands on the target.
	landed, cmd, _ := v.Update(stale)
	require.NotNil(t, cmd)
	require.Equal(t, 79, landed.wrapWidth)
	landed = settleViewerFind(t, landed, cmd)
	assert.False(t, landed.find.view.plain)
	assert.Equal(t, 59, landed.wrapWidth)
	onTarget(t, landed, jumpPrompt, 3)
	assert.Equal(t, landed.active.msgRowStart[3], landed.vp.YOffset, "not the row of the occurrence the search had selected")

	// A reader who scrolls after the jump is where they scrolled to when the
	// rows arrive: neither on the target nor on the old occurrence.
	moved, _, _ := v.Update(keyMsg("g"))
	require.Equal(t, jumpTarget{}, moved.goal)
	moved, cmd, _ = moved.Update(stale)
	moved = settleViewerFind(t, moved, cmd)
	require.Equal(t, 59, moved.wrapWidth)
	assert.Equal(t, 0, moved.vp.YOffset)
	assert.Equal(t, jumpTarget{}, moved.goal)

	// No search is left for esc to clear, and the target stands.
	_, _, action := v.Update(keyMsg("esc"))
	assert.Equal(t, viewerBack, action)
}

// An edit jump from a search focuses its target on the key, also where the
// normal rows it returns to are still of another width: enter opens the edit
// the jump reached, not the one that had the focus before the search.
func TestViewerEditJumpFromFindFocusesAtOnce(t *testing.T) {
	for name, prefs := range map[string]readerPrefs{"edits shown": {}, "edits hidden": hiddenEdits} {
		t.Run(name, func(t *testing.T) {
			v := prefsFindViewer(t, readerPrefs{}, editMessages(), 80, 10)
			v = findKey(t, v, ")")
			onTarget(t, v, jumpEdit, 2)
			v = reflowed(t, v.setPrefs(prefs))
			v = searchViewer(t, v, "gamma 3")
			require.True(t, v.find.view.plain)
			v = reflowed(t, settleViewerFind(t, v.setSize(60, 10), nil))
			require.True(t, v.find.view.plain)
			require.Equal(t, 79, v.find.view.normalWidth, "the normal rows are of the earlier width")

			v, cmd, _ := v.Update(keyMsg(")"))
			require.NotNil(t, cmd, "a reflow follows")
			require.False(t, v.find.view.plain)
			onTarget(t, v, jumpEdit, 6)
			assert.Equal(t, prefs.hideEdits, v.reveal.active)
			detail, _, _ := v.Update(keyMsg("enter"))
			require.Equal(t, viewerTargetTool, detail.target.kind)
			assert.Equal(t, "Patch failed", detail.target.label)
		})
	}
}

// A marker the reader focused during a search keeps the focus through a
// prompt jump, also where the normal rows the search kept were laid out
// before the reader showed that marker.
func TestViewerJumpFromFindKeepsTheFocus(t *testing.T) {
	v := searchViewer(t, prefsFindViewer(t, hiddenEdits, editMessages(), 80, 10), "alpha 3")
	require.True(t, v.find.view.plain)
	require.Empty(t, v.find.view.normal.markers, "the normal rows the search keeps have no edit")
	v = reflowed(t, v.setPrefs(readerPrefs{}))
	require.True(t, v.find.view.plain)
	v = findKey(t, v, "]")
	require.GreaterOrEqual(t, v.focusedMarker, 0)
	require.Equal(t, 2, v.active.markers[v.focusedMarker], "the first edit has the focus in the search view")

	asked := findKey(t, v, "}")
	require.False(t, asked.find.view.plain)
	onTarget(t, asked, jumpPrompt, 0)
	require.GreaterOrEqual(t, asked.focusedMarker, 0, "the focus is not lost on the way")
	assert.Equal(t, 2, asked.active.markers[asked.focusedMarker])
	opened := findKey(t, asked, "enter")
	require.Equal(t, viewerTargetTool, opened.target.kind)
	assert.Equal(t, "Edit /p/a.go (+1 −1)", opened.target.label)

	// A member the reader opened and focused inside a group keeps it too.
	messages := []vault.TranscriptMessage{
		prompt("one"), answer("alpha", 12), // 0 1
		entry("Looking.", "→ Bash ls"), // 2
		{Role: vault.RoleTool, Collapsed: true, ToolSummary: "Bash ls", Body: paragraphs("row", 30)}, // 3
		prompt("two"), answer("beta", 12), // 4 5
	}
	grouped := searchViewer(t, prefsFindViewer(t, groupedTools, messages, 80, 12), "beta 3")
	require.True(t, grouped.find.view.plain)
	grouped = findKey(t, findKey(t, grouped, "["), "enter")
	require.NotNil(t, grouped.opened, "the group is open in the search view")
	grouped = findKey(t, grouped, "]")
	require.Equal(t, 3, grouped.active.markers[grouped.focusedMarker], "its collapsed result has the focus")
	left := findKey(t, grouped, "{")
	require.False(t, left.find.view.plain)
	onTarget(t, left, jumpPrompt, 0)
	require.GreaterOrEqual(t, left.focusedMarker, 0)
	assert.Equal(t, 3, left.active.markers[left.focusedMarker], "not the header of its group")
}

// A jump supersedes the reveal a search gave its selected occurrence, also
// where that text is still in the window: what the reader hid is hidden again
// in the normal rows, whether the worker had delivered the search's rows with
// the reveal or not.
func TestViewerJumpRetiresTheSearchReveal(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("one"),                  // 0
		entry("Looking.", "→ Bash ls"), // 1
		{Role: vault.RoleTool, ToolSummary: "Bash ls", Body: "uniqueterm listing"}, // 2
		answer("alpha", 12), // 3
	}
	found := searchViewer(t, prefsFindViewer(t, fullTools, messages, 80, 16), "uniqueterm")
	require.Equal(t, 2, selectedFindPosition(t, found).message)
	hiding := found.setPrefs(readerPrefs{})
	delivered := reflowed(t, hiding)
	require.True(t, delivered.find.view.plain)
	require.Equal(t, reveal{message: 2, active: true}, delivered.reveal, "the search keeps its occurrence readable")
	want := renderTranscript(vault.PlatformClaudeCode, messages, delivered.styles, delivered.contentWidth(), visibility{}).rows

	for name, v := range map[string]viewerModel{"rows delivered": delivered, "rows pending": hiding} {
		t.Run(name, func(t *testing.T) {
			jumped, _, _ := v.Update(keyMsg("{"))
			require.False(t, jumped.find.view.plain)
			onTarget(t, jumped, jumpPrompt, 0)
			assert.Equal(t, reveal{}, jumped.reveal)
			assert.Equal(t, want, jumped.active.rows)
			assert.NotContains(t, ansi.Strip(jumped.View()), "uniqueterm")
			settled := reflowed(t, jumped)
			assert.Equal(t, reveal{}, settled.reveal)
			assert.NotContains(t, ansi.Strip(settled.View()), "uniqueterm")
		})
	}

	// The target of an earlier jump gives its reveal up the same way, while
	// it is still in the window.
	edits := []vault.TranscriptMessage{prompt("ask"), answer("alpha", 1), editMarker("Edit /p/a.go (+1 −1)"), answer("tail", 12)}
	revealed := findKey(t, prefsFindViewer(t, hiddenEdits, edits, 80, 16), ")")
	onTarget(t, revealed, jumpEdit, 2)
	require.True(t, revealed.reveal.active)
	asked := findKey(t, revealed, "{")
	onTarget(t, asked, jumpPrompt, 0)
	assert.Equal(t, reveal{}, asked.reveal)
	assert.Empty(t, asked.active.markers)
}

// A jump starts from the first row the window paints. Rows that await the
// reader are painted without what they have just hidden, so that is not
// always the row at the window's offset.
func TestViewerJumpStartsFromThePaintedRow(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("one"), answer("needle", 12), // 0 1
		editMarker("Edit /p/a.go (+1 −1)"), // 2
		prompt("two"), answer("beta", 12),  // 3 4
		prompt("three"), answer("gamma", 12), // 5 6
	}
	v := searchViewer(t, findTestViewer(t, messages, 80, 10), "needle 3")
	require.True(t, v.find.view.plain)
	v.vp.SetYOffset(v.active.msgRowStart[2])
	require.Equal(t, 2, v.active.anchorAt(v.vp.YOffset).message, "the edit's marker is the top row")

	// The reader hides the edits. Until the worker delivers, the rows are
	// painted without the marker, and the prompt below it is the top row.
	hidden := v.setPrefs(hiddenEdits)
	require.True(t, hidden.rowsAwaitReader())
	require.Equal(t, hidden.active.msgRowStart[3], hidden.windowRows()[0])
	next, _, _ := hidden.Update(keyMsg("}"))
	onTarget(t, next, jumpPrompt, 5)
	back, _, _ := hidden.Update(keyMsg("{"))
	onTarget(t, back, jumpPrompt, 0)

	assert.Equal(t, 1, findKeyHeld(t, hidden, "o").outline.cursor, "the outline opens on the prompt the reader sees")
	onTarget(t, findKeyHeld(t, findKeyHeld(t, hidden, "o"), "enter"), jumpPrompt, 3)

	// With the marker painted it is the top row, and the prompt below it is next.
	shown, _, _ := v.Update(keyMsg("}"))
	onTarget(t, shown, jumpPrompt, 3)
	assert.Equal(t, 0, findKeyHeld(t, v, "o").outline.cursor)
}

// Search work that is still being prepared over the normal rows ends with a
// jump too: an accepted fuzzy row cannot arrive afterwards and take the frame.
func TestViewerJumpCancelsPendingSearch(t *testing.T) {
	v := findTestViewer(t, turnMessages(), 80, 10)
	v = findKey(t, findKey(t, v, "ctrl+f"), "beta 3")
	require.NotEmpty(t, v.find.picker.results.hits)
	v, accept, _ := v.Update(keyMsg("enter"))
	require.NotNil(t, accept)
	require.False(t, v.find.view.plain, "the normal rows are on screen")
	require.True(t, v.pendingFuzzySelection())

	v, cmd, _ := v.Update(keyMsg("}"))
	assert.Nil(t, cmd, "the worker is busy with the accepted row")
	onTarget(t, v, jumpPrompt, 1)
	assert.Nil(t, v.find.latest, "no search work is wanted any longer")

	v, cmd, _ = v.Update(findResult(t, accept))
	v = settleViewerFind(t, v, cmd)
	assert.False(t, v.find.view.plain)
	assert.False(t, v.find.view.fuzzy)
	onTarget(t, v, jumpPrompt, 1)

	// A fuzzy selection that is on screen ends the same way.
	chosen := findKey(t, findKey(t, findKey(t, findTestViewer(t, turnMessages(), 80, 10), "ctrl+f"), "beta 3"), "enter")
	require.True(t, chosen.find.view.plain)
	require.True(t, chosen.find.view.fuzzy)
	left := findKey(t, chosen, "}")
	assert.False(t, left.findShown())
	assert.False(t, left.find.view.fuzzy)
	onTarget(t, left, jumpPrompt, 6)
}

// A detail that a search opened is a tool detail like any other: it counts no
// turn and no jump acts in it, while the search stands and once it is cleared.
func TestViewerSearchOpenedDetailHasNoTurns(t *testing.T) {
	found := searchViewer(t, prefsFindViewer(t, hiddenEdits, editMessages(), 80, 10), "Edit /p/b.go")
	require.True(t, found.target.searchSelected)
	require.Equal(t, 4, found.target.origin.message)
	cleared := findKey(t, found, "esc")
	require.False(t, cleared.find.view.plain)
	require.False(t, cleared.target.searchSelected)
	for name, detail := range map[string]viewerModel{"search standing": found, "search cleared": cleared} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, viewerTargetTool, detail.target.kind)
			header := strings.TrimRight(ansi.Strip(detail.header()), " ")
			assert.NotContains(t, header, "Turn")
			assert.Regexp(t, `  \d+%$`, header)
			for _, key := range []string{"{", "}", "(", ")"} {
				same := findKey(t, detail, key)
				assert.Equal(t, viewerTargetTool, same.target.kind, key)
				assert.Equal(t, detail.find.view.plain, same.find.view.plain, key)
				assert.Equal(t, detail.vp, same.vp, key)
				assert.Equal(t, jumpTarget{}, same.goal, key)
				assert.Len(t, same.parents, 1, key)
			}
		})
	}
}

// A reflow lands where the reader is when it applies. A target the last page
// clamps is not where the window is: the rows of the new width land on the
// target itself.
func TestViewerJumpHeldThroughReflow(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("one"),
		{Role: vault.RoleAssistant, Body: strings.Repeat("alpha beta gamma delta ", 60)},
		prompt("two"),
		{Role: vault.RoleAssistant, Body: strings.Repeat("omega ", 300)},
	}
	v := findKey(t, findTestViewer(t, messages, 80, 40), "}")
	onTarget(t, v, jumpPrompt, 2)
	require.Greater(t, v.active.msgRowStart[2], v.vp.maxOffset(), "the last page clamps the target")
	require.Equal(t, "Turn 2/2 · 100%", position(v))

	v = v.setSize(40, 40)
	v, reflow := held(t, v)
	require.Equal(t, 79, v.wrapWidth)
	onTarget(t, v, jumpPrompt, 2)
	assert.Contains(t, ansi.Strip(v.header()), "laying out…")
	result := findResult(t, reflow)

	narrow, cmd, _ := v.Update(result)
	narrow = settleViewerFind(t, narrow, cmd)
	require.Equal(t, 39, narrow.wrapWidth)
	require.LessOrEqual(t, narrow.active.msgRowStart[2], narrow.vp.maxOffset(), "the answer below the target has more rows now")
	onTarget(t, narrow, jumpPrompt, 2)
	assert.Equal(t, narrow.active.msgRowStart[2], narrow.vp.YOffset, "the window starts on the target, not on the last page")
	assert.True(t, strings.HasPrefix(viewRows(narrow)[1], "╭─ You"), "%q", viewRows(narrow)[1])

	// A jump made while the worker runs wins.
	moved, cmd, _ := v.Update(keyMsg("{"))
	assert.Nil(t, cmd)
	onTarget(t, moved, jumpPrompt, 0)
	moved, cmd, _ = moved.Update(result)
	moved = settleViewerFind(t, moved, cmd)
	require.Equal(t, 39, moved.wrapWidth)
	onTarget(t, moved, jumpPrompt, 0)
	assert.Equal(t, 0, moved.vp.YOffset)

	// G pressed while the worker runs names the end, which the window is
	// already at: the rows that arrive land on their last page, not on the
	// target.
	ended, _, _ := v.Update(keyMsg("G"))
	require.Equal(t, jumpTarget{}, ended.goal)
	ended, cmd, _ = ended.Update(result)
	ended = settleViewerFind(t, ended, cmd)
	require.Equal(t, 39, ended.wrapWidth)
	assert.Equal(t, ended.vp.maxOffset(), ended.vp.YOffset)
	assert.Greater(t, ended.vp.YOffset, ended.active.msgRowStart[2])

	// A reader who scrolled instead keeps their own place, as before.
	scrolled, _, _ := v.Update(keyMsg("k"))
	require.Equal(t, jumpTarget{}, scrolled.goal)
	place := scrolled.active.placeAt(scrolled.vp.YOffset)
	scrolled, cmd, _ = scrolled.Update(result)
	scrolled = settleViewerFind(t, scrolled, cmd)
	assert.Equal(t, place.pos, scrolled.active.placeAt(scrolled.vp.YOffset).pos)

	// A window that shrinks can start on the target, and does: on the resize
	// itself, and where a draft that was cancelled or a frame the reader
	// returned to finds another height.
	wide := findKey(t, findTestViewer(t, messages, 80, 40), "}")
	row := wide.active.msgRowStart[2]
	require.Less(t, wide.vp.YOffset, row)
	short := wide.setSize(80, 12)
	onTarget(t, short, jumpPrompt, 2)
	assert.Equal(t, row, short.vp.YOffset)
	assert.Equal(t, wide.vp.YOffset, short.setSize(80, 40).vp.YOffset, "and a taller one ends on the last page again")

	draft := findKey(t, wide, "/")
	require.True(t, draft.find.editing)
	cancelled := findKey(t, draft.setSize(80, 12), "esc")
	require.False(t, cancelled.findShown())
	onTarget(t, cancelled, jumpPrompt, 2)
	assert.Equal(t, row, cancelled.vp.YOffset)

	detail := wide.pushTarget(toolViewerTarget(wide.target, wide.active.messages[1], findPosition{message: 1}), wide.active.messages[1:2], 0, reveal{})
	require.Equal(t, viewerTargetTool, detail.target.kind)
	returned := detail.setSize(80, 12).returnToParent()
	onTarget(t, returned, jumpPrompt, 2)
	assert.Equal(t, row, returned.vp.YOffset)
}

// The jump keys are text wherever the reader types.
func TestAppJumpKeysAreTextInEditors(t *testing.T) {
	sess, files := toolsSession(t)
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{sess.UUID: files}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	m = appFindResize(t, m, 100, 12)
	for _, key := range []string{"{", "}", "(", ")"} {
		listed := appFindKey(t, m, key)
		assert.Equal(t, modeList, listed.mode, "the list binds none of them")
	}
	m = appFindKey(t, m, "enter")
	require.Equal(t, modeView, m.mode)
	require.Len(t, m.viewer.targets.edits, 1)
	for _, key := range []string{"{", "}", "(", ")"} {
		typed := appFindKey(t, appFindKey(t, m, "/"), key)
		assert.Equal(t, key, typed.viewer.find.input.Value())
		assert.Equal(t, jumpTarget{}, typed.viewer.goal)
		picked := appFindKey(t, appFindKey(t, m, "ctrl+f"), key)
		assert.Equal(t, key, picked.viewer.find.input.Value(), "the fuzzy picker takes it as well")
		assert.Equal(t, jumpTarget{}, picked.viewer.goal)
		renamed := appFindKey(t, appFindKey(t, m, "e"), key)
		assert.True(t, strings.HasSuffix(renamed.renameInput.Value(), key))
		assert.Equal(t, jumpTarget{}, renamed.viewer.goal)
		assert.Equal(t, m.viewer.vp.YOffset, renamed.viewer.vp.YOffset)
	}
	// Outside an editor the root passes them to the reader.
	onTarget(t, appFindKey(t, m, ")").viewer, jumpEdit, m.viewer.targets.edits[0])
	onTarget(t, appFindKey(t, m, "}").viewer, jumpPrompt, m.viewer.targets.prompts[0])
}

// Turns belong to the transcript on screen. A child session and a sidecar
// have their own, and the frame the reader returns to has kept its target.
func TestAppJumpSurvivesChildReturn(t *testing.T) {
	lines := []map[string]any{codexHumanLine("please review the latest commit"), codexAssistantLine("spawning a reviewer")}
	lines = append(lines, codexSpawnLines("call_child", codexChildID)...)
	lines = append(lines,
		codexAssistantLine(paragraphs("waiting", 12)),
		codexHumanLine("and the second thing"),
		codexAssistantLine(paragraphs("second", 2)),
		codexHumanLine("and the third"),
		codexAssistantLine("third done"))
	parent := codexSession(t, codexParentID, "", "Parent review", lines...)
	m, _ := codexFamilyApp(t, parent, codexChildSession(t, codexChildID, codexParentID))
	m = appFindResize(t, m, 100, 18)
	m = press(t, m, "enter", "]")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	require.GreaterOrEqual(t, m.viewer.focusedMarker, 0, "the launch marker has the focus")
	prompts := m.viewer.targets.prompts
	require.Len(t, prompts, 3)

	// To the last prompt, which the last page holds below its first row.
	m = press(t, m, "{")
	onTarget(t, m.viewer, jumpPrompt, prompts[2])
	require.Greater(t, m.viewer.active.msgRowStart[prompts[2]], m.viewer.vp.YOffset)
	require.Contains(t, ansi.Strip(m.View()), "Turn 3/3")
	require.Contains(t, ansi.Strip(m.View()), "╭▶ You")
	before := m.viewer

	// Enter opens the focused launch, which the window no longer shows.
	m = press(t, m, "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	assert.NotContains(t, firstLine(ansi.Strip(m.View())), "Turn", "a child without a prompt has no turn")
	assert.Equal(t, &navIndex{}, m.viewer.targets)
	child := press(t, m, "}", "{", ")", "(")
	assert.Equal(t, jumpTarget{}, child.viewer.goal)
	assert.Equal(t, m.viewer.vp, child.viewer.vp)

	back := press(t, child, "esc")
	require.Equal(t, codexParentID, back.viewer.sess.UUID)
	onTarget(t, back.viewer, jumpPrompt, prompts[2])
	assert.Equal(t, before.vp, back.viewer.vp)
	assert.Contains(t, ansi.Strip(back.View()), "Turn 3/3")
	assert.Contains(t, ansi.Strip(back.View()), "╭▶ You")
	onTarget(t, press(t, back, "}").viewer, jumpPrompt, prompts[0])
	onTarget(t, press(t, back, "{").viewer, jumpPrompt, prompts[1])

	// At another width the parent is laid out again and lands on its target.
	resized := appFindResize(t, child, 60, 18)
	resized = settleAppFind(t, press(t, resized, "esc"), nil)
	resized.viewer = reflowed(t, resized.viewer)
	require.Equal(t, 59, resized.viewer.wrapWidth)
	onTarget(t, resized.viewer, jumpPrompt, prompts[2])

	// A Claude sidecar counts its own prompt.
	sess, files := sampleSession(t)
	v := reflowed(t, newViewerModel(DefaultStyles(), 100, 12).loadSession(sess, files))
	v.find.ctx = t.Context()
	require.Len(t, v.targets.prompts, 2)
	v = findKey(t, v, "}")
	onTarget(t, v, jumpPrompt, v.targets.prompts[1])
	sidecar := findKey(t, findKey(t, v, "]"), "enter")
	require.Equal(t, viewerTargetSidecar, sidecar.target.kind)
	assert.Equal(t, &navIndex{prompts: []int{0}}, sidecar.targets)
	assert.True(t, strings.HasPrefix(position(sidecar), "Turn 1/1 · "), "a sidecar opens on its own first prompt: %q", position(sidecar))
	assert.Equal(t, jumpTarget{}, sidecar.goal, "a frame starts without a target")
	sidecar = findKey(t, sidecar, "}")
	onTarget(t, sidecar, jumpPrompt, 0)
	assert.True(t, strings.HasPrefix(position(sidecar), "Turn 1/1 · "), "%q", position(sidecar))
}

// The header keeps the reader's place at its right edge and gives up optional
// metadata before the title: the project first, then the session ID.
func TestViewerHeaderPosition(t *testing.T) {
	sess := codexSession(t, codexParentID, "", "Authentication middleware",
		codexHumanLine("first"), codexAssistantLine(paragraphs("alpha", 60)),
		codexHumanLine("second"), codexAssistantLine(paragraphs("beta", 60)))
	// The widths below are those of this path as it is written.
	t.Setenv("HOME", t.TempDir())
	project := displayPath("/home/u/codexproj")
	require.Equal(t, "/home/u/codexproj", project)
	at := func(width int) viewerModel {
		v := newViewerModel(terminalStyles(t, false), width, 12).loadSession(sess, nil)
		v.find.ctx = t.Context()
		return reflowed(t, v)
	}
	header := func(v viewerModel) string { return strings.TrimRight(v.header(), " ") }
	right := headerRow

	wide := at(100)
	assert.Equal(t, right("Authentication middleware  019dc606-f55 · Codex · "+project, "Turn 1/2 · 0%", 100), header(wide))
	end := findKey(t, wide, "G")
	assert.Equal(t, right("Authentication middleware  019dc606-f55 · Codex · "+project, "Turn 2/2 · 100%", 100), header(end))
	require.Greater(t, end.vp.maxOffset(), 200)
	assert.True(t, strings.HasSuffix(header(findKey(t, end, "k")), "Turn 2/2 · 99%"), "only the last page is the end")
	assert.True(t, strings.HasSuffix(header(findKey(t, wide, "j")), "Turn 1/2 · 0%"), "progress is whole percent passed")
	assert.Equal(t, right("Authentication middleware  Codex · "+project, "Turn 1/2 · 0%", 70), header(at(70)), "the session ID goes first")
	assert.Equal(t, right("Authentication middleware  Codex", "Turn 1/2 · 0%", 52), header(at(52)), "then the project")
	assert.Equal(t, right("Authentication m…  Codex", "Turn 1/2 · 0%", 40), header(at(40)), "and only then is the title cut")
	assert.Equal(t, right("Authenti…  Codex", "Turn 1/2 · 0%", 32), header(at(32)), "down to its floor beside the platform")
	assert.Equal(t, right("Authentic…", "Turn 1/2 · 0%", 26), header(at(26)), "the platform goes before the reader's place")
	assert.Equal(t, "Authentication middl…", header(at(22)), "a window this narrow keeps the title")

	// A long title is cut to its room before anything else goes.
	long := at(100)
	long.sess.Title = strings.Repeat("A long title of a session ", 4)
	assert.Equal(t, right(strings.Repeat("A long title of a session ", 4)[:41]+"…  019dc606-f55 · Codex · "+project, "Turn 1/2 · 0%", 100), header(long))
	assert.Contains(t, header(reflowed(t, long.setSize(82, 12))), "A long title of a sessi…  019dc606-f55 · Codex · "+project, "24 cells are its room")
	assert.Contains(t, header(reflowed(t, long.setSize(81, 12))), "A long title of a session A long titl…  Codex · "+project+"  Turn", "one cell less, and the session ID goes for it")

	// The note on rows that are being laid out again stays at every width,
	// before the reader's place while the row holds both.
	for _, width := range []int{100, 70, 52, 40, 30} {
		held := at(120).setSize(width, 12)
		assert.Contains(t, header(held), "laying out…", "width %d", width)
		assert.Equal(t, width >= 40, strings.HasSuffix(header(held), "Turn 1/2 · 0%"), "width %d: %q", width, header(held))
	}
	assert.True(t, strings.HasPrefix(header(at(120).setSize(10, 12)), "…  laying"), "a title with no room is an ellipsis")
	for width := 1; width <= 130; width++ {
		v := at(130).setSize(width, 12)
		assert.LessOrEqual(t, displayWidth(v.header()), width, "width %d", width)
		assert.LessOrEqual(t, displayWidth(reflowed(t, v).header()), width, "width %d", width)
	}

	// A child session names its parent until the row cannot hold it.
	child := newViewerModel(terminalStyles(t, false), 100, 12).loadSession(codexChildSession(t, codexChildID, codexParentID), nil)
	child.find.ctx = t.Context()
	child = reflowed(t, child)
	assert.Contains(t, header(child), "019dc608-006 · Codex · child of 019dc606-f55 · "+project)
	assert.True(t, strings.HasSuffix(header(child), "  100%"), "a transcript the window holds is read to its end: %q", header(child))
	narrower := reflowed(t, child.setSize(80, 12))
	assert.Contains(t, header(narrower), "  Codex · child of 019dc606-f55 · "+project, "its own ID goes first")
	assert.NotContains(t, header(narrower), "019dc608-006")
	narrow := reflowed(t, child.setSize(60, 12))
	assert.Contains(t, header(narrow), "  Codex · "+project, "then its parent, and the project stays")
	assert.NotContains(t, header(narrow), "child of")
}

// A hostile prompt that is marked as the target paints no control sequence,
// and neither does a header that cuts a hostile title at any width.
func TestJumpMarkEscapesControlSequences(t *testing.T) {
	titled := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, []vault.TranscriptMessage{prompt("one"), answer("alpha", 20)}, 120, 12)
	titled.sess.Title = hostileText + " " + hostileText
	titled.sess.ProjectPath = "/p/" + hostileText
	for width := 1; width <= 120; width++ {
		sized := titled.setSize(width, 12)
		requireInert(t, fmt.Sprintf("the header at width %d", width), sized.header())
		assert.LessOrEqual(t, displayWidth(sized.header()), width)
	}

	messages := []vault.TranscriptMessage{prompt("one"), answer("alpha", 20), prompt(hostileText), answer("b", 1)}
	for _, styled := range []bool{false, true} {
		v := findKey(t, messagesViewer(t, terminalStyles(t, styled), readerPrefs{}, messages, 60, 20), "}")
		onTarget(t, v, jumpPrompt, 2)
		require.Contains(t, ansi.Strip(v.View()), "╭▶ You")
		if styled {
			requirePalette(t, v.View())
			continue
		}
		requireInert(t, "a marked prompt", v.View())
	}
}
