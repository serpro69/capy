//go:build glamour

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
	"github.com/serpro69/capy/internal/terminal"
	"github.com/serpro69/capy/internal/vault"
)

// canRenderMarkdown says that this build has a Markdown renderer, so the
// reader can switch between its output and plain text.
const canRenderMarkdown = true

// rendersMarkdown reports whether a role's text is rendered as Markdown at
// this width. A layout made on Update gives such text a plain stand-in instead
// (draftTranscript), and the plain mode shows it that way.
func rendersMarkdown(role string, width int) bool {
	return width > 0 && (role == vault.RoleUser || role == vault.RoleAssistant)
}

// renderMarkdown is the renderer behind renderMarkdownBody. Tests replace it
// to fail or to observe its calls.
var renderMarkdown = glamourRender

// renderMarkdownBody turns a message body into viewport display rows for a
// viewport of the given content width, and reports a renderer failure.
//
// This is the -tags glamour path: user/assistant bodies (which are markdown)
// are rendered through glamour for rich styling and syntax highlighting; every
// other role (tool output, system text) falls back to the lipgloss word-wrap,
// because tool results are frequently code/log payloads that markdown rendering
// would mangle. A zero/negative width (the unwrapped contract, exercised before
// the first WindowSizeMsg) falls back to wrapBody too. A failure is a renderer
// error or output that is not safe to show: the rows are then the escaped
// source, so the viewer never loses content to a styling failure. Text the
// renderer is never given is no failure. A layout whose context has ended is
// discarded whole: it gets no rows and no failure, whether its call was made
// or not.
//
// The renderer wraps everything it is given at the width, so code blocks and
// tables never reach it: they are laid out here, apart from the prose around
// them (planMarkdown). Their rows are not wrapped, and wide reports them as
// the regions the reader pans. Rows the renderer wrapped lose the padding it
// fills its width with (unpadded).
func renderMarkdownBody(ctx context.Context, role string, body string, st Styles, width int) (rows []string, wide []wideSpan, failed bool) {
	if !rendersMarkdown(role, width) {
		return wrapBody(body, st.Body, width), nil, false
	}
	// Glamour decodes character references after input escaping. Reject
	// encoded controls even when they would look like legitimate SGR styles.
	escaped := terminal.EscapeText(body)
	if strings.Contains(escaped, "&#") {
		decoded := html.UnescapeString(escaped)
		if terminal.EscapeText(decoded) != decoded {
			return wrapBody(body, st.Body, width), nil, false
		}
	}
	ok := true
	switch plan := planMarkdown(escaped); {
	case plan.literal:
		rows, wide = plan.literalRows(ctx, st, width)
	case plan.pieces != nil:
		rows, wide, ok = plan.rows(ctx, st, width)
	default:
		if rows, ok = markdownRows(ctx, escaped, width); ok {
			rows = unpadded(rows)
		}
	}
	if ctx.Err() != nil {
		// The layout is discarded whole. A call that was in progress has
		// finished, and its output is neither checked nor trimmed.
		return nil, nil, false
	}
	if !ok {
		return wrapBody(body, st.Body, width), nil, true
	}
	return rows, wide, false
}

// markdownRows renders one document and returns its rows as the renderer made
// them, or false for a failure: an error, or output that is not safe to show.
// The output is checked whole, before it is split, trimmed or clipped. A
// cancelled call returns no rows: the caller reads its context.
//
// glamour frames its output with a leading blank line (document margin) and a
// trailing newline. Both are dropped: markdown rendering already normalizes
// away any author-intended leading/trailing blank lines, so this strips only
// glamour's own framing, keeping message spacing identical to the lipgloss
// path (layoutTranscript adds its own single blank separator between messages).
func markdownRows(ctx context.Context, body string, width int) ([]string, bool) {
	out, err := renderMarkdown(ctx, body, width)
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

// glamourRenderer caches a single width-bound *glamour.TermRenderer.
// layoutTranscript styles every message at one width per pass, so one renderer
// serves the whole pass; a terminal resize (a new width) rebuilds it. Building a
// TermRenderer compiles a chroma style and is far too costly to do per message.
//
// The cache is package-level and guarded by a mutex. A frame's worker renders
// one layout at a time (findController). Jobs of different frames can overlap:
// one that was cancelled finishes the call it is in while the next frame's job
// waits, and one that was cancelled while it waited starts no call.
var (
	glamourMu       sync.Mutex
	glamourRenderer *glamour.TermRenderer
	glamourWidth    int
)

// glamourRender renders markdown to ANSI-styled text wrapped at width, reusing
// (or lazily building) the width-bound renderer. It returns the context's
// error without rendering when the context ended while it waited its turn.
func glamourRender(ctx context.Context, body string, width int) (string, error) {
	glamourMu.Lock()
	defer glamourMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if glamourRenderer == nil || glamourWidth != width {
		r, err := glamour.NewTermRenderer(
			glamour.WithAutoStyle(),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return "", fmt.Errorf("build glamour renderer: %w", err)
		}
		glamourRenderer = r
		glamourWidth = width
	}
	out, err := glamourRenderer.Render(body)
	if err != nil {
		return "", fmt.Errorf("glamour render: %w", err)
	}
	return out, nil
}
