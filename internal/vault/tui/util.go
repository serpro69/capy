package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/serpro69/capy/internal/vault"
)

// Shared display helpers for the tui package (mirroring the CLI's cmd/capy
// formatting so the TUI and `capy vault list` read consistently).
//
// Everything here returns text for the screen. Titles, snippets, projects and
// IDs come from archived transcripts and imported metadata, and bubbletea
// writes a view's bytes to the terminal as they are, so each helper escapes
// control characters (terminal.EscapeField). Bodies go through wrapBody.

// displaySessionProject shortens only fallback paths. A custom label remains
// literal even when it looks like, or equals, the imported path.
func displaySessionProject(s vault.Session) string {
	project := s.EffectiveProject()
	if s.ProjectOverride != nil && s.ProjectOverride.CustomProject != nil {
		return terminal.EscapeField(project)
	}
	return displayPath(project)
}

// displaySearchProject uses the store's resolved value and label provenance.
func displaySearchProject(r vault.SearchResult) string {
	if r.CustomProject != nil {
		return terminal.EscapeField(r.Project)
	}
	return displayPath(r.Project)
}

// fitRow bounds styled metadata to one terminal row, measured in display cells
// so wide Unicode labels cannot wrap. Width zero means size is not known yet.
func fitRow(s string, width int) string {
	return lipgloss.NewStyle().MaxWidth(width).MaxHeight(1).Render(s)
}

// displayPath shortens a home-relative absolute path to ~/… for compact display.
func displayPath(p string) string {
	if p == "" {
		return "-"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		p = "~" + strings.TrimPrefix(p, home)
	}
	return terminal.EscapeField(p)
}

// fmtSize renders a byte count in B/KB/MB/GB with one decimal place above KB.
func fmtSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// truncate shortens s to max runes, appending an ellipsis when cut.
func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

// oneLine collapses internal whitespace (FTS snippets may contain newlines) for
// single-row display, and escapes the control characters that remain.
func oneLine(s string) string {
	return terminal.EscapeField(strings.Join(strings.Fields(s), " "))
}
