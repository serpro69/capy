package tui

import (
	"bytes"
	"context"
	"html"
	"sort"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// The renderer takes a document as one string and wraps all of it at one
// width, code lines and table cells with the prose. This file reads the block
// structure of a document first, with the parser the renderer uses, and lays
// the blocks that must not be wrapped out itself:
//
//   - A code block is one row for each of its lines. A bounded one is
//     highlighted here, token by token. A larger one is shown as its escaped
//     lines.
//   - A table is drawn from its parsed cells, aligned and not wrapped.
//
// Neither reaches the renderer. The text between such blocks goes to it run by
// run, with the reference definitions of the whole document before a run that
// can refer to one. A document
// with no such block is rendered whole. One whose blocks cannot be cut out of
// it, such as a code block inside a list, is shown as its escaped source with
// its code and table lines intact (literalRows). So is one with HTML outside
// code and tables: the renderer drops every tag and comment, and with them
// text such as the type in Vec<String>.

const (
	// A code block above either limit is not highlighted: a lexer's work
	// grows with the block, and cannot be interrupted.
	maxHighlightBytes = 64 << 10
	maxHighlightLines = 1024

	// markdownMargin is the left margin of a rendered document: the gutter
	// every row of prose leaves. A code block has the same margin again.
	markdownMargin = proseGutter

	// tableGutter is how many cells separate two columns of a table.
	tableGutter = 2

	// maxTableCells bounds the cells the tables of one document can take below
	// their headers, whose cells are no more than the source writes. The
	// parser gives every row a cell for each column the table declares,
	// written or not, so a few kilobytes of source could fill gigabytes. A
	// document above the limit is not parsed.
	maxTableCells = 1 << 16

	// maxDefinitionCopies bounds the bytes of reference definitions that the
	// runs of one document are given together. Every run that can refer to
	// one gets all of them, so a document with many of both is not cut. It
	// also bounds what the references in its tables add to their cells.
	maxDefinitionCopies = 1 << 20

	// layoutCheckRows is how many rows of a block are laid out between two
	// looks at the context, or how many tokens of code are read.
	layoutCheckRows = 256
)

// markdownParser is the parser of the pinned renderer (glamour.NewTermRenderer),
// so that the blocks found here are the blocks it renders. The parser keeps
// its state in a context of each call. It is not documented as safe for
// concurrent use, and layouts of different frames can overlap.
var (
	markdownParserMu sync.Mutex
	markdownParser   = sync.OnceValue(func() parser.Parser {
		return goldmark.New(
			goldmark.WithExtensions(extension.GFM, extension.DefinitionList),
			goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		).Parser()
	})
)

func parseMarkdown(src []byte) (ast.Node, parser.Context) {
	pc := parser.NewContext()
	markdownParserMu.Lock()
	defer markdownParserMu.Unlock()
	return markdownParser().Parse(text.NewReader(src), parser.WithContext(pc)), pc
}

type pieceKind uint8

const (
	pieceProse pieceKind = iota // blocks the renderer lays out at the width
	pieceCode
	pieceTable
)

// markdownPiece is a run of a document's source that is laid out on its own.
type markdownPiece struct {
	kind       pieceKind
	start, end int
	node       ast.Node // the code block or the table
}

// markdownPlan is how one document is laid out. Its ranges are offsets into
// the escaped text it was made from, never into the transcript's own bytes.
type markdownPlan struct {
	text string
	src  []byte // the same bytes, as the parser's nodes read them
	// pieces are the document in order, when it holds a block that is kept
	// from the renderer's width. Nil for a document that is rendered whole.
	pieces []markdownPiece
	// defs are the document's reference definitions, written out for each run
	// of prose: a link can be defined after the table it precedes.
	defs string
	// literal marks a document that is shown as its escaped source, and
	// intact the ranges of whole lines in it that are code or table rows. One
	// that was not parsed (maxTableCells) has none.
	literal bool
	intact  [][2]int
}

// planMarkdown reads the block structure of an escaped document and decides
// how it is laid out.
func planMarkdown(escaped string) markdownPlan {
	plan := markdownPlan{text: escaped}
	if !mayHoldBlocks(escaped) {
		return plan
	}
	if tableCells(escaped) > maxTableCells {
		plan.literal = true
		return plan
	}
	plan.src = []byte(escaped)
	root, pc := parseMarkdown(plan.src)
	// apart are the code blocks and tables, in document order.
	var apart []ast.Node
	nested, dropped := false, false
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindFencedCodeBlock, ast.KindCodeBlock, east.KindTable:
			apart = append(apart, n)
			nested = nested || n.Parent() != root
			return ast.WalkSkipChildren, nil
		case ast.KindRawHTML, ast.KindHTMLBlock:
			dropped = true
		}
		return ast.WalkContinue, nil
	})
	if len(apart) == 0 && !dropped {
		return plan
	}
	if !nested && !dropped && plan.partition(root, pc, apart) {
		return plan
	}
	// The renderer cannot be given part of a list or a quote, and a block
	// whose lines were not found is not guessed at.
	plan.pieces, plan.defs, plan.literal = nil, "", true
	for _, n := range apart {
		if start, end, ok := blockLines(n, plan.src); ok {
			plan.intact = append(plan.intact, [2]int{start, end})
		}
	}
	return plan
}

