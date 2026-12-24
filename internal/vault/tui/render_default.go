//go:build !glamour

package tui

import "context"

// This is the default, lipgloss-only build: a body is word-wrapped with no
// Markdown styling, keeping the binary lean (no glamour/chroma/goldmark
// dependency linked). The -tags glamour build renders user and assistant
// bodies as Markdown instead — see render_glamour.go.

// canRenderMarkdown says that this build has a Markdown renderer. It has none:
// prose is plain text and the reader has no mode to switch.
const canRenderMarkdown = false

// rendersMarkdown reports whether a role's text is rendered as Markdown at
// this width. This build never does, so no layout holds a draft.
func rendersMarkdown(string, int) bool { return false }

// renderMarkdownBody turns a message body into viewport display rows for a
// viewport of the given content width (width <= 0 disables wrapping), and
// reports a renderer failure. This build has no renderer to fail or to cancel,
// and uses neither the context nor the role. Every row is wrapped, so none is
// wider than the width and there is nothing to pan.
func renderMarkdownBody(_ context.Context, _ string, body string, st Styles, width int) ([]string, []wideSpan, bool) {
	return wrapBody(body, st.Body, width), nil, false
}
