package tui

import (
	"bytes"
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
		m = showTools(m) // every marker of the frozen workload, as before tools could be hidden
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
		m = showTools(m) // the rows of the frozen workload, as before tools could be hidden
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
			measure(t, readerModel(t, platform, readerFixture(t, platform)))
		})
	}
}

func readerModel(t *testing.T, platform vault.Platform, raw []byte) Model {
	t.Helper()
	m, err := newModel(t.Context(), &stubStore{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	m.width, m.height, m.mode = 100, 30, modeView
	m = m.layoutSubmodels()
	m.viewer = m.viewer.loadSession(vault.Session{UUID: "reader", Platform: platform, RawJSONL: raw}, nil)
	m = m.assignFindEpoch()
	_ = m.View()
	layout := m.viewer.active
	t.Logf("rows=%d markers=%d", len(layout.rows), len(layout.markers))
	return m
}

// A reader opens with tools hidden. The cycle shows and hides every call,
// input and result of the frozen workload from the middle of the transcript,
// and a search then steps through hits that each lie in another hidden call.
func TestReaderToolsLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		hidden := m.viewer.active
		if hidden.shown != (visibility{}) || strings.Contains(ansi.Strip(hidden.content()), "→") {
			t.Fatal("the opening shows tool activity")
		}
		m.viewer.vp.SetYOffset(len(hidden.rows) / 2)
		reading := m.viewer.findReadingAnchor()
		top := strings.TrimSpace(ansi.Strip(hidden.rows[m.viewer.vp.YOffset]))
		// A cycle reuses the rows both modes show and renders the tool rows
		// again whenever it shows them, so the first reveal is no different. It
		// is logged on its own to show that.
		start := time.Now()
		next, _ := m.Update(keyMsg("t"))
		m = next.(Model)
		screen := strings.Split(m.View(), "\n")
		first := time.Since(start)
		full := m.viewer.active
		t.Logf("%-22s n=1   first=%8.3fms rows=%d→%d markers=%d→%d", "tools/cycle first", float64(first)/float64(time.Millisecond),
			len(hidden.rows), len(full.rows), len(hidden.markers), len(full.markers))
		// Each turn has two calls and one collapsed result, at least.
		if len(full.markers) != len(hidden.markers)+100 || len(full.rows) < len(hidden.rows)+300 || m.viewer.findReadingAnchor() != reading ||
			strings.TrimSpace(ansi.Strip(screen[1])) != top || first > 100*time.Millisecond {
			t.Fatalf("first reveal took %v or shows the wrong rows or reading position", first)
		}
		next, _ = m.Update(keyMsg("t"))
		m = next.(Model)
		measureFindLatency(t, "tools/cycle", func() time.Duration {
			next, cmd := m.Update(keyMsg("t"))
			if cmd != nil {
				t.Fatal("the cycle scheduled unexpected work")
			}
			m = next.(Model)
			screen := strings.Split(m.View(), "\n")
			want := hidden
			if m.prefs.tools == toolsFull {
				want = full
			}
			if len(m.viewer.active.rows) != len(want.rows) || len(m.viewer.active.markers) != len(want.markers) ||
				m.viewer.findReadingAnchor() != reading || strings.TrimSpace(ansi.Strip(screen[1])) != top {
				t.Fatalf("wrong rows or reading position in mode %q", m.prefs.tools.label())
			}
			return 0
		})
		if m.prefs.tools != toolsHidden {
			t.Fatal("an even number of steps must end hidden")
		}

		// The arrow is part of the canonical body, so only the calls match.
		start = time.Now()
		m = findLatencyQuery(t, m, "→ "+map[vault.Platform]string{vault.PlatformClaudeCode: "Bash", vault.PlatformCodex: "exec"}[m.viewer.platform()]+" go test")
		first = time.Since(start)
		t.Logf("%-22s n=1   first=%8.3fms (open, edit and commit)", "find/hidden-call first", float64(first)/float64(time.Millisecond))
		if len(m.viewer.find.view.hits) != 100 || first > 100*time.Millisecond {
			t.Fatalf("hits = %d, want one a call; first reveal took %v", len(m.viewer.find.view.hits), first)
		}
		revealed := func() bool {
			v := m.viewer
			position := selectedFindPosition(t, v)
			msg := v.active.messages[position.message]
			part := partAt(msg.Parts, position.offset)
			return part >= 0 && msg.Parts[part].Call && v.active.shown.reveal == (reveal{message: position.message, part: part + 1, active: true}) &&
				len(v.parents) == 0 && strings.Contains(ansi.Strip(m.View()), " go test]")
		}
		rows := len(m.viewer.active.rows)
		if !revealed() || strings.Count(ansi.Strip(m.viewer.active.content()), "→") != 1 {
			t.Fatal("the first hidden call is not the only one revealed")
		}
		measureFindLatency(t, "find/hidden-call-step", func() time.Duration {
			m = stepFindLatency(t, m, keyMsg("n"))
			if !revealed() || len(m.viewer.active.rows) != rows {
				t.Fatal("the selected hidden call is not the only one revealed")
			}
			return 0
		})
	})
}

