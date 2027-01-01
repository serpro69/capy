package tui

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clockAt is a recorded time of the mock-up conversation and what the reader
// shows for it: the local HH:MM.
func clockAt(hour, minute int) (stamp, shown string) {
	at := time.Date(2026, 5, 1, hour, minute, 0, 0, time.UTC)
	return at.Format(time.RFC3339), at.Local().Format("15:04")
}

// recordedAt records a line at another time than the fixtures' common one.
func recordedAt(line map[string]any, stamp string) map[string]any {
	line["timestamp"] = stamp
	return line
}

// The texts of the design's mock-up.
const (
	mockupPrompt = "Can we simplify the authentication middleware?"
	mockupNote   = "I'll check how the handlers validate tokens."
	mockupAnswer = "The handlers now share one validation function."
	mockupEdit   = "▸ 1 file changed (+1 −0)" + expandHint
)

// mockupSession is the conversation of the design's mock-up: a prompt, a
// progress note that edits a file, and the answer.
func mockupSession(t *testing.T, answer string) vault.Session {
	t.Helper()
	asked, _ := clockAt(14, 32)
	answered, _ := clockAt(14, 35)
	return codexSession(t, codexParentID, "", "Authentication middleware",
		recordedAt(codexHumanLine(mockupPrompt), asked),
		recordedAt(codexPhaseLine(mockupNote, "commentary"), asked),
		codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "apply_patch", "call_id": "patch", "input": codexAddPatch}),
		codexEnv("event_msg", map[string]any{"type": "patch_apply_end", "call_id": "patch", "success": true, "status": "completed",
			"changes": map[string]any{"/home/u/codexproj/a.go": map[string]any{"type": "add", "content": "package a\n"}}}),
		codexOutput("patch", `{"output":"Success. Updated the following files:\nA /home/u/codexproj/a.go\n","metadata":{"exit_code":0}}`),
		recordedAt(codexPhaseLine(answer, "final_answer"), answered))
}

// sessionViewer opens a session in a viewer of the given styles and lets its
// first layout finish.
func sessionViewer(t *testing.T, st Styles, sess vault.Session, width, height int) viewerModel {
	t.Helper()
	v := newViewerModel(st, width, height).loadSession(sess, nil)
	v.find.ctx = t.Context()
	return reflowed(t, v)
}

// messagesViewer shows hand-built messages in a viewer of the given styles.
func messagesViewer(t *testing.T, st Styles, prefs readerPrefs, messages []vault.TranscriptMessage, width, height int) viewerModel {
	t.Helper()
	v := newViewerModel(st, width, height)
	v.prefs = prefs
	v.sess = vault.Session{UUID: "conversation", Title: "Conversation"}
	v.ready = true
	v.target = viewerTarget{kind: viewerTargetMain, scope: v.sess.UUID,
		source: viewerTranscriptSource{session: v.sess.UUID, platform: vault.PlatformClaudeCode}}
	v = v.setActive(renderTranscript(vault.PlatformClaudeCode, messages, st, v.contentWidth(), visibility{prefs: prefs}), 0)
	v.find.ctx = t.Context()
	return v
}

// viewRows is what a viewer shows, row by row, without its styling and the
// blanks a row ends in.
func viewRows(v viewerModel) []string {
	rows := strings.Split(ansi.Strip(v.View()), "\n")
	for i, row := range rows {
		rows[i] = strings.TrimRight(row, " ")
	}
	return rows
}

// framedRow is a row of a prompt's text between its borders, at a content
// width.
func framedRow(text string, width int) string {
	return "│ " + text + strings.Repeat(" ", width-3-lipgloss.Width(text)) + "│"
}

// timedRow is a row that ends in a recorded time, in the last cells of a
// content width.
func timedRow(text, stamp string, width int) string {
	return text + strings.Repeat(" ", width-lipgloss.Width(text+stamp)) + stamp
}

// entry builds an assistant message from prose and calls, in order. A segment
// that starts with the call arrow is a call.
func entry(segments ...string) vault.TranscriptMessage {
	m := vault.TranscriptMessage{Role: vault.RoleAssistant}
	for i, segment := range segments {
		if i > 0 {
			m.Body += "\n"
		}
		part := vault.TranscriptPart{Start: len(m.Body), Call: strings.HasPrefix(segment, "→ ")}
		if part.Call {
			part.Name = strings.Fields(segment)[1]
		}
		m.Body += segment
		part.End = len(m.Body)
		m.Parts = append(m.Parts, part)
	}
	return m
}

