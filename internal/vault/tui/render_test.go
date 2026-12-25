package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderTranscript_RowMapAndMarkers(t *testing.T) {
	sess, files := sampleSession(t)
	ids := sortedSubagentIDs(files)
	msgs := vault.ParseTranscript(vault.PlatformClaudeCode, sess.RawJSONL, ids)
	rt := renderTranscript(vault.PlatformClaudeCode, msgs, DefaultStyles(), 80, visibility{})

	require.Equal(t, len(msgs), len(rt.msgRowStart))
	// Row starts are monotonically non-decreasing and the content has as many
	// rows as the last start implies.
	for i := 1; i < len(rt.msgRowStart); i++ {
		assert.GreaterOrEqual(t, rt.msgRowStart[i], rt.msgRowStart[i-1])
	}
	assert.Len(t, rt.markers, 1, "one openable subagent marker (counts align)")

	// The openable marker row is the start row of a RoleSubagent message.
	row := rt.rowForMarker(0)
	require.GreaterOrEqual(t, row, 0)
	assert.Contains(t, rt.rows[row], "subagent")
	assert.Equal(t, -1, rt.rowForMarker(1), "out-of-range marker")
}

func TestRenderTranscript_RowForLine(t *testing.T) {
	sess, _ := sampleSession(t)
	msgs := vault.ParseTranscript(vault.PlatformClaudeCode, sess.RawJSONL, nil)
	rt := renderTranscript(vault.PlatformClaudeCode, msgs, DefaultStyles(), 80, visibility{})

	// Source line 3 is the final assistant message ("final answer"); its row must
	// contain that body once we scroll there.
	row := rt.rowForLine(3)
	joined := strings.Join(rt.rows[row:], "\n")
	assert.Contains(t, joined, "final answer")

	// A line before the first message resolves to row 0.
	assert.Equal(t, 0, rt.rowForLine(-1))
	// A line past the end resolves to the last message's start (clamped forward).
	assert.GreaterOrEqual(t, rt.rowForLine(9999), rt.msgRowStart[len(msgs)-1])
}

// content lets tests inspect the entire layout, including off-screen rows.
func (r renderedTranscript) content() string {
	return strings.Join(r.rows, "\n")
}

// onScreen reports whether a row of the message lies in the window.
func (r renderedTranscript) onScreen(message, top, height int) bool {
	for i, e := range r.elements {
		if !e.hidden && e.message == message && e.row < top+height && r.end(i) > top {
			return true
		}
	}
	return false
}

func TestRenderTranscript_ContentJoinsRows(t *testing.T) {
	rt := renderedTranscript{rows: []string{"a", "b", "c"}}
	assert.Equal(t, "a\nb\nc", rt.content())
}

func TestRenderTranscript_QueuedUserHeaderAnnotated(t *testing.T) {
	// A queued user message (A2) renders with a "· queued" header annotation; a
	// normal user message does not. The role/style is unchanged (both are users).
	msgs := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "normal turn"},
		{Role: vault.RoleUser, Body: "in-flight turn", Queued: true},
	}
	rt := renderTranscript(vault.PlatformClaudeCode, msgs, DefaultStyles(), 0, visibility{})

	normalHdr := rt.rows[rt.msgRowStart[0]]
	queuedHdr := rt.rows[rt.msgRowStart[1]]
	assert.Contains(t, normalHdr, "You")
	assert.NotContains(t, normalHdr, "queued", "a normal user turn is not annotated")
	assert.Contains(t, queuedHdr, "You")
	assert.Contains(t, queuedHdr, "queued", "the queued turn header is annotated")
}

// TestRenderTranscript_AssistantLabelIsPlatformAware pins where the platform
// names the assistant. The normal view gives an assistant message no heading,
// so the same messages have the same rows under both platforms: the viewer's
// header names the platform there. A plain find view heads every message, and
// the assistant's heading carries the platform's name.
func TestRenderTranscript_AssistantLabelIsPlatformAware(t *testing.T) {
	st := DefaultStyles()
	msgs := []vault.TranscriptMessage{
		{Role: vault.RoleUser, Body: "hi"},
		{Role: vault.RoleAssistant, Body: "hello"},
		{Role: vault.RoleTool, Body: "out", ToolSummary: "exec_command ls"},
	}
	claude := renderTranscript(vault.PlatformClaudeCode, msgs, st, 0, visibility{prefs: fullTools})
	codex := renderTranscript(vault.PlatformCodex, msgs, st, 0, visibility{prefs: fullTools})
	assert.Equal(t, claude.rows, codex.rows, "no row of the normal view depends on the platform")
	assert.Contains(t, ansi.Strip(claude.rows[claude.msgRowStart[1]]), "hello", "the message starts on its text")

	assert.Equal(t, "▌ Claude", ansi.Strip(st.transcriptMessageHeader(msgs[1], vault.PlatformClaudeCode, readerPrefs{}, 0)))
	assert.Equal(t, "▌ Codex", ansi.Strip(st.transcriptMessageHeader(msgs[1], vault.PlatformCodex, readerPrefs{}, 0)))
	for _, m := range []vault.TranscriptMessage{msgs[0], msgs[2]} {
		assert.Equal(t, st.transcriptMessageHeader(m, vault.PlatformClaudeCode, readerPrefs{}, 0), st.transcriptMessageHeader(m, vault.PlatformCodex, readerPrefs{}, 0))
	}
}

