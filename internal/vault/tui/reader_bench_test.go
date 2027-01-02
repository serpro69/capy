package tui

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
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

// endsInTime matches the recorded time that ends the first row of an assistant
// message, after the blank cells that separate it from the text.
var endsInTime = regexp.MustCompile(` {2,}\d\d:\d\d$`)

// ownText is the text of a painted row without what the reader paints beside
// it: the side borders of a prompt, the cue of an assistant message and the
// time that ends its row. A border row of a prompt is returned as it is.
func ownText(painted string) string {
	text := strings.TrimSpace(ansi.Strip(painted))
	if strings.HasPrefix(text, "╭") || strings.HasPrefix(text, "╰") {
		return text
	}
	text = strings.TrimSuffix(strings.TrimPrefix(text, "│"), "│")
	for _, glyph := range []string{glyphAnswer, glyphProgress} {
		text = strings.TrimPrefix(text, glyph+" ")
	}
	return strings.TrimSpace(endsInTime.ReplaceAllString(strings.TrimSpace(text), ""))
}

// shownRow is a prepared row as the window shows it: a table's with the blanks
// between its cells.
func shownRow(layout renderedTranscript, row int) string {
	if region := layout.wideAt(row); region >= 0 && layout.wide[region].gaps {
		return drawn(layout.rows[row])
	}
	return ansi.Strip(layout.rows[row])
}

func TestReaderScrollLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		m = showTools(m) // the rows of the frozen workload, as before tools could be hidden
		layout := m.viewer.active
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
				ownText(screen[1]) != strings.TrimSpace(shownRow(layout, top)) {
				t.Fatalf("wrong scroll position or painted row at %d", top)
			}
			return 0
		})
	})
}