var sgrSequence = regexp.MustCompile("\x1b\\[([0-9;]*)m")

// requirePalette fails if a frame holds anything but text and styling from
// the terminal's own 16-color palette: weight, slant, underline, reverse and
// the sixteen foreground colors. A background or an extended color would
// assume what the terminal's theme looks like.
func requirePalette(t *testing.T, frame string) {
	t.Helper()
	require.NotContains(t, sgrSequence.ReplaceAllString(frame, ""), "\x1b", "only SGR sequences style a frame")
	for _, sequence := range sgrSequence.FindAllStringSubmatch(frame, -1) {
		for _, field := range strings.Split(sequence[1], ";") {
			n := 0
			if field != "" {
				var err error
				n, err = strconv.Atoi(field)
				require.NoError(t, err)
			}
			basic := n <= 4 || n == 7 || n == 9 || n >= 22 && n <= 29 || n >= 30 && n <= 37 || n == 39 || n >= 90 && n <= 97
			assert.True(t, basic, "parameter %d of %q is no part of the 16-color palette", n, sequence[0])
		}
	}
}

// The conversation of the design's mock-up, at the two sizes the plan names,
// on a terminal with the 16-color palette and on one that takes no styling.
// A prompt stands in its border with its time, the progress note and the
// answer start on a cue and end in their time, the edit stays with the note it
// follows, and a blank row separates the blocks. Without color the border, the
// two cues and the marker's glyph say the same.
func TestConversationMockup(t *testing.T) {
	_, asked := clockAt(14, 32)
	_, answered := clockAt(14, 35)
	wideFooter := "t tools off   d edits on   p progress on   / find   o prompts   ]/[ marker · enter open   ? help"
	if canRenderMarkdown {
		wideFooter = "t tools off   d edits on   p progress on   m Markdown   / find   o prompts   ? help"
	}
	frames := []struct {
		width, height int
		// The header: the title, what the width leaves of the session's
		// location, and the reader's place at the right edge.
		header string
		rows   []string
		// The rows of the prompt's text, the note, the edit and the answer.
		text, note, edit, answer int
		// The footer: the toggles, what the width leaves of the actions, and
		// the key of the help.
		footer string
	}{
		{100, 30, headerRow("Authentication middleware  019dc606-f55 · Codex · "+displayPath("/home/u/codexproj"), "Turn 1/1 · 100%", 100), []string{
			promptTopRow("You · "+asked, 99),
			framedRow(mockupPrompt, 99),
			promptBottomRow(99),
			"",
			timedRow(glyphProgress+" "+mockupNote, asked, 99),
			mockupEdit,
			"",
			timedRow(glyphAnswer+" "+mockupAnswer, answered, 99),
		}, 1, 4, 5, 7, wideFooter},
		// The answer lies below this window. The header gives up the project
		// and the session ID, and only then cuts the title.
		{40, 9, headerRow("Authentication m…  Codex", "Turn 1/1 · 0%", 40), []string{
			promptTopRow("You · "+asked, 39),
			framedRow("Can we simplify the authentication", 39),
			framedRow("middleware?", 39),
			promptBottomRow(39),
			"",
			timedRow(glyphProgress+" I'll check how the handlers", asked, 39),
			"  validate tokens.",
		}, 1, 5, -1, -1, "t tools off   d edits on   ? help"},
	}
	for _, frame := range frames {
		for _, styled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d styled=%t", frame.width, frame.height, styled), func(t *testing.T) {
				v := sessionViewer(t, terminalStyles(t, styled), mockupSession(t, mockupAnswer), frame.width, frame.height)
				painted := strings.Split(v.View(), "\n")
				require.Len(t, painted, frame.height)
				for i, row := range painted {
					assert.LessOrEqual(t, lipgloss.Width(row), frame.width, "row %d fits the window", i)
				}
				rows := viewRows(v)
				assert.Equal(t, frame.header, rows[0], "the header names the platform, which no row of the conversation does")
				assert.Equal(t, frame.footer, rows[len(rows)-1], "the toggles lead the footer and the help key ends it")
				body := rows[1 : len(rows)-1]
				assert.Equal(t, frame.rows, body[:len(frame.rows)])
				for _, row := range body[len(frame.rows):] {
					assert.Empty(t, row)
				}
				if !styled {
					assert.NotContains(t, v.View(), "\x1b", "a terminal without styling gets none")
					return
				}
				requirePalette(t, v.View())
				body = painted[1:]
				assert.True(t, strings.HasPrefix(body[0], "\x1b[36m╭─ \x1b[0m\x1b[1;36mYou\x1b[0m\x1b[90m · "+asked+"\x1b[0m\x1b[36m ─"), "%q", body[0])
				assert.True(t, strings.HasPrefix(body[frame.text], "\x1b[36m│\x1b[0m "), "%q", body[frame.text])
				assert.True(t, strings.HasSuffix(body[frame.text], " \x1b[36m│\x1b[0m"), "%q", body[frame.text])
				assert.True(t, strings.HasPrefix(body[frame.note], "\x1b[2m"+glyphProgress+"\x1b[0m\x1b[2m I'll check"), "a dim cue and dim text: %q", body[frame.note])
				assert.True(t, strings.HasSuffix(body[frame.note], "\x1b[90m"+asked+"\x1b[0m"), "%q", body[frame.note])
				if frame.edit >= 0 {
					assert.Equal(t, "\x1b[34m"+mockupEdit+"\x1b[0m", body[frame.edit])
					assert.True(t, strings.HasPrefix(body[frame.answer], "\x1b[1;32m"+glyphAnswer+"\x1b[0m "), "%q", body[frame.answer])
					assert.True(t, strings.HasSuffix(body[frame.answer], "\x1b[90m"+answered+"\x1b[0m"), "%q", body[frame.answer])
				}
			})
		}
	}
}

