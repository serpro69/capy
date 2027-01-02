package tui

import (
	"context"
	"fmt"
	"html"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

// rendersMarkdown reports whether a role's text is rendered as Markdown at
// this width. A layout made on Update gives such text a plain stand-in instead
// (draftTranscript), and the plain mode shows it that way.
func rendersMarkdown(role string, width int) bool {
	return width > 0 && isProse(role)
}

// renderMarkdown is the renderer behind renderMarkdownBody. Tests replace it
// to fail or to observe its calls.
var renderMarkdown = glamourRender

// markdownLook is how rendered Markdown is styled: the application's own
// styles, as the renderer takes them. It is comparable, so a renderer built
// for one look serves every layout that has it.
type markdownLook struct {
	// styled is false for a terminal that takes no styling. Structure is then
	// written out as text: heading marks, emphasis marks and backticks.
	styled                                  bool
	heading, code, link, rule, emph, strong markdownInk
}

// markdownInk is one style as the renderer takes it: a color of the
// terminal's palette by its number, and attributes.
type markdownInk struct {
	color                          string
	bold, italic, underline, faint bool
}

func markdownInkOf(style lipgloss.Style) markdownInk {
	k := markdownInk{bold: style.GetBold(), italic: style.GetItalic(), underline: style.GetUnderline(), faint: style.GetFaint()}
	if c, ok := style.GetForeground().(lipgloss.Color); ok {
		k.color = string(c)
	}
	return k
}

func (k markdownInk) primitive() ansi.StylePrimitive {
	var p ansi.StylePrimitive
	if k.color != "" {
		p.Color = &k.color
	}
	for _, attr := range []struct {
		on  bool
		set **bool
	}{{k.bold, &p.Bold}, {k.italic, &p.Italic}, {k.underline, &p.Underline}, {k.faint, &p.Faint}} {
		if attr.on {
			on := true
			*attr.set = &on
		}
	}
	return p
}

// markdownLook derives the look of rendered Markdown from the styles: the
// colors are those of the terminal's 16-color palette that the rest of the
// reader uses, and none is a background. Styles that write no sequence, as on
// a terminal without colors, ask for the look that needs none.
func (s Styles) markdownLook() markdownLook {
	if s.Heading.Render("x") == "x" {
		return markdownLook{}
	}
	return markdownLook{
		styled:  true,
		heading: markdownInkOf(s.Heading),
		code:    markdownInkOf(s.InlineCode),
		link:    markdownInkOf(s.Link),
		rule:    markdownInkOf(s.StatusBar),
		emph:    markdownInk{italic: true},
		strong:  markdownInk{bold: true},
	}
}

// config is the renderer's style for a look. The plain look is the renderer's
// own style for output that is no terminal, which writes emphasis as its
// marks, with the backticks of inline code where the renderer reads them: it
// writes a code span between the prefix and suffix of its style, and that
// style names the backticks as a block's. The styled look keeps that
// structure and its heading marks, so a heading reads the same in both, and
// writes emphasis, inline code and links as styles. Both have the gutter as
// their document margin, whatever the renderer's own style has. Neither has a
// code block or a table to style: the reader lays those out itself
// (planMarkdown).
func (l markdownLook) config() ansi.StyleConfig {
	margin := uint(markdownMargin)
	if !l.styled {
		plain := styles.NoTTYStyleConfig
		plain.Document.Margin = &margin
		plain.Code.Prefix, plain.Code.Suffix = plain.Code.BlockPrefix, plain.Code.BlockSuffix
		return plain
	}
	quote, bar := uint(1), "│ "
	heading := func(marks string) ansi.StyleBlock {
		return ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Prefix: marks + " "}}
	}
	block := l.heading.primitive()
	block.BlockSuffix = "\n"
	rule := l.rule.primitive()
	rule.Format = "\n--------\n"
	image := l.rule.primitive()
	image.Format = "Image: {{.text}} →"
	crossed := true
	return ansi.StyleConfig{
		Document: ansi.StyleBlock{
			StylePrimitive: ansi.StylePrimitive{BlockPrefix: "\n", BlockSuffix: "\n"},
			Margin:         &margin,
		},
		BlockQuote:            ansi.StyleBlock{Indent: &quote, IndentToken: &bar},
		List:                  ansi.StyleList{LevelIndent: 2},
		Heading:               ansi.StyleBlock{StylePrimitive: block},
		H1:                    heading("#"),
		H2:                    heading("##"),
		H3:                    heading("###"),
		H4:                    heading("####"),
		H5:                    heading("#####"),
		H6:                    heading("######"),
		Strikethrough:         ansi.StylePrimitive{CrossedOut: &crossed},
		Emph:                  l.emph.primitive(),
		Strong:                l.strong.primitive(),
		HorizontalRule:        rule,
		Item:                  ansi.StylePrimitive{BlockPrefix: "• "},
		Enumeration:           ansi.StylePrimitive{BlockPrefix: ". "},
		Task:                  ansi.StyleTask{Ticked: "[✓] ", Unticked: "[ ] "},
		Link:                  l.link.primitive(),
		LinkText:              l.strong.primitive(),
		Image:                 l.link.primitive(),
		ImageText:             image,
		Code:                  ansi.StyleBlock{StylePrimitive: l.code.primitive()},
		DefinitionDescription: ansi.StylePrimitive{BlockPrefix: "\n  "},
	}
}

