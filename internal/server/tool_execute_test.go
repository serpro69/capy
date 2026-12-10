package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/serpro69/capy/internal/config"
	"github.com/serpro69/capy/internal/executor"
	"github.com/serpro69/capy/internal/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestServer(t *testing.T, policies []security.SecurityPolicy) *Server {
	t.Helper()
	return newTestServerWithProjectDir(t, policies, "")
}

func newTestServerWithProjectDir(t *testing.T, policies []security.SecurityPolicy, projectDir string) *Server {
	t.Helper()
	t.Setenv("CAPY_DB_KEY", "test-passphrase-at-least-32-characters-long!!")
	// Isolate the vault: doctor/stats open it when CAPY_VAULT_KEY is set in the
	// ambient environment, and must never touch the developer's real vault.db.
	t.Setenv("CAPY_VAULT_PATH", filepath.Join(t.TempDir(), "vault.db"))
	cfg := config.DefaultConfig()
	if projectDir == "" {
		projectDir = t.TempDir()
	}
	cfg.Store.Path = filepath.Join(projectDir, "test.db")
	exec := executor.NewExecutor(projectDir, 0)
	srv := NewServer(cfg, policies, exec, projectDir)
	t.Cleanup(func() { srv.shutdown() })
	return srv
}

func callTool(t *testing.T, srv *Server, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	result, err := srv.handleExecute(context.Background(), req)
	require.NoError(t, err)
	return result
}

func resultText(r *mcp.CallToolResult) string {
	for _, c := range r.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			return tc.Text
		}
	}
	return ""
}

func TestExecute_Shell_Success(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "echo hello world",
	})
	assert.False(t, r.IsError)
	assert.NotContains(t, resultText(r), "hello world")
	assert.Contains(t, capturedOutput(t, srv, r, "stdout"), "hello world")
}

func TestExecute_Python_Success(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callTool(t, srv, map[string]any{
		"language": "python",
		"code":     "print('hello from python')",
	})
	assert.False(t, r.IsError)
	assert.Contains(t, capturedOutput(t, srv, r, "stdout"), "hello from python")
}

func TestExecute_SecurityDeny_Shell(t *testing.T) {
	policies := []security.SecurityPolicy{
		{Deny: []string{"Bash(sudo *)"}},
	}
	srv := newTestServer(t, policies)
	r := callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "sudo rm -rf /",
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "blocked by security policy")
}

func TestExecute_SecurityDeny_ShellEscape(t *testing.T) {
	policies := []security.SecurityPolicy{
		{Deny: []string{"Bash(rm -rf *)"}},
	}
	srv := newTestServer(t, policies)
	r := callTool(t, srv, map[string]any{
		"language": "python",
		"code":     `import os; os.system("rm -rf /tmp")`,
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "blocked by security policy")
	assert.Contains(t, resultText(r), "embedded shell command")
}

func TestExecute_NonZeroExit(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "exit 2",
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "Exit code: 2")
}

func TestExecute_ExitOneRetainsFailure(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "echo 'some output'; exit 1",
	})
	assert.True(t, r.IsError)
	assert.Equal(t, 1, *capturedResult(t, r).ExitCode)
	assert.Contains(t, capturedOutput(t, srv, r, "stdout"), "some output")
}

func TestExecute_MissingCode(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callTool(t, srv, map[string]any{
		"language": "shell",
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "missing required parameter")
}

func TestExecute_IntentSearch(t *testing.T) {
	srv := newTestServer(t, nil)
	// Generate output > 5KB
	bigOutput := strings.Repeat("line of test output\n", 300) // ~6KB
	r := callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "echo '" + bigOutput + "'",
		"intent":   "test output",
	})
	assert.False(t, r.IsError)
	assert.Equal(t, "ready", capturedResult(t, r).Index.State)
	assert.Contains(t, capturedResult(t, r).Preview, "test output")
	assert.Contains(t, capturedOutput(t, srv, r, "stdout"), bigOutput)
	assert.Nil(t, srv.store, "intent must not write new execute sources into knowledge storage")
}

func TestIntentSearch_IndexErrorTruncates(t *testing.T) {
	// Create a server with a store path that will fail to init
	cfg := config.DefaultConfig()
	cfg.Store.Path = "/dev/null/impossible/path.db"
	srv := NewServer(cfg, nil, nil, t.TempDir())

	bigOutput := strings.Repeat("x", 10000)
	result := srv.intentSearch(t.Context(), bigOutput, "test", "source", 5)

	// Should NOT return full 10KB output — should truncate
	assert.Less(t, len(result), 4000, "should truncate output on index failure")
	assert.Contains(t, result, "indexing failed")
}

func TestExecute_StatsTracking(t *testing.T) {
	srv := newTestServer(t, nil)
	callTool(t, srv, map[string]any{
		"language": "shell",
		"code":     "echo stats_test",
	})
	snap := srv.stats.Snapshot()
	assert.Equal(t, 1, snap.Calls["capy_execute"])
	assert.Greater(t, snap.BytesReturned["capy_execute"], int64(0))
	assert.Greater(t, snap.BytesSandboxed, int64(0))
}

// Executed programs do not inherit capy's own database keys, and a key that a
// program prints from elsewhere, such as a dotenv file, is redacted in the
// default projection.
func TestExecute_WithholdsAndRedactsCapyKeys(t *testing.T) {
	const vaultKey, mergeKey = "synthetic-vault-key-withheld-from-children", "synthetic-merge-key-withheld-from-children"
	t.Setenv("CAPY_VAULT_KEY", vaultKey)
	t.Setenv("CAPY_VAULT_MERGE_KEY", mergeKey)
	t.Setenv("CAPY_TEST_BENIGN", "inherited")
	srv := newTestServer(t, nil)
	dotenvKey := "synthetic-dotenv-key-" + strings.Repeat("d", 20)
	require.NoError(t, os.WriteFile(filepath.Join(srv.projectDir, "fixture.env"), []byte("CAPY_DB_KEY="+dotenvKey+"\n"), 0o600))

	code := `printf 'db=%s vault=%s merge=%s benign=%s\n' "${CAPY_DB_KEY-unset}" "${CAPY_VAULT_KEY-unset}" "${CAPY_VAULT_MERGE_KEY-unset}" "${CAPY_TEST_BENIGN-unset}"; cat fixture.env`
	result := callTool(t, srv, map[string]any{"language": "shell", "code": code})
	require.False(t, result.IsError, resultText(result))

	raw := capturedOutput(t, srv, result, "stdout")
	require.Contains(t, raw, "db=unset vault=unset merge=unset benign=inherited\n")
	require.Contains(t, raw, dotenvKey, "raw output is the program's own")

	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), dotenvKey)
	run := capturedResult(t, result)
	page := callRuns(t, srv, map[string]any{"action": "read", "run_id": *run.RunID, "stream": "stdout", "max_bytes": 65536})
	require.False(t, page.IsError, resultText(page))
	encoded, err = json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), dotenvKey)
	require.Contains(t, string(encoded), "benign=inherited")
}