// Blank rows separate blocks, not messages. One follows a prompt, a tool
// result and a system message, and one precedes the element that leads a
// message. A marker or a group header begins no block: an edit, a launch and
// a group of calls stay with the message they follow.
func TestConversationBlocks(t *testing.T) {
	result := vault.TranscriptMessage{Role: vault.RoleTool, Body: "listing"}
	edit := vault.TranscriptMessage{Role: vault.RoleTool, Edit: true, Collapsed: true, ToolSummary: "Edit /p/a.go (+1 −1)", Body: "+after"}
	launch := vault.TranscriptMessage{Role: vault.RoleSubagent, Body: "review"}
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "ask"},
		entry("Looking.", "→ Bash ls"),
		result, edit, launch,
		{Role: vault.RoleAssistant, Body: "Done."},
		{Role: vault.RoleSystem, Body: "away note"},
		{Role: vault.RoleUser, Body: "next", Queued: true},
	}
	layout := func(messages []vault.TranscriptMessage, shown visibility) renderedTranscript {
		return renderTranscript(vault.PlatformClaudeCode, messages, DefaultStyles(), 60, shown)
	}
	top, queued, bottom := promptTopRow("You", 60), promptTopRow("You · queued", 60), promptBottomRow(60)
	const editRow, launchRow = "▸ Edit /p/a.go (+1 −1)" + expandHint, "▸ subagent: review"

	assert.Equal(t, []string{
		top, "ask", bottom, "",
		"Looking.", editRow, launchRow, "",
		"Done.", "",
		queued, "next", bottom, "",
	}, stripRows(layout(messages, visibility{}).rows), "an opening: the activity stays with the answer it follows")

	assert.Equal(t, []string{
		top, "ask", bottom, "",
		"Looking.", "→ Bash ls", "",
		"▌ Tool result", "listing", "",
		editRow, launchRow, "",
		"Done.", "",
		"▌ System", "away note", "",
		queued, "next", bottom, "",
	}, stripRows(layout(messages, visibility{prefs: readerPrefs{tools: toolsFull, system: true}}).rows), "every block shown: a result and a system message are blocks of their own")

	closed := layout(messages, visibility{prefs: groupedTools})
	header := "1 tool call · 1 command"
	assert.Equal(t, []string{
		top, "ask", bottom, "",
		"Looking.", "▸ " + header + expandHint, editRow, launchRow, "",
		"Done.", "",
		queued, "next", bottom, "",
	}, stripRows(closed.rows), "a group header is activity like a marker")
	require.Len(t, closed.groups, 1)
	open := layout(messages, visibility{prefs: groupedTools, opened: (*openGroups)(nil).toggled(closed.groups[0].key)})
	assert.Equal(t, []string{
		top, "ask", bottom, "",
		"Looking.", "▾ " + header + collapseHint, "→ Bash ls", "",
		"▌ Tool result", "listing", "",
		editRow, launchRow, "",
		"Done.", "",
		queued, "next", bottom, "",
	}, stripRows(open.rows), "an open group shows its members as full mode does")
	assert.Equal(t, closed.rowForMarker(0), open.rowForMarker(0), "the header keeps its row")

	// A group whose first call leads its entry: the call stands directly under
	// the open header, and the closed header keeps the same row.
	led := []vault.TranscriptMessage{{Role: vault.RoleUser, Body: "ask"}, entry("→ Bash one"), result, {Role: vault.RoleAssistant, Body: "Done."}}
	closed = layout(led, visibility{prefs: groupedTools})
	assert.Equal(t, []string{top, "ask", bottom, "", "▸ " + header + expandHint, "", "Done.", ""}, stripRows(closed.rows))
	open = layout(led, visibility{prefs: groupedTools, opened: (*openGroups)(nil).toggled(closed.groups[0].key)})
	assert.Equal(t, []string{top, "ask", bottom, "", "▾ " + header + collapseHint, "→ Bash one", "", "▌ Tool result", "listing", "", "Done.", ""}, stripRows(open.rows))
	assert.Equal(t, closed.rowForMarker(0), open.rowForMarker(0))

	// A transcript that ends in a marker or a group header ends on it: only a
	// block is followed by the last blank row.
	assert.Equal(t, []string{"Done.", editRow}, stripRows(layout([]vault.TranscriptMessage{{Role: vault.RoleAssistant, Body: "Done."}, edit}, visibility{}).rows))
	assert.Equal(t, []string{"Looking.", "▸ " + header + expandHint}, stripRows(layout([]vault.TranscriptMessage{entry("Looking.", "→ Bash ls"), result}, visibility{prefs: groupedTools}).rows))

	// A launch between two runs of prose of one message begins no block.
	split := []vault.TranscriptMessage{entry("Before.", "After."), launch}
	split[0].Parts = append(split[0].Parts[:1], vault.TranscriptPart{Start: 7, End: 7, Call: true, Detail: 1}, split[0].Parts[1])
	assert.Equal(t, []string{"Before.", launchRow, "After.", ""}, stripRows(layout(split, visibility{}).rows))

	// The plain find view keeps a heading for every message and a blank row
	// after each: it is laid out without these rules.
	found := searchViewer(t, messagesViewer(t, DefaultStyles(), readerPrefs{}, messages, 61, 30), "Done")
	require.True(t, found.find.view.plain)
	requireInOrder(t, ansi.Strip(found.active.content()), "▌ You", "ask", "▌ Claude", "Looking.", "▌ Claude", "Done.", "▌ You · queued", "next")
}

