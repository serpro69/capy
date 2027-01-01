package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// outlineMessages is a transcript with a preamble and five prompts, two of
// them identical and one queued. The third holds a word far behind its start.
func outlineMessages() []vault.TranscriptMessage {
	long := "deploy the service\n\n" + strings.Repeat("with every detail there is ", 40) + "\nand mind the quokka"
	return []vault.TranscriptMessage{
		answer("preamble", 10),
		prompt("run the tests"), answer("one", 10),
		prompt("run the tests"), answer("two", 10),
		prompt(long), answer("three", 10),
		{Role: vault.RoleUser, Body: "later please", Queued: true}, answer("four", 10),
		prompt("finish"), answer("five", 2),
	}
}

// outlineMessage is the canonical message of each prompt of outlineMessages.
var outlineMessage = []int{1, 3, 5, 7, 9}

func outlineViewer(t *testing.T, width, height int) viewerModel {
	t.Helper()
	return messagesViewer(t, terminalStyles(t, false), readerPrefs{}, outlineMessages(), width, height)
}

// typeKeys presses one key for each character of a text.
func typeKeys(t *testing.T, v viewerModel, text string) viewerModel {
	t.Helper()
	for _, r := range text {
		v = findKey(t, v, string(r))
	}
	return v
}

// listed are the rows of the outline's list that hold a prompt.
func listed(v viewerModel) []string {
	var rows []string
	all := viewRows(v)
	for _, row := range all[2 : len(all)-1] {
		if row != "" {
			rows = append(rows, row)
		}
	}
	return rows
}

// An empty query lists every prompt with its turn number, in order. Identical
// prompts keep a row each and the one the reader picks is the one they reach.
func TestOutlineListsEveryPrompt(t *testing.T) {
	v := outlineViewer(t, 60, 12)
	open := findKey(t, v, "o")
	require.Equal(t, overlayOutline, open.overlay)
	rows := viewRows(open)
	require.Len(t, rows, 12)
	assert.Equal(t, "prompts · Conversation", rows[0])
	assert.True(t, strings.HasPrefix(rows[1], "prompts> "), "%q", rows[1])
	assert.True(t, strings.HasSuffix(rows[1], "  1/5"), "%q", rows[1])
	assert.Equal(t, []string{
		"> 1  run the tests",
		"  2  run the tests",
		"  3  deploy the service with every detail there is with eve…",
		"  4  later please",
		"  5  finish",
	}, listed(open), "the preamble opens on the first prompt, and the glyph marks it without color")
	assert.Equal(t, "↑/↓ select · pgup/pgdown page · enter jump · esc cancel", rows[11])

	second := findKey(t, findKey(t, open, "down"), "enter")
	assert.Equal(t, overlayNone, second.overlay)
	onTarget(t, second, jumpPrompt, outlineMessage[1])
	assert.Contains(t, position(second), "Turn 2/5")

	// The outline opens on the turn of the reader's place, and on the target
	// of their last jump where the last page holds it below the first row.
	assert.Equal(t, 1, findKey(t, second, "o").outline.cursor)
	last := findKey(t, v, "{")
	onTarget(t, last, jumpPrompt, outlineMessage[4])
	require.Greater(t, last.active.msgRowStart[outlineMessage[4]], last.vp.YOffset)
	assert.Equal(t, 4, findKey(t, last, "o").outline.cursor)
	mid := v
	mid.vp.SetYOffset(v.active.msgRowStart[outlineMessage[2]] + 3)
	assert.Equal(t, 2, findKey(t, mid, "o").outline.cursor)
}

