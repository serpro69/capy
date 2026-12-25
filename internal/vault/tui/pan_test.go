package tui

import (
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A slice of a row is cut between graphemes and counted in cells. Sequences
// are never broken, the slice starts in the style its first cell has, and a
// style that is still in effect where it ends is closed.
func TestCutCells(t *testing.T) {
	for _, tc := range []struct {
		name        string
		row         string
		from, cells int
		gaps        bool
		want        string
		shown       int // the cells of want, as the terminal draws it
		more        bool
	}{
		{"whole row", "abcdef", 0, 6, false, "abcdef", 6, false},
		{"wider window", "abc", 0, 9, false, "abc", 3, false},
		{"right edge", "abcdef", 0, 4, false, "abcd", 4, true},
		{"left edge", "abcdef", 2, 4, false, "cdef", 4, false},
		{"both edges", "abcdef", 1, 3, false, "bcd", 3, true},
		{"past the end", "abc", 5, 4, false, "", 0, false},
		{"no cells", "abc", 1, 0, false, "", 0, true},
		{"negative cells", "abc", 1, -2, false, "", 0, true},
		{"style before the window", "\x1b[31mab\x1b[0mcd", 1, 2, false, "\x1b[31mb\x1b[0mc", 2, true},
		{"style open at the edge", "\x1b[1;31mabcdef\x1b[0m", 1, 3, false, "\x1b[1;31mbcd" + sgrReset, 3, true},
		{"reset kept inside", "ab\x1b[2mcd\x1b[0mef", 3, 3, false, "\x1b[2md\x1b[0mef", 3, false},
		{"styles that ended before the window", "\x1b[31ma\x1b[0m\x1b[1mb\x1b[0m\x1b[32mcd\x1b[0me", 3, 2, false, "\x1b[32md\x1b[0me", 2, false},
		{"a style ended where the window starts", "\x1b[31mab\x1b[0mcd", 2, 2, false, "\x1b[31m\x1b[0mcd", 2, false},
		{"wide graphemes", "界界界", 2, 4, false, "界界", 4, false},
		{"wide grapheme on the left edge", "界界界", 1, 4, false, " 界 ", 4, true},
		{"wide grapheme on the right edge", "a界b", 0, 2, false, "a ", 2, true},
		{"combining mark stays with its base", "e\u0301x", 0, 1, false, "e\u0301", 1, true},
		{"combining mark leaves with its base", "e\u0301x", 1, 1, false, "x", 1, false},
		{"emoji sequence is one grapheme", "a👨‍👩‍👧b", 1, 2, false, "👨‍👩‍👧", 2, true},
		{"a rune without width at the edge", "ab\u200b", 0, 2, false, "ab\u200b", 2, false},
		{"a rune without width before the window", "a\u200bbc", 2, 1, false, "c", 1, false},
		{"a mark parted from its base by a style leaves with it", "a\x1b[31m\u0301b\x1b[0m", 1, 1, false, "\x1b[31mb\x1b[0m", 1, false},
		{"and stays with a base the window shows", "a\x1b[31m\u0301\x1b[0mb", 0, 1, false, "a\x1b[31m\u0301\x1b[0m", 1, true},
		{"a mark after a grapheme across the left edge", "界\x1b[31m\u0301\x1b[0mx", 1, 2, false, " \x1b[31m\x1b[0mx", 2, false},
		{"a mark after a gap stays on its last blank", "ab" + gap(2) + "\u0301cd", 3, 3, true, " \u0301cd", 3, false},
		{"and leaves with a gap left of the window", "ab" + gap(2) + "\u0301cd", 4, 2, true, "cd", 2, false},
		{"a gap is its cells", "ab" + gap(3) + "cd", 0, 9, true, "ab   cd", 7, false},
		{"a gap across the left edge", "ab" + gap(3) + "cd", 3, 4, true, "  cd", 4, false},
		{"a gap across the right edge", "ab" + gap(3) + "cd", 1, 3, true, "b  ", 3, true},
		{"a gap wider than the window", "ab" + gap(1<<40) + "cd", 5, 4, true, "    ", 4, true},
		{"a gap left of the window", gap(1<<40) + "cd", 1<<40 - 1, 3, true, " cd", 3, false},
		{"a gap between styles", "\x1b[1mab\x1b[0m" + gap(2) + "\x1b[2mcd\x1b[0m", 1, 4, true, "\x1b[1mb\x1b[0m  \x1b[2mc\x1b[0m", 4, true},
		{"a gap of no cells", "ab" + gap(0) + "cd", 0, 9, true, "abcd", 4, false},
		{"a gap of fewer ends the row", "ab\t-3\tcd", 0, 9, true, "ab", 2, false},
		{"a tab that opens no gap ends the row", "ab\tcd", 0, 9, true, "ab", 2, false},
		{"a gap without a length ends the row", "ab\tx\tcd", 0, 9, true, "ab", 2, false},
		{"a row without gaps keeps its tab", "ab\t3\tcd", 0, 9, false, "ab\t3\tcd", 7, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cut := cutCells(tc.row, tc.from, tc.cells, tc.gaps)
			assert.Equal(t, tc.want, cut.text)
			if !strings.Contains(tc.want, "\t") {
				assert.Equal(t, tc.shown, ansi.StringWidth(cut.text))
			}
			assert.Equal(t, tc.more, cut.more)
		})
	}

	// Text before the window counts when it is more than spaces.
	assert.False(t, cutCells("    code", 4, 4, false).before, "a margin")
	assert.False(t, cutCells("code", 0, 2, false).before)
	assert.True(t, cutCells("    code", 5, 3, false).before)
	assert.True(t, cutCells("界界", 1, 3, false).before, "a grapheme across the edge")
	assert.True(t, cutCells("\x1b[2m x\x1b[0m  tail", 3, 4, false).before, "whatever its style")
	assert.False(t, cutCells(gap(6)+"code", 4, 4, true).before, "nor does a gap")
	assert.True(t, cutCells("a"+gap(6)+"code", 4, 4, true).before)
}

