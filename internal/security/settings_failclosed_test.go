package security

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useManagedSettingsDir points the managed settings lookup at dir for one test.
func useManagedSettingsDir(t *testing.T, dir string) {
	t.Helper()
	original := managedSettingsDir
	managedSettingsDir = func() string { return dir }
	t.Cleanup(func() { managedSettingsDir = original })
}

// TestReadBashPoliciesFailsClosed pins that a settings file capy cannot
// interpret refuses the load instead of silently dropping its deny rules. A
// trailing comma used to leave "rm" allowed under Bash(rm:*).
func TestReadBashPoliciesFailsClosed(t *testing.T) {
	for _, source := range []string{"local", "shared", "user", "managed", "drop-in"} {
		for name, content := range map[string]string{
			"trailing comma":       `{"permissions":{"deny":["Bash(rm:*)",]}}`,
			"top-level array":      `[{"permissions":{"deny":["Bash(rm:*)"]}}]`,
			"permissions string":   `{"permissions":"deny Bash(rm:*)"}`,
			"deny string":          `{"permissions":{"deny":"Bash(rm:*)"}}`,
			"non-string rule":      `{"permissions":{"deny":["Bash(rm:*)", 7]}}`,
			"dangling symlink":     "",
			"null permissions arr": `{"permissions":{"ask":null}}`,
		} {
			t.Run(source+"/"+name, func(t *testing.T) {
				project, user, managed := t.TempDir(), filepath.Join(t.TempDir(), "settings.json"), t.TempDir()
				useManagedSettingsDir(t, managed)
				path := map[string]string{
					"local":   filepath.Join(project, ".claude", "settings.local.json"),
					"shared":  filepath.Join(project, ".claude", "settings.json"),
					"user":    user,
					"managed": filepath.Join(managed, "managed-settings.json"),
					"drop-in": filepath.Join(managed, "managed-settings.d", "20-security.json"),
				}[source]
				if name == "dangling symlink" {
					require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
					require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "missing.json"), path))
				} else {
					writeSettingsFile(t, path, content)
				}
				policies, err := ReadBashPolicies(project, user)
				require.Error(t, err)
				assert.Contains(t, err.Error(), path, "the error names the file to fix")
				assert.Nil(t, policies)
			})
		}
	}
}

func TestReadBashPoliciesUserSettingsFollowClaudeConfigDir(t *testing.T) {
	home, configDir, project := t.TempDir(), t.TempDir(), t.TempDir()
	useManagedSettingsDir(t, "")
	t.Setenv("HOME", home)
	writeSettingsFile(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"deny":["Bash(home-default:*)"]}}`)
	writeSettingsFile(t, filepath.Join(configDir, "settings.json"), `{"permissions":{"deny":["Bash(rm:*)"]}}`)

	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	policies, err := ReadBashPolicies(project, "")
	require.NoError(t, err)
	require.Len(t, policies, 1)
	assert.Equal(t, filepath.Join(configDir, "settings.json"), policies[0].SourcePath)
	decision, err := EvaluateProgram("rm -rf /tmp/x", "shell", policies, true)
	require.NoError(t, err)
	assert.Equal(t, "deny", decision.Decision)

	t.Setenv("CLAUDE_CONFIG_DIR", "")
	policies, err = ReadBashPolicies(project, "")
	require.NoError(t, err)
	require.Len(t, policies, 1)
	assert.Equal(t, filepath.Join(home, ".claude", "settings.json"), policies[0].SourcePath)
}

func TestReadBashPoliciesManagedSettings(t *testing.T) {
	project, managed := t.TempDir(), t.TempDir()
	useManagedSettingsDir(t, managed)
	writeSettingsFile(t, filepath.Join(managed, "managed-settings.json"), `{"permissions":{"deny":["Bash(rm:*)"]}}`)
	writeSettingsFile(t, filepath.Join(managed, "managed-settings.d", "20-b.json"), `{"permissions":{"ask":["Bash(deploy:*)"]}}`)
	writeSettingsFile(t, filepath.Join(managed, "managed-settings.d", "10-a.json"), `{"permissions":{"deny":["Bash(curl:*)"]}}`)
	writeSettingsFile(t, filepath.Join(managed, "managed-settings.d", ".hidden.json"), `not read`)
	writeSettingsFile(t, filepath.Join(managed, "managed-settings.d", "notes.txt"), `not read`)

	policies, err := ReadBashPolicies(project, filepath.Join(t.TempDir(), "settings.json"))
	require.NoError(t, err)
	var sources []string
	for _, policy := range policies {
		sources = append(sources, policy.SourcePath)
	}
	assert.Equal(t, []string{
		filepath.Join(managed, "managed-settings.json"),
		filepath.Join(managed, "managed-settings.d", "10-a.json"),
		filepath.Join(managed, "managed-settings.d", "20-b.json"),
	}, sources)
	for command, want := range map[string]string{"rm -rf /tmp/x": "deny", "if true; then curl https://example.invalid; fi": "deny", "deploy prod": "ask"} {
		decision, err := EvaluateProgram(command, "shell", policies, false)
		require.NoError(t, err)
		assert.Equal(t, want, decision.Decision, command)
	}

	// A managed-settings.d that exists but cannot be listed is present policy.
	if os.Geteuid() != 0 {
		dropins := filepath.Join(managed, "managed-settings.d")
		require.NoError(t, os.Chmod(dropins, 0))
		t.Cleanup(func() { _ = os.Chmod(dropins, 0o755) })
		_, err = ReadBashPolicies(project, "")
		require.ErrorContains(t, err, dropins)
	}
}

// TestLoadReadPolicyUsesClaudeConfigDirAndManagedSettings keeps the Read rules
// on the same sources as the Bash rules.
func TestLoadReadPolicyUsesClaudeConfigDirAndManagedSettings(t *testing.T) {
	for _, source := range []string{"config dir", "managed", "drop-in"} {
		t.Run(source, func(t *testing.T) {
			project, configDir, managed := t.TempDir(), t.TempDir(), t.TempDir()
			useManagedSettingsDir(t, managed)
			t.Setenv("CLAUDE_CONFIG_DIR", configDir)
			secret := filepath.Join(project, "secret.txt")
			require.NoError(t, os.WriteFile(secret, []byte("x"), 0o600))
			rule := `{"permissions":{"deny":["Read(./secret.txt)"]}}`
			switch source {
			case "config dir":
				writeSettingsFile(t, filepath.Join(configDir, "settings.json"), rule)
			case "managed":
				writeSettingsFile(t, filepath.Join(managed, "managed-settings.json"), rule)
			case "drop-in":
				writeSettingsFile(t, filepath.Join(managed, "managed-settings.d", "50-read.json"), rule)
			}
			policy, err := LoadReadPolicy(FilePolicyContext{ProjectDir: project, HomeDir: t.TempDir()})
			require.NoError(t, err)
			assert.Error(t, policy.Check(secret))
		})
	}

	t.Run("broken managed file", func(t *testing.T) {
		project, managed := t.TempDir(), t.TempDir()
		useManagedSettingsDir(t, managed)
		writeSettingsFile(t, filepath.Join(managed, "managed-settings.json"), `{`)
		_, err := LoadReadPolicy(FilePolicyContext{ProjectDir: project, HomeDir: t.TempDir()})
		require.ErrorContains(t, err, filepath.Join(managed, "managed-settings.json"))
	})
}