// The frozen inputs decode no system message, and Codex has none to decode.
// This companion adds one Claude away summary after each queued prompt, so the
// s preference and a search step onto a hidden message have rows to change.
func readerSystemFixture(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	notes := 0
	for line := range bytes.Lines(readerFixture(t, vault.PlatformClaudeCode)) {
		out.Write(line)
		if bytes.Contains(line, []byte(`"queued_command"`)) {
			out.Write(jsonlLines(t, systemLine(fmt.Sprintf("Away summary %03d: the tests kept running.", notes))))
			notes++
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(out.Bytes()))
	t.Logf("system records=%d bytes=%d sha256=%s", notes, out.Len(), digest)
	if notes != 100 || out.Len() != 539500 || digest != "9da9397c1ef2df20d29698d62604375e765c7b454c8a983811a54423648c8f78" {
		t.Fatal("reader system fixture changed")
	}
	return out.Bytes()
}

func TestReaderSystemFilterLatency(t *testing.T) {
	if os.Getenv("CAPY_FIND_BENCH") != "1" {
		t.Skip("opt-in reference workload: CAPY_FIND_BENCH=1")
	}
	t.Logf("terminal=100x30 Go=%s %s/%s GOMAXPROCS=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
	m := readerModel(t, vault.PlatformClaudeCode, readerSystemFixture(t))
	hidden := len(m.viewer.active.rows)
	// Read from the middle, where half of the system rows shift the window.
	m.viewer.vp.SetYOffset(hidden / 2)
	reading := m.viewer.findReadingAnchor()
	top := strings.TrimSpace(ansi.Strip(m.viewer.active.rows[m.viewer.vp.YOffset]))
	// A toggle reuses the rows both filters show and renders the system
	// messages again whenever it shows them. Nothing is cached across toggles,
	// so the first reveal is logged on its own only to show that.
	start := time.Now()
	next, _ := m.Update(keyMsg("s"))
	m = next.(Model)
	screen := strings.Split(m.View(), "\n")
	first := time.Since(start)
	t.Logf("%-22s n=1   first=%8.3fms", "filter/system first", float64(first)/float64(time.Millisecond))
	if len(m.viewer.active.rows) != hidden+300 || m.viewer.findReadingAnchor() != reading ||
		strings.TrimSpace(ansi.Strip(screen[1])) != top || first > 100*time.Millisecond {
		t.Fatalf("first reveal took %v or shows the wrong rows or reading position", first)
	}
	next, _ = m.Update(keyMsg("s"))
	m = next.(Model)
	measureFindLatency(t, "filter/system", func() time.Duration {
		next, cmd := m.Update(keyMsg("s"))
		if cmd != nil {
			t.Fatal("filter scheduled unexpected work")
		}
		m = next.(Model)
		screen := strings.Split(m.View(), "\n")
		rows := hidden
		if m.prefs.system {
			rows += 300 // a header, one body row and a separator each
		}
		if len(m.viewer.active.rows) != rows || m.viewer.findReadingAnchor() != reading ||
			strings.TrimSpace(ansi.Strip(screen[1])) != top {
			t.Fatalf("wrong rows or reading position with system=%v", m.prefs.system)
		}
		return 0
	})
	if m.prefs.system {
		t.Fatal("an even number of toggles must end hidden")
	}

	// Each step selects a hit in another hidden message and replaces the reveal.
	// The commit before it is the first reveal of this view.
	start = time.Now()
	m = findLatencyQuery(t, m, "Away summary")
	first = time.Since(start)
	t.Logf("%-22s n=1   first=%8.3fms (open, edit and commit)", "find/hidden first", float64(first)/float64(time.Millisecond))
	if len(m.viewer.find.view.hits) != 100 || first > 100*time.Millisecond {
		t.Fatalf("hits = %d, want one a system message; first reveal took %v", len(m.viewer.find.view.hits), first)
	}
	if position := selectedFindPosition(t, m.viewer); m.viewer.active.messages[position.message].Role != vault.RoleSystem ||
		m.viewer.active.shown.reveal != (reveal{message: position.message, active: true}) || !strings.Contains(ansi.Strip(m.View()), "[Away summary]") {
		t.Fatal("the first hidden occurrence is not revealed")
	}
	measureFindLatency(t, "find/hidden-step", func() time.Duration {
		m = stepFindLatency(t, m, keyMsg("n"))
		v := m.viewer
		position := selectedFindPosition(t, v)
		if v.active.messages[position.message].Role != vault.RoleSystem ||
			v.active.shown.reveal != (reveal{message: position.message, active: true}) ||
			len(v.active.rows) != len(v.find.view.ownerProjection.rows) || !strings.Contains(ansi.Strip(m.View()), "[Away summary]") {
			t.Fatal("the selected hidden occurrence is not the one revealed")
		}
		return 0
	})

	// A change of preference during the committed search is prepared by the
	// worker and keeps the selected occurrence and the reading row.
	position, reading := selectedFindPosition(t, m.viewer), m.viewer.findReadingAnchor()
	plain := len(m.viewer.active.rows)
	measureFindLatency(t, "find/filter-system", func() time.Duration {
		m = stepFindLatency(t, m, keyMsg("s"))
		v := m.viewer
		rows := plain
		if m.prefs.system {
			rows += 99 * 3 // every other note: a header, its one line and a separator
		}
		if v.appliedPrefs() != m.prefs || len(v.active.rows) != rows || selectedFindPosition(t, v) != position ||
			v.findReadingAnchor() != reading || !strings.Contains(ansi.Strip(m.View()), "[Away summary]") {
			t.Fatalf("wrong rows, selection or reading position with system=%v", m.prefs.system)
		}
		return 0
	})
}

// A global result opens through the root, which loads the session before it
// jumps. That load is an initial opening, which has no interaction limit until
// layouts are prepared away from Update, so it is recorded through root Update
// and View beside the list opening of the same session, which jumps nowhere.
// The jump itself is held to the limit on the loaded frame the root gives it.
func TestReaderJumpLatency(t *testing.T) {
	if os.Getenv("CAPY_FIND_BENCH") != "1" {
		t.Skip("opt-in reference workload: CAPY_FIND_BENCH=1")
	}
	t.Logf("terminal=100x30 Go=%s %s/%s GOMAXPROCS=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
	sess := vault.Session{UUID: "reader", Platform: vault.PlatformClaudeCode, RawJSONL: readerSystemFixture(t)}
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
	listed, err := newModel(t.Context(), st, Options{})
	if err != nil {
		t.Fatal(err)
	}
	listed.width, listed.height = 100, 30
	listed = listed.layoutSubmodels()
	open := func(from Model) Model {
		next, _ := from.Update(keyMsg("enter"))
		m := next.(Model)
		if m.mode != modeView || m.viewer.sess.UUID != sess.UUID {
			t.Fatal("the session did not open")
		}
		return m
	}
	m := open(listed)
	loaded := m.viewer
	var notes, results []int
	for i, msg := range loaded.active.messages {
		switch {
		case msg.Role == vault.RoleSystem:
			notes = append(notes, i)
		case msg.Role == vault.RoleTool && msg.Collapsed && !msg.Edit:
			results = append(results, i)
		}
	}
	if len(notes) != 100 || len(results) != 100 {
		t.Fatalf("notes = %d, collapsed results = %d, want 100 each", len(notes), len(results))
	}
	shows := func(m Model, sample int, detail bool) bool {
		v, screen := m.viewer, ansi.Strip(m.View())
		if detail {
			i := results[sample]
			return v.target.kind == viewerTargetTool && v.target.origin.message == i && len(v.parents) == 1 &&
				strings.Contains(screen, fmt.Sprintf("run-%03d", sample))
		}
		i := notes[sample]
		return v.target.kind == viewerTargetMain && v.reveal == (reveal{message: i, active: true}) &&
			v.vp.YOffset == v.active.msgRowStart[i] && strings.Contains(screen, fmt.Sprintf("Away summary %03d", sample))
	}
	classes := []struct {
		name     string
		messages []int
		detail   bool
	}{{"hidden", notes, false}, {"detail", results, true}}

	observeLatency(t, "open/list", func() time.Duration {
		if v := open(listed).viewer; v.target.kind != viewerTargetMain || v.reveal.active || v.vp.YOffset != 0 {
			t.Fatal("a list opening jumped")
		}
		return 0
	})
	searching := listed
	searching.mode = modeSearch
	for _, class := range classes {
		sample := 0
		observeLatency(t, "open/result-"+class.name, func() time.Duration {
			from := searching
			hit := vault.SearchResult{SessionUUID: sess.UUID, LineIndex: loaded.active.messages[class.messages[sample]].SourceLine}
			from.search, _ = from.search.Update(searchResultsMsg{seq: from.search.seq, results: []vault.SearchResult{hit}})
			start := time.Now()
			m := open(from)
			ok := shows(m, sample, class.detail)
			elapsed := time.Since(start)
			if !ok || m.prevMode != modeSearch {
				t.Fatalf("result %d opened through the root shows the wrong place", sample)
			}
			sample++
			return elapsed
		})
	}
	for _, class := range classes {
		sample := 0
		measureFindLatency(t, "jump/"+class.name, func() time.Duration {
			m.viewer = loaded.jumpTo("", loaded.active.messages[class.messages[sample]].SourceLine)
			if !shows(m, sample, class.detail) {
				t.Fatalf("result %d does not show its place", sample)
			}
			sample++
			return 0
		})
	}
}