// The highlight moves by rows and by pages, stops at the ends and stays in a
// window that shows fewer rows than there are prompts.
func TestOutlineWindowFollowsTheHighlight(t *testing.T) {
	var messages []vault.TranscriptMessage
	for i := range 40 {
		messages = append(messages, prompt(fmt.Sprintf("prompt number %d", i+1)), answer("reply", 2))
	}
	v := findKey(t, messagesViewer(t, terminalStyles(t, false), readerPrefs{}, messages, 60, 10), "o")
	visible := func(v viewerModel, turn int) {
		t.Helper()
		assert.Equal(t, turn-1, v.outline.cursor)
		assert.Contains(t, listed(v), fmt.Sprintf("> %2d  prompt number %d", turn, turn))
		assert.Len(t, listed(v), min(40, outlineRows(v.height)))
	}
	visible(v, 1)
	visible(findKey(t, v, "up"), 1)
	v = findKey(t, v, "pgdown")
	visible(v, 8)
	v = findKey(t, findKey(t, v, "ctrl+n"), "down")
	visible(v, 10)
	v = findKey(t, findKey(t, v, "ctrl+p"), "up")
	visible(v, 8)
	for range 6 {
		v = findKey(t, v, "pgdown")
	}
	visible(v, 40)
	// A resize keeps the highlight in the window and nothing beyond it blank.
	visible(v.setSize(60, 30), 40)
	visible(v.setSize(60, 5), 40)
	visible(v.setSize(60, 60), 40)
	visible(findKey(t, v.setSize(60, 30).setSize(30, 6), "pgup"), 37)
	onTarget(t, findKey(t, v, "enter"), jumpPrompt, 78)
}

// A query matches the whole prompt, also text the preview cuts off, ignores
// case and keeps the turn numbers and their order.
func TestOutlineFiltersFullPrompts(t *testing.T) {
	v := findKey(t, outlineViewer(t, 60, 12), "o")
	hit := typeKeys(t, v, "QUOKKA")
	require.Len(t, listed(hit), 1)
	assert.True(t, strings.HasPrefix(listed(hit)[0], "> 3  deploy the service"), "%q", listed(hit)[0])
	assert.NotContains(t, listed(hit)[0], "quokka")
	assert.Contains(t, viewRows(hit)[1], "1/1")
	onTarget(t, findKey(t, hit, "enter"), jumpPrompt, outlineMessage[2])

	// Identical prompts stay apart in a filtered list, in order.
	tests := typeKeys(t, v, "runtests")
	assert.Equal(t, []string{"> 1  run the tests", "  2  run the tests"}, listed(tests))
	onTarget(t, findKey(t, findKey(t, tests, "down"), "enter"), jumpPrompt, outlineMessage[1])
}

// The highlight stays on the prompt the reader chose while the query lists it,
// goes to the next one listed otherwise, and is back once the query is gone.
func TestOutlineKeepsTheChoice(t *testing.T) {
	v := findKey(t, outlineViewer(t, 60, 12), "o")
	for range 3 {
		v = findKey(t, v, "down")
	}
	highlighted := func(v viewerModel) int { return v.outline.matches[v.outline.cursor] + 1 }
	require.Equal(t, 4, highlighted(v))
	assert.Equal(t, 4, highlighted(typeKeys(t, v, "later")))
	finish := typeKeys(t, v, "finish")
	require.Equal(t, 5, highlighted(finish))
	onTarget(t, findKey(t, finish, "enter"), jumpPrompt, outlineMessage[4])
	run := typeKeys(t, v, "run")
	assert.Equal(t, 2, highlighted(run), "no later prompt matches: the last one listed")
	for range 3 {
		run = findKey(t, run, "backspace")
	}
	assert.Empty(t, run.outline.input.Value())
	assert.Equal(t, 4, highlighted(run))
}

// The query is edited as a search draft is: bounded, in the process alone and
// with its end in view where the window cannot hold it.
func TestOutlineQueryInput(t *testing.T) {
	v := findKey(t, outlineViewer(t, 40, 12), "o")
	v, cmd, _ := v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(strings.Repeat("a", 250) + "bcdefghij"), Paste: true})
	assert.Nil(t, cmd)
	assert.Equal(t, strings.Repeat("a", 250)+"bcdefg", v.outline.input.Value(), "the matcher takes 256 characters")
	row := viewRows(v)[1]
	assert.True(t, strings.HasSuffix(row, "bcdefg   no matches"), "the end of the query and the cursor stay in view: %q", row)
	_, cmd, _ = v.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	assert.Nil(t, cmd, "ctrl+v would read the clipboard with another program")
}

