package vault

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTranscriptCodeInput_BoundariesAndBytes(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		collapsed  bool
	}{
		{"empty", "", false},
		{"short escapes", "  text(\"quote\\\" and newline\\n\");\r\n", false},
		{"2000 bytes", strings.Repeat("x", 2000), false},
		{"2001 bytes", strings.Repeat("x", 2001), true},
		{"20 lines", strings.Repeat("x\n", 19) + "x", false},
		{"21 lines", strings.Repeat("x\n", 20) + "x", true},
		{"multibyte bytes", strings.Repeat("界", 667), true},
		{"pragma and escapes", "// @exec: {\"yield_time_ms\": 1000}\r\ntext(\"a\\nb\\\"c\");\r\n" + strings.Repeat("// padding\n", 21), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := codexRollout(t, codexPaginated, codexCustomToolCallLine(at(0), "code", "exec", tc.code))
			tr := decodeCodexRaw(t, raw)
			require.Len(t, tr.Entries, 1)
			call := tr.Entries[0].Parts[0].Call
			require.NotNil(t, call)
			assert.Equal(t, tc.code, call.CodeText)
			var input string
			require.NoError(t, json.Unmarshal(call.Input, &input))
			assert.Equal(t, tc.code, input)
			assert.Equal(t, "exec", call.Name)
			first, _, _ := strings.Cut(strings.TrimSpace(tc.code), "\n")
			wantSummary := "exec"
			if strings.TrimSpace(first) != "" {
				wantSummary += " " + strings.TrimSpace(first)
			}
			assert.Equal(t, wantSummary, call.Summary)
			msgs := transcriptMessages(tr, nil)
			if !tc.collapsed {
				require.Len(t, msgs, 1)
				assert.Equal(t, "→ "+wantSummary, msgs[0].Body)
				assert.False(t, msgs[0].SourceAnchor)
				return
			}
			require.Len(t, msgs, 2)
			assert.Equal(t, "→ exec · input", msgs[0].Body)
			assert.True(t, msgs[0].SourceAnchor)
			assert.Equal(t, TranscriptMessage{Role: RoleTool, Body: tc.code, SourceLine: 0,
				Collapsed: true, ToolSummary: "exec · input", Heading: "Tool input"}, msgs[1])
		})
	}
	for _, name := range []string{"apply_patch", "future_tool"} {
		t.Run(name+" has no executable metadata", func(t *testing.T) {
			tr := decodeCodexRaw(t, codexRollout(t, codexLegacy,
				codexCustomToolCallLine(at(0), "other", name, strings.Repeat("x", 2100))))
			assert.Empty(t, tr.Entries[0].Parts[0].Call.CodeText)
			assert.Len(t, transcriptMessages(tr, nil), 1)
		})
	}
	encoded, err := json.Marshal(ToolCall{})
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "CodeText")
	encoded, err = json.Marshal(TranscriptMessage{})
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "SourceAnchor")
}

func TestTranscriptCodeInput_OrderedDetails(t *testing.T) {
	codeA, codeB := strings.Repeat("a", 2001), strings.Repeat("b\n", 21)
	tr := &Transcript{Entries: []Entry{{Kind: EntryAssistant, LineIndex: 7, Parts: []Part{
		{Text: "before"},
		{Call: &ToolCall{Summary: "exec large A", CodeText: codeA}},
		{Text: "between"},
		{Call: &ToolCall{Launch: &Launch{Label: "sidecar"}}},
		{Call: &ToolCall{Summary: "exec short"}},
		{Call: &ToolCall{Summary: "exec large B", CodeText: codeB}},
		{Call: &ToolCall{Launch: &Launch{Label: "child", ChildUUID: "child-id"}}},
		{Text: "after"},
	}}}}
	msgs := transcriptMessages(tr, []string{"sidecar-id"})
	require.Len(t, msgs, 5)
	assert.Equal(t, "before\n→ exec · input\nbetween\n→ exec short\n→ exec · input\nafter", msgs[0].Body)
	assert.True(t, msgs[0].SourceAnchor)
	assert.Equal(t, codeA, msgs[1].Body)
	assert.Equal(t, RoleSubagent, msgs[2].Role)
	assert.Equal(t, "sidecar-id", msgs[2].AgentID, "input markers do not count as sidecars")
	assert.True(t, msgs[2].Openable)
	assert.Equal(t, codeB, msgs[3].Body)
	assert.Equal(t, "child-id", msgs[4].ChildUUID)
	assert.True(t, msgs[4].Openable)
	require.Len(t, msgs[0].Parts, 8)
	for i, want := range []string{"before", "→ exec · input", "between", "", "→ exec short", "→ exec · input", "", "after"} {
		part := msgs[0].Parts[i]
		assert.Equal(t, want, msgs[0].Body[part.Start:part.End])
		assert.Equal(t, []int{0, 1, 0, 2, 0, 3, 4, 0}[i], part.Detail)
		assert.Equal(t, 7, part.Line)
	}
	for i, msg := range msgs {
		assert.Equal(t, 7, msg.SourceLine)
		assert.Equal(t, i == 0, msg.SourceAnchor)
	}
}