// drawn is a row with its gaps as the blank cells a window that holds all of
// it shows, without styling.
func drawn(row string) string {
	return ansi.Strip(cutCells(row, 0, 1<<20, true).text)
}

// Every offset shows a different slice, no cell hides under a cue, and the
// last one shows the end of the row: with a cue for each side that has more.
func TestPanRowReachesEveryCell(t *testing.T) {
	st := DefaultStyles()
	for _, window := range []int{4, 5, 12, 31} {
		for _, row := range []string{
			"    one two three four five six seven end",
			"\x1b[32m    func\x1b[0m main() { \x1b[1mprintln\x1b[0m(\"界界 wide 界\") } // end",
			"    界界界界界界界界界界界界 end",
			gap(2) + "\x1b[1mName\x1b[0m" + gap(9) + "\x1b[1m界界\x1b[0m" + gap(14) + "the end",
		} {
			plainRow := drawn(row)
			width := ansi.StringWidth(plainRow)
			last := maxPan(width, window)
			require.Positive(t, last)
			seen := make([]bool, width)
			shown := map[rune]bool{}
			for offset := 0; offset <= last; offset++ {
				painted := st.panRow(row, 0, offset, window, true)
				plain := ansi.Strip(painted)
				require.Equal(t, window, ansi.StringWidth(plain), "window %d offset %d: %q", window, offset, plain)
				body, cells := plain, window
				if offset > 0 {
					// The first cell is the cue.
					require.True(t, strings.HasPrefix(plain, cueLeft), "offset %d: %q", offset, plain)
					body, cells = strings.TrimPrefix(plain, cueLeft), cells-1
				}
				if offset < last {
					require.True(t, strings.HasSuffix(body, cueRight), "offset %d: more to the right: %q", offset, plain)
					body, cells = strings.TrimSuffix(body, cueRight), cells-1
				} else {
					require.False(t, strings.HasSuffix(body, cueRight), "the last offset shows the end: %q", plain)
					assert.True(t, strings.HasSuffix(body, "end"[max(0, 3-cells):]), "%q", plain)
				}
				assert.Equal(t, cutCells(plainRow, offset, cells, false).text, body, "window %d offset %d shows cells %d–%d", window, offset, offset, offset+cells)
				for cell := offset; cell < min(offset+cells, width); cell++ {
					seen[cell] = true
				}
				for _, r := range body {
					shown[r] = true
				}
				assert.False(t, endsStyledRow(painted), "offset %d leaves a style open: %q", offset, painted)
			}
			for cell, ok := range seen {
				assert.True(t, ok, "window %d: cell %d of %q is never shown", window, cell, plainRow)
			}
			// Also a grapheme of two cells, which a cut across it blanks.
			for _, r := range plainRow {
				assert.True(t, shown[r], "window %d: %q of %q is never shown whole", window, r, plainRow)
			}
		}
	}

	// A window too narrow for two cues and a wide grapheme between them shows
	// no cue: every cell is text, and the last offset shows the last cell.
	for window := 1; window <= 3; window++ {
		const row = "ab界cd界ef"
		last := maxPan(ansi.StringWidth(row), window)
		require.Equal(t, ansi.StringWidth(row)-window, last)
		for offset := 0; offset <= last; offset++ {
			painted := st.panRow(row, 0, offset, window, false)
			assert.Equal(t, cutCells(row, offset, window, false).text, painted, "window %d offset %d", window, offset)
			assert.Equal(t, window, ansi.StringWidth(painted), "window %d offset %d: %q", window, offset, painted)
		}
		assert.True(t, strings.HasSuffix(st.panRow(row, 0, last, window, false), "f"))
	}
	assert.Empty(t, st.panRow("abc", 0, 1, 0, false), "no window shows nothing")

	const window = 12
	// A row that ends left of the window says so, a row whose margin alone
	// is hidden does too, and a blank one says nothing.
	assert.Equal(t, cueLeft, ansi.Strip(st.panRow("    short", 0, 12, window, false)))
	assert.Equal(t, cueLeft+"   short", ansi.Strip(st.panRow("    short", 0, 1, window, false)))
	assert.Equal(t, cueLeft+"    "+cueRight, ansi.Strip(st.panRow("          text further right", 0, 1, 6, false)), "also where its text is still out of the window")
	assert.Equal(t, " ", ansi.Strip(st.panRow("    ", 0, 6, window, false)))
	assert.Equal(t, " ", ansi.Strip(st.panRow("", 0, 6, window, true)), "the row between two cells of a table")
	assert.Equal(t, cueLeft+"f", ansi.Strip(st.panRow("abcdef", 0, 5, window, false)))
	// A row is read up to the window's right edge, however long it is, and
	// what lies before the window is not copied: not its text to see whether
	// it is blank, and not the styles that ended there.
	long := "    " + strings.Repeat("x", 8<<20) + "END"
	styled := "    " + strings.Repeat("\x1b[31mx\x1b[0m", 1<<20) + "END"
	for _, tc := range []struct {
		row    string
		offset int
		want   string
	}{
		{long, 5, cueLeft + strings.Repeat("x", window-2) + cueRight},
		{long, maxPan(ansi.StringWidth(long), window), cueLeft + strings.Repeat("x", window-4) + "END"},
		{styled, maxPan(4+1<<20+3, window), cueLeft + strings.Repeat("x", window-4) + "END"},
		{gap(1<<40) + "END", maxPan(1<<40+3, window), cueLeft + strings.Repeat(" ", window-4) + "END"},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		painted := st.panRow(tc.row, 0, tc.offset, window, true)
		runtime.ReadMemStats(&after)
		assert.Equal(t, tc.want, ansi.Strip(painted))
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20), "painting a slice at %d does not copy the row", tc.offset)
	}

	assert.Equal(t, 0, maxPan(window, window), "a region the window holds does not pan")
	assert.Equal(t, 0, maxPan(40, 0), "nor one in a window that was not measured")
	assert.Equal(t, 2, maxPan(window+1, window), "one cell for the cue and one for the text")
	assert.Equal(t, 2, maxPan(cueWindow+1, cueWindow))
	assert.Equal(t, 1, maxPan(cueWindow, cueWindow-1), "a window without cues gives no cell to one")
}