// renderMarkdownBody turns prose into viewport display rows for a viewport of
// the given content width, and reports a renderer failure. Its caller decides
// what is prose and when it is rendered (bodyRows): tool output is frequently
// code or logs that Markdown rendering would mangle.
//
// A failure is a renderer error or output that is not safe
// to show: the rows are then the escaped source, so the viewer never loses
// content to a styling failure. Text the renderer is never given is no
// failure, and neither is a document that lays out no row, such as an empty
// code block alone: it is shown as its escaped source, so that every element
// shown owns a row, which the cue, the time, copy and the reader's place count
// on. A layout whose context has ended is discarded whole: it gets no rows and
// no failure, whether its call was made or not.
//
// The renderer wraps everything it is given at the width, so code blocks and
// tables never reach it: they are laid out here, apart from the prose around
// them (planMarkdown). Their rows are not wrapped, and wide reports them as
// the regions the reader pans. Rows the renderer wrapped lose the padding it
// fills its width with (unpadded).
func renderMarkdownBody(ctx context.Context, body string, st Styles, width int) (rows []string, wide []wideSpan, failed bool) {
	// Glamour decodes character references after input escaping. Reject
	// encoded controls even when they would look like legitimate SGR styles.
	escaped := terminal.EscapeText(body)
	if strings.Contains(escaped, "&#") {
		decoded := html.UnescapeString(escaped)
		if terminal.EscapeText(decoded) != decoded {
			return wrapProse(body, st.Body, width), nil, false
		}
	}
	plan := planMarkdown(escaped)
	if !plan.literal && joinsControl(escaped) {
		return wrapProse(body, st.Body, width), nil, false
	}
	ok := true
	switch {
	case plan.literal:
		rows, wide = plan.literalRows(ctx, st, width)
	case plan.pieces != nil:
		rows, wide, ok = plan.rows(ctx, st, width)
	default:
		if rows, ok = markdownRows(ctx, escaped, st, width); ok {
			rows = unpadded(rows)
		}
	}
	if ctx.Err() != nil {
		// The layout is discarded whole. A call that was in progress has
		// finished, and its output is neither checked nor trimmed.
		return nil, nil, false
	}
	if !ok {
		return wrapProse(body, st.Body, width), nil, true
	}
	if len(rows) == 0 {
		return wrapProse(body, st.Body, width), nil, false
	}
	return rows, wide, false
}

