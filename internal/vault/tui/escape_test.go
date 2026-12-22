package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostileText is what a fetched page, a file or tool output can put into a
// transcript: an OSC 52 clipboard write, a screen clear, a cursor move, and a
// carriage return that would overwrite the line it sits on.
const hostileText = "before \x1b]52;c;ZXZpbA==\x07 \x1b[2J\x1b[H after\rOVERWRITE"

// requireInert fails if text still holds a byte a terminal would act on. The
// test styles add no escape sequences of their own (no colour profile), so any
// ESC here came from the content.
func requireInert(t *testing.T, where, text string) {
	t.Helper()
	for _, bad := range []string{"\x1b", "\x07", "\r", "\u009b"} {
		if strings.Contains(text, bad) {
			t.Errorf("%s: control character %q reached the screen: %q", where, bad, text)
		}
	}
}

// bubbletea writes a view's bytes to the terminal as they are, and lipgloss and
// the viewport pass escape sequences through, so every place the TUI turns
// transcript text into rows has to make control characters visible.
func TestTranscriptRowsEscapeControlSequences(t *testing.T) {
	raw := jsonlLines(t,
		userLine(hostileText),
		assistantLine("m1", []map[string]any{textBlock("# reply\n\n" + hostileText), taskBlock(hostileText)}),
	)
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil)
	messages = append(messages,
		vault.TranscriptMessage{Role: vault.RoleTool, Body: hostileText + "\nsecond line"},
		vault.TranscriptMessage{Role: vault.RoleTool, Diff: true, Body: "@@ -1 +1 @@\r\n-old " + hostileText + "\r\n+new"},
		vault.TranscriptMessage{Role: vault.RoleTool, Collapsed: true, ToolSummary: "Read " + hostileText, Body: hostileText},
		vault.TranscriptMessage{Role: vault.RoleSubagent, Openable: true, AgentID: "agent\x1b[2J", Body: hostileText + "\nnext"},
		vault.TranscriptMessage{Role: vault.RoleAssistant, Heading: "Heading " + hostileText, Body: "body"},
	)

	for _, width := range []int{0, 40, 120} {
		rt := renderTranscript(vault.PlatformClaudeCode, messages, DefaultStyles(), width, visibility{})
		requireInert(t, "transcript rows", rt.content())
		for focused := range rt.markers {
			requireInert(t, "focused marker", rt.focusedRows[focused])
		}
		if !strings.Contains(rt.content(), `\x1b]52;c;ZXZpbA==\a`) {
			t.Errorf("width %d: the sequence should stay readable as text:\n%s", width, rt.content())
		}
		// Copy and find work on the archived text, not on what the rows show.
		if rt.messages[0].Body != hostileText {
			t.Errorf("message body was altered: %q", rt.messages[0].Body)
		}
	}
}

func TestListSearchAndHeadersEscapeControlSequences(t *testing.T) {
	custom := "label\x1b[2J"
	sess := vault.Session{
		UUID: "abcd1234\x1b[2J", ParentUUID: "parent\x1b]0;x\x07", Title: hostileText,
		ProjectPath: "/work/proj\x1b[2J", Platform: vault.PlatformClaudeCode,
	}
	for depth := range 2 {
		item := sessionItem{sess: sess, depth: depth}
		requireInert(t, "list title", item.Title())
		requireInert(t, "list description", item.Description())
	}
	labelled := sess
	labelled.ProjectOverride = &vault.SessionProject{CustomProject: &custom}
	requireInert(t, "custom project", displaySessionProject(labelled))

	hit := vault.SearchResult{SessionUUID: sess.UUID, Role: "user", Title: hostileText, Snippet: hostileText + "\n" + hostileText, Project: sess.ProjectPath}
	search := searchModel{styles: DefaultStyles(), width: 200}
	for _, selected := range []bool{false, true} {
		requireInert(t, "search row", search.resultRow(hit, selected))
	}
	hit.CustomProject = &custom
	hit.Project = custom
	requireInert(t, "search row with a custom project", search.resultRow(hit, false))

	viewer := viewerModel{styles: DefaultStyles(), width: 200, sess: sess}
	requireInert(t, "viewer header", viewer.header())
	viewer.target = viewerTarget{kind: viewerTargetTool, label: "Read " + hostileText}
	requireInert(t, "viewer header for a tool target", viewer.header())

	requireInert(t, "raw view header", rawModel{styles: DefaultStyles(), width: 200, height: 1, title: hostileText}.View())
}