// TestMarkerRow_ChildUUIDLabel pins the Codex child marker: the label carries
// the child SESSION's short id (ChildUUID), reads "subagent" like a Claude
// sidecar marker, and is styled openable. A ChildUUID wins over a stray AgentID.
func TestMarkerRow_ChildUUIDLabel(t *testing.T) {
	st := DefaultStyles()
	child := vault.TranscriptMessage{Role: vault.RoleSubagent, Body: "review", ChildUUID: codexChildID, Openable: true}
	row := st.markerRow(child, false)
	assert.Contains(t, row, "subagent "+shortID(codexChildID)+": review")
	assert.Contains(t, row, "(enter to open)")
	rt := renderTranscript(vault.PlatformCodex, []vault.TranscriptMessage{child}, st, 80, visibility{})
	assert.Equal(t, row, rt.rows[0])
	assert.Equal(t, st.markerRow(child, true), rt.focusedRows[0])

	claude := vault.TranscriptMessage{Role: vault.RoleSubagent, Body: "explore", AgentID: "agent-xyz", Openable: true}
	assert.Contains(t, st.markerRow(claude, false), "subagent "+shortID("agent-xyz")+": explore",
		"Claude markers are unchanged")

	both := child
	both.AgentID = "agent-xyz"
	assert.Contains(t, st.markerRow(both, false), shortID(codexChildID))
	assert.NotContains(t, st.markerRow(both, false), "agent-xyz", "ChildUUID names the open target")
}

func TestMessageHeader_Queued(t *testing.T) {
	st := DefaultStyles()
	assert.NotContains(t, st.messageHeader("user", false, vault.PlatformClaudeCode), "queued")
	assert.Contains(t, st.messageHeader("user", true, vault.PlatformClaudeCode), "queued")
}

func TestRenderedTranscript_MarkerFromViewport(t *testing.T) {
	// Three openable markers at rows 5, 12, 20 (A4 viewport-relative resolution).
	rt := renderedTranscript{
		msgRowStart: []int{0, 5, 6, 12, 13, 20},
		markers:     []int{1, 3, 5},
	}

	// next (delta>0): the first marker at or below the viewport top (inclusive).
	assert.Equal(t, 0, rt.markerFromViewport(0, 1), "from the very top → first marker")
	assert.Equal(t, 0, rt.markerFromViewport(5, 1), "exactly on the first marker (inclusive) → that marker")
	assert.Equal(t, 1, rt.markerFromViewport(6, 1), "just past the first marker → second")
	assert.Equal(t, 2, rt.markerFromViewport(13, 1), "between the second and third → third")
	assert.Equal(t, 0, rt.markerFromViewport(21, 1), "below every marker → wrap to the first")

	// prev (delta<0): the last marker at or above the viewport top (inclusive).
	assert.Equal(t, 2, rt.markerFromViewport(20, -1), "exactly on the last marker (inclusive) → that marker")
	assert.Equal(t, 1, rt.markerFromViewport(19, -1), "just above the last marker → second")
	assert.Equal(t, 0, rt.markerFromViewport(5, -1), "exactly on the first marker → first")
	assert.Equal(t, 2, rt.markerFromViewport(4, -1), "above every marker → wrap to the last")

	// No markers → -1 in both directions.
	empty := renderedTranscript{}
	assert.Equal(t, -1, empty.markerFromViewport(0, 1))
	assert.Equal(t, -1, empty.markerFromViewport(0, -1))
}

func TestRenderTranscript_LineForRowInvertsRowForLine(t *testing.T) {
	sess, _ := sampleSession(t)
	msgs := vault.ParseTranscript(vault.PlatformClaudeCode, sess.RawJSONL, nil)
	rt := renderTranscript(vault.PlatformClaudeCode, msgs, DefaultStyles(), 80, visibility{})

	// For each message, the row it starts at maps back to its source line.
	for i, m := range msgs {
		assert.Equal(t, m.SourceLine, rt.lineForRow(rt.msgRowStart[i]),
			"row %d (message %d) should map back to source line %d", rt.msgRowStart[i], i, m.SourceLine)
	}
	// A row before the first message resolves to line 0.
	assert.Equal(t, 0, rt.lineForRow(-1))
}
