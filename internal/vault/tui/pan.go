package tui

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// A wide region is a run of rows the layout did not wrap: a code block or a
// table. Its rows hold their whole text, tabs expanded. A window that cannot
// hold them shows a slice, which h and l move and 0 puts back. Every region on
// screen moves, each within its own extent, so a second one is in reach even
// where the transcript does not scroll. The prose around a region is wrapped
// and stays where it is.
//
// A region is recorded whatever its width. Whether it pans is decided against
// the window as it is when it is painted (maxPan), so a block that fitted the
// width it was laid out for is in reach as soon as the window is narrower,
// before the rows of the new width arrive.
//
// A region inside a prompt is painted between the prompt's borders
// (regionWindow): its window is narrower, and starts after the cell the left
// border stands in. So does the window of a region that starts an assistant
// message's prose: the message's cue stands in that cell on its first row,
// whether the reader panned it or not.

// wideSpan is one such run: rows [first, limit) of a layout, or of one
// element's own text, and the cells of its widest row.
type wideSpan struct {
	first, limit, width int
	// gaps marks rows that hold runs of blank cells as their length (gap), to
	// be drawn only where a window shows them: a table's.
	gaps bool
	// framed marks a region of a layout that lies inside a prompt, whose
	// borders take a cell on either side of it.
	framed bool
	// cued marks a region of a layout that starts on the row of an assistant
	// message's cue, which takes the first cell of that row.
	cued bool
}

// from returns the span counted from another first row.
func (w wideSpan) from(row int) wideSpan {
	w.first, w.limit = row+w.first, row+w.limit
	return w
}

// gap stands in a row for n blank cells: their number between two tabs. A
// row with gaps holds no other tab.
func gap(n int) string {
	return "\t" + strconv.Itoa(n) + "\t"
}

// widestSpan is the span over all of rows, as wide as the widest of them.
func widestSpan(rows []string) wideSpan {
	widest := 0
	for _, row := range rows {
		widest = max(widest, ansi.StringWidth(row))
	}
	return wideSpan{limit: len(rows), width: widest}
}

// wideAt returns the position in wide of the region that holds a row, or -1.
func (r renderedTranscript) wideAt(row int) int {
	k := sort.Search(len(r.wide), func(k int) bool { return r.wide[k].limit > row })
	if k < len(r.wide) && r.wide[k].first <= row {
		return k
	}
	return -1
}

// cueWindow is the narrowest window that shows overflow cues: narrower, the
// two cues would leave no room for a grapheme of two cells between them.
const cueWindow = 4

// maxPan is how far a region of a width pans in a window: until its last cell
// stands in the window's last one. A panned row gives its first cell to the
// cue, so one more step than the difference is needed. A region the window
// holds does not pan.
func maxPan(width, window int) int {
	switch {
	case window <= 0 || width <= window:
		return 0
	case window < cueWindow:
		return width - window
	}
	return width - window + 1
}

// regionWindow is where the rows of a region are painted: the cell of a row
// that stands first before the reader pans, and how many cells are shown. A
// region fills the terminal's width from its first cell, and a window that
// was not measured shows it whole. One that starts on the row of a cue does
// both from its second cell on: the first is the cue's on that row and blank
// on the others (paintWide), so every row of the region keeps its columns. One
// inside a prompt lies between the prompt's borders, whose left one stands in
// the first cell of the gutter. The borders follow the content width, which a
// window that was not measured has too (contentWidth).
func (m viewerModel) regionWindow(region int) (base, cells int) {
	span := m.active.wide[region]
	if span.cued {
		base = 1
	}
	switch {
	case span.framed:
		return 1, max(m.contentWidth()-2, 0)
	case m.width <= 0:
		return base, span.width
	}
	return base, m.width - base
}

// regionRow paints a row of a region in the region's window, at the reader's
// offset. The cell before the window of a region with one is its caller's.
func (m viewerModel) regionRow(region int, line string) string {
	base, cells := m.regionWindow(region)
	return m.styles.panRow(line, base, m.panOf(region), cells, m.active.wide[region].gaps)
}

// regionPan is how far a region pans in its window as it is now.
func (m viewerModel) regionPan(region int) int {
	base, cells := m.regionWindow(region)
	return maxPan(m.active.wide[region].width-base, cells)
}

// panOf is the offset a region is painted at: the reader's, held to the extent
// the region has in the window as it is now.
func (m viewerModel) panOf(region int) int {
	if region < 0 || region >= len(m.pan) {
		return 0
	}
	return min(m.pan[region], m.regionPan(region))
}

// panned moves every region the window paints, each within its own extent.
// move maps a region's offset to the one the reader asks for.
func (m viewerModel) panned(move func(offset int) int) viewerModel {
	var next []int
	for _, row := range m.windowRows() {
		region := m.active.wideAt(row)
		if region < 0 {
			continue
		}
		at := m.panOf(region)
		to := min(max(move(at), 0), m.regionPan(region))
		if to == at && (region >= len(m.pan) || m.pan[region] == at) {
			continue
		}
		if next == nil {
			// Frames and earlier models share the offsets they have.
			next = make([]int, len(m.active.wide))
			copy(next, m.pan)
		}
		next[region] = to
	}
	if next != nil {
		m.pan = next
	}
	return m
}

