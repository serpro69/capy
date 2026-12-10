package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBrokenBashSettingsRefuseExecution drives the real binary: with a Claude
// settings file capy cannot interpret, CLI capture and MCP execution refuse
// before running anything, and doctor reports the file.
func TestBrokenBashSettingsRefuseExecution(t *testing.T) {
	bin := buildStdioCapy(t)
	project := stdioProject(t)
	settings := filepath.Join(project, ".claude", "settings.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(settings), 0o755))
	require.NoError(t, os.WriteFile(settings, []byte(`{"permissions":{"deny":["Bash(rm:*)",]}}`), 0o600))
	marker := filepath.Join(t.TempDir(), "spawned")
	env := stdioEnv(t, "synthetic-broken-settings-key")

	cli := exec.Command(bin, "execute", "--project-dir", project, "--code", ": > "+marker)
	cli.Env = env
	out, err := cli.CombinedOutput()
	require.Error(t, err, "%s", out)
	assert.Contains(t, string(out), "Bash permission rules could not be loaded")
	assert.NoFileExists(t, marker)

	doctor := exec.Command(bin, "doctor", "--project-dir", project)
	doctor.Env = env
	out, _ = doctor.CombinedOutput()
	assert.Contains(t, string(out), "Bash permission rules could not be loaded")
	assert.Contains(t, string(out), settings)

	p := startStdioProcess(t, stdioCommand{executable: bin, args: []string{"serve", "--project-dir", project}, dir: project, env: env})
	p.initialize(t)
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	require.NoError(t, p.request("tools/call", map[string]any{"name": "capy_execute", "arguments": map[string]any{"language": "shell", "code": ": > " + marker}}, &result))
	var text strings.Builder
	for _, content := range result.Content {
		text.WriteString(content.Text)
	}
	assert.True(t, result.IsError, text.String())
	assert.Contains(t, text.String(), "Bash permission rules could not be loaded")
	assert.NoFileExists(t, marker)
	// The rest of the server keeps working.
	p.tool(t, "capy_index", map[string]any{"source": "still-works", "content": "server stays available"})
	p.close(t)
}
