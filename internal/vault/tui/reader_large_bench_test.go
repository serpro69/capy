package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

func requireBench(t *testing.T) {
	t.Helper()
	if os.Getenv("CAPY_FIND_BENCH") != "1" {
		t.Skip("opt-in reference workload: CAPY_FIND_BENCH=1")
	}
}

// largeReader is the list on the one session whose answers are given, one
// turn for each. Enter opens it through the root model, as a reader does.
func largeReader(t *testing.T, answers ...string) Model {
	t.Helper()
	records := []map[string]any{}
	for i, answer := range answers {
		records = append(records, userLine("Show the output."), assistantLine(fmt.Sprintf("large-%04d", i), []map[string]any{textBlock(answer)}))
	}
	raw := jsonlLines(t, records...)
	t.Logf("terminal=100x30 Go=%s %s/%s GOMAXPROCS=%d answers=%d bytes=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH,
		runtime.GOMAXPROCS(0), len(answers), len(raw))
	st := &stubStore{sessions: []vault.Session{{UUID: "large", Platform: vault.PlatformClaudeCode, RawJSONL: raw}}, files: map[string][]vault.File{}}
	m, err := newModel(t.Context(), st, Options{})
	if err != nil {
		t.Fatal(err)
	}
	m.width, m.height = 100, 30
	return m.layoutSubmodels()
}

// openPending opens the session and leaves its layout to a worker that never
// runs, which is what the reader has while a layout takes long. The command is
// that worker.
func openPending(t *testing.T, listed Model) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := listed.Update(keyMsg("enter"))
	m := next.(Model)
	if cmd == nil || !m.viewer.reflowing() {
		t.Fatal("the opening queued no layout")
	}
	return m, cmd
}

// measureLeavePending times q on a reader whose layout is pending. Leaving
// cancels that layout, so every sample leaves an opening of its own.
func measureLeavePending(t *testing.T, name string, listed Model) {
	t.Helper()
	slowest, _ := sampleLatency(t, name, 20, func() time.Duration {
		m, layout := openPending(t, listed)
		start := time.Now()
		next, _ := m.Update(keyMsg("q"))
		m = next.(Model)
		screen := m.View()
		took := time.Since(start)
		if m.mode != modeList || screen == "" {
			t.Fatal("the reader did not return to the list")
		}
		output := make(chan findResultMsg, 8)
		<-dispatchFindLatency(layout, output)
		if result := <-output; !errors.Is(result.err, context.Canceled) {
			t.Fatalf("the layout of the reader who left goes on: %v", result.err)
		}
		return took
	})
	if slowest > 100*time.Millisecond {
		t.Errorf("%s exceeded the 100 ms gate: %v", name, slowest)
	}
}

// laidOut says what is wrong with the rows of an open transcript, or nothing:
// they are final, at a width and in a mode, and the page that g or G goes to
// shows every text asked of it.
func laidOut(m Model, width int, plain bool, pages map[string][]string) string {
	v := m.viewer
	switch {
	case v.layoutStale() || v.active.drafts != 0 || v.active.failures != 0:
		return "the rows are not final"
	case v.wrapWidth != width-1 || v.active.shown.prefs.plainText != plain:
		return fmt.Sprintf("laid out at %d, plain=%v", v.wrapWidth, v.active.shown.prefs.plainText)
	}
	for key, texts := range pages {
		next, _ := m.Update(keyMsg(key))
		screen := ansi.Strip(next.(Model).View())
		for _, text := range texts {
			if !strings.Contains(screen, text) {
				return fmt.Sprintf("%q is not on the page %s goes to", text, key)
			}
		}
	}
	return ""
}

