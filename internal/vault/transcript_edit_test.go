package vault

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// editSummaries lists the marker summary of every edit and checks the
// classification invariants on the way: an edit is a collapsed tool detail, and
// rendered hunks never appear outside one.
func editSummaries(t *testing.T, msgs []TranscriptMessage) []string {
	t.Helper()
	var edits []string
	for _, m := range msgs {
		if !m.Edit {
			assert.False(t, m.Diff, "hunks only render inside an edit: %q", m.ToolSummary)
			continue
		}
		assert.True(t, m.Role == RoleTool && m.Collapsed, "an edit is a collapsed tool detail: %q", m.ToolSummary)
		edits = append(edits, m.ToolSummary)
	}
	return edits
}

func TestTranscriptEdit_ResultDiffs(t *testing.T) {
	patch := []map[string]any{{"oldStart": 1, "oldLines": 1, "newStart": 1, "newLines": 1, "lines": []string{"-old", "+new"}}}
	codex := func(name string) []TranscriptMessage { return ParseTranscript(PlatformCodex, codexRaw(t, name), nil) }
	const patched = "apply_patch /tmp/proj/script.py (+2 −0)"
	for _, tc := range []struct {
		name    string
		msgs    []TranscriptMessage
		markers int // collapsed tool details, edits or not
		edits   []string
	}{
		{"Claude Edit", diffToolSession(t, "Edit", "/p/a", "updated", patch), 1, []string{"Edit /p/a (+1 −1)"}},
		{"Claude Write", diffToolSession(t, "Write", "/p/a", "updated", patch), 1, []string{"Write /p/a (+1 −1)"}},
		{"Claude Edit without a patch", diffToolSession(t, "Edit", "/p/a", "updated", nil), 0, nil},
		{"Claude collapsed output", bashResultSession(t, strings.Repeat("line\n", collapseToolResultLines+1)), 1, nil},
		{"Codex eventless success", codex("apply_patch_success"), 1, []string{patched}},
		{"Codex success without an exit code", codex("apply_patch_no_exit_code"), 1, []string{patched}},
		{"Codex failure", codex("apply_patch_failure"), 0, nil},
		{"Codex unconvertible patch", codex("apply_patch_malformed"), 0, nil},
		{"Codex exec", codex("custom_exec"), 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NotEmpty(t, transcriptRole(tc.msgs, RoleTool))
			assert.Equal(t, tc.edits, editSummaries(t, tc.msgs))
			markers := 0
			for _, m := range tc.msgs {
				assert.Equal(t, m.Edit, m.Diff, "a result is an edit exactly when its diff was reconstructed")
				if m.Role == RoleTool && m.Collapsed {
					markers++
				}
			}
			assert.Equal(t, tc.markers, markers)
		})
	}
}

// Each recorded event is one edit whatever its outcome. The call's own output
// stays tool activity, and an unrelated event leaves the eventless fallback alone.
func TestTranscriptEdit_RecordedEvents(t *testing.T) {
	success := codexCustomOutputJSON(t, "Success. Updated the following files:\nA /tmp/proj/script.py\n", 0)
	failure := codexCustomOutputJSON(t, "Failed to apply patch\n", 1)
	for _, tc := range []struct {
		name, eventID, status, output string
		edits                         []string
	}{
		{"completed", "direct", "completed", success, []string{"1 file changed (+1 −0)"}},
		{"failed", "direct", "failed", failure, []string{"Patch failed"}},
		{"declined", "direct", "declined", failure, []string{"Patch declined"}},
		{"unconfirmed", "direct", "future", success, []string{"Patch unconfirmed"}},
		{"contradicted", "direct", "completed", failure, []string{"Patch unconfirmed"}},
		{"unrelated", "other", "failed", success, []string{"Patch failed", "apply_patch /tmp/proj/script.py (+2 −0)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := decodeCodexRaw(t, codexRollout(t, codexLegacy,
				codexCustomToolCallLine(at(0), "direct", "apply_patch", codexAddPatch),
				legacyChangeEvent(at(1), tc.eventID, tc.status == "completed", tc.status),
				codexCustomToolOutput(at(2), "direct", tc.output)))
			msgs := transcriptMessages(tr, nil)
			assert.Equal(t, tc.edits, editSummaries(t, msgs))
			assert.Len(t, transcriptRole(msgs, RoleTool), 2, "the event and the call output are separate details")
		})
	}
}

// The classification follows decoded evidence in every fixture: one edit per
// recorded event and per reconstructed result diff, and none from anything else.
func TestTranscriptEdit_FollowsEvidence(t *testing.T) {
	for _, fixture := range append(codexCases(t), codexEditCompatibilityCases(t)...) {
		t.Run(fixture.name, func(t *testing.T) {
			tr := decodeCodex(t, fixture)
			evidence := 0
			for _, e := range tr.Entries {
				recorded := e.Kind == EntryFileChange && e.FileChange != nil
				reconstructed := e.Kind == EntryToolResult && e.Diff != nil
				if recorded || reconstructed {
					evidence++
				}
			}
			assert.Len(t, editSummaries(t, transcriptMessages(tr, nil)), evidence)
		})
	}
}
