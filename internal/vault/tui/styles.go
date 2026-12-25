// Package tui implements the interactive bubbletea interface for `capy vault`,
// activated by the --tui flag on the list/search/show commands. It is pure
// presentation: it composes a session list, a content viewer, and an FTS search
// over data read from internal/vault (VaultStore + ParseTranscript) and never
// opens or closes the store itself (the CLI owns that lifecycle).
package tui

import "github.com/charmbracelet/lipgloss"

// Styles holds every lipgloss style the TUI uses. It is constructed once
// (DefaultStyles) and passed by value to the sub-models; lipgloss styles are
// immutable value types, so sharing a Styles is safe and cheap.
//
// The default build is lipgloss-only — glamour (rich markdown / syntax
// highlighting) is excluded to keep the binary lean (see docs/feat/wip/vault/design.md
// §Dependencies). The opt-in `-tags glamour` build renders user/assistant
// markdown through glamour (render_glamour.go), which takes its colors from
// these styles too (markdownLook); they apply to role cues, prompt borders,
// subagent markers, and panel chrome in both builds.
//
// No style sets a background or the color of ordinary text: the terminal's
// own foreground is readable on its background, light or dark. Color never
// carries a distinction alone: a glyph, a border or a label says the same
// where the terminal takes no styling.
type Styles struct {
	// Role styles for the viewer headers, role cues and search-result rows.
	RoleUser      lipgloss.Style
	RoleAssistant lipgloss.Style
	RoleTool      lipgloss.Style
	RoleSystem    lipgloss.Style

	// Prompt draws the border around a user prompt.
	Prompt lipgloss.Style

	// Subagent launch markers: dimmed when visible-only, accented when openable.
	Marker         lipgloss.Style
	MarkerOpenable lipgloss.Style
	MarkerFocused  lipgloss.Style

	// Progress dims explicit commentary, on top of the styling its rows have.
	// System dims the text of a system message. Time is the recorded time of
	// an entry, beside its label or at the end of its first row.
	Progress lipgloss.Style
	System   lipgloss.Style
	Time     lipgloss.Style

	// Body text and structural chrome.
	Body      lipgloss.Style
	Title     lipgloss.Style
	StatusBar lipgloss.Style
	Help      lipgloss.Style
	ErrorMsg  lipgloss.Style

	// Diff lines for an expanded Edit/Write diff view (A3), colored by unified-diff
	// prefix: added (+) green, removed (-) red, hunk header (@@) cyan.
	DiffAdd  lipgloss.Style
	DiffDel  lipgloss.Style
	DiffHunk lipgloss.Style

	// Rendered Markdown: headings, inline code and link targets. Emphasis is
	// weight and slant alone, rules are in the status style, and the bar of a
	// quote has the color of the text.
	Heading    lipgloss.Style
	InlineCode lipgloss.Style
	Link       lipgloss.Style

	// Tokens of a highlighted code block in rendered Markdown. Every other
	// token is in the body style.
	CodeComment lipgloss.Style
	CodeKeyword lipgloss.Style
	CodeString  lipgloss.Style
	CodeNumber  lipgloss.Style

	// Search-result rows.
	ResultSelected lipgloss.Style
	ResultMeta     lipgloss.Style
	Snippet        lipgloss.Style
}

// Palette colors. ANSI 16-color codes (lipgloss.Color("1".."15")) so the UI
// adapts to the user's terminal theme rather than hard-coding hex values.
const (
	colCyan    = lipgloss.Color("6")
	colGreen   = lipgloss.Color("2")
	colYellow  = lipgloss.Color("3")
	colMagenta = lipgloss.Color("5")
	colBlue    = lipgloss.Color("4")
	colGray    = lipgloss.Color("8")
	colRed     = lipgloss.Color("1")
)

// DefaultStyles returns the standard style set.
func DefaultStyles() Styles {
	return Styles{
		RoleUser:      lipgloss.NewStyle().Foreground(colCyan).Bold(true),
		RoleAssistant: lipgloss.NewStyle().Foreground(colGreen).Bold(true),
		RoleTool:      lipgloss.NewStyle().Foreground(colYellow),
		RoleSystem:    lipgloss.NewStyle().Foreground(colMagenta),

		Prompt: lipgloss.NewStyle().Foreground(colCyan),

		Marker:         lipgloss.NewStyle().Foreground(colGray).Faint(true),
		MarkerOpenable: lipgloss.NewStyle().Foreground(colBlue),
		MarkerFocused:  lipgloss.NewStyle().Foreground(colBlue).Bold(true).Reverse(true),

		Progress: lipgloss.NewStyle().Faint(true),
		System:   lipgloss.NewStyle().Faint(true),
		Time:     lipgloss.NewStyle().Foreground(colGray),

		Body:      lipgloss.NewStyle(),
		Title:     lipgloss.NewStyle().Bold(true),
		StatusBar: lipgloss.NewStyle().Foreground(colGray),
		Help:      lipgloss.NewStyle().Foreground(colGray).Faint(true),
		ErrorMsg:  lipgloss.NewStyle().Foreground(colRed).Bold(true),

		DiffAdd:  lipgloss.NewStyle().Foreground(colGreen),
		DiffDel:  lipgloss.NewStyle().Foreground(colRed),
		DiffHunk: lipgloss.NewStyle().Foreground(colCyan),

		Heading:    lipgloss.NewStyle().Foreground(colBlue).Bold(true),
		InlineCode: lipgloss.NewStyle().Foreground(colYellow),
		Link:       lipgloss.NewStyle().Foreground(colBlue).Underline(true),

		CodeComment: lipgloss.NewStyle().Foreground(colGray),
		CodeKeyword: lipgloss.NewStyle().Foreground(colMagenta),
		CodeString:  lipgloss.NewStyle().Foreground(colGreen),
		CodeNumber:  lipgloss.NewStyle().Foreground(colCyan),

		ResultSelected: lipgloss.NewStyle().Bold(true).Reverse(true),
		ResultMeta:     lipgloss.NewStyle().Foreground(colGray),
		Snippet:        lipgloss.NewStyle(),
	}
}

// roleStyle returns the style for a transcript/search role string.
func (s Styles) roleStyle(role string) lipgloss.Style {
	switch role {
	case "user":
		return s.RoleUser
	case "assistant":
		return s.RoleAssistant
	case "tool":
		return s.RoleTool
	default:
		return s.RoleSystem
	}
}
