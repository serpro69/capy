package vault

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// codexPhased is an assistant message with the given phase, or with none when
// set is false.
func codexPhased(ts, text string, phase any, set bool) map[string]any {
	line := codexMessageItem(ts, "assistant", "output_text", text)
	if set {
		line["payload"].(map[string]any)["phase"] = phase
	}
	return line
}

// The assistant phase is optional. Only an explicit "commentary" marks an
// entry as progress. Any other value, none, and a value of another JSON type
// leave an ordinary answer and never cost the message.
func TestCodexDecoder_CommentaryPhase(t *testing.T) {
	for _, tc := range []struct {
		name  string
		phase any
		set   bool
		want  bool
	}{
		{"commentary", "commentary", true, true},
		{"final answer", "final_answer", true, false},
		{"absent", nil, false, false},
		{"unknown", "planning", true, false},
		{"another case", "Commentary", true, false},
		{"empty", "", true, false},
		{"null", nil, true, false},
		{"number", 3, true, false},
		{"boolean", true, true, false},
		{"object", map[string]any{"name": "commentary"}, true, false},
		{"array", []string{"commentary"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := decodeCodexRaw(t, codexRollout(t, codexLegacy,
				codexUserEvent(at(0), "go"), codexPhased(at(1), "Checking the handlers.", tc.phase, tc.set)))
			require.Len(t, tr.Entries, 2, "the message survives its phase")
			e := tr.Entries[1]
			assert.Equal(t, EntryAssistant, e.Kind)
			assert.Equal(t, []Part{{Text: "Checking the handlers."}}, e.Parts)
			assert.Equal(t, parseJSONLTime(at(1)), e.Timestamp)
			assert.Equal(t, tc.want, e.Commentary)
			assert.False(t, tr.Entries[0].Commentary, "a prompt has no phase")
		})
	}
}

// Calls attach to the open assistant message, so a commentary entry holds its
// prose and the calls that follow it. The phase belongs to that message alone:
// an entry a call opens on its own and a later answer carry none. The viewer
// message of each entry has the entry's time, and a marker appended for a call
// has none of its own.
func TestTranscriptMessages_ProgressAndTime(t *testing.T) {
	code := strings.Repeat("// step\n", collapseToolResultLines+1) + "run();"
	tr := decodeCodexRaw(t, codexRollout(t, codexLegacy,
		codexUserEvent(at(0), "go"),
		codexPhased(at(1), "Looking.", "commentary", true),
		codexFunctionCallLine(t, at(2), "c1", "exec_command", map[string]any{"cmd": "ls"}),
		codexCustomToolCallLine(at(3), "c2", "exec", code),
		codexFunctionOutput(at(4), "c1", "listing"),
		codexFunctionCallLine(t, at(5), "c3", "exec_command", map[string]any{"cmd": "pwd"}),
		codexFunctionOutput(at(6), "c3", "/p"),
		codexPhased(at(7), "Done.", "final_answer", true),
		// Every way a result or an edit becomes a message: a patch that
		// succeeded without an event, a recorded change with the output of its
		// call, and a result long enough to collapse.
		codexCustomToolCallLine(at(8), "p1", "apply_patch", codexAddPatch),
		codexCustomToolOutput(at(9), "p1", codexCustomOutputJSON(t, "Success. Updated the following files:\nA /tmp/proj/script.py\n", 0)),
		codexCustomToolCallLine(at(10), "p2", "apply_patch", codexAddPatch),
		codexFileChangeEvent(at(11), "p2", "completed", map[string]any{"/tmp/proj/script.py": map[string]any{"type": "add", "content": "x\n"}}),
		codexCustomToolOutput(at(12), "p2", codexCustomOutputJSON(t, "Success. Updated the following files:\nA /tmp/proj/script.py\n", 0)),
		codexFunctionCallLine(t, at(13), "c4", "exec_command", map[string]any{"cmd": "make"}),
		codexFunctionOutput(at(14), "c4", strings.Repeat("line\n", collapseToolResultLines+1)),
	))
	var commentary []bool
	for _, e := range tr.Entries {
		if e.Kind == EntryAssistant {
			commentary = append(commentary, e.Commentary)
		} else {
			assert.False(t, e.Commentary, "%s at line %d", e.Kind, e.LineIndex)
		}
	}
	require.Equal(t, []bool{true, false, false, false}, commentary[:4], "the commentary, the entry a call opened, the answer, later calls")
	require.Len(t, tr.Entries[1].Parts, 3, "prose and both calls stay one entry")

	type seen struct {
		role     string
		summary  string
		at       int // seconds after the fixture epoch, -1 for no time
		progress bool
	}
	var got []seen
	for _, m := range transcriptMessages(tr, nil) {
		s := seen{role: m.Role, summary: m.ToolSummary, at: -1, progress: m.Progress}
		if !m.Time.IsZero() {
			s.at = int(m.Time.Sub(parseJSONLTime(at(0))) / time.Second)
		}
		got = append(got, s)
	}
	assert.Equal(t, []seen{
		{RoleUser, "", 0, false},
		{RoleAssistant, "", 1, true},
		{RoleTool, "exec · input", -1, false},
		{RoleTool, "", 4, false},
		{RoleAssistant, "", 5, false},
		{RoleTool, "", 6, false},
		{RoleAssistant, "", 7, false}, // the next call attaches to this open answer
		{RoleTool, "apply_patch /tmp/proj/script.py (+2 −0)", 9, false},
		{RoleAssistant, "", 10, false},
		{RoleTool, "1 file changed (+1 −0)", 11, false},
		{RoleTool, "apply_patch · output", 12, false},
		{RoleAssistant, "", 13, false},
		{RoleTool, "exec_command make", 14, false},
	}, got)
}

