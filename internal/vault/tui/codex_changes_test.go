package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func codexChangesViewer(t *testing.T) viewerModel {
	t.Helper()
	changes := map[string]any{}
	for i, counts := range [][2]int{{5, 2}, {2, 2}, {10, 8}, {6, 2}} {
		text := fmt.Sprintf("@@ -1,%d +1,%d @@\n", counts[1], counts[0]) +
			strings.Repeat("-old example\n", counts[1]) + strings.Repeat("+new example\n", counts[0])
		changes[fmt.Sprintf("/archive/project/file-%d", i+1)] = map[string]any{
			"type": "update", "move_path": nil, "unified_diff": text}
	}
	raw := jsonlLines(t,
		map[string]any{"type": "session_meta", "payload": map[string]any{"cwd": "/archive/project"}},
		map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": map[string]any{
			"type": "FileChange", "id": "nested-edit", "status": "completed", "changes": changes}}},
	)
	return reflowed(t, newViewerModel(DefaultStyles(), 100, 24).loadSession(vault.Session{
		UUID: "grouped-diff", Platform: vault.PlatformCodex, RawJSONL: raw}, nil))
}

func TestViewerCodexFileChanges(t *testing.T) {
	v := codexChangesViewer(t)
	require.Len(t, v.active.markers, 1)
	assert.Contains(t, v.active.content(), "4 files changed (+23 −14)")
	assert.NotContains(t, v.active.content(), "line(s)")
	assert.NotContains(t, v.active.content(), "+new example")
	v = v.focusMarker(1)
	before, position := v.active.content(), v.vp.YOffset
	v, _ = v.openFocusedMarker()
	assert.Equal(t, viewerTargetTool, v.target.kind)
	assert.Equal(t, "4 files changed (+23 −14)", v.target.label)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ File changes · completed")
	assert.NotContains(t, ansi.Strip(v.active.content()), "▌ Tool result")
	assert.Contains(t, v.active.content(), "*** Update File: file-4 (+6 −2)")
	msg, ok := v.currentMessage()
	require.True(t, ok)
	assert.Equal(t, v.parents[0].active.messages[0].Body, msg.Body, "copy uses the complete grouped body")
	v = v.returnToParent()
	assert.Equal(t, before, v.active.content())
	assert.Equal(t, position, v.vp.YOffset)
	assert.Equal(t, 0, v.focusedMarker)

	v = searchViewer(t, v, "new example")
	require.True(t, v.target.searchSelected)
	require.Len(t, v.find.view.hits, 23)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ File changes · completed")
	assert.True(t, v.active.messages[0].Diff)
	corpus := v.find.view.corpus
	for range 24 {
		v = findKey(t, v, "n")
		assert.Same(t, corpus, v.find.view.corpus)
		assert.Len(t, v.parents, 1)
	}
	v = resizeTargetViewer(t, v, 60)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ File changes · completed")
	assert.Contains(t, ansi.Strip(v.View()), "[new example]")
}

// editOutcome is one state a Codex file-change event records, with the text
// its marker shows.
type editOutcome struct {
	name, status string
	changes      any
	marker       string
}