// A wheel step over the transcript, the outline and the help. Terminals send
// them in bursts, so each has to keep up by itself.
func TestReaderWheelLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		step := func(m Model, msg tea.MouseMsg) Model {
			t.Helper()
			next, cmd := m.Update(msg)
			if cmd != nil {
				t.Fatal("a wheel step scheduled unexpected work")
			}
			return next.(Model)
		}
		m = showTools(m)
		transcript, row := m, 0
		measureFindLatency(t, "wheel/transcript", func() time.Duration {
			transcript, row = step(transcript, wheelDown), row+wheelStep
			screen := strings.Split(transcript.View(), "\n")
			if transcript.viewer.vp.YOffset != row || transcript.viewer.focusedMarker != -1 ||
				ownText(screen[1]) != strings.TrimSpace(shownRow(m.viewer.active, row)) {
				t.Fatalf("wrong scroll position or painted row: %d, want %d", transcript.viewer.vp.YOffset, row)
			}
			return 0
		})
		open := func(key string) Model {
			next, _ := m.Update(keyMsg(key))
			return next.(Model)
		}
		// Each goes down to its end and back up.
		outline, at, last, msg := open("o"), 0, len(m.viewer.targets.prompts)-1, wheelDown
		measureFindLatency(t, "wheel/outline", func() time.Duration {
			if at == last {
				msg = wheelUp
			} else if at == 0 {
				msg = wheelDown
			}
			outline, at = step(outline, msg), max(0, min(at+wheelRows(msg), last))
			if screen := ansi.Strip(outline.View()); !strings.Contains(screen, fmt.Sprintf("> %3d  ", at+1)) {
				t.Fatalf("prompt %d is not highlighted:\n%s", at+1, screen)
			}
			return 0
		})
		help := open("?")
		rows := help.viewer.helpRows()
		at, last, msg = 0, len(rows)-(help.viewer.height-helpChromeRows), wheelDown
		measureFindLatency(t, "wheel/help", func() time.Duration {
			if at == last {
				msg = wheelUp
			} else if at == 0 {
				msg = wheelDown
			}
			help, at = step(help, msg), max(0, min(at+wheelRows(msg), last))
			if screen := strings.Split(help.View(), "\n"); screen[1] != rows[at] {
				t.Fatalf("the help starts on %q, want row %d", screen[1], at)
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
	m = finishReaderLayout(t, m)
	layout := m.viewer.active
	t.Logf("rows=%d markers=%d", len(layout.rows), len(layout.markers))
	return m
}

// finishReaderLayout runs the reflow the scheduler has for the viewer's rows
// to its end, as the program does after the message that made them stale: an
// opening, a new width or newly shown Markdown.
func finishReaderLayout(t *testing.T, m Model) Model {
	t.Helper()
	output := make(chan findResultMsg, 8)
	var cmd tea.Cmd
	m.viewer, cmd = m.viewer.nextFindCommand()
	submitFindLatency(t, cmd, output)
	m = finishFindLatency(t, m, output, func(cmd tea.Cmd) { submitFindLatency(t, cmd, output) })
	if m.viewer.layoutStale() {
		t.Fatal("the reader's rows are not the ones it wants")
	}
	return m
}

// A reader opens with tools hidden. The cycle groups, shows and hides every
// call, input and result of the frozen workload from the middle of the
// transcript. A group is then opened and closed in place, and a search steps
// through hits that each lie in another hidden call.
func TestReaderToolsLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		hidden := m.viewer.active
		if hidden.shown != (visibility{}) || strings.Contains(ansi.Strip(hidden.content()), "→") {
			t.Fatal("the opening shows tool activity")
		}
		m.viewer.vp.SetYOffset(len(hidden.rows) / 2)
		reading := m.viewer.findReadingAnchor()
		top := strings.TrimSpace(ansi.Strip(hidden.rows[m.viewer.vp.YOffset]))
		// A cycle reuses the rows the modes share and renders the headers and
		// the tool rows again whenever it shows them, so a first reveal is no
		// different. Each is logged on its own to show that.
		first := func(name string) (renderedTranscript, time.Duration) {
			start := time.Now()
			next, _ := m.Update(keyMsg("t"))
			m = next.(Model)
			screen := strings.Split(m.View(), "\n")
			took := time.Since(start)
			shown := m.viewer.active
			t.Logf("%-22s n=1   first=%8.3fms rows=%d→%d markers=%d→%d", name, float64(took)/float64(time.Millisecond),
				len(hidden.rows), len(shown.rows), len(hidden.markers), len(shown.markers))
			if m.viewer.findReadingAnchor() != reading || ownText(screen[1]) != top || took > 100*time.Millisecond {
				t.Fatalf("%s took %v or lost the reading position", name, took)
			}
			return shown, took
		}
		// Each turn has two runs of activity: a call with its result, and a
		// call or a patch on the other side of a prompt or an edit.
		grouped, _ := first("tools/grouped first")
		if m.prefs.tools != toolsGrouped || len(grouped.groups) != 200 || len(grouped.markers) != len(hidden.markers)+200 ||
			strings.Contains(ansi.Strip(grouped.content()), "→") {
			t.Fatalf("grouped mode has %d groups and %d markers, or shows a call", len(grouped.groups), len(grouped.markers))
		}
		// Each turn has two calls and one collapsed result, at least.
		full, _ := first("tools/full first")
		if m.prefs.tools != toolsFull || len(full.markers) != len(hidden.markers)+100 || len(full.rows) < len(hidden.rows)+300 || len(full.groups) != 0 {
			t.Fatal("full mode shows the wrong rows")
		}
		next, _ := m.Update(keyMsg("t"))
		m = next.(Model)
		modes := map[toolMode]renderedTranscript{toolsHidden: hidden, toolsGrouped: grouped, toolsFull: full}
		measureFindLatency(t, "tools/cycle", func() time.Duration {
			next, cmd := m.Update(keyMsg("t"))
			if cmd != nil {
				t.Fatal("the cycle scheduled unexpected work")
			}
			m = next.(Model)
			screen := strings.Split(m.View(), "\n")
			want := modes[m.prefs.tools]
			if len(m.viewer.active.rows) != len(want.rows) || len(m.viewer.active.markers) != len(want.markers) ||
				m.viewer.findReadingAnchor() != reading || ownText(screen[1]) != top {
				t.Fatalf("wrong rows or reading position in mode %q", m.prefs.tools.label())
			}
			return 0
		})
		if m.prefs.tools != toolsGrouped {
			t.Fatal("one hundred steps from hidden must end grouped")
		}

		// Enter opens and closes the nearest group below the reader. Its header
		// keeps the focus and its row, and the window does not move.
		for range 3 {
			next, _ = m.Update(keyMsg("]"))
			m = next.(Model)
			if _, ok := markerGroup(m.viewer.active.markers[m.viewer.focusedMarker]); ok {
				break
			}
		}
		g, ok := markerGroup(m.viewer.active.markers[m.viewer.focusedMarker])
		if !ok {
			t.Fatal("no group header near the middle of the transcript")
		}
		key, header, closed := grouped.groups[g].key, m.viewer.active.rowForMarker(m.viewer.focusedMarker), len(grouped.rows)
		offset := m.viewer.vp.YOffset
		if header < offset || header >= offset+m.viewer.vp.Height {
			t.Fatal("the focused header is not on screen")
		}
		toggle := func() (rows int) {
			next, cmd := m.Update(keyMsg("enter"))
			if cmd != nil {
				t.Fatal("the toggle scheduled unexpected work")
			}
			m = next.(Model)
			screen, v := strings.Split(ansi.Strip(m.View()), "\n"), m.viewer
			open := v.opened.has(key)
			glyph := map[bool]string{false: "▶", true: "▼"}[open]
			focused, ok := markerGroup(v.active.markers[v.focusedMarker])
			if !ok || v.active.groups[focused].key != key || v.active.groups[focused].open != open ||
				v.active.rowForMarker(v.focusedMarker) != header || v.vp.YOffset != offset || !strings.HasPrefix(screen[1+header-offset], glyph) ||
				open == (len(v.active.rows) == closed) {
				t.Fatalf("the toggle moved the header, lost its focus or shows the wrong rows (open=%v)", open)
			}
			return len(v.active.rows)
		}
		start := time.Now()
		opened := toggle()
		took := time.Since(start)
		t.Logf("%-22s n=1   first=%8.3fms rows=%d→%d", "group/toggle first", float64(took)/float64(time.Millisecond), closed, opened)
		if opened <= closed || took > 100*time.Millisecond {
			t.Fatalf("the first expansion took %v or added no row", took)
		}
		measureFindLatency(t, "group/toggle", func() time.Duration {
			toggle()
			return 0
		})
		if !m.viewer.opened.has(key) {
			t.Fatal("an even number of toggles after the first must leave the group open")
		}
		toggle()

		// With every other group open, each layout looks every group up in a
		// longer set.
		all := m.viewer.opened
		for _, group := range grouped.groups {
			if group.key != key {
				all = all.toggled(group.key)
			}
		}
		m.viewer.opened = all
		m.viewer = m.viewer.refilter()
		if len(m.viewer.opened.keys) != len(grouped.groups)-1 || len(m.viewer.active.rows) < len(full.rows) {
			t.Fatal("not every other group is open")
		}
		header, offset, closed = m.viewer.active.rowForMarker(m.viewer.focusedMarker), m.viewer.vp.YOffset, len(m.viewer.active.rows)
		measureFindLatency(t, "group/toggle all open", func() time.Duration {
			toggle()
			return 0
		})
		m.viewer.opened = nil
		m.viewer = m.viewer.refilter()
		header, offset, closed = m.viewer.active.rowForMarker(m.viewer.focusedMarker), m.viewer.vp.YOffset, len(grouped.rows)

		// The same toggle in a committed search prepares the plain rows again
		// in the worker.
		m = findLatencyQuery(t, m, "Done.")
		if !m.viewer.find.view.plain || len(m.viewer.find.view.hits) != 100 {
			t.Fatalf("hits = %d, want the closing word of each answer", len(m.viewer.find.view.hits))
		}
		m.viewer.focusedMarker = slices.Index(m.viewer.active.markers, groupMarker(g))
		plain := len(m.viewer.active.rows)
		measureFindLatency(t, "find/group-toggle", func() time.Duration {
			m = stepFindLatency(t, m, keyMsg("enter"))
			v := m.viewer
			focused, ok := markerGroup(v.active.markers[v.focusedMarker])
			open := v.opened.has(key)
			if !ok || v.active.groups[focused].key != key || v.active.groups[focused].open != open || v.rowsAwaitReader() ||
				!v.find.view.plain || open == (len(v.active.rows) == plain) {
				t.Fatalf("the toggle in a search lost the focus or shows the wrong rows (open=%v)", open)
			}
			return 0
		})
		if m.viewer.opened != nil {
			t.Fatal("an even number of toggles must leave the group closed")
		}
		next, _ = m.Update(keyMsg("esc"))
		m = next.(Model)
		for m.prefs.tools != toolsHidden {
			next, _ = m.Update(keyMsg("t"))
			m = next.(Model)
		}
		if len(m.viewer.active.rows) != len(hidden.rows) || m.viewer.opened != nil {
			t.Fatal("the reader is not back on the hidden rows")
		}

		// The arrow is part of the canonical body, so only the calls match.
		start = time.Now()
		m = findLatencyQuery(t, m, "→ "+map[vault.Platform]string{vault.PlatformClaudeCode: "Bash", vault.PlatformCodex: "exec"}[m.viewer.platform()]+" go test")
		took = time.Since(start)
		t.Logf("%-22s n=1   first=%8.3fms (open, edit and commit)", "find/hidden-call first", float64(took)/float64(time.Millisecond))
		if len(m.viewer.find.view.hits) != 100 || took > 100*time.Millisecond {
			t.Fatalf("hits = %d, want one a call; first reveal took %v", len(m.viewer.find.view.hits), took)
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

// d hides and shows every edit marker of the frozen workload from the middle
// of the transcript. A search then steps through hits that each lie in another
// hidden edit, whose detail it opens, and d is pressed during a committed
// search of the prose. The first transition each way is timed on its own.
func TestReaderEditsLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		shown := m.viewer.active
		edits := 0
		for _, msg := range shown.messages {
			if msg.Edit {
				edits++
			}
		}
		// Tools are hidden at opening, so every marker is an edit.
		if edits < 100 || len(shown.markers) != edits {
			t.Fatalf("edits = %d, markers = %d", edits, len(shown.markers))
		}
		m.viewer.vp.SetYOffset(len(shown.rows) / 2)
		if msg, ok := m.viewer.currentMessage(); !ok || msg.Edit {
			t.Fatal("the reader starts on a marker that the filter removes")
		}
		reading := m.viewer.findReadingAnchor()
		top := strings.TrimSpace(ansi.Strip(shown.rows[m.viewer.vp.YOffset]))
		// A marker is one row, and a blank row goes with it where it stood
		// between two blocks: the rows without the edits are those of a fresh
		// layout.
		hiddenRows := len(renderTranscript(m.viewer.platform(), shown.messages, m.styles, m.viewer.contentWidth(), visibility{prefs: hiddenEdits}).rows)
		if len(shown.rows)-hiddenRows < edits {
			t.Fatalf("rows without edits = %d of %d, with %d edits", hiddenRows, len(shown.rows), edits)
		}
		// first times one transition and holds it to the interaction limit.
		first := func(name string, transition func()) {
			t.Helper()
			before := len(m.viewer.active.rows)
			start := time.Now()
			transition()
			took := time.Since(start)
			t.Logf("%-22s n=1   first=%8.3fms rows=%d→%d", name, float64(took)/float64(time.Millisecond), before, len(m.viewer.active.rows))
			if took > 100*time.Millisecond {
				t.Fatalf("%s took %v", name, took)
			}
		}
		// A toggle reuses the rows both filters show and renders the markers
		// again whenever it shows them.
		toggle := func() {
			t.Helper()
			next, cmd := m.Update(keyMsg("d"))
			if cmd != nil {
				t.Fatal("the filter scheduled unexpected work")
			}
			m = next.(Model)
			screen := strings.Split(m.View(), "\n")
			rows, markers := len(shown.rows), edits
			if m.prefs.hideEdits {
				rows, markers = hiddenRows, 0
			}
			v := m.viewer
			if len(v.active.rows) != rows || len(v.active.markers) != markers {
				t.Fatalf("edits hidden=%v: rows = %d, want %d; markers = %d, want %d", m.prefs.hideEdits, len(v.active.rows), rows, len(v.active.markers), markers)
			}
			if at := ownText(screen[1]); v.findReadingAnchor() != reading || at != top {
				t.Fatalf("edits hidden=%v: reading %+v on %q, want %+v on %q", m.prefs.hideEdits, v.findReadingAnchor(), at, reading, top)
			}
		}
		first("filter/edits first hide", toggle)
		if !m.prefs.hideEdits {
			t.Fatal("the first filter hid nothing")
		}
		first("filter/edits first show", toggle)
		measureFindLatency(t, "filter/edits", func() time.Duration {
			toggle()
			return 0
		})
		if m.prefs.hideEdits {
			t.Fatal("an even number of toggles must end shown")
		}
		toggle()

		// Each turn has one edit that adds this line. A hit in it opens the
		// detail of that edit, which the next hit replaces.
		first("find/hidden-edit first", func() { m = findLatencyQuery(t, m, "+after") })
		hits := len(m.viewer.find.view.hits)
		if hits != 100 {
			t.Fatalf("hits = %d, want one in each turn", hits)
		}
		// opened says what is wrong with the detail on screen, or nothing.
		opened := func() string {
			v := m.viewer
			position := selectedFindPosition(t, v)
			owner := v.find.view.ownerProjection.transcript
			switch {
			case !v.find.view.normal.messages[position.message].Edit:
				return "the selected occurrence is in no edit"
			case !v.target.searchSelected || v.target.origin.message != position.message || !v.active.shown.detail:
				return "the detail of the selected edit is not open"
			case len(v.parents) != 1:
				return fmt.Sprintf("%d frames behind the detail, want the owner alone", len(v.parents))
			case owner.shown != (visibility{prefs: m.prefs}) || len(owner.markers) != 0:
				return "the owner's rows show an edit"
			case !strings.Contains(ansi.Strip(m.View()), "[+after]"):
				return "the occurrence is not on screen"
			}
			return ""
		}
		if reason := opened(); reason != "" {
			t.Fatal("first hidden edit: " + reason)
		}
		measureFindLatency(t, "find/hidden-edit-step", func() time.Duration {
			previous := m.viewer.find.view.selected
			m = stepFindLatency(t, m, keyMsg("n"))
			if selected := m.viewer.find.view.selected; selected != (previous+1)%hits {
				t.Fatalf("n selected occurrence %d after %d of %d", selected, previous, hits)
			}
			if reason := opened(); reason != "" {
				t.Fatal("hidden edit step: " + reason)
			}
			return 0
		})

		// A change of the preference during a committed search of the prose is
		// prepared by the worker and keeps the occurrence and the reading row.
		for _, key := range []string{"esc", "q"} {
			m = stepFindLatency(t, m, keyMsg(key))
		}
		if m.viewer.target.kind != viewerTargetMain || m.viewer.find.view.plain {
			t.Fatal("the reader did not return from the detail")
		}
		m = findLatencyQuery(t, m, "Done.")
		if !m.viewer.find.view.plain || len(m.viewer.find.view.hits) != 100 || m.viewer.reveal.active {
			t.Fatalf("hits = %d, want the closing word of each answer and no reveal", len(m.viewer.find.view.hits))
		}
		position, place := selectedFindPosition(t, m.viewer), m.viewer.findReadingAnchor()
		// The plain view gives a shown edit its marker and the rows around it.
		rows := map[bool]int{true: len(m.viewer.active.rows)}
		filter := func() {
			t.Helper()
			m = stepFindLatency(t, m, keyMsg("d"))
			v := m.viewer
			if _, seen := rows[m.prefs.hideEdits]; !seen {
				rows[m.prefs.hideEdits] = len(v.active.rows)
			}
			markers := edits
			if m.prefs.hideEdits {
				markers = 0
			}
			if v.appliedPrefs() != m.prefs || v.rowsAwaitReader() {
				t.Fatalf("edits hidden=%v: the rows on screen were laid out under %+v", m.prefs.hideEdits, v.appliedPrefs())
			}
			if len(v.active.rows) != rows[m.prefs.hideEdits] || len(v.active.markers) != markers {
				t.Fatalf("edits hidden=%v: rows = %d, want %d; markers = %d, want %d", m.prefs.hideEdits,
					len(v.active.rows), rows[m.prefs.hideEdits], len(v.active.markers), markers)
			}
			if at := selectedFindPosition(t, v); at != position || v.findReadingAnchor() != place || !strings.Contains(ansi.Strip(m.View()), "[Done.]") {
				t.Fatalf("edits hidden=%v: selected %+v reading %+v, want %+v reading %+v on screen", m.prefs.hideEdits, at, v.findReadingAnchor(), position, place)
			}
		}
		first("find/filter-edits first show", filter)
		if rows[false] < rows[true]+edits {
			t.Fatalf("showing %d edits added %d rows to the plain view", edits, rows[false]-rows[true])
		}
		first("find/filter-edits first hide", filter)
		measureFindLatency(t, "find/filter-edits", func() time.Duration {
			filter()
			return 0
		})
	})
}