func TestTranscriptCallLines(t *testing.T) {
	a := codexCustomToolCallLine(at(0), "same", "exec", "text(1)")
	b := codexFunctionCallLine(t, at(2), "same", "exec_command", map[string]any{"cmd": "echo two"})
	web := codexWebSearchCallLine(at(3), map[string]any{"type": "search", "query": "three"})
	event := legacyChangeEvent(at(1), "event", true, "completed")
	raw := codexRollout(t, codexLegacy, a, event, b, web)
	tr := decodeCodexRaw(t, raw)
	require.Len(t, tr.Entries, 2)
	require.Len(t, tr.Entries[0].Parts, 3)
	msgs := transcriptMessages(tr, nil)
	require.Len(t, msgs, 2)
	require.Len(t, msgs[0].Parts, 3)
	for i, line := range []int{0, 2, 3} {
		call := tr.Entries[0].Parts[i].Call
		require.NotNil(t, call.PhysicalLine)
		assert.Equal(t, line, *call.PhysicalLine)
		part := msgs[0].Parts[i]
		assert.Equal(t, line, part.Line)
		assert.Equal(t, call.Name, part.Name)
		assert.Equal(t, call.ID, part.ID)
		assert.Equal(t, "→ "+call.Summary, msgs[0].Body[part.Start:part.End])
	}
	assert.Equal(t, 0, msgs[0].SourceLine)
	assert.Equal(t, 1, msgs[1].SourceLine)
	assert.NotContains(t, string(marshalGolden(t, msgs)), "Parts")
	assert.NotContains(t, string(marshalGolden(t, tr)), "PhysicalLine")
	without := codexRollout(t, codexLegacy, a, b, web)
	assert.Equal(t, codexCompatibilityOutputs(t, without), codexCompatibilityOutputs(t, raw))
}

func TestTranscriptCodeInput_OutputAliases(t *testing.T) {
	for _, tc := range []struct {
		name, id, body     string
		collapsed, aliased bool
	}{
		{"inline", "call-code", "complete output", false, true},
		{"collapsed", "call-code", strings.Repeat("output\n", 21), true, true},
		{"nested ID independent", "exec-patch", "nested result", false, false},
		{"missing ID", "", "unidentified", false, false},
		{"unknown ID", "unknown", "unmatched", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const summary = "exec original shared summary"
			// Result deliberately precedes the call: aliases are whole-transcript.
			tr := &Transcript{Entries: []Entry{
				{Kind: EntryToolResult, CallID: tc.id, CallName: "exec", CallSummary: summary, Body: tc.body},
				{Kind: EntryAssistant, Parts: []Part{{Call: &ToolCall{ID: "call-code", Summary: summary, CodeText: strings.Repeat("x", 2001)}}}},
			}}
			msg := transcriptMessages(tr, nil)[0]
			want := summary
			if tc.aliased {
				want = "exec · output"
			}
			assert.Equal(t, tc.collapsed, msg.Collapsed)
			if tc.collapsed {
				assert.Equal(t, want, msg.ToolSummary)
				assert.Equal(t, tc.body, msg.Body)
			} else {
				assert.Equal(t, want+"\n"+tc.body, msg.Body)
			}
			assert.Equal(t, summary, tr.Entries[0].CallSummary, "viewer never mutates shared summaries")
		})
	}
}

func TestTranscriptCodeInput_WrappedEdit(t *testing.T) {
	tr := decodeCodexRaw(t, codexEditCompatibilityCases(t)[0].raw)
	msgs := transcriptMessages(tr, nil)
	var inputs, edits, outputs int
	for _, m := range msgs {
		switch {
		case m.Heading == "Tool input":
			inputs++
			assert.Equal(t, tr.Entries[1].Parts[1].Call.CodeText, m.Body)
		case m.Heading == "File changes · completed":
			edits++
			assert.Equal(t, "4 files changed (+23 −14)", m.ToolSummary)
		case strings.HasPrefix(m.Body, "exec · output\n"):
			outputs++
		default:
			assert.NotContains(t, m.Body, "const edit = await")
		}
	}
	assert.Equal(t, 1, inputs)
	assert.Equal(t, 1, edits)
	assert.Equal(t, 1, outputs)
}