// mayHoldBlocks reports whether a document can hold a code block, a table or
// HTML at all, so that the many that cannot are not parsed twice. A code block
// needs a fence, or a line indented by four columns, which takes four spaces
// or a tab. A table needs a delimiter row, which takes a pipe or a colon
// beside a dash.
func mayHoldBlocks(text string) bool {
	if strings.ContainsAny(text, "|\t<") {
		return true
	}
	for _, mark := range []string{"```", "~~~", "    ", ":-", "-:"} {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

// tableCells is at least how many cells the parser would make for the rows
// under the headers of a document's tables, found without parsing it. It
// stops counting above maxTableCells. A table lies inside a run of lines
// without a blank one, and each line after its delimiter row is a row with a
// cell for every declared column. So a line counts for the widest row above
// it in its run that could be a delimiter row, whether the parser takes it
// for one or not.
func tableCells(text string) int {
	cells, columns := 0, 0
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Trim(line, " \t") == "" {
			columns = 0
			continue
		}
		if cells += columns; cells > maxTableCells {
			break
		}
		columns = max(columns, declaredColumns(line))
	}
	return cells
}

// declaredColumns is how many columns a line declares if it is a delimiter
// row, possibly after the markers of a quote or a list. It can be more, and
// is zero for a line that cannot be one. Dashes alone under a line of text
// make it a heading.
func declaredColumns(line string) int {
	const delimiters = "|-: \t"
	row := line[len(strings.TrimRight(line, delimiters)):]
	if !strings.Contains(row, "-") || !strings.ContainsAny(row, "|:") {
		return 0
	}
	row = strings.Trim(row, " \t")
	row = strings.TrimSuffix(strings.TrimPrefix(row, "|"), "|")
	return strings.Count(row, "|") + 1
}

// partition cuts the document at its top-level code blocks and tables: each
// of them is a piece, and so is every run of other blocks between two.
// Top-level blocks read the same on their own as in their document, but for
// the reference definitions, which each run is given again. It reports false
// when it cannot vouch for the cut or afford it: a block whose lines it did
// not find, a definition it cannot write out again, or more definitions than
// its runs can each be given or its cells can each show.
func (p *markdownPlan) partition(root ast.Node, pc parser.Context, apart []ast.Node) bool {
	defs, ok := referenceDefinitions(pc.References())
	if !ok {
		return false
	}
	p.defs = defs
	at, prose := 0, false
	flush := func(end int) {
		if prose {
			p.pieces = append(p.pieces, markdownPiece{kind: pieceProse, start: at, end: end})
		}
		prose = false
	}
	// Both are in document order.
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		if len(apart) == 0 || apart[0] != n {
			prose = prose || !definitionsOnly(n)
			continue
		}
		apart = apart[1:]
		start, end, ok := blockExtent(n, p.src)
		if !ok || start < at {
			return false
		}
		flush(start)
		kind := pieceCode
		if n.Kind() == east.KindTable {
			kind = pieceTable
		}
		p.pieces = append(p.pieces, markdownPiece{kind: kind, start: start, end: end, node: n})
		at = end
	}
	flush(len(p.text))
	copies := 0
	for _, piece := range p.pieces {
		if piece.kind == pieceProse && p.refers(piece) {
			copies += len(p.defs)
		}
	}
	return copies <= maxDefinitionCopies && p.cellDestinations()-len(p.text) <= maxDefinitionCopies
}