// A small window gives the query its room first, then the highlighted prompt:
// the reader sees what they type and what enter would accept.
func TestOutlineInASmallWindow(t *testing.T) {
	base := findKey(t, outlineViewer(t, 60, 12), "o")
	for width := 12; width <= 60; width++ {
		for height := 1; height <= 6; height++ {
			v := typeKeys(t, base.setSize(width, height), "quokkaxy")
			rows := viewRows(v)
			query := rows[0]
			if height >= 4 {
				query = rows[1]
			}
			require.Contains(t, query, "quokkaxy", "%dx%d", width, height)
			hit := typeKeys(t, base.setSize(width, height), "quokka")
			if height >= 2 {
				require.Contains(t, hit.View(), "> 3  ", "%dx%d", width, height)
			}
		}
	}
	rows := func(width, height int) []string { return viewRows(typeKeys(t, base.setSize(width, height), "run")) }
	assert.Equal(t, []string{"> run", "> 1  run th…", "↑/↓ select ·"}, rows(12, 3), "no room for the counter")
	assert.Equal(t, []string{"> run            1/2", "> 1  run the tests"}, rows(20, 2), "a short prompt beside it")
	assert.Equal(t, "prompts> run                 1/2", rows(32, 4)[1])
}

// A list without rows says why and accepts nothing.
func TestOutlineWithoutRows(t *testing.T) {
	v := findKey(t, outlineViewer(t, 60, 12), "o")
	none := typeKeys(t, v, "zzz")
	assert.Empty(t, listed(none))
	assert.Contains(t, viewRows(none)[1], "no matches")
	for _, key := range []string{"enter", "down", "pgup"} {
		pressed := findKey(t, none, key)
		assert.Equal(t, overlayOutline, pressed.overlay, key)
		assert.Equal(t, jumpTarget{}, pressed.goal, key)
	}
	assert.Equal(t, v.vp, findKey(t, none, "esc").vp)

	empty := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, []vault.TranscriptMessage{answer("alone", 20)}, 60, 12)
	assert.NotContains(t, empty.helpLine(), "o prompts")
	empty = findKey(t, empty, "o")
	assert.Contains(t, viewRows(empty)[1], "no prompts")
	assert.Equal(t, overlayOutline, findKey(t, empty, "enter").overlay)
	assert.Contains(t, viewRows(typeKeys(t, empty, "x"))[1], "no prompts")
}

// The end of the program's context lists nothing, so that no row of the
// earlier query can be accepted.
func TestOutlineFilterCancelled(t *testing.T) {
	v := findKey(t, outlineViewer(t, 60, 12), "o")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	v.find.ctx = ctx
	v, _, _ = v.Update(keyMsg("r"))
	assert.Empty(t, v.outline.matches)
	v, _, _ = v.Update(keyMsg("enter"))
	assert.Equal(t, overlayOutline, v.overlay)
}

// Esc leaves the frame as it was: the window, the focus, the target of the
// last jump and a committed search with its occurrence. Enter ends the search.
func TestOutlineOverCommittedFind(t *testing.T) {
	v := outlineViewer(t, 60, 12)
	jumped := findKey(t, findKey(t, v, "}"), "}")
	back := findKey(t, typeKeys(t, findKey(t, jumped, "o"), "fin"), "esc")
	assert.Equal(t, jumped.View(), back.View())
	assert.Equal(t, jumped.goal, back.goal)
	assert.Equal(t, jumped.vp, back.vp)

	found := findKey(t, searchViewer(t, v, "three"), "n")
	require.Equal(t, 1, found.find.view.selected)
	open := findKey(t, found, "o")
	assert.Equal(t, 2, open.outline.cursor, "the turn of the row on screen")
	back = findKey(t, findKey(t, typeKeys(t, open, "e"), "down"), "esc")
	assert.Equal(t, found.View(), back.View())
	assert.Equal(t, selectedFindPosition(t, found), selectedFindPosition(t, back))
	stepped := findKey(t, back, "n")
	assert.Equal(t, 2, stepped.find.view.selected, "the search goes on")

	accepted := findKey(t, typeKeys(t, open, "finish"), "enter")
	assert.False(t, accepted.findShown())
	assert.Empty(t, accepted.find.view.query)
	onTarget(t, accepted, jumpPrompt, outlineMessage[4])
}