// One answer holds a single code block above the highlighting limits, whose
// rows no window holds. It opens, pans and narrows from 100 to 80 columns in
// the same viewer, without the block ever reaching the Markdown renderer, and
// twice the block allocates about twice as much. A reader who leaves while
// the layout is pending is back on the list at once.
func TestReaderLargeFence(t *testing.T) {
	requireBench(t)
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	var prose atomic.Int32
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		if strings.Contains(body, "That is all.") {
			prose.Add(1)
		}
		if strings.Contains(body, "generated output") {
			t.Error("the code block reached the Markdown renderer")
		}
		return renderer(ctx, body, width, look)
	}
	perOpen, perResize := map[int]uint64{}, map[int]uint64{}
	for _, lines := range []int{5_000, 10_000} {
		t.Run(fmt.Sprint(lines), func(t *testing.T) {
			var source strings.Builder
			for i := range lines {
				fmt.Fprintf(&source, "%05d generated output %s END-%05d\n", i, strings.Repeat("value ", 16), i)
			}
			listed := largeReader(t, "The output:\n\n~~~text\n"+source.String()+"~~~\n\nThat is all.")
			first := "00000 generated output"
			lastLine := fmt.Sprintf("%05d generated output", lines-1)
			pages := map[string][]string{"g": {"The output:", first}, "G": {lastLine, "That is all."}}
			// block says what is wrong with the open block, or nothing: a row
			// for each line, in one region whose widest row can be panned to
			// its end on the last page.
			block := func(m Model, width int) string {
				regions := m.viewer.active.wide
				if len(regions) != 1 || regions[0].limit-regions[0].first != lines {
					return fmt.Sprintf("regions = %+v, want one with a row for each line", regions)
				}
				next, _ := m.Update(keyMsg("G"))
				m = next.(Model)
				for range maxPan(regions[0].width, width) {
					next, _ = m.Update(keyMsg("l"))
					m = next.(Model)
				}
				if end := fmt.Sprintf("END-%05d", lines-1); !strings.Contains(ansi.Strip(m.View()), end) {
					return end + " is out of reach"
				}
				return ""
			}
			measureFindLatency(t, "fence/first-frame", func() time.Duration {
				m, _ := openPending(t, listed)
				if !strings.Contains(ansi.Strip(m.View()), first) {
					t.Fatal("the first frame does not show the block")
				}
				return 0
			})
			measureLeavePending(t, "fence/leave pending", listed)
			var open Model
			_, perOpen[lines] = sampleLatency(t, "fence/open complete", 20, func() time.Duration {
				open = stepFindLatency(t, listed, keyMsg("enter"))
				return 0
			})
			if reason := laidOut(open, 100, false, pages) + block(open, 100); reason != "" {
				t.Fatal("opened: " + reason)
			}
			at := 0
			panned := open
			measureFindLatency(t, "fence/pan", func() time.Duration {
				next, cmd := panned.Update(keyMsg("l"))
				panned = next.(Model)
				at = min(at+1, maxPan(open.viewer.active.wide[0].width, 100))
				screen := ansi.Strip(panned.View())
				if cmd != nil || panned.viewer.panOf(0) != at || !strings.Contains(screen, cueLeft) {
					t.Fatalf("offset %d, want %d", panned.viewer.panOf(0), at)
				}
				return 0
			})
			measureFindLatency(t, "fence/resize first-frame", func() time.Duration {
				next, cmd := open.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
				m := next.(Model)
				if screen := ansi.Strip(m.View()); cmd == nil || !m.viewer.reflowing() || !strings.Contains(screen, first) || displayWidth(screen) > 80 {
					t.Fatal("the frame after the resize is not usable, or no layout is queued")
				}
				return 0
			})
			var narrow Model
			_, perResize[lines] = sampleLatency(t, "fence/resize complete", 20, func() time.Duration {
				narrow = stepFindLatency(t, open, tea.WindowSizeMsg{Width: 80, Height: 30})
				return 0
			})
			if reason := laidOut(narrow, 80, false, pages) + block(narrow, 80); reason != "" {
				t.Fatal("narrowed: " + reason)
			}
		})
	}
	if prose.Load() == 0 {
		t.Error("the prose around the block did not reach the Markdown renderer either")
	}
	for name, per := range map[string]map[int]uint64{"open": perOpen, "resize": perResize} {
		if per[5_000] > 0 && 2*per[10_000] > 5*per[5_000] {
			t.Errorf("%s allocates %d bytes for 10,000 lines and %d for half of them", name, per[10_000], per[5_000])
		}
	}
}