// The fuzzy picker names what it searches in its header: the session ID, and
// for a sidecar the ID taken from its archived path. A merged vault supplies
// both. Merge rejects control characters in the session ID only, so the
// sidecar path reaches the display as stored.
func TestFindPickerScopeEscapesControlSequences(t *testing.T) {
	// Controls, a line break, a C1 control and a format character: the header
	// is one row of metadata, so none of them may survive.
	const hostileID = "agent\x1b[2J\x1b]52;c;ZXZpbA==\x07\r\n\u009b\u202e"
	main := jsonlLines(t, userLine("go"), assistantLine("m1", []map[string]any{textBlock("reply")}))
	viewer := newViewerModel(DefaultStyles(), 100, 12)

	hostileSession := viewer.loadSession(vault.Session{UUID: hostileID, RawJSONL: main}, nil)
	files := []vault.File{{RelativePath: vault.SubagentRelPath(hostileID), RawContent: main}}
	hostileSidecar := viewer.loadSession(vault.Session{UUID: "abcdef0123456789", RawJSONL: main}, files).
		openSubagent(hostileID, 0)

	for name, v := range map[string]viewerModel{"session": hostileSession, "sidecar": hostileSidecar} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, name == "sidecar", v.target.kind == viewerTargetSidecar)
			v = findKey(t, v, "ctrl+f")
			require.True(t, v.find.picking)
			requireInert(t, "picker frame", v.View())
			assert.NotContains(t, v.View(), "\u202e")
			header := firstLine(v.View())
			assert.Contains(t, header, `agent\x1b[2J`, "the scope stays readable as text")
			assert.Contains(t, header, `\r\n\u009b\u202e`, "the line break stays in the header row")
		})
	}
}

// The same guarantee, checked on complete frames of the running app: the list,
// the search results and the viewer of a session whose title, project and
// transcript all carry escape sequences.
func TestAppFramesEscapeControlSequences(t *testing.T) {
	main := jsonlLines(t,
		userLine(hostileText),
		assistantLine("m1", []map[string]any{textBlock("reply " + hostileText), taskBlock(hostileText)}),
	)
	sess := vault.Session{UUID: "abcdef0123456789", Title: hostileText, ProjectPath: "/home/u/proj\x1b[2J", RawJSONL: main}
	st := &stubStore{
		sessions: []vault.Session{sess},
		files:    map[string][]vault.File{sess.UUID: {{RelativePath: "subagents/agent-xyz.jsonl", RawContent: main}}},
		results:  []vault.SearchResult{{SessionUUID: sess.UUID, LineIndex: 0, Role: "user", Title: hostileText, Snippet: hostileText, Project: sess.ProjectPath}},
	}
	m, err := newModel(context.Background(), st, Options{})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = next.(Model)
	requireInert(t, "list frame", m.View())

	searching := press(t, m, "/")
	searching.search, _ = searching.search.Update(searchResultsMsg{seq: searching.search.seq, results: st.results})
	requireInert(t, "search frame", searching.View())
	assert.Contains(t, searching.View(), `\x1b]52`)

	viewing := press(t, m, "enter")
	require.Equal(t, modeView, viewing.mode)
	requireInert(t, "viewer frame", viewing.View())
	assert.Contains(t, viewing.View(), `\x1b]52`)

	// Open the subagent marker: the sidecar transcript is rendered the same way.
	opened := press(t, viewing, "]", "enter")
	requireInert(t, "subagent frame", opened.View())
}