// A search step taken just before the outline opens delivers behind it. Where
// it opens a tool detail there, the accepted prompt is in the transcript the
// detail belongs to.
func TestOutlineOverPendingSearchStep(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("first"), {Role: vault.RoleAssistant, Body: "a needle here"},
		editMarker("Edit /p/a.go (+1 −1)"),
		prompt("second"), answer("tail", 20),
	}
	messages[2].Body = "@@ -1 +1 @@\n-old\n+needle"
	v := searchViewer(t, messagesViewer(t, terminalStyles(t, false), readerPrefs{}, messages, 60, 12), "needle")
	require.Equal(t, viewerTargetMain, v.target.kind)
	v, cmd, _ := v.Update(keyMsg("n"))
	require.NotNil(t, cmd)
	v, _, _ = v.Update(keyMsg("o"))
	require.Equal(t, overlayOutline, v.overlay)
	v = settleViewerFind(t, v, cmd)
	require.True(t, v.target.searchSelected, "the step opened the edit's detail behind the outline")
	require.Equal(t, overlayOutline, v.overlay)
	assert.Equal(t, []string{"> 1  first", "  2  second"}, listed(v), "the outline keeps its transcript")
	assert.Equal(t, "prompts · Conversation", viewRows(v)[0], "and its title")

	detail := findKey(t, v, "esc")
	assert.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Equal(t, overlayNone, findKey(t, detail, "o").overlay, "a detail has no outline")

	accepted := findKey(t, findKey(t, v, "down"), "enter")
	assert.Equal(t, viewerTargetMain, accepted.target.kind)
	assert.Empty(t, accepted.parents)
	assert.False(t, accepted.findShown())
	onTarget(t, accepted, jumpPrompt, 3)
}

// The frame behind an open outline is laid out for the new width meanwhile,
// and the accepted prompt is reached on its rows.
func TestOutlineResize(t *testing.T) {
	// A command runs once: the copies of a model share its cancellation.
	held := func() (viewerModel, tea.Cmd) {
		v := findKey(t, outlineViewer(t, 100, 12), "o")
		v = findKey(t, findKey(t, v, "down"), "down")
		v, cmd := v.setSize(50, 9).nextFindCommand()
		require.NotNil(t, cmd)
		return v, cmd
	}
	v, cmd := held()
	accepted, _, _ := v.Update(keyMsg("enter"))
	assert.Equal(t, jumpTarget{kind: jumpPrompt, message: outlineMessage[2]}, accepted.goal)
	accepted = settleViewerFind(t, accepted, cmd)
	require.Equal(t, 49, accepted.wrapWidth)
	onTarget(t, accepted, jumpPrompt, outlineMessage[2])
	v, cmd = held()
	settled := settleViewerFind(t, v, cmd)
	assert.Equal(t, 2, settled.outline.cursor)
	assert.Equal(t, 49, settled.wrapWidth)
}

// Every size gets a frame of that size. The query has priority in a window of
// one row.
func TestOutlineFitsEveryWindow(t *testing.T) {
	for _, styled := range []bool{false, true} {
		base := messagesViewer(t, terminalStyles(t, styled), readerPrefs{}, append(outlineMessages(), prompt("界界界 "+hostileText)), 60, 12)
		base.sess.Title = hostileText
		for width := 1; width <= 80; width += 3 {
			for _, height := range []int{1, 2, 3, 4, 7, 20} {
				v := typeKeys(t, findKey(t, base.setSize(width, height), "o"), "e")
				screen := v.View()
				rows := strings.Split(screen, "\n")
				require.Len(t, rows, height, "%dx%d", width, height)
				for _, row := range rows {
					require.LessOrEqual(t, displayWidth(row), width, "%dx%d: %q", width, height, row)
				}
				if styled {
					requirePalette(t, screen)
				}
			}
		}
		if !styled {
			v := findKey(t, base.setSize(200, 12), "o")
			list := strings.Join(strings.Split(v.View(), "\n")[2:], "\n")
			requireInert(t, "the outline's rows", list)
			assert.Contains(t, list, `\x1b`, "the sequence stays readable")
			requireInert(t, "the outline's header", firstLine(v.View()))
		}
	}
}