// Prose leaves the gutter on both sides at every width, as rendered Markdown
// leaves its margin. A width that cannot hold the gutter still wraps, a cell
// of text a row, so that no text is lost to the clipping of a narrow window.
func TestWrapProseLeavesTheGutter(t *testing.T) {
	st := DefaultStyles()
	rows := wrapProse("alpha beta gamma delta epsilon zeta", st.Body, 20)
	assert.Equal(t, []string{"  alpha beta gamma  ", "  delta epsilon     ", "  zeta              "}, rows)
	assert.Equal(t, []string{"  one", "  two words"}, stripTrailing(wrapProse("one\ntwo words", st.Body, 0)), "an unwrapped row has the gutter too")
	for width := 1; width <= 2*proseGutter+1; width++ {
		var text []string
		for _, row := range wrapProse("ab cd", st.Body, width) {
			require.True(t, strings.HasPrefix(row, strings.Repeat(" ", proseGutter)), "width %d: %q", width, row)
			cell := strings.TrimSpace(row)
			require.LessOrEqual(t, lipgloss.Width(cell), 1, "width %d: %q", width, row)
			text = append(text, cell)
		}
		assert.Equal(t, "abcd", strings.Join(text, ""), "width %d", width)
	}
	hostile := wrapProse(hostileText, st.Body, 40)
	requireInert(t, "prose rows", strings.Join(hostile, "\n"))
}

// stripTrailing drops the blanks rows end in.
func stripTrailing(rows []string) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = strings.TrimRight(row, " ")
	}
	return out
}

