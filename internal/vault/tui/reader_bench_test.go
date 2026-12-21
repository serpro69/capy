package tui

import (
	"crypto/sha256"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// Freeze the wire inputs independently of decoder output and display choices.
// Count each payload before encoding, including patch lines but excluding
// envelope fields, IDs, path metadata and exit status.
func readerFixture(t *testing.T, platform vault.Platform) []byte {
	t.Helper()
	var records []map[string]any
	var lines int
	payload := func(text string) string {
		lines += strings.Count(text, "\n") + 1
		return text
	}
	if platform == vault.PlatformCodex {
		records = append(records, codexSessionMeta(codexParentID, ""))
	}
	for i := range 100 {
		id := fmt.Sprintf("run-%03d", i)
		edit := fmt.Sprintf("edit-%03d", i)
		path := fmt.Sprintf("/p/file-%03d", i)
		prompt := payload("Check the tests again.")
		progress := payload("Checking the current results.")
		command := payload("go test ./pkg/" + id)
		result := payload(strings.Repeat("package passed\n", 23) + id)
		var proseLines int
		switch platform {
		case vault.PlatformClaudeCode:
			proseLines = 59
			records = append(records,
				userLine(prompt),
				assistantLine(id, []map[string]any{textBlock(progress), bashUse(id, command)}),
				toolResultFor(id, result),
				map[string]any{"type": "attachment", "attachment": map[string]any{
					"type": "queued_command", "commandMode": "prompt", "prompt": payload("Update the status too.")}},
				assistantLine(edit, []map[string]any{{"type": "tool_use", "id": edit, "name": "Edit",
					"input": map[string]any{"file_path": path, "old_string": payload("before"), "new_string": payload("after")}}}),
			)
			out := toolResultFor(edit, payload("Updated "+path))
			out["toolUseResult"] = map[string]any{"filePath": path, "structuredPatch": []map[string]any{{
				"oldStart": 1, "oldLines": 1, "newStart": 1, "newLines": 1,
				"lines": []string{payload("-before"), payload("+after")},
			}}}
			records = append(records, out)
		case vault.PlatformCodex:
			proseLines = 56
			comment := codexAssistantLine(progress)
			comment["payload"].(map[string]any)["phase"] = "commentary"
			// An edit separates two calls attached to one assistant entry.
			// The second patch succeeds without a corresponding event.
			records = append(records,
				codexHumanLine(prompt), comment,
				codexEnv("response_item", map[string]any{"type": "custom_tool_call",
					"name": "exec", "call_id": id, "input": command}),
				codexEnv("event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
					"type": "FileChange", "id": "change-" + id, "status": "completed",
					"changes": map[string]any{path: map[string]any{"type": "update",
						"unified_diff": payload("@@ -1 +1 @@\n-before\n+after")}}}}),
				codexEnv("response_item", map[string]any{"type": "custom_tool_call", "name": "apply_patch",
					"call_id": edit, "input": payload("*** Begin Patch\n*** Add File: " + path + ".txt\n+added\n*** End Patch")}),
				codexEnv("response_item", map[string]any{"type": "custom_tool_call_output", "call_id": id, "output": result}),
				codexEnv("response_item", map[string]any{"type": "custom_tool_call_output", "call_id": edit,
					"output": fmt.Sprintf(`{"output":%q,"metadata":{"exit_code":0}}`, payload("Success. Updated the following files:\nA "+path+".txt"))}),
			)
		}

		// Complete each 100-line turn with a Markdown answer.
		answer := payload("| Test | Result |\n| --- | --- |\n| " + id + " | passed |\n\n```go\nprintln(42)\n```\n" +
			strings.Repeat("Review **changes** in 界 and é before the next test.\n", proseLines) + "Done.")
		if platform == vault.PlatformCodex {
			records = append(records, codexAssistantLine(answer))
		} else {
			records = append(records, assistantLine("answer-"+id, []map[string]any{textBlock(answer)}))
		}
	}
	raw := jsonlLines(t, records...)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	t.Logf("logical=%d records=%d bytes=%d sha256=%s", lines, len(records), len(raw), digest)
	want := map[vault.Platform]struct {
		records, bytes int
		digest         string
	}{
		vault.PlatformClaudeCode: {700, 526300, "1f2f41a49d79dd5d6765d2403377a1aafc6d79ba1985c97022777a4a62f2d51b"},
		vault.PlatformCodex:      {801, 518823, "5ed582bd47eb0c36e0c9506e3214ae5b166bb4d7702ac0f0e43e0e6466fa329d"},
	}[platform]
	if lines != 10_000 || len(records) != want.records || len(raw) != want.bytes || digest != want.digest {
		t.Fatal("reader fixture changed")
	}
	return raw
}