// T hides and shows the recorded time in every heading of the frozen workload
// from the middle of the transcript. On the Codex workload, whose progress
// notes are explicit commentary, p then hides and shows their prose, a search
// steps through hits that each lie in another hidden note, which it shows in
// place, and p is pressed during a committed search of the answers. The first
// transition each way is timed on its own. Claude records no phase.
func TestReaderProgressLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		shown := m.viewer.active
		progress := 0
		for _, msg := range shown.messages {
			if msg.Progress {
				progress++
			}
		}
		codex := m.viewer.platform() == vault.PlatformCodex
		if codex && progress != 100 || !codex && progress != 0 || shown.hasProgress != codex {
			t.Fatalf("commentary messages = %d on %s", progress, m.viewer.platform().DisplayName())
		}
		m.viewer.vp.SetYOffset(len(shown.rows) / 2)
		current, ok := m.viewer.currentMessage()
		if !ok || current.Role != vault.RoleUser || current.Time.IsZero() {
			t.Fatal("the reader starts on a message without a border, or one that records no time")
		}
		// The reader's own row is text: T changes the border above it.
		heading := shown.msgRowStart[m.viewer.findReadingAnchor().message]
		if m.viewer.vp.YOffset == heading {
			m.viewer.vp.SetYOffset(heading + 1)
		}
		reading := m.viewer.findReadingAnchor()
		top := strings.TrimSpace(ansi.Strip(shown.rows[m.viewer.vp.YOffset]))
		if top == "" || strings.Contains(top, fixtureClock) {
			t.Fatalf("the reader starts on %q, not on text", top)
		}
		// first times one transition and holds it to the interaction limit.
		first := func(name string, transition func()) {
			t.Helper()
			before := len(m.viewer.active.rows)
			start := time.Now()
			transition()
			took := time.Since(start)
			t.Logf("%-22s n=1   first=%8.3fms rows=%d→%d", name, float64(took)/float64(time.Millisecond), before, len(m.viewer.active.rows))
			if took > 100*time.Millisecond {
				t.Fatalf("%s took %v", name, took)
			}
		}
		// placed says what moved under the reader, or nothing.
		placed := func() string {
			screen := strings.Split(m.View(), "\n")
			if at := ownText(screen[1]); m.viewer.findReadingAnchor() != reading || at != top {
				return fmt.Sprintf("reading %+v on %q, want %+v on %q", m.viewer.findReadingAnchor(), at, reading, top)
			}
			return ""
		}

		// A heading is rendered again on every layout and no row is added or
		// removed, so every other row is reused.
		times := func() {
			t.Helper()
			next, cmd := m.Update(keyMsg("T"))
			if cmd != nil {
				t.Fatal("the toggle scheduled unexpected work")
			}
			m = next.(Model)
			v := m.viewer
			if timed := strings.Contains(ansi.Strip(v.active.rows[heading]), fixtureClock); len(v.active.rows) != len(shown.rows) || timed == m.prefs.hideTimes {
				t.Fatalf("times hidden=%v: rows = %d, want %d; heading %q", m.prefs.hideTimes, len(v.active.rows), len(shown.rows), ansi.Strip(v.active.rows[heading]))
			}
			if moved := placed(); moved != "" {
				t.Fatalf("times hidden=%v: %s", m.prefs.hideTimes, moved)
			}
		}
		first("filter/times first hide", times)
		if !m.prefs.hideTimes {
			t.Fatal("the first toggle hid nothing")
		}
		first("filter/times first show", times)
		measureFindLatency(t, "filter/times", func() time.Duration {
			times()
			return 0
		})
		if m.prefs.hideTimes {
			t.Fatal("an even number of toggles must end shown")
		}
		if !codex {
			return
		}

		// Tools are hidden at opening, so a note is all its entry shows: its
		// heading, its prose and its separator go together. Hiding is done on
		// the key. Showing lays the notes out as escaped source on the key and
		// renders their Markdown in the worker, where the build has a
		// renderer: a sample ends when those rows have applied.
		rows := map[bool]int{false: len(shown.rows)}
		toggle := func() {
			t.Helper()
			m = stepFindLatency(t, m, keyMsg("p"))
			v := m.viewer
			if v.layoutStale() {
				t.Fatalf("progress hidden=%v: %d notes are still escaped source", m.prefs.hideProgress, v.active.drafts)
			}
			if _, seen := rows[m.prefs.hideProgress]; !seen {
				rows[m.prefs.hideProgress] = len(v.active.rows)
			}
			if len(v.active.rows) != rows[m.prefs.hideProgress] || len(v.active.markers) != len(shown.markers) {
				t.Fatalf("progress hidden=%v: rows = %d, want %d; markers = %d, want %d", m.prefs.hideProgress,
					len(v.active.rows), rows[m.prefs.hideProgress], len(v.active.markers), len(shown.markers))
			}
			if moved := placed(); moved != "" {
				t.Fatalf("progress hidden=%v: %s", m.prefs.hideProgress, moved)
			}
		}
		first("filter/progress first hide", toggle)
		// A note is at least one row. The blank row after it stays where an
		// edit or a group of calls follows the note.
		if !m.prefs.hideProgress || rows[true] > rows[false]-progress {
			t.Fatalf("hiding %d notes removed %d rows", progress, rows[false]-rows[true])
		}
		first("filter/progress first show", toggle)
		measureFindLatency(t, "filter/progress", func() time.Duration {
			toggle()
			return 0
		})
		if m.prefs.hideProgress {
			t.Fatal("an even number of toggles must end shown")
		}
		toggle()

		// Every note has the same text. A hit in one shows that note alone,
		// which the next hit replaces.
		first("find/hidden-note first", func() { m = findLatencyQuery(t, m, "Checking the current") })
		hits := len(m.viewer.find.view.hits)
		if hits != progress {
			t.Fatalf("hits = %d, want one in each note", hits)
		}
		revealed := len(m.viewer.active.rows)
		// shownAlone says what is wrong with the revealed note, or nothing.
		shownAlone := func() string {
			v := m.viewer
			position := selectedFindPosition(t, v)
			switch {
			case !v.find.view.normal.messages[position.message].Progress:
				return "the selected occurrence is in no commentary"
			case v.reveal != (reveal{message: position.message, part: 1, active: true}) || v.active.shown.reveal != v.reveal:
				return fmt.Sprintf("the rows reveal %+v", v.active.shown.reveal)
			case v.target.kind != viewerTargetMain || len(v.parents) != 0:
				return "a detail opened"
			case len(v.active.rows) != revealed:
				return fmt.Sprintf("rows = %d, want the %d of one revealed note", len(v.active.rows), revealed)
			case !strings.Contains(ansi.Strip(m.View()), "[Checking the current] results."):
				return "the occurrence is not on screen"
			}
			return ""
		}
		if reason := shownAlone(); reason != "" {
			t.Fatal("first hidden note: " + reason)
		}
		measureFindLatency(t, "find/hidden-note-step", func() time.Duration {
			previous := m.viewer.find.view.selected
			m = stepFindLatency(t, m, keyMsg("n"))
			if selected := m.viewer.find.view.selected; selected != (previous+1)%hits {
				t.Fatalf("n selected occurrence %d after %d of %d", selected, previous, hits)
			}
			if reason := shownAlone(); reason != "" {
				t.Fatal("hidden note step: " + reason)
			}
			return 0
		})

		// A change of the preference during a committed search of the answers
		// is prepared by the worker and keeps the occurrence and the reading row.
		m = findLatencyQuery(t, m, "Done.")
		if !m.viewer.find.view.plain || len(m.viewer.find.view.hits) != 100 || m.viewer.reveal.active {
			t.Fatalf("hits = %d, want the closing word of each answer and no reveal", len(m.viewer.find.view.hits))
		}
		position, place := selectedFindPosition(t, m.viewer), m.viewer.findReadingAnchor()
		plain := map[bool]int{true: len(m.viewer.active.rows)}
		filter := func() {
			t.Helper()
			m = stepFindLatency(t, m, keyMsg("p"))
			v := m.viewer
			if _, seen := plain[m.prefs.hideProgress]; !seen {
				plain[m.prefs.hideProgress] = len(v.active.rows)
			}
			if v.appliedPrefs() != m.prefs || v.rowsAwaitReader() {
				t.Fatalf("progress hidden=%v: the rows on screen were laid out under %+v", m.prefs.hideProgress, v.appliedPrefs())
			}
			if len(v.active.rows) != plain[m.prefs.hideProgress] {
				t.Fatalf("progress hidden=%v: rows = %d, want %d", m.prefs.hideProgress, len(v.active.rows), plain[m.prefs.hideProgress])
			}
			if at := selectedFindPosition(t, v); at != position || v.findReadingAnchor() != place || !strings.Contains(ansi.Strip(m.View()), "[Done.]") {
				t.Fatalf("progress hidden=%v: selected %+v reading %+v, want %+v reading %+v on screen", m.prefs.hideProgress, at, v.findReadingAnchor(), position, place)
			}
		}
		first("find/filter-progress first show", filter)
		if plain[false] < plain[true]+3*progress {
			t.Fatalf("showing %d notes added %d rows to the plain view", progress, plain[false]-plain[true])
		}
		first("find/filter-progress first hide", filter)
		measureFindLatency(t, "find/filter-progress", func() time.Duration {
			filter()
			return 0
		})
	})
}