// A prompt's rows stand between two borders that follow the window, also
// while rows of an earlier width are still on screen. The borders are painted
// beside the rows and are no part of them.
func TestConversationPromptBorders(t *testing.T) {
	text := "A prompt that is long enough to wrap at each of these widths, more than once over."
	messages := []vault.TranscriptMessage{{Role: vault.RoleUser, Body: text}, {Role: vault.RoleAssistant, Body: "ok"}}
	v := messagesViewer(t, DefaultStyles(), readerPrefs{}, messages, 41, 12)
	// prompt returns the rows of the prompt on screen and the text between
	// their borders.
	prompt := func(v viewerModel, width int) (rows, inner []string) {
		t.Helper()
		rows = viewRows(v)[1:]
		end := 0
		for !strings.HasPrefix(rows[end], "╰") {
			end++
		}
		rows = rows[:end+1]
		assert.Equal(t, promptTopRow("You", width), rows[0])
		assert.Equal(t, promptBottomRow(width), rows[end])
		for _, row := range rows[1:end] {
			require.Equal(t, width, lipgloss.Width(row), "%q spans the content width", row)
			require.True(t, strings.HasPrefix(row, "│ ") && strings.HasSuffix(row, " │"), "%q", row)
			inner = append(inner, strings.TrimSpace(strings.Trim(row, "│")))
		}
		return rows, inner
	}
	_, inner := prompt(v, 40)
	assert.Equal(t, strings.Fields(text), strings.Fields(strings.Join(inner, " ")), "all of the text, wrapped between the borders")
	for _, row := range v.active.rows {
		assert.NotContains(t, row, "│", "no row holds a side border")
	}

	// A narrower window: the borders follow at once, over rows that are
	// clipped until the reflow delivers.
	narrow := v.setSize(31, 12)
	require.Equal(t, 40, narrow.wrapWidth, "the rows are those of the earlier width")
	rows, clipped := prompt(narrow, 30)
	assert.Len(t, rows, len(inner)+2)
	for i, row := range clipped {
		assert.True(t, strings.HasPrefix(inner[i], row), "%q is the start of %q", row, inner[i])
	}
	narrow = reflowed(t, narrow)
	require.Equal(t, 30, narrow.wrapWidth)
	_, inner = prompt(narrow, 30)
	assert.Equal(t, strings.Fields(text), strings.Fields(strings.Join(inner, " ")))

	// No window is too narrow to paint: every row fits it.
	for width := 1; width <= 8; width++ {
		tiny := reflowed(t, v.setSize(width, 12))
		for _, row := range strings.Split(tiny.View(), "\n") {
			assert.LessOrEqual(t, lipgloss.Width(row), width, "width %d: %q", width, row)
		}
	}

	// A styled border is the prompt's color around a bold label. One without a
	// time holds no sequence for one.
	styled := terminalStyles(t, true)
	assert.Equal(t, "\x1b[36m╭─ \x1b[0m\x1b[1;36mYou\x1b[0m\x1b[36m "+strings.Repeat("─", 12)+"╮\x1b[0m", styled.promptTop(vault.TranscriptMessage{}, true, 20))
	assert.Equal(t, "\x1b[36m╰"+strings.Repeat("─", 18)+"╯\x1b[0m", styled.promptBottom(20))

	// The time in the border leaves on the key that hides it.
	stamp, shown := clockAt(9, 5)
	recorded, err := time.Parse(time.RFC3339, stamp)
	require.NoError(t, err)
	messages[0].Time = recorded
	timed := messagesViewer(t, DefaultStyles(), readerPrefs{}, messages, 41, 12)
	assert.Equal(t, promptTopRow("You · "+shown, 40), viewRows(timed)[1])
	assert.Equal(t, promptTopRow("You", 40), viewRows(timed.setPrefs(readerPrefs{hideTimes: true}))[1])
}