func editOutcomes() []editOutcome {
	update := map[string]any{"/archive/project/a": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-old\n+new\n"}}
	return []editOutcome{
		{"failed", "failed", update, "Patch failed"},
		{"declined", "declined", update, "Patch declined"},
		{"unconfirmed", "", update, "Patch unconfirmed"},
		{"unreadable changes", "completed", nil, "Patch completed · diff unavailable"},
		{"empty file list", "completed", map[string]any{}, "Patch completed · no file changes recorded"},
		{"incomplete", "completed", map[string]any{"a": nil}, "1 file changed · diff incomplete"},
		{"complete", "completed", update, "1 file changed (+1 −1)"},
	}
}

// event is the record of the outcome, without an envelope timestamp.
func (o editOutcome) event() map[string]any {
	item := map[string]any{"type": "FileChange", "id": "edit", "changes": o.changes}
	if o.status != "" {
		item["status"] = o.status
	}
	return map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": item}}
}

// A recorded edit shows its outcome on the marker whether or not hunks exist.
// Only ordinary collapsed results report an omitted line count.
func TestViewerEditOutcomeMarkers(t *testing.T) {
	for _, tc := range editOutcomes() {
		t.Run(tc.name, func(t *testing.T) {
			raw := jsonlLines(t, tc.event())
			v := newViewerModel(DefaultStyles(), 100, 24).loadSession(vault.Session{
				UUID: "edit-outcome", Platform: vault.PlatformCodex, RawJSONL: raw}, nil)
			require.Len(t, v.active.markers, 1)
			assert.Equal(t, "▸ "+tc.marker+"  (enter to expand)", ansi.Strip(v.active.rows[v.active.rowForMarker(0)]))
			v = v.focusMarker(1)
			assert.Contains(t, ansi.Strip(v.View()), "▶ "+tc.marker+"  (enter to expand)")
			v, _ = v.openFocusedMarker()
			assert.Equal(t, tc.marker, v.target.label)
			assert.Contains(t, ansi.Strip(v.active.content()), "▌ File changes · ")
		})
	}
}

func TestTranscriptHeadingOverride(t *testing.T) {
	for _, tc := range []struct{ name, heading, want string }{
		{"default", "", "▌ Tool result"},
		{"file changes", "File changes · completed", "▌ File changes · completed"},
		{"multiline", "custom\nheading", "▌ custom heading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages := []vault.TranscriptMessage{{Role: vault.RoleTool, Heading: tc.heading, Body: "**literal**\n+diff"}}
			st := DefaultStyles()
			rendered := renderTranscript(vault.PlatformCodex, messages, st, 80, visibility{prefs: fullTools})
			assert.Equal(t, tc.want, ansi.Strip(rendered.rows[0]))
			assert.Contains(t, ansi.Strip(rendered.content()), "**literal**", "tool bodies bypass Markdown in both builds")
			v := fullFindViewer(t, messages, 80, 24)
			v = searchViewer(t, v, "literal")
			assert.Equal(t, tc.want, ansi.Strip(v.active.rows[0]))
			for _, row := range v.active.rows {
				assert.NotContains(t, row, "\n")
			}
		})
	}
	encoded, err := json.Marshal(vault.TranscriptMessage{Role: vault.RoleTool})
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "Heading", "existing Claude goldens omit the optional override")
}

func TestViewerCodexDirectPatchOutput(t *testing.T) {
	const output = "Success. full result needle\nA /archive/project/a\n"
	inner, err := json.Marshal(map[string]any{"output": output, "metadata": map[string]any{"exit_code": 0}})
	require.NoError(t, err)
	raw := jsonlLines(t,
		map[string]any{"type": "response_item", "payload": map[string]any{
			"type": "custom_tool_call", "name": "apply_patch", "call_id": "direct", "input": "*** Begin Patch\n*** Add File: /archive/project/a\n+input fallback\n*** End Patch"}},
		map[string]any{"type": "event_msg", "payload": map[string]any{
			"type": "patch_apply_end", "call_id": "direct", "success": true, "status": "completed",
			"changes": map[string]any{"/archive/project/a": map[string]any{"type": "add", "content": "recorded content\n"}}}},
		map[string]any{"type": "response_item", "payload": map[string]any{
			"type": "custom_tool_call_output", "call_id": "direct", "output": string(inner)}},
	)
	v := fullToolsViewer(100, 24).loadSession(vault.Session{
		UUID: "legacy-direct", Platform: vault.PlatformCodex, RawJSONL: raw}, nil)
	require.Len(t, v.active.markers, 2, "one grouped edit and one compact result")
	assert.Contains(t, v.active.content(), "1 file changed (+1 −0)")
	assert.Contains(t, v.active.content(), "apply_patch · output  ⋯ 4 line(s)", "the call output stays ordinary tool activity")
	assert.NotContains(t, v.active.content(), "Success.")
	assert.NotContains(t, v.active.content(), "input fallback")
	v = v.focusMarker(1)
	v, _ = v.openFocusedMarker()
	assert.Contains(t, v.active.content(), "+recorded content")
	assert.NotContains(t, v.active.content(), "input fallback")
	v = v.returnToParent().focusMarker(1)
	before, position := v.active.content(), v.vp.YOffset
	v, _ = v.openFocusedMarker()
	assert.Equal(t, viewerTargetTool, v.target.kind)
	assert.Equal(t, "apply_patch · output", v.target.label)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ Tool result")
	msg, ok := v.currentMessage()
	require.True(t, ok)
	assert.Equal(t, "Process exited with code 0\n"+output, msg.Body, "copy gets the full decoded result")
	v = v.returnToParent()
	assert.Equal(t, before, v.active.content())
	assert.Equal(t, position, v.vp.YOffset)
	v = searchViewer(t, v, "full result needle")
	require.True(t, v.target.searchSelected)
	require.Len(t, v.find.view.hits, 1)
	assert.Contains(t, ansi.Strip(v.active.content()), "▌ Tool result")
	corpus := v.find.view.corpus
	v = findKey(t, v, "n")
	assert.Same(t, corpus, v.find.view.corpus)
	assert.Len(t, v.parents, 1)
	v = resizeTargetViewer(t, v, 60)
	assert.Contains(t, ansi.Strip(v.View()), "[full result needle]")
}
