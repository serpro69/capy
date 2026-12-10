package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/serpro69/capy/internal/config"
	"github.com/serpro69/capy/internal/executor"
	"github.com/serpro69/capy/internal/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShellPolicyLimitsBeforeSpawn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestServer(t, nil)
	inputFile := filepath.Join(srv.projectDir, "input.txt")
	require.NoError(t, os.WriteFile(inputFile, []byte("input"), 0o600))
	marker := filepath.Join(t.TempDir(), "spawned")
	prefix := ": > " + marker + "; "
	for _, tc := range []struct{ name, at, over string }{
		{"input bytes", strings.Repeat("x", security.MaxShellInputBytes), strings.Repeat("x", security.MaxShellInputBytes+1)},
		{"frames", strings.Repeat("( ", 64) + ":" + strings.Repeat(")", 64), strings.Repeat("( ", 65) + ":" + strings.Repeat(")", 65)},
		{"elements", strings.Repeat(":;", 4096), strings.Repeat(":;", 4097)},
		{"visits", strings.Repeat("echo $(", 6) + strings.Repeat("x", 4096) + strings.Repeat(")", 6), strings.Repeat("echo $(", 16) + strings.Repeat("x", 4096) + strings.Repeat(")", 16)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Nil(t, srv.checkDenyPolicy(tc.at))
			for _, mode := range []string{"shell", "javascript", "file", "batch serial", "batch parallel"} {
				t.Run(mode, func(t *testing.T) {
					command := prefix + tc.over
					req := mcp.CallToolRequest{}
					var result *mcp.CallToolResult
					var err error
					switch mode {
					case "file":
						req.Params.Arguments = map[string]any{"language": "shell", "code": command, "path": inputFile}
						result, err = srv.handleExecuteFile(context.Background(), req)
					case "batch serial", "batch parallel":
						concurrency := 1
						if mode == "batch parallel" {
							concurrency = 2
						}
						req.Params.Arguments = map[string]any{"commands": []any{map[string]any{"label": "first", "command": prefix + ":"}, map[string]any{"label": "limited", "command": command}}, "queries": []any{"test"}, "concurrency": concurrency}
						result, err = srv.handleBatchExecute(context.Background(), req)
					default:
						code := command
						if mode == "javascript" {
							code = "require('child_process').execSync(`" + command + "`)"
						}
						req.Params.Arguments = map[string]any{"language": mode, "code": code}
						result, err = srv.handleExecute(context.Background(), req)
					}
					require.NoError(t, err)
					require.True(t, result.IsError, resultText(result))
					assert.Contains(t, resultText(result), tc.name+" limit exceeded")
					_, err = os.Stat(marker)
					require.ErrorIs(t, err, os.ErrNotExist, "rejected request spawned a child")
				})
			}
		})
	}
}