// endsStyledRow reports whether a style is still in effect where a row ends.
func endsStyledRow(row string) bool {
	styled := false
	for {
		_, rest, found := strings.Cut(row, "\x1b[")
		if !found {
			return styled
		}
		params, after, _ := strings.Cut(rest, "m")
		styled, _ = sgrState(params, styled, false)
		row = after
	}
}

// wideViewer is a viewer over three answers whose rows are replaced by hand:
// prose, a region of 60 cells, prose, a region of 90 cells and prose. The
// default build lays out no region of its own, and the pan keys act on what a
// layout records, whichever build made it.
func wideViewer(t *testing.T, width, height int) viewerModel {
	t.Helper()
	v := prefsFindViewer(t, readerPrefs{}, []vault.TranscriptMessage{{Role: vault.RoleAssistant, Body: "placeholder"}}, width, height)
	rt := v.active
	narrow := "    " + strings.Repeat("n", 53) + "END"
	broad := "    " + strings.Repeat("b", 83) + "END"
	rt.rows = []string{rt.rows[0], "prose one", narrow, "    short", "prose two", broad, broad, "prose three", ""}
	rt.wide = []wideSpan{{first: 2, limit: 4, width: 60}, {first: 5, limit: 7, width: 90}}
	return v.withLayout(rt, v.contentWidth(), 0)
}