// Prompt and edit jumps on the reference workload: every sample goes through
// root Update and View and is checked for its target, the window, the focus
// and the turn the header names. A jump to an edit the reader hid lays the
// transcript out again with its reveal, and one from a committed search waits
// for the normal rows the worker prepares with it.
func TestReaderTurnLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		prompts, edits := m.viewer.targets.prompts, m.viewer.targets.edits
		if len(prompts) < 100 || len(edits) < 100 {
			t.Fatalf("prompts = %d, edits = %d, want at least 100 each", len(prompts), len(edits))
		}
		shown := len(m.viewer.active.rows)
		// turnOf is the turn a target lies in, counted over the canonical
		// messages: both fixtures record their prompts and edits in order.
		turnOf := func(message int) int {
			turn := 0
			for _, p := range prompts {
				if p <= message {
					turn++
				}
			}
			return turn
		}
		// reached says what is wrong with the frame after a jump, or nothing:
		// the state, the header and the row the window paints for the target,
		// which the last page can hold below its first row.
		reached := func(kind jumpKind, want int) string {
			v, screen := m.viewer, strings.Split(ansi.Strip(m.View()), "\n")
			header, painted := screen[0], ""
			if at := 1 + v.active.msgRowStart[want] - v.vp.YOffset; at >= 1 && at < len(screen)-1 {
				painted = screen[at]
			}
			switch {
			case v.goal != (jumpTarget{kind: kind, message: want}):
				return fmt.Sprintf("goal %+v, want message %d", v.goal, want)
			case v.vp.YOffset != min(v.active.msgRowStart[want], v.vp.maxOffset()):
				return fmt.Sprintf("window at row %d, target on row %d", v.vp.YOffset, v.active.msgRowStart[want])
			case kind == jumpEdit && (v.focusedMarker < 0 || v.active.markers[v.focusedMarker] != want):
				return "the edit's marker has no focus"
			case !strings.Contains(header, fmt.Sprintf("Turn %d/%d · ", turnOf(want), len(prompts))):
				return fmt.Sprintf("header %q, want turn %d", header, turnOf(want))
			case kind == jumpPrompt && !strings.HasPrefix(painted, "╭─ You") && !strings.HasPrefix(painted, "╭▶ You"):
				return fmt.Sprintf("the target's row shows %q, want the top border of a prompt", painted)
			case kind == jumpEdit && !strings.HasPrefix(painted, "▶ "+singleLine(v.active.messages[want].ToolSummary)):
				return fmt.Sprintf("the target's row shows %q, want the focused marker of %q", painted, v.active.messages[want].ToolSummary)
			}
			return ""
		}
		// step presses a key and returns the target the cycle reaches from the
		// one the frame has.
		step := func(key string, kind jumpKind, delta int) int {
			t.Helper()
			targets := m.viewer.targets.of(kind)
			at := slices.Index(targets, m.viewer.goal.message)
			if m.viewer.goal.kind != kind || at < 0 {
				t.Fatalf("%s: the frame's target %+v is none of its kind", key, m.viewer.goal)
			}
			want := targets[(at+delta+len(targets))%len(targets)]
			next, cmd := m.Update(keyMsg(key))
			if cmd != nil {
				t.Fatalf("%s scheduled unexpected work", key)
			}
			m = next.(Model)
			if reason := reached(kind, want); reason != "" {
				t.Fatalf("%s: %s", key, reason)
			}
			return want
		}
		// first times one jump through root Update and View and checks where
		// it went before the clock stops. The target is worked out before the
		// key, from the rows and the canonical order, not by the code that
		// resolves the jump.
		first := func(name, key string, kind jumpKind, want int) {
			t.Helper()
			start := time.Now()
			next, cmd := m.Update(keyMsg(key))
			m = next.(Model)
			reason := reached(kind, want)
			took := time.Since(start)
			t.Logf("%-22s n=1   first=%8.3fms", name, float64(took)/float64(time.Millisecond))
			switch {
			case cmd != nil:
				t.Fatalf("%s scheduled unexpected work", name)
			case reason != "":
				t.Fatalf("%s: %s", name, reason)
			case took > 100*time.Millisecond:
				t.Fatalf("%s took %v", name, took)
			}
		}
		// below is the first target of a list that starts below a row, or the
		// first of all: both fixtures paint their prompts and shown edits in
		// canonical order.
		below := func(targets []int, row int) int {
			for _, target := range targets {
				if m.viewer.active.msgRowStart[target] > row {
					return target
				}
			}
			return targets[0]
		}
		// after is the target that follows one in its list, around its end.
		after := func(targets []int, target int) int {
			at := slices.Index(targets, target)
			if at < 0 {
				t.Fatalf("message %d is no target of the list", target)
			}
			return targets[(at+1)%len(targets)]
		}

		// From the middle of the transcript, so that a cycle of a hundred
		// passes the last page and wraps.
		m.viewer.vp.SetYOffset(shown / 2)
		first("jump/prompt first", "}", jumpPrompt, below(prompts, m.viewer.vp.YOffset))
		measureFindLatency(t, "jump/prompt-next", func() time.Duration {
			step("}", jumpPrompt, 1)
			return 0
		})
		measureFindLatency(t, "jump/prompt-previous", func() time.Duration {
			step("{", jumpPrompt, -1)
			return 0
		})
		first("jump/edit first", ")", jumpEdit, below(edits, m.viewer.active.msgRowStart[m.viewer.goal.message]))
		measureFindLatency(t, "jump/edit-next", func() time.Duration {
			step(")", jumpEdit, 1)
			return 0
		})
		measureFindLatency(t, "jump/edit-previous", func() time.Duration {
			step("(", jumpEdit, -1)
			return 0
		})

		// With the edits hidden every jump moves the frame's one reveal.
		{
			next, cmd := m.Update(keyMsg("d"))
			if cmd != nil {
				t.Fatal("d scheduled unexpected work")
			}
			m = next.(Model)
		}
		hidden := len(m.viewer.active.rows)
		// A marker is one row, and a blank row goes with it where it stands
		// between two blocks: the same for every edit of a fixture.
		each := (shown - hidden) / len(edits)
		if !m.prefs.hideEdits || each < 1 || each*len(edits) != shown-hidden || len(m.viewer.active.markers) != 0 {
			t.Fatalf("edits hidden=%v: rows %d of %d, markers %d", m.prefs.hideEdits, hidden, shown, len(m.viewer.active.markers))
		}
		revealed := func(want int) {
			t.Helper()
			v := m.viewer
			if v.reveal != (reveal{message: want, active: true}) || len(v.active.rows) != hidden+each || len(v.active.markers) != 1 {
				t.Fatalf("reveal %+v with %d rows and %d markers, want message %d alone", v.reveal, len(v.active.rows), len(v.active.markers), want)
			}
		}
		if m.viewer.goal.kind != jumpEdit {
			t.Fatalf("the frame's target %+v is no edit", m.viewer.goal)
		}
		hiddenFirst := after(edits, m.viewer.goal.message)
		first("jump/hidden-edit first", ")", jumpEdit, hiddenFirst)
		revealed(hiddenFirst)
		measureFindLatency(t, "jump/hidden-edit-next", func() time.Duration {
			revealed(step(")", jumpEdit, 1))
			return 0
		})
		measureFindLatency(t, "jump/hidden-edit-prev", func() time.Duration {
			revealed(step("(", jumpEdit, -1))
			return 0
		})

		// From a committed search of the prose. Committing it is no part of
		// the time of a sample: the jump is timed until its normal rows are
		// on screen.
		from := func(key string, kind jumpKind) time.Duration {
			t.Helper()
			m = findLatencyQuery(t, m, "Done.")
			if !m.viewer.find.view.plain || m.viewer.goal.set() {
				t.Fatal("the search did not take the frame")
			}
			// The search view starts on an occurrence in an answer. The next
			// target in canonical order is the next one on screen.
			targets, top := m.viewer.targets.of(kind), m.viewer.active.anchorAt(m.viewer.vp.YOffset).message
			want := targets[0]
			if next := slices.IndexFunc(targets, func(target int) bool { return target > top }); next >= 0 {
				want = targets[next]
			}
			// At the width of its rows a jump leaves a search on the key and
			// needs no worker. The sample is one Update and one View. Its
			// allocations include committing the search before it.
			start := time.Now()
			next, cmd := m.Update(keyMsg(key))
			m = next.(Model)
			reason := reached(kind, want)
			took := time.Since(start)
			switch {
			case cmd != nil:
				t.Fatalf("%s from a search scheduled unexpected work", key)
			case reason != "":
				t.Fatalf("%s from a search: %s", key, reason)
			case m.viewer.find.view.plain || m.viewer.findShown() || m.viewer.find.view.query != "":
				t.Fatalf("%s left the search standing", key)
			}
			if kind == jumpEdit {
				revealed(want)
			}
			return took
		}
		measureFindLatency(t, "find/jump-prompt", func() time.Duration { return from("}", jumpPrompt) })
		measureFindLatency(t, "find/jump-hidden-edit", func() time.Duration { return from(")", jumpEdit) })
	})
}