// A preview is the start of a prompt on one line, whatever the prompt's size.
func TestPromptPreview(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		width      int
		want       string
	}{
		{"short", "fix it", 20, "fix it"},
		{"line breaks", "\n\n  fix\n\tit  \r\n now", 20, "fix it now"},
		{"cut", "fix the thing", 8, "fix the…"},
		{"wide cells", "界界界界", 5, "界界…"},
		{"no room", "fix", 0, ""},
		{"blank", " \n ", 10, ""},
		{"directional override", "a\u202eb", 20, `a\u202eb`},
		{"more than is read", strings.Repeat("界", 2000), 3000, strings.Repeat("界", previewBytes/3) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, promptPreview(tc.body, tc.width)) })
	}
	huge := strings.Repeat("x ", 8<<20)
	assert.Less(t, testing.AllocsPerRun(5, func() { promptPreview(huge, 60) }), 200.0, "a pasted log costs no more than a line")
}

// Each transcript has its own outline: a sidecar lists its own prompt, and a
// tool detail has none.
func TestOutlineBelongsToTheTranscript(t *testing.T) {
	sess, files := sampleSession(t)
	v := reflowed(t, newViewerModel(DefaultStyles(), 100, 12).loadSession(sess, files))
	v.find.ctx = t.Context()
	assert.Len(t, listed(findKey(t, v, "o")), 2)
	sidecar := findKey(t, findKey(t, v, "]"), "enter")
	require.Equal(t, viewerTargetSidecar, sidecar.target.kind)
	open := findKey(t, sidecar, "o")
	assert.Len(t, listed(open), 1)
	assert.Contains(t, viewRows(open)[0], "› subagent ")
	onTarget(t, findKey(t, open, "enter"), jumpPrompt, 0)

	main := messagesViewer(t, DefaultStyles(), readerPrefs{}, []vault.TranscriptMessage{prompt("one"), editMarker("Edit /p/a.go (+1 −1)")}, 80, 12)
	detail := findKey(t, findKey(t, main, ")"), "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Equal(t, overlayNone, findKey(t, detail, "o").overlay)
	assert.NotContains(t, detail.helpLine(), "o prompts")
}

// The root gives an open overlay every key but ctrl+c: nothing behind it is
// copied, renamed, restored, filtered or left.
func TestAppOverlaysOwnTheKeys(t *testing.T) {
	sess, files := toolsSession(t)
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{sess.UUID: files}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	m = appFindResize(t, m, 100, 12)
	m = appFindKey(t, m, "enter")
	require.Equal(t, modeView, m.mode)

	actions := []string{"o", "?", "c", "e", "r", "R", "v", "q", "s", "t", "d", "p", "T", "m", "/", "n", "N", "h", "l", "0", "{", "}", "(", ")", "[", "]", "j", "G", " ", "ctrl+f", "ctrl+g"}
	same := func(got Model, key string) {
		t.Helper()
		assert.Equal(t, modeView, got.mode, key)
		assert.False(t, got.renaming || got.quitting, key)
		assert.Equal(t, ActionNone, got.action.Kind, key)
		assert.Equal(t, m.prefs, got.prefs, key)
		assert.Empty(t, got.status, key)
		assert.False(t, got.viewer.find.editing, key)
		assert.Equal(t, m.viewer.vp, got.viewer.vp, key)
		assert.Equal(t, m.viewer.goal, got.viewer.goal, key)
	}
	outline := appFindKey(t, m, "o")
	for _, key := range actions {
		got := appFindKey(t, outline, key)
		same(got, key)
		require.Equal(t, overlayOutline, got.viewer.overlay, key)
		if len(key) == 1 {
			assert.Equal(t, key, got.viewer.outline.input.Value(), "a printable key is text")
		}
	}
	help := appFindKey(t, m, "?")
	for _, key := range actions {
		got := appFindKey(t, help, key)
		same(got, key)
		want := overlayHelp
		if key == "?" {
			want = overlayNone
		}
		assert.Equal(t, want, got.viewer.overlay, key)
	}
	for _, open := range []Model{outline, help} {
		next, cmd := open.Update(keyMsg("ctrl+c"))
		assert.True(t, next.(Model).quitting)
		assert.NotNil(t, cmd)
		// A wheel step does not reach the transcript behind an overlay.
		next, _ = open.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
		same(next.(Model), "wheel")
		assert.Equal(t, m.View(), appFindKey(t, open, "esc").View())
	}

	// Both keys are text in the editors, and nothing in the list.
	for _, key := range []string{"o", "?"} {
		assert.Equal(t, key, appFindKey(t, appFindKey(t, m, "/"), key).viewer.find.input.Value())
		assert.Equal(t, key, appFindKey(t, appFindKey(t, m, "ctrl+f"), key).viewer.find.input.Value())
		assert.True(t, strings.HasSuffix(appFindKey(t, appFindKey(t, m, "e"), key).renameInput.Value(), key))
	}
	// Through the root the accepted prompt is reached as by a jump.
	onTarget(t, appFindKey(t, outline, "enter").viewer, jumpPrompt, m.viewer.targets.prompts[0])
}

// The help covers what is bound in the frame on screen, with the state of each
// toggle, and names nothing the build or the frame does not have.
func TestHelpFollowsTheFrame(t *testing.T) {
	v := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, []vault.TranscriptMessage{
		prompt("one"), {Role: vault.RoleAssistant, Body: "needle and needle"}, editMarker("Edit /p/a.go (+1 −1)"), prompt("two")}, 120, 20)
	text := func(v viewerModel) string { return ansi.Strip(strings.Join(v.helpRows(), "\n")) }
	key := func(key string) string {
		return `(?m)^  ` + strings.NewReplacer("{", `\{`, "}", `\}`, "(", `\(`, ")", `\)`, "]", `\]`, "[", `\[`, "+", `\+`).Replace(key) + `  +\S`
	}
	always := []string{"j k ↓ ↑", "g G", "/", "ctrl+f", "t", "d", "p", "s", "T", "c", "v", "e", "ctrl+g", "r R", "ctrl+c"}
	transcript := []string{"] [", "enter", "n N", "o", "{ }", "( )", "▸ ▶"}
	conversation := []string{"Turn 7/24 · 32%", "╭─ You", "╭▶", "●", "·", "14:32"}
	rendered := []string{"h l", "0"}

	main := text(v)
	for _, k := range append(append(append([]string{"esc q"}, always...), transcript...), conversation...) {
		assert.Regexp(t, key(k), main)
	}
	for _, k := range rendered {
		assert.Equal(t, canRenderMarkdown, strings.Contains(main, "\n  "+k+"  "), k)
	}
	assert.Equal(t, canRenderMarkdown, strings.Contains(main, "Markdown"))
	assert.Contains(t, main, "off, grouped or full (now off)")
	assert.Contains(t, main, "recorded edits (now on)")
	assert.Contains(t, main, "back to where you opened this transcript")
	changed := v.setPrefs(readerPrefs{tools: toolsGrouped, hideEdits: true, hideProgress: true, hideTimes: true, system: true})
	for _, state := range []string{"(now grouped)", "recorded edits (now off)", "tool calls (now off)", "system messages (now on)", "recorded times (now off)"} {
		assert.Contains(t, text(changed), state)
	}

	found := searchViewer(t, v, "needle")
	searching := text(found)
	assert.Regexp(t, key("esc"), searching)
	assert.Regexp(t, key("q"), searching)
	assert.Regexp(t, `(?m)^  n N +next or previous match$`, searching)
	for _, k := range conversation {
		assert.NotRegexp(t, key(k), searching, "the plain view paints none of these")
	}
	assert.Contains(t, ansi.Strip(found.setSize(40, 20).View()), "? help", "the label keeps the key in a narrow window")
	// A fuzzy line has no other matches, and esc clears it while it is still
	// being prepared over the normal rows too.
	picked := typeKeys(t, findKey(t, v, "ctrl+f"), "needle")
	pending := findKeyHeld(t, picked, "enter")
	require.True(t, pending.pendingFuzzySelection())
	require.False(t, pending.findShown())
	for _, fuzzy := range []viewerModel{pending, findKey(t, picked, "enter")} {
		assert.Regexp(t, key("esc"), text(fuzzy))
		assert.Contains(t, text(fuzzy), "match of a / search. Otherwise the same as ] [")
	}
	assert.Equal(t, found.View(), findKey(t, findKey(t, found, "?"), "esc").View(), "the search stands behind the help")

	detail := findKey(t, findKey(t, v, ")"), "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	inside := text(detail)
	for _, k := range append([]string{"esc q"}, always...) {
		assert.Regexp(t, key(k), inside)
	}
	for _, k := range append(transcript, conversation...) {
		assert.NotRegexp(t, key(k), inside)
	}
	assert.Contains(t, inside, "return to the session")
	assert.Contains(t, inside, "Only T changes this detail")
	assert.Contains(t, inside, "A search here covers this detail alone.")
	assert.Regexp(t, key("n N"), text(searchViewer(t, detail, "new")), "a search of the detail has matches to step through")

	// A detail a search opened belongs to the search of its transcript.
	opened := searchViewer(t, v, "old")
	require.True(t, opened.target.searchSelected)
	assert.NotContains(t, text(opened), "covers this detail alone")
	assert.Contains(t, text(opened), "A search also reaches what t, d, p and s hide.")
}

// The help scrolls where the window cannot hold it, ends on its last row and
// keeps its place within a window of another size.
func TestHelpScrolls(t *testing.T) {
	v := findKey(t, outlineViewer(t, 80, 12), "?")
	require.Equal(t, overlayHelp, v.overlay)
	all := v.helpRows()
	require.Greater(t, len(all), 30)
	body := func(v viewerModel) []string { rows := viewRows(v); return rows[1 : len(rows)-1] }
	at := func(v viewerModel, top int) {
		t.Helper()
		rows := v.helpRows()
		want := strings.Split(ansi.Strip(strings.Join(rows[top:top+v.height-helpChromeRows], "\n")), "\n")
		assert.Equal(t, want, body(v))
	}
	at(v, 0)
	assert.Equal(t, "esc/? close · j/k scroll · g/G top/bottom · 0%", viewRows(v)[11])
	at(findKey(t, v, "k"), 0)
	at(findKey(t, findKey(t, v, "j"), "down"), 2)
	at(findKey(t, findKey(t, v, "j"), "up"), 0)
	at(findKey(t, v, " "), 5)
	at(findKey(t, findKey(t, v, "pgdown"), "ctrl+d"), 10)
	at(findKey(t, findKey(t, findKey(t, v, "pgdown"), "ctrl+d"), "b"), 5)
	end := findKey(t, v, "G")
	at(end, len(all)-10)
	at(findKey(t, end, "j"), len(all)-10)
	assert.Contains(t, viewRows(end)[11], "100%")
	at(findKey(t, end, "g"), 0)
	assert.Equal(t, overlayNone, findKey(t, end, "?").overlay)
	assert.Equal(t, 0, findKey(t, findKey(t, end, "esc"), "?").helpTop, "the help opens at its top")
	at(end.setSize(80, 20), len(all)-18)
	assert.Len(t, strings.Split(end.setSize(80, 200).View(), "\n"), 200)

	// A narrow window puts the text below its key, further in than the key.
	narrow := body(findKey(t, outlineViewer(t, 40, 12), "?"))
	assert.Equal(t, []string{"Move", "  j k ↓ ↑", "    scroll one row", "  space b", "    half a page down or up, also ctrl+d"}, narrow[:5])
}

// Every size gets a frame of that size and every word of the help, which a
// narrow window puts below its key instead of beside it.
func TestHelpFitsEveryWindow(t *testing.T) {
	words := func(rows []string) string {
		return strings.Join(strings.Fields(ansi.Strip(strings.Join(rows, ""))), "")
	}
	plain := outlineViewer(t, 200, 12)
	want := words(plain.helpRows())
	for _, styled := range []bool{false, true} {
		base := messagesViewer(t, terminalStyles(t, styled), readerPrefs{}, outlineMessages(), 60, 12)
		for width := 1; width <= 100; width++ {
			for _, height := range []int{1, 2, 3, 9} {
				screen := findKey(t, base.setSize(width, height), "?").View()
				rows := strings.Split(screen, "\n")
				require.Len(t, rows, height, "%dx%d", width, height)
				for _, row := range rows {
					require.LessOrEqual(t, displayWidth(row), width, "%dx%d: %q", width, height, row)
				}
				if styled {
					requirePalette(t, screen)
				} else {
					require.NotContains(t, screen, "\x1b")
				}
			}
			if width >= 20 {
				require.Equal(t, want, words(base.setSize(width, 9).helpRows()), "width %d", width)
			}
		}
	}
}

// The footer keeps the help key at every width. Actions go first, then the
// toggles from the last to the first, and what a detail returns to stays
// longest beside it.
func TestFooterKeepsTheHelpKey(t *testing.T) {
	messages := []vault.TranscriptMessage{
		prompt("one"),
		{Role: vault.RoleAssistant, Progress: true, Body: "Checking.\n→ Bash ls", Parts: []vault.TranscriptPart{{Start: 0, End: 9}, {Start: 10, End: 21, Call: true, Name: "Bash"}}},
		editMarker("Edit /p/a.go (+1 −1)"),
		{Role: vault.RoleSystem, Body: "away note"},
	}
	v := messagesViewer(t, terminalStyles(t, false), readerPrefs{}, messages, 200, 12)
	footer := func(v viewerModel, width int) string { return strings.TrimRight(v.setSize(width, 12).helpLine(), " ") }
	mode := ""
	if canRenderMarkdown {
		mode = "   m Markdown"
	}
	toggles := "t tools off   d edits on   p progress on   s system off" + mode
	full := toggles + "   / find   o prompts   ]/[ marker · enter open   q back   ? help"
	assert.Equal(t, full, footer(v, 200))
	assert.Equal(t, full, footer(v, displayWidth(full)))
	assert.Equal(t, strings.Replace(full, "   q back", "", 1), footer(v, displayWidth(full)-1))
	assert.Equal(t, toggles+"   ? help", footer(v, displayWidth(toggles+"   ? help")))
	assert.Equal(t, "t tools off   d edits on   p progress on   ? help", footer(v, 50))
	assert.Equal(t, "t tools off   ? help", footer(v, 20))
	assert.Equal(t, "? help", footer(v, 19))
	assert.Equal(t, "? h", footer(v, 3))
	assert.Equal(t, full, strings.TrimRight(v.setSize(0, 0).helpLine(), " "), "nothing is dropped before the size is known")

	detail := findKey(t, findKey(t, v, ")"), "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Equal(t, "esc/q return to session   / find   ? help", footer(detail, 100))
	assert.Equal(t, "esc/q return to session   ? help", footer(detail, 40))
	assert.Equal(t, "? help", footer(detail, 20))

	// No toggle changes an opened tool result either.
	long := vault.TranscriptMessage{Role: vault.RoleTool, Collapsed: true, ToolSummary: "Bash ls", Body: paragraphs("row", 30)}
	result := messagesViewer(t, terminalStyles(t, false), fullTools, []vault.TranscriptMessage{prompt("one"), long}, 120, 12)
	result = findKey(t, findKey(t, result, "]"), "enter")
	require.Equal(t, viewerTargetTool, result.target.kind)
	assert.Equal(t, "esc/q return to session   / find   ? help", footer(result, 120))
}