func BenchmarkExecutableInputThreshold(b *testing.B) {
	for _, tc := range []struct{ name, body string }{
		{"short", "text('example');"},
		{"21-lines", strings.Repeat("// context\n", 20)},
		{"4-KiB", strings.Repeat("x", 4<<10)},
		{"4-MiB", strings.Repeat("x", 4<<20)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				overCollapseThreshold(tc.body)
			}
		})
	}
}

// A boundary between text parts becomes a paragraph only outside a fenced or
// lazy block. Fence structure the line scan cannot resolve keeps the original
// single newline for the rest of the message.
func TestProseBoundary(t *testing.T) {
	for _, tc := range []struct {
		name      string
		parts     []string
		paragraph bool // promotion of the last part
	}{
		{"ordinary prose", []string{"First.", "Second."}, true},
		{"list continuation", []string{"- first", "- second"}, false},
		{"open fence", []string{"```\ncode a", "code b\n```"}, false},
		{"closed fence", []string{"```\ncode\n```", "After."}, true},
		{"closer with trailing spaces", []string{"```\ncode\n```  ", "After."}, true},
		{"carriage returns", []string{"```\r\ncode\r\n```\r", "After."}, true},
		{"indented literal fence", []string{"```\n    ```\ncode a", "code b\n```"}, false},
		{"tab-indented literal fence", []string{"~~~\n\t~~~\ncode a", "code b\n~~~"}, false},
		{"no-break space is not indentation", []string{"```\n\u00a0```\ncode a", "code b\n```"}, false},
		{"closer indented up to three", []string{"```\ncode\n   ```", "After."}, true},
		{"shorter run inside a longer fence", []string{"````\n```\ncode", "more\n````"}, false},
		{"nested fence closes at its own indent", []string{"- item\n    ```\n    code\n    ```\n\nDone.", "After."}, true},
		{"nested closer behind a tab stop", []string{"- item\n    ```\n    code\n  \t```\n\nDone.", "After."}, true},
		{"nested fence keeps deeper literal", []string{"- item\n    ```\n        ```\n    code", "more"}, false},
		{"nested closer between the two rules", []string{"- item\n\n    ```\n    a\n     ```\n\n    ```\n  b", "  c\n    ```"}, false},
		{"fence after a list marker", []string{"- ```\n  a\n\n  b", "  c\n  ```"}, false},
		{"uncertainty lasts for the message", []string{"> ```\n> a\n> ```\n\nDone.", "After.", "Last."}, false},
		{"later uncertainty keeps the boundary before it", []string{"First.", "Second.\n\n> ~~~\n> example\n> ~~~"}, true},
		{"later uncertainty stops the boundary after it", []string{"First.", "Second.\n\n> ~~~\n> example\n> ~~~", "Third."}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b proseBoundary
			var got bool
			for _, part := range tc.parts {
				got = b.add(part)
			}
			assert.Equal(t, tc.paragraph, got)
		})
	}
}

// A call without a summary has no bytes in the canonical body. It keeps its
// place and identity among the parts without separating the prose around it.
func TestTranscriptSilentCall(t *testing.T) {
	line := 4
	tr := &Transcript{Entries: []Entry{
		{Kind: EntryAssistant, LineIndex: 3, Parts: []Part{
			{Text: "Before."},
			{Call: &ToolCall{ID: "quiet", PhysicalLine: &line}},
			{Text: "After."},
			{Call: &ToolCall{Name: "Bash", Summary: "Bash ls"}},
		}},
		{Kind: EntryAssistant, LineIndex: 5, Parts: []Part{{Call: &ToolCall{ID: "alone"}}}},
	}}
	msgs := transcriptMessages(tr, nil)
	require.Len(t, msgs, 1, "a call-only entry without a summary still has no message")
	m := msgs[0]
	assert.Equal(t, "Before.\nAfter.\n→ Bash ls", m.Body)
	require.Len(t, m.Parts, 4)
	quiet := m.Parts[1]
	assert.True(t, quiet.Silent())
	assert.Equal(t, "quiet", quiet.ID)
	assert.Equal(t, 4, quiet.Line)
	assert.Equal(t, len("Before."), quiet.Start)
	assert.Empty(t, quiet.CallText(m.Body))
	assert.True(t, m.Parts[2].Paragraph, "the silent call does not hide the paragraph boundary")
	assert.Equal(t, "After.", m.Body[m.Parts[2].Start:m.Parts[2].End])
	assert.False(t, m.Parts[3].Silent())
	assert.Equal(t, "→ Bash ls", m.Body[m.Parts[3].Start:m.Parts[3].End])
	assert.Equal(t, "Bash ls", m.Parts[3].CallText(m.Body))
}
