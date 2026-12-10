package hook

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/serpro69/capy/internal/adapter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPreToolUseRefusesWhenBashPolicyCannotLoad pins that a broken settings
// file blocks policy-checked tools instead of dropping its deny rules. Claude
// Code skips such a file after its Settings Error dialog, so the hook is then
// the only enforcer of those rules.
func TestPreToolUseRefusesWhenBashPolicyCannotLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	project := t.TempDir()
	settings := filepath.Join(project, ".claude", "settings.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(settings), 0o755))
	require.NoError(t, os.WriteFile(settings, []byte(`{"permissions":{"deny":["Bash(rm:*)",]}}`), 0o644))

	for _, tc := range []struct {
		name  string
		a     adapter.HookAdapter
		tool  string
		input map[string]any
	}{
		{"claude bash", ccAdapter(), "Bash", map[string]any{"command": "rm -rf /tmp/x"}},
		{"claude harmless bash", ccAdapter(), "Bash", map[string]any{"command": "ls"}},
		{"claude capy_execute", ccAdapter(), "mcp__capy__capy_execute", map[string]any{"language": "shell", "code": "rm -rf /tmp/x"}},
		{"claude capy_execute_file", ccAdapter(), "mcp__capy__capy_execute_file", map[string]any{"language": "shell", "path": "x.txt", "code": "cat"}},
		{"claude capy_batch_execute", ccAdapter(), "mcp__capy__capy_batch_execute", map[string]any{"commands": []any{map[string]any{"label": "x", "command": "ls"}}}},
		{"codex bash", &adapter.CodexAdapter{}, "Bash", map[string]any{"command": "rm -rf /tmp/x"}},
		{"codex capy_execute", &adapter.CodexAdapter{}, "mcp__capy__capy_execute", map[string]any{"language": "shell", "code": "ls"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output, err := handleEvent("pretooluse", hookInput(t, tc.tool, tc.input, nil), tc.a, &project)
			require.NoError(t, err)
			response := ccParse(t, output)
			assert.Equal(t, "deny", response["permissionDecision"])
			assert.Contains(t, response["permissionDecisionReason"], "Bash permission rules could not be loaded")
			assert.Contains(t, response["permissionDecisionReason"], settings)
		})
	}

	// Tools the Bash rules do not govern keep their own handling.
	output, err := handleEvent("pretooluse", hookInput(t, "mcp__capy__capy_search", map[string]any{"queries": []any{"x"}}, nil), ccAdapter(), &project)
	require.NoError(t, err)
	assert.NotContains(t, string(output), "Bash permission rules could not be loaded")
}