// The first run of an assistant message's prose starts on a cue: one for an
// answer, another for a progress note. A later run of the same message
// continues it without a cue. The recorded time of the message ends the first
// row it shows, where the text leaves two cells before it, and nowhere else:
// the row of the cue, or the row of a call that leads the message. Cue and
// time are painted beside the rows: T changes none of them.
func TestConversationCues(t *testing.T) {
	stamp, shown := clockAt(9, 5)
	recorded, err := time.Parse(time.RFC3339, stamp)
	require.NoError(t, err)
	fits, tight := strings.Repeat("x", 30), strings.Repeat("y", 31)
	note := entry("Checking.", "→ Bash ls", "Checked.")
	note.Progress, note.Time = true, recorded
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Body: fits, Time: recorded},
		{Role: vault.RoleAssistant, Body: tight, Time: recorded},
		{Role: vault.RoleAssistant, Body: "untimed"},
		note,
	}
	v := messagesViewer(t, DefaultStyles(), fullTools, messages, 40, 20)
	want := []string{
		timedRow(glyphAnswer+" "+fits, shown, 39), "",
		glyphAnswer + " " + tight, "",
		glyphAnswer + " untimed", "",
		timedRow(glyphProgress+" Checking.", shown, 39),
		"→ Bash ls",
		"  Checked.",
	}
	assert.Equal(t, want, viewRows(v)[1:1+len(want)])
	content := ansi.Strip(v.active.content())
	for _, painted := range []string{glyphAnswer, shown} {
		assert.NotContains(t, content, painted, "no row holds what is painted beside it")
	}
	for _, e := range v.active.elements {
		assert.False(t, e.headed, "an assistant message has no heading")
	}

	hidden := v.setPrefs(readerPrefs{tools: toolsFull, hideTimes: true})
	assert.True(t, sameRows(v.active.rows, hidden.active.rows), "the rows are the same strings")
	untimed := []string{glyphAnswer + " " + fits, "", glyphAnswer + " " + tight, "", glyphAnswer + " untimed", "", glyphProgress + " Checking.", "→ Bash ls", "  Checked."}
	assert.Equal(t, untimed, viewRows(hidden)[1:1+len(untimed)])

	// With the call hidden the two runs are one, under the one cue.
	joined := v.setPrefs(readerPrefs{})
	assert.Equal(t, []string{timedRow(glyphProgress+" Checking.", shown, 39), "  Checked.", ""}, viewRows(joined)[7:10])
	// With the note hidden the call leads the message: nothing carries a cue
	// for it, and its row ends in the time of the entry.
	calls := v.setPrefs(readerPrefs{tools: toolsFull, hideProgress: true})
	assert.Equal(t, []string{glyphAnswer + " untimed", "", timedRow("→ Bash ls", shown, 39)}, viewRows(calls)[5:8])
	calls = v.setPrefs(readerPrefs{tools: toolsFull, hideProgress: true, hideTimes: true})
	assert.Equal(t, []string{glyphAnswer + " untimed", "", "→ Bash ls"}, viewRows(calls)[5:8])
}

// The time of an assistant message is shown once, on the first row the
// message shows, whatever that row holds: a call alone, a call before the
// prose, a call too long to leave room, and a first row of prose that is
// blank.
func TestConversationTimeEndsTheLeadingRow(t *testing.T) {
	stamp, shown := clockAt(9, 5)
	recorded, err := time.Parse(time.RFC3339, stamp)
	require.NoError(t, err)
	timed := func(m vault.TranscriptMessage) vault.TranscriptMessage {
		m.Time = recorded
		return m
	}
	// One cell short of the two that a time needs before it.
	long := "→ Bash " + strings.Repeat("z", 39-len(shown)-1-lipgloss.Width("→ Bash "))
	messages := []vault.TranscriptMessage{
		timed(entry("→ Bash pwd")),
		timed(entry("→ Bash one", "Then prose.", "→ Bash two")),
		timed(entry(long)),
		entry(long),
		entry("→ Bash untimed"),
	}
	v := messagesViewer(t, DefaultStyles(), fullTools, messages, 40, 20)
	want := []string{
		timedRow("→ Bash pwd", shown, 39), "",
		timedRow("→ Bash one", shown, 39),
		glyphAnswer + " Then prose.",
		"→ Bash two", "",
		long, "",
		long, "",
		"→ Bash untimed",
	}
	require.Equal(t, 39-len(shown)-1, lipgloss.Width(long))
	assert.Equal(t, want, viewRows(v)[1:1+len(want)])
	// A row that takes no time is painted like any other row, also while it
	// is a row of an earlier width: the call with a time that does not fit,
	// and its twin without one.
	clipped := viewRows(v.setSize(31, 20))
	assert.Equal(t, long[:len(long)-2], clipped[7], "cut at the window's width")
	assert.Equal(t, clipped[9], clipped[7])
	for _, row := range strings.Split(v.View(), "\n") {
		assert.LessOrEqual(t, lipgloss.Width(row), 40, "%q fits the window", row)
	}
	assert.NotContains(t, ansi.Strip(v.active.content()), shown, "no row holds the time painted beside it")

	hidden := v.setPrefs(readerPrefs{tools: toolsFull, hideTimes: true})
	assert.True(t, sameRows(v.active.rows, hidden.active.rows), "the rows are the same strings")
	assert.NotContains(t, ansi.Strip(hidden.View()), shown)

	// With the calls hidden the prose leads its message, and a message of
	// calls alone shows no row to carry a time.
	prose := v.setPrefs(readerPrefs{})
	assert.Equal(t, []string{timedRow(glyphAnswer+" Then prose.", shown, 39), ""}, viewRows(prose)[1:3])
	assert.Equal(t, 1, strings.Count(ansi.Strip(prose.View()), shown))

	// A closed group stands for its calls and carries no time. The prose
	// after it is the first row its message shows.
	grouped := v.setPrefs(groupedTools)
	rows := viewRows(grouped)
	for i, row := range rows {
		if strings.HasPrefix(row, "▸ ") {
			assert.NotContains(t, row, shown, "row %d is a group header", i)
		}
	}
	assert.Contains(t, rows, timedRow(glyphAnswer+" Then prose.", shown, 39))

	// A first row of prose that is blank carries the cue alone, and the time
	// still ends in the last cell of the content width.
	blank := []vault.TranscriptMessage{timed(vault.TranscriptMessage{Role: vault.RoleAssistant, Body: "\nbelow a blank row"})}
	source := messagesViewer(t, DefaultStyles(), readerPrefs{plainText: true}, blank, 40, 20)
	assert.Equal(t, []string{timedRow(glyphAnswer, shown, 39), "  below a blank row"}, viewRows(source)[1:3])
}