// overflows reports whether the window paints a region it cannot hold.
func (m viewerModel) overflows() bool {
	return slices.ContainsFunc(m.windowRows(), func(row int) bool {
		region := m.active.wideAt(row)
		return region >= 0 && m.regionPan(region) > 0
	})
}

// paintWide paints a row of a region at the reader's offset, or reports that
// the row is in none. The borders of a prompt are no part of it (paintPrompt),
// nor is the cue on the first row of a region that starts an assistant
// message's prose (paintLead): the other rows of such a region leave that cell
// blank.
func (m viewerModel) paintWide(row int, line string) (string, bool) {
	region := m.active.wideAt(row)
	if region < 0 {
		return "", false
	}
	text := m.regionRow(region, line)
	if m.active.wide[region].cued {
		text = " " + text
	}
	return text, true
}

// Overflow cues stand in the first and the last cell of a panned row. They
// are no part of its text.
const (
	cueLeft  = "‹"
	cueRight = "›"
)

// panRow paints the slice of a wide row that a window of the given cells
// shows from an offset on. The window starts at the row's cell base before the
// reader pans: the cells left of it are a gutter that something else is
// painted in. A panned row gives its first cell to the cue that says it does
// not start at its first cell, and a row with more to its right ends in the
// other cue, so the text between them never hides under one. A blank row of a
// panned region keeps that cell blank: every row of a region starts in the
// same column. A window too narrow for cues shows none. Only the cells up to
// the window's right edge are read, however long the row is.
func (s Styles) panRow(row string, base, offset, window int, gaps bool) string {
	cues := window >= cueWindow
	cells := window
	if cues && offset > 0 {
		cells--
	}
	from := base + offset
	cut := cutCells(row, from, cells, gaps)
	text := cut.text
	if cues && cut.more {
		// Every cell up to the cue is taken: a grapheme across the edge
		// leaves its cells blank.
		text = cutCells(row, from, cells-1, gaps).text + s.Help.Render(cueRight)
	}
	switch {
	case !cues || offset <= 0:
		return text
	case !cut.before && !cut.more && strings.TrimSpace(ansi.Strip(cut.text)) == "":
		return " " + text
	}
	return s.Help.Render(cueLeft) + text
}

// cellSlice is the part of a row that a window shows: its text, and whether
// the row has text other than spaces before it and anything after it.
type cellSlice struct {
	text         string
	before, more bool
}

// cutCells returns the cells [from, from+cells) of a row. The cut falls
// between graphemes: one that lies across an edge leaves its cells in the
// window blank, so that every row of a region keeps its columns. A mark
// without a cell of its own goes where the cell before it goes, also where a
// change of style stands between the two, as between two tokens of
// highlighted code. A row holds text and SGR sequences only
// (safeMarkdownOutput, lipgloss), and with gaps set also runs of blank cells
// written as their length (gap), of which only the cells inside the window
// are generated. The slice starts in the style the row has there: every
// sequence since the last one left of the window that ended all styles is
// kept. A style still in effect where the slice ends is closed. Nothing right
// of the window is read.
func cutCells(row string, from, cells int, gaps bool) cellSlice {
	var b []byte
	var cut cellSlice
	end := from + max(cells, 0)
	at, styled := 0, false
	// based is whether the cell a mark would join is in the slice: a grapheme
	// that is shown whole, or the last blank of a gap.
	based := true
	for i := 0; i < len(row); {
		if strings.HasPrefix(row[i:], "\x1b[") {
			n := strings.IndexByte(row[i:], 'm')
			if n < 0 {
				break
			}
			if styled, _ = sgrState(row[i+2:i+n], styled, false); !styled && at < from {
				// Nothing of the row is in the slice yet and none of its
				// styles is in effect: the sequences so far change nothing.
				b = b[:0]
			} else {
				b = append(b, row[i:i+n+1]...)
			}
			i += n + 1
			continue
		}
		cluster, width, blank := row[i:i+1], 1, false
		switch {
		case gaps && row[i] == '\t':
			size := strings.IndexByte(row[i+1:], '\t')
			n, err := strconv.Atoi(row[i+1 : i+1+max(size, 0)])
			if size < 0 || err != nil || n < 0 {
				// No gap this package wrote: the row ends here.
				i = len(row)
				continue
			}
			cluster, width, blank = row[i:i+size+2], n, true
		case row[i] >= 0x80 || i+1 < len(row) && row[i+1] >= 0x80:
			// A mark can join the ASCII rune before it.
			cluster, width = ansi.FirstGraphemeCluster(row[i:], ansi.GraphemeWidth)
		}
		if width > 0 && at >= end {
			cut.more = true
			break
		}
		i += len(cluster)
		shown := !blank && at >= from && at+width <= end
		if width > 0 {
			based = shown || blank && at+width > from && at+width <= end
		}
		if shown && (width > 0 || based) {
			b = append(b, cluster...)
		} else {
			// A gap, or a grapheme left of the window or across one of its
			// edges: the cells inside the window are blank. A mark without
			// its base has none.
			for range min(at+width, end) - max(at, from) {
				b = append(b, ' ')
			}
			cut.before = cut.before || at < from && !blank && cluster != " "
			cut.more = cut.more || at+width > end
		}
		at += width
	}
	if styled {
		b = append(b, sgrReset...)
	}
	cut.text = string(b)
	return cut
}