// cellDestinations is how many bytes of link and image destinations the
// document's tables show. Those written where they are shown are no more
// than the document. A reference shows the destination of its definition
// again.
func (p markdownPlan) cellDestinations() int {
	size := 0
	for _, piece := range p.pieces {
		if piece.kind != pieceTable {
			continue
		}
		_ = ast.Walk(piece.node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if entering {
				switch n := n.(type) {
				case *ast.Link:
					size += len(n.Destination)
				case *ast.Image:
					size += len(n.Destination)
				}
			}
			return ast.WalkContinue, nil
		})
	}
	return size
}

// refers reports whether a run of prose is given the document's reference
// definitions: when there are any, and it holds the bracket that every
// reference starts with.
func (p markdownPlan) refers(piece markdownPiece) bool {
	return p.defs != "" && strings.Contains(p.text[piece.start:piece.end], "[")
}

// run is the document the renderer is given for a run of prose.
func (p markdownPlan) run(piece markdownPiece) string {
	if p.refers(piece) {
		return p.defs + p.text[piece.start:piece.end]
	}
	return p.text[piece.start:piece.end]
}

// definitionsOnly reports the empty block the parser leaves where a paragraph
// held nothing but link reference definitions. It renders as nothing.
func definitionsOnly(n ast.Node) bool {
	return n.Kind() == ast.KindTextBlock && n.Lines().Len() == 0 && !n.HasChildren()
}