func TestShellPolicyNestedDenyBeforeSpawn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestServer(t, []security.SecurityPolicy{{Deny: []string{"Bash(blocked:*)"}}})
	marker := filepath.Join(t.TempDir(), "spawned")
	for _, tc := range []struct{ name, command string }{
		{"newline", "echo ok\nblocked arg"},
		{"substitution", `echo "$(blocked arg)"`},
		{"heredoc", "cat <<EOF\n$(blocked arg)\nEOF"},
		{"array expansion", `values=($(blocked arg))`},
		{"reserved word", "if true; then blocked arg; fi"},
		{"loop body", "for f in a; do blocked arg; done"},
		{"case clause", "case x in x) blocked arg;; esac"},
		{"group", "{ blocked arg; }"},
		{"prefix command", "timeout 5 blocked arg"},
		{"pathed executable", "/usr/bin/blocked arg"},
		{"partly dynamic sh -c", `bash -c "blocked $HOME"`},
		{"partly dynamic eval", `eval blocked "$HOME"`},
		{"capture owner override", `capy --project-dir /other execute --code 'blocked arg'`},
		{"nested capture", `capy execute --code "capy execute --code 'blocked arg'"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := ": > " + marker + "; " + tc.command
			result := callTool(t, srv, map[string]any{"language": "shell", "code": command})
			require.True(t, result.IsError)
			assert.Contains(t, resultText(result), "Bash(blocked:*)")
			_, err := os.Stat(marker)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
	result := callTool(t, srv, map[string]any{"language": "shell", "code": "cat <<'EOF'\n$(blocked literal)\nEOF"})
	require.False(t, result.IsError, resultText(result))
	assert.Contains(t, capturedOutput(t, srv, result, "stdout"), "$(blocked literal)")
}

func TestEmbeddedArgvAndArrayDataExecute(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestServer(t, []security.SecurityPolicy{{Deny: []string{"Bash(blocked:*)"}}})
	result := callTool(t, srv, map[string]any{"language": "shell", "code": `values=(blocked); printf '%s' "${values[0]}"`})
	require.False(t, result.IsError, resultText(result))
	assert.Contains(t, capturedOutput(t, srv, result, "stdout"), "blocked")
	if srv.executor.Runtimes()["python"] == "" {
		t.Skip("python runtime unavailable")
	}
	result = callTool(t, srv, map[string]any{"language": "python", "code": "import subprocess\nsubprocess.run([\"printf\", \"%s\", \"foo(\"], check=True)"})
	require.False(t, result.IsError, resultText(result))
	assert.Contains(t, capturedOutput(t, srv, result, "stdout"), "foo(")
	result = callTool(t, srv, map[string]any{"language": "python", "code": "import subprocess\nsubprocess.run([\"bash\", \"-c\", \"blocked arg\"])"})
	require.True(t, result.IsError)
	assert.Contains(t, resultText(result), "Bash(blocked:*)")
}

func TestExecuteHeadTailPreview(t *testing.T) {
	srv := newTestServer(t, nil)
	result := callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "printf 'HEAD_MARKER\\n'; head -c 150000 /dev/zero | tr '\\000' x; printf 'TAIL_FAILURE\\n' >&2; exit 1",
	})
	require.True(t, result.IsError)
	encoded, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.Contains(t, string(encoded), "HEAD_MARKER")
	require.Contains(t, string(encoded), "TAIL_FAILURE")
}

// TestBashPolicyLoadErrorBlocksExecution pins that a server whose Bash rules
// could not be loaded refuses every policy-checked execution before spawning,
// instead of running against fewer rules.
func TestBashPolicyLoadErrorBlocksExecution(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	projectDir := t.TempDir()
	t.Setenv("CAPY_DB_KEY", "test-passphrase-at-least-32-characters-long!!")
	t.Setenv("CAPY_VAULT_PATH", filepath.Join(t.TempDir(), "vault.db"))
	cfg := config.DefaultConfig()
	cfg.Store.Path = filepath.Join(projectDir, "test.db")
	loadErr := errors.New(`invalid policy settings "/synthetic/.claude/settings.json": expected JSON object`)
	srv := NewServer(cfg, nil, executor.NewExecutor(projectDir, 0), projectDir, WithBashPolicyError(loadErr))
	t.Cleanup(func() { srv.shutdown() })
	inputFile := filepath.Join(projectDir, "input.txt")
	require.NoError(t, os.WriteFile(inputFile, []byte("x"), 0o600))
	marker := filepath.Join(t.TempDir(), "spawned")
	command := ": > " + marker

	for _, mode := range []string{"shell", "javascript", "file", "batch"} {
		t.Run(mode, func(t *testing.T) {
			req := mcp.CallToolRequest{}
			var result *mcp.CallToolResult
			var err error
			switch mode {
			case "file":
				req.Params.Arguments = map[string]any{"language": "shell", "code": command, "path": inputFile}
				result, err = srv.handleExecuteFile(context.Background(), req)
			case "batch":
				req.Params.Arguments = map[string]any{"commands": []any{map[string]any{"label": "only", "command": command}}, "queries": []any{"x"}}
				result, err = srv.handleBatchExecute(context.Background(), req)
			case "javascript":
				req.Params.Arguments = map[string]any{"language": "javascript", "code": `require("fs").writeFileSync(` + strconv.Quote(marker) + `, "")`}
				result, err = srv.handleExecute(context.Background(), req)
			default:
				req.Params.Arguments = map[string]any{"language": "shell", "code": command}
				result, err = srv.handleExecute(context.Background(), req)
			}
			require.NoError(t, err)
			require.True(t, result.IsError, resultText(result))
			assert.Contains(t, resultText(result), "Bash permission rules could not be loaded")
			assert.Contains(t, resultText(result), "/synthetic/.claude/settings.json")
			_, statErr := os.Stat(marker)
			require.ErrorIs(t, statErr, os.ErrNotExist, "nothing may run")
		})
	}
}
