//go:build !glamour

package tui

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
)

// In the default build, renderBody must be byte-for-byte the lipgloss word-wrap
// for every role — markdown is NOT rendered. Prose leaves its gutter
// (wrapProse) and any other text starts in the first cell (wrapBody). This
// guards the design goal that the default build links no renderer.
func TestRenderBody_DefaultIsLipglossOnly(t *testing.T) {
	st := DefaultStyles()
	md := "# Heading\n\nSome **bold** text\n\n- one\n- two\n"

	for _, role := range []string{vault.RoleUser, vault.RoleAssistant, vault.RoleTool, vault.RoleSystem} {
		t.Run(role, func(t *testing.T) {
			got := renderBody(role, md, st, 80)
			want := wrapBody(md, st.Body, 80)
			if isProse(role) {
				want = wrapProse(md, st.Body, 80)
			}
			assert.Equal(t, want, got, "default renderBody must equal the plain wrap (no markdown styling)")
		})
	}
}

// This build has no Markdown renderer, so it has one rendering mode: m is
// bound to nothing in the reader and the help line names no mode.
func TestAppRenderingModeNeedsRenderer(t *testing.T) {
	sess, _ := toolsSession(t)
	m := visibilityApp(t, sess, 100, 20)
	rows := m.viewer.active.rows
	next, cmd := m.Update(keyMsg("m"))
	m = next.(Model)
	assert.Nil(t, cmd)
	assert.Equal(t, readerPrefs{}, m.prefs)
	assert.Equal(t, readerPrefs{}, m.viewer.prefs)
	assert.True(t, sameRows(rows, m.viewer.active.rows))
	screen := ansi.Strip(m.View())
	assert.Contains(t, screen, "t tools off · d edits on · ctrl+f fuzzy")
	assert.NotContains(t, screen, "Markdown")
	assert.NotContains(t, screen, "plain text")
}