// referenceDefinitions writes a document's link reference definitions out as
// source that defines the same references, in a stable order. The parser
// keeps the label, the destination and the title as they were written, and
// not the lines they stood on. It reports false when the text it wrote does
// not read back as these definitions: a line that is no definition defines
// nothing.
func referenceDefinitions(refs []parser.Reference) (string, bool) {
	if len(refs) == 0 {
		return "", true
	}
	sort.Slice(refs, func(i, j int) bool { return bytes.Compare(refs[i].Label(), refs[j].Label()) < 0 })
	var b strings.Builder
	for _, ref := range refs {
		b.WriteByte('[')
		b.Write(ref.Label())
		b.WriteString("]: ")
		if dest := ref.Destination(); bareDestination(dest) {
			b.Write(dest)
		} else {
			b.WriteByte('<')
			b.Write(dest)
			b.WriteByte('>')
		}
		if title := ref.Title(); title != nil {
			open, end := titleQuotes(title)
			b.WriteByte(' ')
			b.WriteByte(open)
			b.Write(title)
			b.WriteByte(end)
		}
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	defs := b.String()
	if tableCells(defs) > maxTableCells {
		// The lines of titles stand without the blank ones between them now.
		return "", false
	}
	_, pc := parseMarkdown([]byte(defs))
	for _, ref := range refs {
		got, ok := pc.Reference(util.ToLinkReference(ref.Label()))
		if !ok || !bytes.Equal(got.Destination(), ref.Destination()) || !bytes.Equal(got.Title(), ref.Title()) {
			return "", false
		}
	}
	return defs, true
}

// bareDestination reports whether a link destination can be written without
// angle brackets: no space, and parentheses that balance.
func bareDestination(dest []byte) bool {
	if len(dest) == 0 || dest[0] == '<' {
		return false
	}
	depth := 0
	for i := 0; i < len(dest); i++ {
		switch c := dest[i]; {
		case c == '\\':
			i++
		case c <= ' ':
			return false
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// titleQuotes picks the delimiters a link title is written between: a pair
// the title does not hold unescaped. A title was written between one of the
// three, which it therefore leaves free.
func titleQuotes(title []byte) (open, end byte) {
	for _, pair := range [][2]byte{{'"', '"'}, {'\'', '\''}} {
		free := true
		for i := 0; i < len(title) && free; i++ {
			switch title[i] {
			case '\\':
				i++
			case pair[0]:
				free = false
			}
		}
		if free {
			return pair[0], pair[1]
		}
	}
	return '(', ')'
}

// lineStart is the offset of the first byte of the line that holds at.
func lineStart(src []byte, at int) int {
	return bytes.LastIndexByte(src[:at], '\n') + 1
}

// lineEnd is the offset after the line that holds at, its newline included.
func lineEnd(src []byte, at int) int {
	if i := bytes.IndexByte(src[at:], '\n'); i >= 0 {
		return at + i + 1
	}
	return len(src)
}

// blockExtent is the source of a top-level block that is kept apart: all its
// lines, from the first byte of the first to the newline of the last.
func blockExtent(n ast.Node, src []byte) (start, end int, ok bool) {
	fence, fenced := n.(*ast.FencedCodeBlock)
	if !fenced {
		return blockLines(n, src)
	}
	// The node records its content lines and its info string. The opening
	// line is the one before the first content line, and at the top level
	// every line up to the closing one is content.
	lines := fence.Lines()
	switch n := lines.Len(); {
	case n > 0:
		start = lineStart(src, max(lineStart(src, lines.At(0).Start)-1, 0))
		end = lines.At(n - 1).Stop
	case fence.Info != nil:
		start = lineStart(src, fence.Info.Segment.Start)
		end = lineEnd(src, start)
	default:
		return 0, 0, false // an empty fence without an info string records no line
	}
	// The line after the content closes the fence, unless the document ends
	// first.
	return start, lineEnd(src, end), true
}

// blockLines is the range of whole lines that hold a code block's content, or
// a table's rows, at any depth. Inside a list or a quote those lines start
// with the container's own markers.
func blockLines(n ast.Node, src []byte) (start, end int, ok bool) {
	if n.Kind() == east.KindTable {
		// A table is one line for its header, one for the delimiter row and
		// one for each row after it. A cell records where its text is, and
		// not every empty one does: the first cell with a record places its
		// row, and the header is as many lines before it.
		back := 0
	rows:
		for row := n.FirstChild(); row != nil; row = row.NextSibling() {
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				if cell.Lines().Len() > 0 {
					start, ok = lineStart(src, cell.Lines().At(0).Start), true
					break rows
				}
			}
			back++
		}
		if !ok {
			return 0, 0, false
		}
		if back > 0 {
			back++ // the delimiter row
		}
		for ; back > 0; back-- {
			start = lineStart(src, max(start-1, 0))
		}
		end = start
		for range n.ChildCount() + 1 {
			end = lineEnd(src, end)
		}
		return start, end, true
	}
	lines := n.Lines()
	if lines.Len() == 0 {
		return 0, 0, false
	}
	// A line of a block is recorded with its newline.
	return lineStart(src, lines.At(0).Start), lines.At(lines.Len() - 1).Stop, true
}

// cellMark is the markup a run of a table cell's text stands in. Marks nest:
// a run can have several.
type cellMark struct{ strong, emph, struck, code, link, image bool }

// cellRun is text of a table cell that is written one way.
type cellRun struct {
	text string
	mark cellMark
}

// cellReader collects the runs of one table cell from its parsed nodes. The
// result reads as the renderer writes the same markup in prose: a link is its
// text and its destination, and an image is named as one. It differs where
// the renderer would lose or repeat text: inline HTML and a link to a place in
// the same document are shown as written, a bare URL stands once, and code
// keeps its character references.
type cellReader struct {
	src []byte
	// styled is whether the terminal tells marks apart. Where it does not,
	// emphasis and code are written with their Markdown marks.
	styled bool
	stop   int    // where the cell's recorded text ends
	rest   string // text the record lacks (cellRuns)
	runs   []cellRun
	// last is the text of the run at the end of runs. A cell can hold a node
	// for every few bytes, and joining them one by one would copy it again for
	// each.
	last strings.Builder
}

// cellBlanks keeps a cell on one row, and its text free of the tab that starts
// a gap. A character reference can stand for either (&Tab;, &NewLine;).
var cellBlanks = strings.NewReplacer("\t", tabCells, "\n", " ")

func (c *cellReader) add(text string, mark cellMark) {
	if text == "" {
		return
	}
	if !c.styled {
		mark = cellMark{} // every run is written alike, and measured as one text
	}
	if n := len(c.runs); n == 0 || c.runs[n-1].mark != mark {
		c.end()
		c.runs = append(c.runs, cellRun{mark: mark})
	}
	c.last.WriteString(cellBlanks.Replace(text))
}

// end completes the run at the end of runs.
func (c *cellReader) end() {
	if n := len(c.runs); n > 0 {
		c.runs[n-1].text = c.last.String()
		c.last.Reset()
	}
}

// between adds what write adds, between two marks where the terminal shows no
// style.
func (c *cellReader) between(sign string, mark cellMark, write func()) {
	if c.styled {
		sign = ""
	}
	c.add(sign, mark)
	write()
	c.add(sign, mark)
}

func (c *cellReader) read(parent ast.Node, outer cellMark) {
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		mark := outer
		switch n := n.(type) {
		case *ast.Text:
			text := string(n.Segment.Value(c.src))
			if n.Segment.Stop == c.stop {
				text, c.rest = text+c.rest, ""
			}
			c.add(inlineText(text), mark)
		case *ast.CodeSpan:
			mark.code = true
			c.between("`", mark, func() {
				for part := n.FirstChild(); part != nil; part = part.NextSibling() {
					if code, ok := part.(*ast.Text); ok {
						c.add(string(code.Segment.Value(c.src)), mark)
					}
				}
			})
		case *ast.Emphasis:
			sign := "*"
			if n.Level > 1 {
				sign, mark.strong = "**", true
			} else {
				mark.emph = true
			}
			c.between(sign, mark, func() { c.read(n, mark) })
		case *east.Strikethrough:
			mark.struck = true
			c.between("~~", mark, func() { c.read(n, mark) })
		case *ast.Link:
			mark.strong = true
			c.read(n, mark)
			c.destination(n.Destination, outer)
		case *ast.Image:
			mark.image = true
			if n.HasChildren() {
				c.add("Image: ", mark)
				c.read(n, mark)
				c.add(" →", mark)
			}
			c.destination(n.Destination, outer)
		case *ast.AutoLink:
			mark.link = true
			c.add(string(n.Label(c.src)), mark)
		case *ast.RawHTML:
			for i := range n.Segments.Len() {
				seg := n.Segments.At(i)
				c.add(string(seg.Value(c.src)), mark)
			}
		default:
			c.read(n, mark)
		}
	}
}

// destination adds where a link or an image leads, apart from any text before
// it: two links without text are two destinations.
func (c *cellReader) destination(dest []byte, mark cellMark) {
	if len(c.runs) > 0 {
		c.add(" ", mark)
	}
	mark.link = true
	c.add(string(util.UnescapePunctuations(dest)), mark)
}

// inlineText is the text that Markdown source outside code stands for:
// character references are decoded and escaped punctuation loses its
// backslash, in the renderer's order. A reference to a control character
// never gets here (renderMarkdownBody).
func inlineText(source string) string {
	if !strings.ContainsAny(source, `&\`) {
		return source
	}
	return string(util.UnescapePunctuations([]byte(html.UnescapeString(source))))
}

// cellRuns reads the text of a table cell, without the spaces around it. An
// empty cell records no line.
//
// The parser drops a pipe that ends a row before it looks whether the pipe is
// escaped, so the last cell of a row written without a closing pipe is
// recorded up to the backslash. No other cell ends in a backslash with a pipe
// after it: inside a row such a pipe closes no cell.
func (p markdownPlan) cellRuns(cell ast.Node, styled bool) []cellRun {
	if cell.Lines().Len() == 0 {
		return nil
	}
	seg := cell.Lines().At(0)
	c := cellReader{src: p.src, styled: styled, stop: seg.Stop}
	if seg.Stop > seg.Start && p.text[seg.Stop-1] == '\\' && seg.Stop < len(p.text) && p.text[seg.Stop] == '|' {
		c.rest = "|"
	}
	c.read(cell, cellMark{})
	c.add(c.rest, cellMark{}) // should the cell end in a node that is no text
	c.end()
	return c.runs
}

// cellInk is how a run of a cell is written, on top of the style of its row.
func (s Styles) cellInk(row lipgloss.Style, mark cellMark) ink {
	style := row
	switch {
	case mark.code:
		style = s.InlineCode.Inherit(style)
	case mark.link:
		style = s.Link.Inherit(style)
	case mark.image:
		style = s.StatusBar.Inherit(style)
	}
	if mark.strong {
		style = style.Bold(true)
	}
	if mark.emph {
		style = style.Italic(true)
	}
	if mark.struck {
		style = style.Strikethrough(true)
	}
	return inkOf(style)
}

// rows lays the pieces of a partitioned document out in order, with a blank
// row between two, and returns its regions: every code block and every table,
// whatever the width. ok is false when the renderer failed on a run
// of prose, and when a row made here is not safe to show: the rows of code
// and tables pass the check the renderer's output passes, before they are
// kept or clipped. A cancelled layout returns early with rows that are not
// used.
func (p markdownPlan) rows(ctx context.Context, st Styles, width int) (rows []string, wide []wideSpan, ok bool) {
	for _, piece := range p.pieces {
		if ctx.Err() != nil {
			return nil, nil, true
		}
		var part []string
		var span wideSpan
		switch piece.kind {
		case pieceProse:
			if part, ok = markdownRows(ctx, p.run(piece), st, width); !ok {
				return nil, nil, false
			}
			part = unpadded(trimBlankRows(part))
		case pieceCode:
			part = p.codeRows(ctx, piece.node, st)
			span = widestSpan(part)
		case pieceTable:
			// A table's rows are complete only as the window paints them.
			part, span = p.tableRows(ctx, piece.node, st)
		}
		if piece.kind != pieceProse && !safeRows(part) {
			return nil, nil, false
		}
		if len(part) == 0 {
			continue
		}
		if len(rows) > 0 {
			rows = append(rows, "")
		}
		if piece.kind != pieceProse {
			wide = append(wide, span.from(len(rows)))
		}
		rows = append(rows, part...)
	}
	return rows, wide, true
}

// blankRow reports a row that shows nothing: the margin the renderer leaves
// around a block, or a reset on a line of its own.
func blankRow(row string) bool {
	return strings.TrimSpace(ansi.Strip(row)) == ""
}

// trimBlankRows drops the blank rows at both ends of a rendered run.
func trimBlankRows(rows []string) []string {
	for len(rows) > 0 && blankRow(rows[0]) {
		rows = rows[1:]
	}
	for len(rows) > 0 && blankRow(rows[len(rows)-1]) {
		rows = rows[:len(rows)-1]
	}
	return rows
}

// lexMu serializes highlighting. The lexers are shared, they are not
// documented as safe for concurrent use, and layouts of different frames can
// overlap. The renderer lexed under its own lock (glamourMu).
var lexMu sync.Mutex

// lexCode splits code into tokens with the lexer for its language: the one
// its fence names, or else the one its text suggests. Tests replace it to
// observe its calls.
//
// The tokens are taken as the lexer makes them. Joining neighbours of one
// type first (chroma.Coalesce) copies a run of short tokens again for each
// of them, and the rows join text that is written alike anyway.
var lexCode = func(language, code string) (chroma.Iterator, error) {
	lexer := lexers.Get(language)
	if lexer == nil {
		lexer = lexers.Analyse(code)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	return lexer.Tokenise(nil, code)
}

// codeRows are the rows of a code block: one for each line of its content,
// never wrapped, with the margin the renderer gives code. Its lines are
// joined in one pass. A block within the limits is then highlighted, where
// the styles tell tokens apart. A larger one, and one the highlighter does
// not give back as it was, is shown as its escaped lines. A tab is four cells
// in a row (tabCells). A cancelled layout gets rows that are not used.
func (p markdownPlan) codeRows(ctx context.Context, n ast.Node, st Styles) []string {
	lines := n.Lines()
	var code strings.Builder
	for i := range lines.Len() {
		seg := lines.At(i)
		code.Write(seg.Value(p.src))
	}
	if code.Len() <= maxHighlightBytes && lines.Len() <= maxHighlightLines {
		language := ""
		if fence, ok := n.(*ast.FencedCodeBlock); ok {
			language = string(fence.Language(p.src))
		}
		if rows, ok := highlightedRows(ctx, language, code.String(), st); ok {
			return rows
		}
	}
	if lines.Len() == 0 {
		return nil
	}
	margin := strings.Repeat(" ", 2*markdownMargin)
	rows := make([]string, 0, lines.Len())
	for i, line := range strings.Split(strings.TrimSuffix(code.String(), "\n"), "\n") {
		if i%layoutCheckRows == 0 && ctx.Err() != nil {
			return nil
		}
		rows = append(rows, st.Body.Render(margin+line))
	}
	return rows
}

// highlightedRows styles code token by token, a row for each line. It reports
// false when the tokens are not the code as it was written, so that no row
// ever shows text the source does not have, and for a cancelled layout.
//
// A row is complete on its own: it ends the style it is in, also inside a
// token that spans lines. Tokens that are written alike share one pair of
// sequences.
func highlightedRows(ctx context.Context, language, code string, st Styles) ([]string, bool) {
	inks, distinct := st.codeInks()
	if !distinct {
		// A terminal that takes no styling shows every token alike.
		return nil, false
	}
	// The tokens are read as the rows are made.
	lexMu.Lock()
	defer lexMu.Unlock()
	if ctx.Err() != nil {
		// Overtaken while it waited for another layout's block.
		return nil, false
	}
	tokens, err := lexCode(language, code)
	if err != nil {
		return nil, false
	}
	margin := strings.Repeat(" ", 2*markdownMargin)
	var rows []string
	var row strings.Builder
	row.WriteString(margin)
	var current ink // how the row is written where it ends
	rest := code
	for seen, token := 1, tokens(); token != chroma.EOF; seen, token = seen+1, tokens() {
		// By tokens, not rows: one line can hold all of a block.
		if seen%layoutCheckRows == 0 && ctx.Err() != nil {
			return nil, false
		}
		if !strings.HasPrefix(rest, token.Value) {
			return nil, false
		}
		rest = rest[len(token.Value):]
		next := inks[codeClassOf(token.Type)]
		for text, more := token.Value, true; more; {
			var line string
			if line, text, more = strings.Cut(text, "\n"); line != "" {
				if current != next {
					row.WriteString(current.off)
					row.WriteString(next.on)
					current = next
				}
				row.WriteString(strings.ReplaceAll(line, "\t", tabCells))
			}
			if !more {
				break
			}
			row.WriteString(current.off)
			rows = append(rows, row.String())
			row.Reset()
			row.WriteString(margin)
			current = ink{}
		}
	}
	// Every line ends in a newline, which started a row that holds nothing.
	return rows, rest == ""
}

// tabCells is a tab in a row of code or in a table cell: the four cells the
// viewer draws one in elsewhere (lipgloss), so that a row's cells are those
// the reader pans over.
const tabCells = "    "

// ink is how a style writes text: the sequences it puts before and after it.
// The styles of this package set colors and weight, which stand around the
// text and never inside it.
type ink struct{ on, off string }

func inkOf(style lipgloss.Style) ink {
	on, off, _ := strings.Cut(style.Render("x"), "x")
	return ink{on, off}
}

// codeClass is how a token of highlighted code is written.
type codeClass uint8

const (
	codePlain codeClass = iota
	codeComment
	codeKeyword
	codeString
	codeNumber
	codeAdded
	codeRemoved
	codeClasses
)

func codeClassOf(t chroma.TokenType) codeClass {
	switch {
	case t.InCategory(chroma.Comment):
		return codeComment
	case t.InCategory(chroma.Keyword):
		return codeKeyword
	case t.InSubCategory(chroma.LiteralString):
		return codeString
	case t.InSubCategory(chroma.LiteralNumber):
		return codeNumber
	case t == chroma.GenericInserted:
		return codeAdded
	case t == chroma.GenericDeleted:
		return codeRemoved
	}
	return codePlain
}

// codeInks are the inks of the classes, made once for a block, and whether
// any class is written unlike plain code.
func (s Styles) codeInks() (inks [codeClasses]ink, distinct bool) {
	inks = [codeClasses]ink{
		codePlain:   inkOf(s.Body),
		codeComment: inkOf(s.CodeComment),
		codeKeyword: inkOf(s.CodeKeyword),
		codeString:  inkOf(s.CodeString),
		codeNumber:  inkOf(s.CodeNumber),
		codeAdded:   inkOf(s.DiffAdd),
		codeRemoved: inkOf(s.DiffDel),
	}
	for _, k := range inks {
		distinct = distinct || k != inks[codePlain]
	}
	return inks, distinct
}

// tableRows draws a table from its parsed cells (cellRuns): a row for the
// header, a rule and a row for each row after it, with the document's margin.
// Columns are as wide as their widest cell as it is drawn and follow the
// alignment the table declares. Nothing is wrapped and no cell is cut, and an
// empty cell keeps its place.
//
// The widths are measured once. A row holds its cells and, between them, how
// many cells to leave blank (gap): the blanks are generated only where a
// window shows them, so a table costs no more than its text however wide one
// of its cells is. The rows are complete only as cutCells reads them.
func (p markdownPlan) tableRows(ctx context.Context, n ast.Node, st Styles) ([]string, wideSpan) {
	// The parser gives every row one cell for each column the delimiter row
	// declares: a longer row is cut and a shorter one filled. The table is
	// read twice, for the widths and for the rows, and no copy of its cells
	// is kept between the two: a sparse table has far more cells than text.
	alignments := n.(*east.Table).Alignments
	styled := st.markdownLook().styled
	// The runs are measured one by one, as a window reads them (cutCells).
	measure := func(runs []cellRun) int {
		width := 0
		for _, run := range runs {
			width += ansi.StringWidth(run.text)
		}
		return width
	}
	widths := make([]int, len(alignments))
	count := 0
	for row := n.FirstChild(); row != nil; row, count = row.NextSibling(), count+1 {
		if count%layoutCheckRows == 0 && ctx.Err() != nil {
			return nil, wideSpan{}
		}
		col := 0
		for cell := row.FirstChild(); cell != nil; cell, col = cell.NextSibling(), col+1 {
			widths[col] = max(widths[col], measure(p.cellRuns(cell, styled)))
		}
	}
	starts := make([]int, len(widths))
	at := markdownMargin
	for col, width := range widths {
		starts[col] = at
		at += width + tableGutter
	}
	span := wideSpan{gaps: true}
	rows := make([]string, 0, count+1)
	header := st.Body.Bold(true)
	inks := map[cellMark]ink{}
	i := 0
	for row := n.FirstChild(); row != nil; row, i = row.NextSibling(), i+1 {
		if i%layoutCheckRows == 0 && ctx.Err() != nil {
			return nil, wideSpan{}
		}
		style := st.Body
		if i == 0 {
			style = header
		} else if i == 1 {
			clear(inks) // those of the header
		}
		var b strings.Builder
		at, col := 0, 0
		for cell := row.FirstChild(); cell != nil; cell, col = cell.NextSibling(), col+1 {
			runs := p.cellRuns(cell, styled)
			if len(runs) == 0 {
				continue
			}
			width := measure(runs)
			start := starts[col]
			switch alignments[col] {
			case east.AlignRight:
				start += widths[col] - width
			case east.AlignCenter:
				start += (widths[col] - width) / 2
			}
			b.WriteString(gap(start - at))
			for _, run := range runs {
				k, ok := inks[run.mark]
				if !ok {
					k = st.cellInk(style, run.mark)
					inks[run.mark] = k
				}
				b.WriteString(k.on)
				b.WriteString(run.text)
				b.WriteString(k.off)
			}
			at = start + width
		}
		rows = append(rows, b.String())
		if i > 0 {
			continue
		}
		// The rule under the header, which ends where the widest row does.
		b.Reset()
		at = 0
		for col, width := range widths {
			if width == 0 {
				continue
			}
			b.WriteString(gap(starts[col] - at))
			b.WriteString(st.StatusBar.Render(strings.Repeat("─", width)))
			at = starts[col] + width
		}
		span.width = at
		rows = append(rows, b.String())
	}
	span.limit = len(rows)
	return rows, span
}

// literalRows shows a document as its escaped source: wrapped like any plain
// prose, except for the lines of its code blocks and tables, which keep one
// row each after the gutter and are its regions. A cancelled layout gets rows
// that are not used.
func (p markdownPlan) literalRows(ctx context.Context, st Styles, width int) (rows []string, wide []wideSpan) {
	at := 0
	wrapTo := func(end int) {
		if end > at {
			rows = append(rows, wrapProse(strings.TrimSuffix(p.text[at:end], "\n"), st.Body, width)...)
		}
	}
	gutter := strings.Repeat(" ", markdownMargin)
	for _, lines := range p.intact {
		wrapTo(lines[0])
		part := strings.Split(strings.TrimSuffix(p.text[lines[0]:lines[1]], "\n"), "\n")
		for i, line := range part {
			if i%layoutCheckRows == 0 && ctx.Err() != nil {
				return nil, nil
			}
			part[i] = st.Body.Render(gutter + line)
		}
		wide = append(wide, widestSpan(part).from(len(rows)))
		rows = append(rows, part...)
		at = lines[1]
	}
	wrapTo(len(p.text))
	return rows, wide
}