// An element that is shown owns a row, whatever its text: a message whose
// Markdown lays out nothing, such as an empty fence that names a language, is
// shown as its source. The marker that follows it has a row of its own, so the
// cue and the time, a copy, a cleared search and a reflow find the message and
// not the marker.
func TestConversationEmptyDocumentOwnsItsRows(t *testing.T) {
	stamp, shown := clockAt(9, 5)
	recorded, err := time.Parse(time.RFC3339, stamp)
	require.NoError(t, err)
	const fence, editRow = "```python\n```", "▸ Edit /p/a.go (+1 −1)" + expandHint
	edit := vault.TranscriptMessage{Role: vault.RoleTool, Edit: true, Collapsed: true, ToolSummary: "Edit /p/a.go (+1 −1)", Body: "+after"}
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "```\n```"},
		{Role: vault.RoleAssistant, Body: fence, Time: recorded},
		edit,
		{Role: vault.RoleAssistant, Body: "after"},
	}
	st := terminalStyles(t, false)
	v := messagesViewer(t, st, readerPrefs{}, messages, 40, 3)
	require.Equal(t, 1, v.vp.Height, "a window of one row, so that every row can be the top one")
	assert.Zero(t, v.active.failures, "a document without a row is no renderer failure")
	require.Equal(t, []string{
		promptTopRow("You", 39), "```", "```", promptBottomRow(39), "",
		"```python", "```", editRow, "",
		"after", "",
	}, stripRows(v.active.rows))
	assert.Equal(t, []int{0, 5, 7, 9}, v.active.msgRowStart, "each message starts on a row of its own")
	assert.Equal(t, []string{
		promptTopRow("You", 59), framedRow("```", 59), framedRow("```", 59), promptBottomRow(59), "",
		timedRow(glyphAnswer+" ```python", shown, 59), "  ```", editRow, "",
		glyphAnswer + " after",
	}, viewRows(messagesViewer(t, st, readerPrefs{}, messages, 60, 12))[1:11])

	copied := func(row int) string {
		t.Helper()
		v.vp.SetYOffset(row)
		require.Equal(t, row, v.vp.YOffset)
		text, ok := v.copyText()
		require.True(t, ok)
		return text
	}
	assert.Equal(t, fence, copied(5))
	assert.Equal(t, fence, copied(6))
	assert.Equal(t, edit.Body, copied(7), "the marker's row copies the edit")

	// A search that selects the message returns to it when it is cleared.
	v.vp.SetYOffset(0)
	cleared := findKey(t, searchViewer(t, v, "python"), "esc")
	require.False(t, cleared.find.view.plain)
	assert.Equal(t, 5, cleared.vp.YOffset)
	// A reflow keeps the reader on the message.
	narrow := reflowed(t, cleared.setSize(30, 3))
	require.Equal(t, 29, narrow.wrapWidth)
	e, ok := narrow.active.elementAt(narrow.vp.YOffset)
	require.True(t, ok)
	assert.Equal(t, 1, e.message)
	assert.Equal(t, glyphAnswer+" ```python", strings.TrimSpace(strings.TrimSuffix(viewRows(narrow)[1], shown)))
}