// The prompt outline and the help on the reference workload: every sample goes
// through root Update and View and is checked for what it paints. The outline
// filters on the key, so none of these schedules work.
func TestReaderOverlayLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		prompts := m.viewer.targets.prompts
		if len(prompts) < 100 {
			t.Fatalf("prompts = %d, want at least 100", len(prompts))
		}
		m.viewer.vp.SetYOffset(len(m.viewer.active.rows) / 2)
		turn, _ := m.viewer.turn()
		// key presses one key on a frame, checks what it paints and returns
		// the next frame.
		key := func(m Model, name, want string) Model {
			t.Helper()
			next, cmd := m.Update(keyMsg(name))
			if cmd != nil {
				t.Fatalf("%s scheduled unexpected work", name)
			}
			out := next.(Model)
			if screen := ansi.Strip(out.View()); !strings.Contains(screen, want) {
				t.Fatalf("%s: %q is not on screen:\n%s", name, want, screen)
			}
			return out
		}
		opened := fmt.Sprintf("%d/%d", turn, len(prompts))
		measureFindLatency(t, "outline/open", func() time.Duration {
			if out := key(m, "o", opened); out.viewer.outline.matches[out.viewer.outline.cursor] != turn-1 {
				t.Fatalf("the outline opened on row %d, want turn %d", out.viewer.outline.cursor, turn)
			}
			return 0
		})
		// highlighted is the painted row of a prompt under the highlight.
		highlighted := func(turn int) string { return fmt.Sprintf("> %3d  ", turn) }
		open, at := key(m, "o", opened), turn
		measureFindLatency(t, "outline/move", func() time.Duration {
			name := "down"
			if at++; at > len(prompts) {
				open, at = key(m, "o", opened), turn
				name, at = "up", at-1
			}
			open = key(open, name, highlighted(at))
			if open.viewer.outline.cursor != at-1 {
				t.Fatalf("%s highlighted row %d, want turn %d", name, open.viewer.outline.cursor, at)
			}
			return 0
		})
		// The query is the number of one prompt and its characters are typed
		// one by one. The matches are worked out here with a plain scan.
		body := func(i int) string { return m.viewer.active.messages[prompts[i]].Body }
		typed := strings.Join(strings.Fields(body(turn-1)), " ")
		typed = typed[:min(len(typed), 20)]
		matches := func(query string) (n int) {
			for i := range prompts {
				rest := []rune(strings.ToLower(query))
				for _, r := range strings.ToLower(body(i)) {
					if len(rest) > 0 && r == rest[0] {
						rest = rest[1:]
					}
				}
				if len(rest) == 0 {
					n++
				}
			}
			return n
		}
		wants := make([]int, len(typed)+1)
		for i := range wants {
			wants[i] = matches(typed[:i])
		}
		length, filtered := 0, key(m, "o", opened)
		measureFindLatency(t, "outline/filter", func() time.Duration {
			if length == len(typed) {
				length, filtered = 0, key(m, "o", opened)
			}
			filtered = key(filtered, typed[length:length+1], highlighted(turn))
			length++
			if o := filtered.viewer.outline; o.input.Value() != typed[:length] || len(o.matches) != wants[length] {
				t.Fatalf("%q lists %d prompts, want %d", o.input.Value(), len(o.matches), wants[length])
			}
			return 0
		})
		t.Logf("query %q lists %d of %d prompts", typed, wants[len(typed)], len(prompts))
		measureFindLatency(t, "outline/accept", func() time.Duration {
			out := key(key(m, "o", opened), "enter", fmt.Sprintf("Turn %d/%d", turn, len(prompts)))
			if out.viewer.goal != (jumpTarget{kind: jumpPrompt, message: prompts[turn-1]}) {
				t.Fatalf("enter reached %+v, want turn %d", out.viewer.goal, turn)
			}
			return 0
		})
		measureFindLatency(t, "help/open", func() time.Duration {
			key(m, "?", "scroll one row")
			return 0
		})
		help := key(m, "?", "scroll one row")
		measureFindLatency(t, "help/scroll", func() time.Duration {
			rows, top := help.viewer.helpRows(), help.viewer.helpTop
			name, want := "j", top+1
			if want > len(rows)-(help.viewer.height-helpChromeRows) {
				name, want = "g", 0
			}
			help = key(help, name, strings.TrimSpace(ansi.Strip(rows[want])))
			if help.viewer.helpTop != want {
				t.Fatalf("%s reached row %d, want %d", name, help.viewer.helpTop, want)
			}
			return 0
		})
	})
}