// h and l move every region the window paints, each within its own extent,
// and 0 puts them back. Prose never moves, and a region off screen keeps the
// offset it has.
func TestViewerPansVisibleRegions(t *testing.T) {
	const width = 40
	v := wideViewer(t, width, 20)
	screen := func(v viewerModel) []string { return strings.Split(ansi.Strip(v.normalViewport()), "\n") }
	start := screen(v)
	require.Equal(t, "prose one", start[1])
	assert.True(t, strings.HasSuffix(start[2], cueRight), "an overflow cue: %q", start[2])
	assert.Equal(t, "    short", start[3], "a row the window holds has no cue")
	assert.Contains(t, ansi.Strip(v.helpLine()), "h/l pan · 0 reset")
	assert.Nil(t, v.pan)

	v = findKey(t, v, "h")
	assert.Nil(t, v.pan, "nothing lies to the left of the first cell")
	v = findKey(t, v, "l")
	assert.Equal(t, []int{1, 1}, v.pan)
	before := v
	v = findKey(t, v, "l")
	assert.Equal(t, []int{2, 2}, v.pan)
	assert.Equal(t, []int{1, 1}, before.pan, "an earlier model keeps its own offsets")
	for range 200 {
		v = findKey(t, v, "l")
	}
	assert.Equal(t, []int{maxPan(60, width), maxPan(90, width)}, v.pan, "each region stops at its own end")
	end := screen(v)
	assert.True(t, strings.HasSuffix(end[2], "END"), "%q", end[2])
	assert.True(t, strings.HasSuffix(end[5], "END"), "%q", end[5])
	assert.True(t, strings.HasPrefix(end[2], cueLeft))
	assert.Equal(t, cueLeft, end[3], "a short row of a panned region lies to the left")
	for _, row := range []int{0, 1, 4, 7} {
		assert.Equal(t, start[row], end[row], "prose stays where it is")
	}

	for range 3 {
		v = findKey(t, v, "h")
	}
	assert.Equal(t, []int{maxPan(60, width) - 3, maxPan(90, width) - 3}, v.pan)
	v = findKey(t, v, "0")
	assert.Equal(t, []int{0, 0}, v.pan)
	assert.Equal(t, start, screen(v))

	// Only the regions in the window move.
	v.vp.Height = 4
	v = findKey(t, findKey(t, v, "l"), "l")
	assert.Equal(t, []int{2, 0}, v.pan)
	v.vp.SetYOffset(4)
	v = findKey(t, v, "l")
	assert.Equal(t, []int{2, 1}, v.pan)
	v = findKey(t, v, "0")
	assert.Equal(t, []int{2, 0}, v.pan, "a region off screen keeps its offset")

	// Other rows start at their first cell again.
	assert.Nil(t, v.withLayout(v.active, v.wrapWidth, 0).pan)

	// A window that holds a region gives it no cue and no offset, whatever
	// the reader chose in a narrower one.
	v = v.setSize(75, 20)
	assert.Equal(t, 0, v.panOf(0))
	assert.Equal(t, 0, v.panOf(1))
	v.pan = []int{9, 9}
	assert.Equal(t, 0, v.panOf(0))
	assert.Equal(t, 9, v.panOf(1))
	roomy := screen(v)
	assert.True(t, strings.HasSuffix(roomy[2], "END") && !strings.HasPrefix(roomy[2], cueLeft), "%q", roomy[2])
	assert.True(t, strings.HasSuffix(roomy[5], cueRight))
	assert.Contains(t, ansi.Strip(v.helpLine()), "h/l pan")

	// One that holds every region has nothing to pan and says nothing of it.
	v = v.setSize(120, 20)
	assert.NotContains(t, ansi.Strip(v.helpLine()), "h/l pan")
	assert.Equal(t, v.active.rows[5], screen(v)[5])
	// A window that was not measured clips nothing.
	v.width = 0
	assert.Equal(t, v.active.rows[5], screen(v)[5])
	assert.Equal(t, v.active.rows[2], screen(v)[2])
}

// A transcript with no region has nothing to pan: the keys change nothing and
// the help line does not name them. The default build never lays one out.
func TestViewerWithoutWideRowsDoesNotPan(t *testing.T) {
	long := "x := " + strings.Repeat("value + ", 40) + "end"
	v := findTestViewer(t, []vault.TranscriptMessage{{Role: vault.RoleUser, Body: long}}, 40, 12)
	before := v.View()
	if !canRenderMarkdown {
		assistant := findTestViewer(t, []vault.TranscriptMessage{{Role: vault.RoleAssistant, Body: "```\n" + long + "\n```"}}, 40, 12)
		assert.Empty(t, assistant.active.wide, "plain text is wrapped")
	}
	assert.Empty(t, v.active.wide)
	assert.NotContains(t, ansi.Strip(before), "h/l pan")
	for _, key := range []string{"l", "l", "h", "0"} {
		v = findKey(t, v, key)
	}
	assert.Nil(t, v.pan)
	assert.Equal(t, before, v.View())
}