func TestReaderFixture(t *testing.T) {
	for _, platform := range []vault.Platform{vault.PlatformClaudeCode, vault.PlatformCodex} {
		t.Run(platform.DisplayName(), func(t *testing.T) {
			raw := readerFixture(t, platform)
			messages := vault.ParseTranscript(platform, raw, nil)
			bodies, summaries, queued, diffs := 0, 0, 0, 0
			for _, m := range messages {
				if m.Body != "" {
					bodies++
				}
				if m.ToolSummary != "" {
					summaries++
				}
				if m.Queued {
					queued++
				}
				if m.Diff {
					diffs++
				}
			}
			t.Logf("messages=%d bodies=%d summaries=%d queued=%d diffs=%d", len(messages), bodies, summaries, queued, diffs)
			if platform == vault.PlatformClaudeCode && (queued != 100 || diffs != 100) ||
				platform == vault.PlatformCodex && diffs != 200 {
				t.Fatal("missing queued prompts or edits")
			}
		})
	}
}

func TestReaderFocusLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		layout := m.viewer.active
		if len(layout.markers) < 100 {
			t.Fatal("not enough focus targets")
		}
		pos := 0
		measureFindLatency(t, "focus", func() time.Duration {
			next, cmd := m.Update(keyMsg("]"))
			if cmd != nil {
				t.Fatal("focus scheduled unexpected work")
			}
			m = next.(Model)
			screen := m.View()
			row := layout.rowForMarker(pos)
			want := strings.Replace(ansi.Strip(layout.rows[row]), "▸", "▶", 1)
			if m.viewer.focusedMarker != pos || !m.viewer.focusedMarkerVisible() ||
				!strings.Contains(ansi.Strip(strings.Split(screen, "\n")[1+row-m.viewer.vp.YOffset]), want) {
				t.Fatalf("wrong focus or painted row for marker %d", pos)
			}
			pos++
			return 0
		})
	})
}

func TestReaderScrollLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		rows := m.viewer.active.rows
		step := m.viewer.vp.Height / 2
		top := 0
		measureFindLatency(t, "scroll", func() time.Duration {
			next, cmd := m.Update(keyMsg("pgdown"))
			if cmd != nil {
				t.Fatal("scroll scheduled unexpected work")
			}
			m = next.(Model)
			screen := strings.Split(m.View(), "\n")
			top += step
			if m.viewer.vp.YOffset != top || m.viewer.focusedMarker != -1 ||
				strings.TrimSpace(ansi.Strip(screen[1])) != strings.TrimSpace(ansi.Strip(rows[top])) {
				t.Fatalf("wrong scroll position or painted row at %d", top)
			}
			return 0
		})
	})
}

func readerLatency(t *testing.T, measure func(*testing.T, Model)) {
	t.Helper()
	if os.Getenv("CAPY_FIND_BENCH") != "1" {
		t.Skip("opt-in reference workload: CAPY_FIND_BENCH=1")
	}
	t.Logf("terminal=100x30 Go=%s %s/%s GOMAXPROCS=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
	for _, platform := range []vault.Platform{vault.PlatformClaudeCode, vault.PlatformCodex} {
		t.Run(platform.DisplayName(), func(t *testing.T) {
			m, err := newModel(t.Context(), &stubStore{}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			m.width, m.height, m.mode = 100, 30, modeView
			m = m.layoutSubmodels()
			m.viewer = m.viewer.loadSession(vault.Session{UUID: "reader", Platform: platform, RawJSONL: readerFixture(t, platform)}, nil)
			m = m.assignFindEpoch()
			_ = m.View()
			layout := m.viewer.active
			t.Logf("rows=%d markers=%d", len(layout.rows), len(layout.markers))
			measure(t, m)
		})
	}
}