// A session of pasted logs: the outline reads the whole of every prompt on
// each key, and a query no prompt matches reads them to their ends. Text
// outside ASCII takes the slower case folding (findFold).
func BenchmarkOutlineFilter(b *testing.B) {
	for name, line := range map[string]string{"ascii": "a line of a pasted log\n", "cyrillic": "строка вставленного журнала\n"} {
		b.Run(name, func(b *testing.B) {
			const size, count = 256 << 10, 16
			messages, prompts := make([]vault.TranscriptMessage, count), make([]int, count)
			for i := range messages {
				messages[i] = prompt(strings.Repeat(line, size/len(line)))
				prompts[i] = i
			}
			b.SetBytes(int64(len(messages[0].Body) * count))
			b.ReportAllocs()
			for b.Loop() {
				matches, err := matchPrompts(b.Context(), messages, prompts, line[:4]+"#")
				if err != nil || len(matches) != 0 {
					b.Fatal(matches, err)
				}
			}
		})
	}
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
		ownText(screen[1]) != top || first > 100*time.Millisecond {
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
			ownText(screen[1]) != top {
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

// A global result opens through the root, which loads the session and jumps
// on the same key. The frame that key paints is the first layout: filtered,
// with escaped source where Markdown is still to be rendered. It is held to
// the interaction limit beside the list opening of the same session, which
// jumps nowhere. The jump alone is timed on the loaded frame the root gives
// it. TestReaderReflowLatency records the completed layout.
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

	measureFindLatency(t, "open/list", func() time.Duration {
		if v := open(listed).viewer; v.target.kind != viewerTargetMain || v.reveal.active || v.vp.YOffset != 0 {
			t.Fatal("a list opening jumped")
		}
		return 0
	})
	searching := listed
	searching.mode = modeSearch
	for _, class := range classes {
		sample := 0
		measureFindLatency(t, "open/result-"+class.name, func() time.Duration {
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

// An opening and a width change each paint a usable frame on their own key
// and complete in the worker. The first frame is held to the interaction
// limit and the completed layout is recorded beside it. While the worker is
// held, scrolling, a filter, a cancelled draft, leaving and quitting stay
// within the limit, the filter applies on its key, and the result lands where
// the reader has moved to.
func TestReaderReflowLatency(t *testing.T) {
	if os.Getenv("CAPY_FIND_BENCH") != "1" {
		t.Skip("opt-in reference workload: CAPY_FIND_BENCH=1")
	}
	t.Logf("terminal=100x30 Go=%s %s/%s GOMAXPROCS=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
	for _, platform := range []vault.Platform{vault.PlatformClaudeCode, vault.PlatformCodex} {
		t.Run(platform.DisplayName(), func(t *testing.T) {
			sess := vault.Session{UUID: "reader", Platform: platform, RawJSONL: readerFixture(t, platform)}
			st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
			listed, err := newModel(t.Context(), st, Options{})
			if err != nil {
				t.Fatal(err)
			}
			listed.width, listed.height = 100, 30
			listed = listed.layoutSubmodels()
			// usable says what is wrong with a frame of the open reader, or nothing.
			usable := func(m Model, width int) string {
				screen := ansi.Strip(m.View())
				switch v := m.viewer; {
				case m.mode != modeView || !v.ready || len(v.active.rows) == 0:
					return "no transcript is shown"
				case v.active.shown != v.wanted():
					return "the rows are not filtered as the reader asked"
				case strings.Contains(screen, "→") || strings.Contains(screen, "Tool result"):
					return "a hidden call or result is painted"
				case displayWidth(screen) > width || len(strings.Split(screen, "\n")) > 30:
					return "the frame does not fit the window"
				}
				return ""
			}

			var held Model
			measureFindLatency(t, "open/first-frame", func() time.Duration {
				next, _ := listed.Update(keyMsg("enter"))
				held = next.(Model)
				if reason := usable(held, 100); reason != "" {
					t.Fatal("first frame: " + reason)
				}
				return 0
			})
			drafts := held.viewer.active.drafts
			var complete Model
			observeLatency(t, "open/complete", func() time.Duration {
				complete = stepFindLatency(t, listed, keyMsg("enter"))
				if reason := usable(complete, 100); reason != "" || complete.viewer.layoutStale() {
					t.Fatalf("completed layout: %s (drafts=%d)", reason, complete.viewer.active.drafts)
				}
				return 0
			})
			t.Logf("rows first=%d complete=%d drafts=%d", len(held.viewer.active.rows), len(complete.viewer.active.rows), drafts)

			// The reader is in the middle of the transcript when the window narrows.
			complete.viewer.vp.SetYOffset(len(complete.viewer.active.rows) / 2)
			reading := complete.viewer.active.placeAt(complete.viewer.vp.YOffset)
			wide := complete.viewer.active
			narrow := tea.WindowSizeMsg{Width: 80, Height: 30}
			var resizing Model
			var reflow tea.Cmd
			measureFindLatency(t, "resize/first-frame", func() time.Duration {
				next, cmd := complete.Update(narrow)
				resizing, reflow = next.(Model), cmd
				v := resizing.viewer
				if reason := usable(resizing, 80); reason != "" || cmd == nil || !v.reflowing() ||
					len(v.active.rows) != len(wide.rows) || v.active.placeAt(v.vp.YOffset) != reading {
					t.Fatalf("frame after the resize: %s; reflowing=%v", reason, v.reflowing())
				}
				return 0
			})
			observeLatency(t, "resize/complete", func() time.Duration {
				m := stepFindLatency(t, complete, narrow)
				v := m.viewer
				if reason := usable(m, 80); reason != "" || v.layoutStale() || v.wrapWidth != 79 || v.active.placeAt(v.vp.YOffset).pos != reading.pos {
					t.Fatalf("completed reflow: %s; width=%d at %+v, want %+v", reason, v.wrapWidth, v.active.placeAt(v.vp.YOffset).pos, reading.pos)
				}
				return 0
			})

			// The worker is held from here on.
			scrolled := resizing
			step := scrolled.viewer.vp.Height / 2
			top := scrolled.viewer.vp.YOffset
			measureFindLatency(t, "held/scroll", func() time.Duration {
				next, cmd := scrolled.Update(keyMsg("pgdown"))
				scrolled = next.(Model)
				_ = scrolled.View()
				top += step
				if cmd != nil || scrolled.viewer.vp.YOffset != top {
					t.Fatalf("scroll under a held worker: offset %d, want %d", scrolled.viewer.vp.YOffset, top)
				}
				return 0
			})
			// The held result lands where the reader scrolled to, at the new
			// width. The copies of the frame measured below share its worker,
			// which stays busy for them: their keys cancel it, so it runs first.
			moved := scrolled.viewer.active.placeAt(scrolled.viewer.vp.YOffset)
			output := make(chan findResultMsg, 8)
			submitFindLatency(t, reflow, output)
			scrolled = finishFindLatency(t, scrolled, output, func(cmd tea.Cmd) { submitFindLatency(t, cmd, output) })
			if v := scrolled.viewer; v.wrapWidth != 79 || v.layoutStale() || v.active.placeAt(v.vp.YOffset).pos != moved.pos || moved.pos == reading.pos {
				t.Fatalf("held reflow applied at %+v, want %+v; width %d", v.active.placeAt(v.vp.YOffset).pos, moved.pos, v.wrapWidth)
			}

			// A filter applies on its key, to the rows the frame has. Each mode
			// has its own number of rows, and only the full one paints a call.
			filtered := resizing
			modeRows := map[toolMode]int{toolsHidden: len(wide.rows)}
			measureFindLatency(t, "held/filter-tools", func() time.Duration {
				next, cmd := filtered.Update(keyMsg("t"))
				filtered = next.(Model)
				screen := ansi.Strip(filtered.View())
				v, mode := filtered.viewer, filtered.prefs.tools
				if _, seen := modeRows[mode]; !seen {
					modeRows[mode] = len(v.active.rows)
				}
				if cmd != nil || v.active.shown.prefs != filtered.prefs || len(v.active.rows) != modeRows[mode] ||
					v.active.groups == nil != (mode != toolsGrouped) || displayWidth(screen) > 80 {
					t.Fatalf("tools %s under a held worker: applied %+v with %d rows, want %d", mode.label(), v.active.shown.prefs, len(v.active.rows), modeRows[mode])
				}
				return 0
			})
			if modeRows[toolsFull] <= modeRows[toolsGrouped] || modeRows[toolsGrouped] <= modeRows[toolsHidden] {
				t.Fatalf("rows by tool mode = %v", modeRows)
			}
			// A committed search paints without what the reader has just hidden
			// while its worker is held. The rows to leave out are worked out on
			// every key and every frame until the result applies.
			searching := cycleTools(t, complete, toolsFull)
			searching = findLatencyQuery(t, searching, "Done.")
			next, prepared := searching.Update(keyMsg("t"))
			searching = next.(Model)
			if prepared == nil || !searching.viewer.rowsAwaitReader() || searching.prefs.tools != toolsHidden || strings.Contains(ansi.Strip(searching.View()), "→") {
				t.Fatal("the rows of a committed search do not wait for the worker without their calls")
			}
			next, _ = searching.Update(keyMsg("g"))
			searching = next.(Model)
			at := searching.viewer.vp.YOffset
			measureFindLatency(t, "held/find-filter-scroll", func() time.Duration {
				next, cmd := searching.Update(keyMsg("j"))
				searching = next.(Model)
				screen := ansi.Strip(searching.View())
				v := searching.viewer
				if cmd != nil || v.vp.YOffset <= at || v.active.rowConcealed(v.concealed(), v.vp.YOffset) || strings.Contains(screen, "→") {
					t.Fatalf("scroll over concealed rows: at row %d after %d, or a call is painted", v.vp.YOffset, at)
				}
				at = v.vp.YOffset
				return 0
			})
			measureFindLatency(t, "held/find-filter-focus", func() time.Duration {
				next, cmd := searching.Update(keyMsg("]"))
				searching = next.(Model)
				v := searching.viewer
				if cmd != nil || v.focusedMarker < 0 || strings.Count(ansi.Strip(searching.View()), "▶") != 1 {
					t.Fatal("focus under a held filter change is not on a painted marker")
				}
				return 0
			})

			measureFindLatency(t, "held/draft-cancel", func() time.Duration {
				next, _ := resizing.Update(keyMsg("/"))
				next, _ = next.(Model).Update(keyMsg("esc"))
				m := next.(Model)
				v := m.viewer
				if reason := usable(m, 80); reason != "" || v.find.editing || v.vp.YOffset != resizing.viewer.vp.YOffset {
					t.Fatalf("a cancelled draft under a held worker: %s", reason)
				}
				return 0
			})
			measureFindLatency(t, "held/back", func() time.Duration {
				next, _ := resizing.Update(keyMsg("q"))
				if m := next.(Model); m.mode != modeList || !strings.Contains(m.View(), "reader") {
					t.Fatal("the reader did not return to the list")
				}
				return 0
			})
			measureFindLatency(t, "held/quit", func() time.Duration {
				next, cmd := resizing.Update(keyMsg("ctrl+c"))
				if m := next.(Model); !m.quitting || cmd == nil || m.View() != "" {
					t.Fatal("the reader did not quit")
				}
				return 0
			})
		})
	}
}

// m lays the other rendering mode out in the worker. The frame its key paints
// is held to the interaction limit and the completed layout is recorded
// beside it, in each direction, as for an opening and a resize. While the
// worker is held, scrolling stays within the limit and the result lands where
// the reader has moved to.
func TestReaderModeLatency(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		m.viewer.vp.SetYOffset(len(m.viewer.active.rows) / 2)
		// pending says what is wrong with the frame a mode key paints, or nothing.
		pending := func(from, m Model, cmd tea.Cmd, hint string) string {
			screen, v := ansi.Strip(m.View()), m.viewer
			switch {
			case cmd == nil || !v.reflowing() || m.prefs.plainText == from.prefs.plainText:
				return "no layout of the other mode is queued"
			case len(v.active.rows) != len(from.viewer.active.rows) || v.vp.YOffset != from.viewer.vp.YOffset:
				return "the rows on screen did not stay"
			case !strings.Contains(screen, "laying out…") || !strings.Contains(screen, hint):
				return "the frame does not say what is pending"
			case !v.showsTranscript() || displayWidth(screen) > 100:
				return "the frame is not usable"
			}
			return ""
		}
		// complete says what is wrong with the rows of a finished mode change.
		complete := func(from, m Model) string {
			v, reading := m.viewer, from.viewer.active.placeAt(from.viewer.vp.YOffset)
			switch {
			case v.layoutStale() || v.active.drafts != 0 || v.active.shown.prefs != m.prefs:
				return "the rows are not the ones the reader asked for"
			case v.active.placeAt(v.vp.YOffset).pos != reading.pos:
				return "the reader is on another element"
			case strings.Contains(ansi.Strip(m.View()), "laying out…"):
				return "the frame still says that work is pending"
			}
			return ""
		}

		var switching Model
		var layout tea.Cmd
		measureFindLatency(t, "mode/plain first-frame", func() time.Duration {
			next, cmd := m.Update(keyMsg("m"))
			switching, layout = next.(Model), cmd
			if reason := pending(m, switching, cmd, "m plain text"); reason != "" {
				t.Fatal("frame after m: " + reason)
			}
			return 0
		})
		var plain Model
		observeLatency(t, "mode/plain complete", func() time.Duration {
			plain = stepFindLatency(t, m, keyMsg("m"))
			if reason := complete(m, plain); reason != "" || !plain.prefs.plainText {
				t.Fatal("plain rows: " + reason)
			}
			return 0
		})
		measureFindLatency(t, "mode/markdown first-frame", func() time.Duration {
			next, cmd := plain.Update(keyMsg("m"))
			if reason := pending(plain, next.(Model), cmd, "m Markdown"); reason != "" {
				t.Fatal("frame after the second m: " + reason)
			}
			return 0
		})
		observeLatency(t, "mode/markdown complete", func() time.Duration {
			back := stepFindLatency(t, plain, keyMsg("m"))
			if reason := complete(plain, back); reason != "" || back.prefs.plainText || len(back.viewer.active.rows) != len(m.viewer.active.rows) {
				t.Fatal("rendered rows: " + reason)
			}
			return 0
		})
		t.Logf("rows rendered=%d plain=%d", len(m.viewer.active.rows), len(plain.viewer.active.rows))

		// The worker is held from here on.
		step, top := switching.viewer.vp.Height/2, switching.viewer.vp.YOffset
		measureFindLatency(t, "held/mode-scroll", func() time.Duration {
			next, cmd := switching.Update(keyMsg("pgdown"))
			switching = next.(Model)
			_ = switching.View()
			top += step
			if cmd != nil || switching.viewer.vp.YOffset != top {
				t.Fatalf("scroll under a held mode change: offset %d, want %d", switching.viewer.vp.YOffset, top)
			}
			return 0
		})
		moved := switching
		output := make(chan findResultMsg, 8)
		submitFindLatency(t, layout, output)
		switching = finishFindLatency(t, switching, output, func(cmd tea.Cmd) { submitFindLatency(t, cmd, output) })
		if reason := complete(moved, switching); reason != "" || !switching.viewer.active.shown.prefs.plainText {
			t.Fatal("held mode change: " + reason)
		}
	})
}

// Whatever replaces a layout leaves none behind. After rounds of tool modes,
// filters, both rendering modes and two widths, the open reader retains what
// it retained after the first rounds: a layout kept per round would be
// megabytes on this workload. Each round ends at the width and under the
// preferences it began with.
func TestReaderRetainedHeap(t *testing.T) {
	readerLatency(t, func(t *testing.T, m Model) {
		opened := findRetainedHeap(m)
		keys := []string{"t", "t", "t", "p", "p", "T", "T", "m", "m"}
		round := func(n int) {
			// A subtest retires every command before the heap is read.
			t.Run(fmt.Sprintf("round %d", n), func(t *testing.T) {
				for _, key := range keys {
					m = stepFindLatency(t, m, keyMsg(key))
				}
				m = stepFindLatency(t, m, tea.WindowSizeMsg{Width: 80, Height: 30})
				m = stepFindLatency(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
			})
			if v := m.viewer; m.prefs != (readerPrefs{}) || v.layoutStale() || v.wrapWidth != 99 {
				t.Fatalf("round %d ended with prefs %+v at width %d", n, m.prefs, v.wrapWidth)
			}
		}
		round(1)
		round(2)
		settled := findRetainedHeap(m)
		for n := 3; n <= 10; n++ {
			round(n)
		}
		final := findRetainedHeap(m)
		t.Logf("retained heap: opened=%d after 2 rounds=%+d after 10 rounds=%+d", opened, int64(settled)-int64(opened), int64(final)-int64(opened))
		if grown := int64(final) - int64(settled); grown > 1<<20 {
			t.Errorf("the reader retains %d more bytes after eight more rounds", grown)
		}
	})
}

// The frozen inputs hold no row that a window of 100 columns cannot show:
// their code and tables are a few cells wide. This companion has 100 turns
// whose answers hold a code block of 40 lines and a table of 20 rows, both
// far wider than the window, with prose around and between them. It counts 10,000 logical lines
// like the others.
func readerWideFixture(t *testing.T) []byte {
	t.Helper()
	var records []map[string]any
	lines := 0
	for i := range 100 {
		var answer strings.Builder
		fmt.Fprintf(&answer, "Comparison %03d of the handlers in 界 and é.\n\n```go\n", i)
		for j := range 40 {
			fmt.Fprintf(&answer, "result%02d := compare(handlers[%d], baseline, tolerance, options) // 界 %sEND-%03d-%02d\n", j, j, strings.Repeat("wide é ", 30), i, j)
		}
		answer.WriteString("```\n\nBetween them, prose that stays where it is.\n\n| Handler | Before | After | Delta | Owner | Reviewer | Status | Notes |\n|---|--:|--:|--:|---|---|:-:|---|\n")
		for j := range 20 {
			fmt.Fprintf(&answer, "| handler-%02d | %d ms | %d ms | -%d ms | team-%d | reviewer-%d | passed | checked against the baseline twice in 界 and é, then once more END-%03d-%02d |\n", j, 40+j, 30+j, 10, j%4, j%3, i, j)
		}
		answer.WriteString("\n" + strings.Repeat("Review **changes** in 界 and é before the next test.\n", 28) + "Done.")
		prompt := "Show the comparison again."
		lines += 1 + strings.Count(answer.String(), "\n") + 1
		records = append(records, userLine(prompt), assistantLine(fmt.Sprintf("wide-%03d", i), []map[string]any{textBlock(answer.String())}))
	}
	raw := jsonlLines(t, records...)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	t.Logf("wide logical=%d records=%d bytes=%d sha256=%s", lines, len(records), len(raw), digest)
	if lines != 10_000 || len(records) != 200 || len(raw) != 1799100 || digest != "9051d89a281444049354ddb2fedbdf54498de9f176d32e31de724d6bfe357028" {
		t.Fatal("reader wide fixture changed")
	}
	return raw
}

// h and l move the slice the window shows of every wide region on screen, by
// one cell, and 0 puts the regions back. Each key paints the frame on Update:
// the rows stay as they are and nothing is laid out. The window here shows
// the end of a code block and the table after it, which have different
// widths, with prose between them.
func TestReaderPanLatency(t *testing.T) {
	if os.Getenv("CAPY_FIND_BENCH") != "1" {
		t.Skip("opt-in reference workload: CAPY_FIND_BENCH=1")
	}
	t.Logf("terminal=100x30 Go=%s %s/%s GOMAXPROCS=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))
	m := readerModel(t, vault.PlatformClaudeCode, readerWideFixture(t))
	layout := m.viewer.active
	if len(layout.wide) != 200 {
		t.Fatalf("%d wide regions, want a code block and a table for each of 100 turns", len(layout.wide))
	}
	code, table := layout.wide[100], layout.wide[101]
	m.viewer.vp.SetYOffset(table.first - 14)
	top := m.viewer.vp.YOffset
	if code.limit <= top || table.first >= top+m.viewer.vp.Height || code.width == table.width {
		t.Fatalf("the window at %d does not show both regions: code %+v table %+v", top, code, table)
	}
	t.Logf("rows=%d regions=%d code=%d cells table=%d cells", len(layout.rows), len(layout.wide), code.width, table.width)
	prose := code.limit + 1 // after the blank row that follows the code
	// frame says what is wrong with a frame painted at the given offsets, or
	// nothing: the window did not move, each region shows its own slice and
	// its last row its end once the region is at its bound.
	frame := func(m Model, cmd tea.Cmd, want [2]int) string {
		v := m.viewer
		screen := strings.Split(ansi.Strip(m.View()), "\n")
		switch {
		case cmd != nil:
			return "the key scheduled work"
		case v.vp.YOffset != top || !sameRows(layout.rows, v.active.rows):
			return "the rows or the window changed"
		case v.panOf(100) != want[0] || v.panOf(101) != want[1]:
			return fmt.Sprintf("offsets %d and %d, want %v", v.panOf(100), v.panOf(101), want)
		}
		// The last line of the code and the first row under the table's rule,
		// which both end in a sentinel.
		for k, row := range []int{code.limit - 1, table.first + 2} {
			region := []wideSpan{code, table}[k]
			cells := 100
			lead := ""
			if want[k] > 0 {
				cells, lead = 99, cueLeft
			}
			cut := cutCells(drawn(layout.rows[row]), want[k], cells, false)
			text := cut.text
			if cut.more {
				text = cutCells(drawn(layout.rows[row]), want[k], cells-1, false).text + cueRight
			}
			if got := screen[1+row-top]; got != lead+text {
				return fmt.Sprintf("row %d shows %q, want %q", row, got, lead+text)
			}
			if want[k] == maxPan(region.width, 100) && !strings.Contains(screen[1+row-top], "END-050-") {
				return fmt.Sprintf("row %d at its bound does not show its end: %q", row, screen[1+row-top])
			}
		}
		if got := screen[1+prose-top]; got != "  Between them, prose that stays where it is." {
			return fmt.Sprintf("the prose between the regions shows %q", got)
		}
		return ""
	}
	if reason := frame(m, nil, [2]int{}); reason != "" {
		t.Fatal("before any key: " + reason)
	}
	bound := [2]int{maxPan(code.width, 100), maxPan(table.width, 100)}
	at := 0
	measureFindLatency(t, "pan/right", func() time.Duration {
		next, cmd := m.Update(keyMsg("l"))
		m = next.(Model)
		at++
		if reason := frame(m, cmd, [2]int{min(at, bound[0]), min(at, bound[1])}); reason != "" {
			t.Fatalf("after %d steps right: %s", at, reason)
		}
		return 0
	})
	if at < bound[1] || at >= bound[0] {
		t.Fatalf("%d steps do not reach the table's bound %d and stay within the code's %d", at, bound[1], bound[0])
	}
	measureFindLatency(t, "pan/left", func() time.Duration {
		next, cmd := m.Update(keyMsg("h"))
		m = next.(Model)
		at--
		// The table left its bound behind when the first step back was taken.
		if reason := frame(m, cmd, [2]int{at, max(0, bound[1]-(100-at))}); reason != "" {
			t.Fatalf("after stepping left to %d: %s", at, reason)
		}
		return 0
	})
	measureFindLatency(t, "pan/reset", func() time.Duration {
		for range 7 {
			next, _ := m.Update(keyMsg("l"))
			m = next.(Model)
		}
		start := time.Now()
		next, cmd := m.Update(keyMsg("0"))
		m = next.(Model)
		reason := frame(m, cmd, [2]int{})
		elapsed := time.Since(start)
		if reason != "" {
			t.Fatal("after 0: " + reason)
		}
		return elapsed
	})
}