// joinsControl reports whether the renderer would decode a control character
// from pieces of a reference that no check of the source sees whole. It reads
// the text inside a strikethrough as one string without the markup in it, and
// decodes that: "&#" before an emphasized "27;" becomes an escape, which could
// then style text as the renderer does. The text is read here as the renderer
// reads it (ansi.NewElement).
func joinsControl(escaped string) bool {
	for _, part := range []string{"~", "&", "#"} {
		if !strings.Contains(escaped, part) {
			return false
		}
	}
	src := []byte(escaped)
	root, _ := parseMarkdown(src)
	found := false
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || n.Kind() != east.KindStrikethrough {
			return ast.WalkContinue, nil
		}
		text := html.UnescapeString(string(n.Text(src))) //nolint: staticcheck // as the renderer
		if terminal.EscapeText(text) != text {
			found = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

// markdownRows renders one document and returns its rows as the renderer made
// them, or false for a failure: an error, or output that is not safe to show.
// The output is checked whole, before it is split, trimmed or clipped. A
// cancelled call returns no rows: the caller reads its context.
//
// glamour frames its output with a leading blank line (document margin) and a
// trailing newline. Both are dropped: markdown rendering already normalizes
// away any author-intended leading/trailing blank lines, so this strips only
// glamour's own framing, keeping spacing identical to the lipgloss path
// (layoutTranscript adds its own single blank separator between blocks).
func markdownRows(ctx context.Context, body string, st Styles, width int) ([]string, bool) {
	out, err := renderMarkdown(ctx, body, width, st.markdownLook())
	if ctx.Err() != nil {
		return nil, true
	}
	if err != nil || !safeMarkdownOutput(out) {
		return nil, false
	}
	return strings.Split(strings.Trim(out, "\n"), "\n"), true
}

// Only text, line breaks, tabs and numeric SGR styling may reach the
// viewport. Check the complete output before splitting or clipping it.
func safeMarkdownOutput(s string) bool {
	for len(s) > 0 {
		if rest, ok := strings.CutPrefix(s, "\x1b["); ok {
			for len(rest) > 0 && (rest[0] == ';' || (rest[0] >= '0' && rest[0] <= '9')) {
				rest = rest[1:]
			}
			if len(rest) == 0 || rest[0] != 'm' {
				return false
			}
			s = rest[1:]
			continue
		}
		r, n := utf8.DecodeRuneInString(s)
		if (r == utf8.RuneError && n == 1) || (unicode.IsControl(r) && r != '\n' && r != '\t') {
			return false
		}
		s = s[n:]
	}
	return true
}

// safeRows applies safeMarkdownOutput to rows that were made one by one.
func safeRows(rows []string) bool {
	for _, row := range rows {
		if !safeMarkdownOutput(row) {
			return false
		}
	}
	return true
}

// glamourRenderer caches a single *glamour.TermRenderer for one width and one
// look. layoutTranscript styles every message at one width per pass, prompts
// and answers alike, so one renderer serves the whole pass; a terminal resize
// (a new width) rebuilds it. Building a TermRenderer is far too costly to do
// per message.
//
// The cache is package-level and guarded by a mutex. A frame's worker renders
// one layout at a time (findController). Jobs of different frames can overlap:
// one that was cancelled finishes the call it is in while the next frame's job
// waits, and one that was cancelled while it waited starts no call.
var (
	glamourMu       sync.Mutex
	glamourRenderer *glamour.TermRenderer
	glamourWidth    int
	glamourLook     markdownLook
)

// glamourRender renders markdown to ANSI-styled text wrapped at width, reusing
// (or lazily building) the renderer for that width and look. It returns the
// context's error without rendering when the context ended while it waited
// its turn.
//
// The look names colors by their number in the terminal's 16-color palette,
// which the renderer writes as the basic color sequences at any color
// profile: the terminal's own theme decides what they look like.
func glamourRender(ctx context.Context, body string, width int, look markdownLook) (string, error) {
	glamourMu.Lock()
	defer glamourMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if glamourRenderer == nil || glamourWidth != width || glamourLook != look {
		r, err := glamour.NewTermRenderer(
			glamour.WithStyles(look.config()),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return "", fmt.Errorf("build glamour renderer: %w", err)
		}
		glamourRenderer = r
		glamourWidth, glamourLook = width, look
	}
	out, err := glamourRenderer.Render(body)
	if err != nil {
		return "", fmt.Errorf("glamour render: %w", err)
	}
	return out, nil
}