// A global result opens a collapsed result's detail on its own, in the main
// transcript and in a sidecar. The detail, its header and the marker it
// returns to stay inert, and opening it requests no copy.
func TestAppGlobalResultDetailEscapesControlSequences(t *testing.T) {
	lines := jsonlLines(t,
		userLine("run it"),
		assistantLine("m1", []map[string]any{bashUse("b1", "echo "+hostileText)}),
		toolResultFor("b1", hostileText+"\n"+bigBody()),
		userLine(strings.Repeat("later\n\n", 20)+"end"),
	)
	sess := vault.Session{UUID: "abcdef0123456789", Title: "Hostile result", RawJSONL: lines}
	st := &stubStore{
		sessions: []vault.Session{sess},
		files:    map[string][]vault.File{sess.UUID: {{RelativePath: "subagents/agent-xyz.jsonl", RawContent: lines}}},
		results: []vault.SearchResult{
			{SessionUUID: sess.UUID, LineIndex: 2, Role: "tool", Snippet: "before"},
			{SessionUUID: sess.UUID, SubagentID: "xyz", LineIndex: 2, Role: "tool", Snippet: "before"},
		},
	}
	m, err := newModel(context.Background(), st, Options{Mode: "search", Query: "before"})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	m = next.(Model)
	m.search, _ = m.search.Update(searchResultsMsg{seq: m.search.seq, results: st.results})
	var clipboard bytes.Buffer
	m.clipOut = &clipboard

	for name, keys := range map[string][]string{"main": {"enter"}, "sidecar": {"down", "enter"}} {
		t.Run(name, func(t *testing.T) {
			detail := m
			for _, key := range keys {
				next, cmd := detail.Update(keyMsg(key))
				runCmds(cmd)
				detail = next.(Model)
			}
			require.Equal(t, viewerTargetTool, detail.viewer.target.kind)
			requireInert(t, "detail frame", detail.View())
			assert.Contains(t, detail.View(), `\x1b]52`, "the body stays readable as text")
			assert.Contains(t, firstLine(detail.View()), `\x1b`, "the header names the call")

			back := press(t, detail, "q")
			require.NotEqual(t, viewerTargetTool, back.viewer.target.kind)
			require.Equal(t, 0, back.viewer.focusedMarker)
			requireInert(t, "parent frame", back.View())
			assert.Contains(t, back.View(), "▶ Bash echo before")
			assert.Zero(t, clipboard.Len(), "opening a result copies nothing")
		})
	}
}

// A system message has three ways onto the screen of its own: the preference
// that shows it, a reveal for a search hit, and rows kept when a filter
// changes. Each must leave hostile text as inert as any other row.
func TestSystemRowsEscapeControlSequences(t *testing.T) {
	messages := []vault.TranscriptMessage{
		{Role: vault.RoleAssistant, Body: "answer"},
		{Role: vault.RoleSystem, Body: hostileText + "\nsecond " + hostileText},
		{Role: vault.RoleAssistant, Body: "tail"},
	}
	st := DefaultStyles()
	filters := []visibility{{}, {prefs: readerPrefs{system: true}}, {reveal: reveal{message: 1, active: true}}}
	for _, width := range []int{0, 40} {
		for _, from := range filters {
			prev := renderTranscript(vault.PlatformClaudeCode, messages, st, width, from)
			requireInert(t, "system rows", prev.content())
			for _, to := range filters {
				next := prev.refiltered(st, to)
				requireInert(t, "rows kept across a filter change", next.content())
				if shown := strings.Contains(next.content(), `\x1b]52;c;ZXZpbA==\a`); shown != (to != visibility{}) {
					t.Errorf("width %d, %+v to %+v: readable sequence shown = %v", width, from, to, shown)
				}
			}
		}
	}

	v := searchViewer(t, findTestViewer(t, messages, 60, 8), "OVERWRITE")
	require.Len(t, v.find.view.hits, 2)
	requireInert(t, "revealed find rows", v.View())
	assert.Contains(t, v.View(), `\u001b]52`)
	v = findKey(t, v, "esc")
	require.True(t, v.reveal.active)
	requireInert(t, "revealed normal rows", v.View())
	assert.Contains(t, v.View(), `\x1b]52`)
}