// c copies the text of a message from any of its rows, and nothing that is
// painted beside it: no border, no cue and no time.
func TestConversationCopyLeavesDecorationOut(t *testing.T) {
	m := visibilityApp(t, mockupSession(t, mockupAnswer), 100, 3)
	var clipboard bytes.Buffer
	m.clipOut = &clipboard
	require.Equal(t, 1, m.viewer.vp.Height, "a window of one row, so that every row can be the top one")
	copied := func(row int) string {
		t.Helper()
		m.viewer.vp.SetYOffset(row)
		require.Equal(t, row, m.viewer.vp.YOffset)
		clipboard.Reset()
		_, cmd := m.Update(keyMsg("c"))
		runCmds(cmd)
		return clipboard.String()
	}
	rows := stripRows(m.viewer.active.rows)
	require.Equal(t, mockupNote, rows[4])
	require.Equal(t, mockupAnswer, rows[7])
	for row := range 4 {
		assert.Equal(t, osc52Sequence(mockupPrompt), copied(row), "row %d of the prompt: %q", row, rows[row])
	}
	assert.Equal(t, osc52Sequence(mockupNote), copied(4))
	assert.Equal(t, osc52Sequence(mockupAnswer), copied(7))
}

// Text that reaches the screen through the conversation's painting stays
// inert: a prompt between its borders, the row of a cue, and rows of an
// earlier width under a window that changed.
func TestConversationRowsEscapeControlSequences(t *testing.T) {
	recorded := time.Date(2026, 5, 1, 9, 5, 0, 0, time.UTC)
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: hostileText, Time: recorded},
		{Role: vault.RoleAssistant, Body: hostileText, Time: recorded},
		{Role: vault.RoleSystem, Body: hostileText},
	}
	for _, width := range []int{12, 40, 120} {
		v := messagesViewer(t, DefaultStyles(), readerPrefs{system: true}, messages, width, 60)
		for name, frame := range map[string]string{"laid out": v.View(), "resized": v.setSize(width-7, 60).View(), "unmeasured": v.setSize(0, 60).View()} {
			requireInert(t, fmt.Sprintf("%s at width %d", name, width), frame)
			if width > 40 {
				assert.Equal(t, 3, strings.Count(frame, `\x1b]52;c;ZXZpbA==\a`), "%s: the sequence stays readable as text in each message", name)
			}
		}
	}
}

// System text is dim, under its heading: the heading tells it from the
// conversation where the terminal takes no styling.
func TestConversationSystemTextIsDimmed(t *testing.T) {
	messages := []vault.TranscriptMessage{{Role: vault.RoleAssistant, Body: "answer"}, {Role: vault.RoleSystem, Body: "away note"}}
	styled := messagesViewer(t, terminalStyles(t, true), readerPrefs{system: true}, messages, 40, 10)
	rows := strings.Split(styled.View(), "\n")
	assert.Equal(t, "\x1b[35m▌ System\x1b[0m", rows[3])
	assert.True(t, strings.HasPrefix(rows[4], "\x1b[2maway note"), "%q", rows[4])
	requirePalette(t, styled.View())

	plain := messagesViewer(t, terminalStyles(t, false), readerPrefs{system: true}, messages, 40, 10)
	assert.Equal(t, []string{glyphAnswer + " answer", "", "▌ System", "away note"}, viewRows(plain)[1:5])
	assert.NotContains(t, plain.View(), "\x1b")
}

// Ordinary text is in the terminal's own foreground, which is readable on its
// background whatever the theme: no style of the reader names white or black.
func TestStylesAssumeNoBackground(t *testing.T) {
	st := terminalStyles(t, true)
	assert.Equal(t, "text", st.Body.Render("text"))
	assert.Equal(t, "text", st.Snippet.Render("text"))
	assert.Equal(t, "\x1b[1mtitle\x1b[0m", st.Title.Render("title"))
	assert.Equal(t, "\x1b[1;7mhit\x1b[0m", st.ResultSelected.Render("hit"))
	for name, style := range map[string]lipgloss.Style{
		"prompt": st.Prompt, "user": st.RoleUser, "assistant": st.RoleAssistant, "tool": st.RoleTool, "system": st.RoleSystem,
		"marker": st.Marker, "openable": st.MarkerOpenable, "focused": st.MarkerFocused, "progress": st.Progress, "system text": st.System,
		"time": st.Time, "status": st.StatusBar, "help": st.Help, "error": st.ErrorMsg, "added": st.DiffAdd, "removed": st.DiffDel,
		"hunk": st.DiffHunk, "heading": st.Heading, "inline code": st.InlineCode, "link": st.Link, "comment": st.CodeComment,
		"keyword": st.CodeKeyword, "string": st.CodeString, "number": st.CodeNumber, "meta": st.ResultMeta,
	} {
		rendered := style.Render("x")
		require.NotEqual(t, "x", rendered, name)
		requirePalette(t, rendered)
	}
}