// Several megabytes of prose. The opening and the completed layouts are
// recorded: they grow with the session and have no limit. What the reader
// presses meanwhile has one, and rounds of both widths and both modes leave
// no layout behind.
func TestReaderLargeProse(t *testing.T) {
	requireBench(t)
	answers := make([]string, 400)
	for i := range answers {
		answers[i] = fmt.Sprintf("## Answer %03d\n\n", i) + strings.Repeat("Review **changes** in 界 and `handlers` before the next test, then [compare](https://example.com/d) them.\n\n- one *item*\n- another\n\n", 75) + fmt.Sprintf("END-%03d", i)
	}
	listed := largeReader(t, answers...)
	pages := map[string][]string{"g": {"Answer 000"}, "G": {"END-399"}}
	var held Model
	sampleLatency(t, "prose/first-frame", 20, func() time.Duration {
		held, _ = openPending(t, listed)
		if !strings.Contains(ansi.Strip(held.View()), "Answer 000") {
			t.Fatal("the first frame does not show the transcript")
		}
		return 0
	})
	measureFindLatency(t, "prose/held scroll", func() time.Duration {
		from := held.viewer.vp.YOffset
		next, cmd := held.Update(keyMsg("pgdown"))
		held = next.(Model)
		if _ = held.View(); cmd != nil || !held.viewer.reflowing() || held.viewer.vp.YOffset <= from {
			t.Fatal("the window did not move, or its layout is no longer pending")
		}
		return 0
	})
	held = Model{}
	measureLeavePending(t, "prose/held leave", listed)
	var m Model
	sampleLatency(t, "prose/open complete", 5, func() time.Duration {
		m = stepFindLatency(t, listed, keyMsg("enter"))
		return 0
	})
	if reason := laidOut(m, 100, false, pages); reason != "" {
		t.Fatal("opened: " + reason)
	}
	sampleLatency(t, "prose/resize complete", 5, func() time.Duration {
		narrow := stepFindLatency(t, m, tea.WindowSizeMsg{Width: 80, Height: 30})
		if reason := laidOut(narrow, 80, false, nil); reason != "" {
			t.Fatal("narrowed: " + reason)
		}
		return 0
	})
	measureFindLatency(t, "prose/scroll", func() time.Duration {
		from := m.viewer.vp.YOffset
		next, cmd := m.Update(keyMsg("pgdown"))
		m = next.(Model)
		if _ = m.View(); cmd != nil || m.viewer.vp.YOffset <= from {
			t.Fatal("the window did not move")
		}
		return 0
	})
	opened := findRetainedHeap(m)
	requireNoGrowth(t, &m, opened, func(t *testing.T, m Model) Model {
		for _, step := range []struct {
			msg   tea.Msg
			width int
			plain bool
		}{
			{tea.WindowSizeMsg{Width: 80, Height: 30}, 80, false},
			{keyMsg("m"), 80, true},
			{tea.WindowSizeMsg{Width: 100, Height: 30}, 100, true},
			{keyMsg("m"), 100, false},
		} {
			m = stepFindLatency(t, m, step.msg)
			if reason := laidOut(m, step.width, step.plain, nil); reason != "" {
				t.Fatalf("after %v: %s", step.msg, reason)
			}
		}
		return m
	})
}

// A child and a grandchild opened over the frozen Codex session, resized and
// left again, with a tool detail on the way, leave nothing but the parent.
func TestReaderNestedHeap(t *testing.T) {
	requireBench(t)
	raw := readerFixture(t, vault.PlatformCodex)
	m := readerModel(t, vault.PlatformCodex, raw)
	m.store = &stubStore{sessions: []vault.Session{
		{UUID: codexChildID, Platform: vault.PlatformCodex, RawJSONL: raw, ParentUUID: "reader"},
		{UUID: codexGrandchildID, Platform: vault.PlatformCodex, RawJSONL: raw, ParentUUID: codexChildID},
	}, files: map[string][]vault.File{}}
	requireNoGrowth(t, &m, findRetainedHeap(m), func(t *testing.T, m Model) Model {
		for depth, id := range []string{codexChildID, codexGrandchildID} {
			m = finishReaderLayout(t, m.openChild(id))
			if len(m.viewerStack) != depth+1 || m.viewer.sess.UUID != id {
				t.Fatalf("depth %d shows %s", len(m.viewerStack), m.viewer.sess.UUID)
			}
			m = stepFindLatency(t, m, tea.WindowSizeMsg{Width: 80 + 10*depth, Height: 30})
		}
		m = stepFindLatency(t, m, keyMsg("]"))
		m = stepFindLatency(t, m, keyMsg("enter"))
		if m.viewer.target.kind != viewerTargetTool {
			t.Fatal("no detail opened in the grandchild")
		}
		m = stepFindLatency(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
		for range 3 {
			m = stepFindLatency(t, m, keyMsg("q"))
		}
		if m.viewer.sess.UUID != "reader" || cap(m.viewerStack) != 0 || cap(m.viewer.parents) != 0 || m.viewer.layoutStale() {
			t.Fatalf("returned to %s with %d frames", m.viewer.sess.UUID, len(m.viewerStack))
		}
		return m
	})
}

// requireNoGrowth runs ten rounds that each end where they began, and holds
// the heap after the last to what it was before the first. One layout or frame
// kept would be megabytes, whether once or for each round.
func requireNoGrowth(t *testing.T, m *Model, opened uint64, round func(*testing.T, Model) Model) {
	t.Helper()
	var settled uint64
	for n := 1; n <= 10; n++ {
		// A subtest retires every command before the heap is read.
		if !t.Run(fmt.Sprintf("round %d", n), func(t *testing.T) { *m = round(t, *m) }) {
			return
		}
		if n == 2 {
			settled = findRetainedHeap(*m)
		}
	}
	final := findRetainedHeap(*m)
	t.Logf("retained heap: opened=%d after 2 rounds=%+d after 10 rounds=%+d", opened, int64(settled)-int64(opened), int64(final)-int64(opened))
	if grown := int64(final) - int64(opened); grown > 1<<20 {
		t.Errorf("the reader retains %d more bytes after ten rounds", grown)
	}
}