// Claude records no phase. A merged snapshot keeps its first line's time, a
// queued prompt the time of its attachment, and a record without a timestamp
// has none: the viewer never invents one.
func TestTranscriptMessages_ClaudeTimes(t *testing.T) {
	msgs := ParseTranscript(PlatformClaudeCode, goldenCaseByName(t, "snapshots").raw, nil)
	assistants := transcriptRole(msgs, RoleAssistant)
	require.Len(t, assistants, 2)
	assert.Equal(t, parseJSONLTime(at(5)), assistants[0].Time, "the first snapshot's time")
	assert.Equal(t, parseJSONLTime(at(8)), assistants[1].Time)

	queued := func(ts any) map[string]any {
		line := map[string]any{"type": "attachment", "uuid": "at1",
			"attachment": map[string]any{"type": "queued_command", "prompt": "also do X", "commandMode": "prompt"}}
		if ts != nil {
			line["timestamp"] = ts
		}
		return line
	}
	msgs = ParseTranscript(PlatformClaudeCode, jsonlBytes(t,
		userLine("u1", "/p", "main", "kick off"),
		queued(at(9)), queued(nil), queued("not a time"),
	), nil)
	require.Len(t, msgs, 4)
	assert.False(t, msgs[0].Time.IsZero())
	assert.Equal(t, parseJSONLTime(at(9)), msgs[1].Time)
	assert.True(t, msgs[1].Queued)
	assert.True(t, msgs[2].Time.IsZero(), "no recorded time")
	assert.True(t, msgs[3].Time.IsZero(), "an unreadable time is none")
	for _, m := range msgs {
		assert.False(t, m.Progress)
	}
}

// The phase and the time are for the viewer alone. The scanner and both
// exports give the same output whatever phase a message has, and neither
// field is serialized, so the goldens hold.
func TestProgressStaysOutOfOtherConsumers(t *testing.T) {
	rollout := func(phase any, set bool) []byte {
		return codexRollout(t, codexLegacy,
			codexUserEvent(at(0), "go"),
			codexPhased(at(1), "Looking at `main.go`.", phase, set),
			codexFunctionCallLine(t, at(2), "c1", "exec_command", map[string]any{"cmd": "ls"}),
			codexFunctionOutput(at(3), "c1", "listing"),
			codexPhased(at(4), "Done.", "final_answer", true))
	}
	plain := rollout(nil, false)
	scan := func(raw []byte) *ScanOutput {
		out, err := ScanSession(PlatformCodex, bytes.NewReader(raw))
		require.NoError(t, err)
		return out
	}
	for _, phase := range []any{"commentary", "final_answer", 7} {
		raw := rollout(phase, true)
		assert.Equal(t, scan(plain), scan(raw), "scanner, phase %v", phase)
		assert.Equal(t, RenderText(PlatformCodex, plain), RenderText(PlatformCodex, raw), "text export, phase %v", phase)
		assert.Equal(t, RenderMarkdown(PlatformCodex, plain), RenderMarkdown(PlatformCodex, raw), "Markdown export, phase %v", phase)
	}
	require.True(t, ParseTranscript(PlatformCodex, rollout("commentary", true), nil)[1].Progress)

	encoded, err := json.Marshal(TranscriptMessage{Role: RoleAssistant, Progress: true, Time: parseJSONLTime(at(1))})
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "Progress")
	assert.NotContains(t, string(encoded), "Time")
	encoded, err = json.Marshal(Entry{Kind: EntryAssistant, Commentary: true})
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "Commentary")
}
