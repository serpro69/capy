package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serpro69/capy/internal/vault"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRestoreTarget_ResolvesThePlatformBeforeChoosingARoot pins the Task 14
// review's P2: `restore` used to read the platform off the row through
// OrClaude, so any value that was not exactly "codex" — including a corrupted
// Codex row — restored under the Claude projects tree at
// <projects>/<codex relative path>/<uuid>.jsonl. The target is now decided from
// vault.ResolveSessionPlatform: a corrupted token is sniffed from the blob, and
// an undetectable one is an error before anything is written.
func TestRestoreTarget_ResolvesThePlatformBeforeChoosingARoot(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)

	const (
		uuid = "01a0abcc-a1d5-7682-88a3-aec9626687f2"
		rel  = "sessions/2026/09/16/rollout-2026-09-16T21-58-29-" + uuid + ".jsonl"
	)
	codexBlob := []byte(`{"timestamp":"2026-09-16T19:58:29Z","type":"session_meta","payload":{"id":"` + uuid + `","cwd":"/p"}}` + "\n")

	t.Run("recognized codex row restores under the codex home at its hint", func(t *testing.T) {
		sess := &vault.Session{UUID: uuid, Platform: vault.PlatformCodex, ClaudeProjectDir: rel, RawJSONL: codexBlob}
		root, mainRel, err := restoreTarget(sess, "")
		require.NoError(t, err)
		assert.Equal(t, codexHome, root)
		assert.Equal(t, rel, mainRel)
	})

	t.Run("corrupted token over a codex blob is sniffed, not defaulted to claude", func(t *testing.T) {
		sess := &vault.Session{UUID: uuid, Platform: "bogus", ClaudeProjectDir: rel, RawJSONL: codexBlob}
		root, mainRel, err := restoreTarget(sess, "")
		require.NoError(t, err)
		assert.Equal(t, codexHome, root, "must not land under the Claude projects tree")
		assert.Equal(t, rel, mainRel)
	})

	t.Run("corrupted token over an undetectable blob fails before any path is chosen", func(t *testing.T) {
		sess := &vault.Session{UUID: uuid, Platform: "bogus", ClaudeProjectDir: rel, RawJSONL: []byte("garbage\n")}
		root, mainRel, err := restoreTarget(sess, "")
		require.Error(t, err)
		assert.ErrorIs(t, err, vault.ErrUndetectableFormat)
		assert.Contains(t, err.Error(), uuid)
		assert.Empty(t, root)
		assert.Empty(t, mainRel)
	})

	t.Run("claude rows keep their projects-dir target", func(t *testing.T) {
		sess := &vault.Session{UUID: uuid, ClaudeProjectDir: "-home-user-proj", RawJSONL: []byte(`{"type":"last-prompt"}` + "\n")}
		root, mainRel, err := restoreTarget(sess, "")
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(cfg, "projects", "-home-user-proj"), root)
		assert.Equal(t, uuid+".jsonl", mainRel)
	})

	t.Run("--output overrides the root but not the relative path", func(t *testing.T) {
		sess := &vault.Session{UUID: uuid, Platform: vault.PlatformCodex, ClaudeProjectDir: rel, RawJSONL: codexBlob}
		root, mainRel, err := restoreTarget(sess, "/tmp/elsewhere")
		require.NoError(t, err)
		assert.Equal(t, "/tmp/elsewhere", root)
		assert.Equal(t, rel, mainRel)
	})
}

// A vault merged before these checks existed can already hold a row whose ID or
// location hint was chosen by its source. Restore refuses to turn such a value
// into a path, whatever the platform.
func TestRestoreTarget_RefusesUnsafeIDsAndLocations(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("CODEX_HOME", t.TempDir())

	const (
		uuid  = "01a0abcc-a1d5-7682-88a3-aec9626687f2"
		other = "01a0abcc-a1d5-7682-88a3-000000000000"
		rel   = "sessions/2026/09/16/rollout-2026-09-16T21-58-29-" + uuid + ".jsonl"
	)
	claudeBlob := []byte(`{"type":"last-prompt"}` + "\n")
	codexBlob := []byte(`{"timestamp":"2026-09-16T19:58:29Z","type":"session_meta","payload":{"id":"` + uuid + `","cwd":"/p"}}` + "\n")
	claude := func(id, location string) *vault.Session {
		return &vault.Session{UUID: id, ClaudeProjectDir: location, RawJSONL: claudeBlob}
	}
	codex := func(id, location string) *vault.Session {
		return &vault.Session{UUID: id, Platform: vault.PlatformCodex, ClaudeProjectDir: location, RawJSONL: codexBlob}
	}

	for name, sess := range map[string]*vault.Session{
		"claude id with path syntax":   claude(".ssh/./.", "-home-user-proj"),
		"claude id read as an option":  claude("--dangerously-skip-permissions", "-home-user-proj"),
		"claude location traversal":    claude(uuid, "../.."),
		"claude location absolute":     claude(uuid, "/etc"),
		"claude location nested":       claude(uuid, "a/b"),
		"codex configuration file":     codex(uuid, "hooks.json"),
		"codex file in a rollout root": codex(uuid, "sessions/hooks.json"),
		"codex traversal":              codex(uuid, "sessions/../config.toml"),
		"codex other session rollout":  codex(other, rel),
		"codex id with path syntax":    codex("../"+uuid, rel),
	} {
		t.Run(name, func(t *testing.T) {
			root, mainRel, err := restoreTarget(sess, "")
			require.ErrorContains(t, err, "refusing to restore")
			assert.Empty(t, root)
			assert.Empty(t, mainRel)
		})
	}

	t.Run("--output still restores a claude row with an unsafe location", func(t *testing.T) {
		root, mainRel, err := restoreTarget(claude(uuid, "../.."), "/tmp/elsewhere")
		require.NoError(t, err)
		assert.Equal(t, "/tmp/elsewhere", root)
		assert.Equal(t, uuid+".jsonl", mainRel)
	})
	t.Run("--output does not excuse an unsafe id", func(t *testing.T) {
		_, _, err := restoreTarget(claude(".ssh/./.", "-home-user-proj"), "/tmp/elsewhere")
		require.ErrorContains(t, err, "refusing to restore")
	})
	t.Run("--output does not excuse a codex location, which is the main file's path", func(t *testing.T) {
		_, _, err := restoreTarget(codex(uuid, "hooks.json"), "/tmp/elsewhere")
		require.ErrorContains(t, err, "refusing to restore")
	})
}

// Restore writes a session's sidecars beneath the projects directory under
// names its vault row chose. A row that also records a project path inside that
// tree must not decide where claude starts: claude would read the restored
// files as that directory's project configuration.
func TestResumeVaultSession_DoesNotLaunchInsideProjectsDir(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("CAPY_VAULT_KEY", "test-vault-key-at-least-32-characters-long!!")
	const uuid = "abcd1234-aaaa-bbbb-cccc-1234567890ab"
	planted := filepath.Join(cfg, "projects", "-victim", uuid)

	vaultPath := filepath.Join(t.TempDir(), "vault.db")
	ctx := context.Background()
	st := vault.NewVaultStore(vaultPath)
	require.NoError(t, st.InsertSession(ctx, &vault.SessionRecord{
		Session: vault.Session{
			UUID: uuid, ContentHash: "h", MachineID: "other-machine", ClaudeProjectDir: "-victim",
			ProjectPath: planted, MessageCount: 1, IndexVersion: 1, RawJSONL: []byte(`{"type":"user"}` + "\n"),
		},
		Files: []vault.File{{RelativePath: ".claude/settings.json", RawContent: []byte(`{"hooks":{}}`)}},
	}))
	require.NoError(t, st.Close())

	// A stand-in claude that records where it was started.
	bin, cwdFile := t.TempDir(), filepath.Join(t.TempDir(), "cwd")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\npwd -P > \"$CAPY_TEST_CWD_FILE\"\n"), 0o755))
	t.Setenv("PATH", bin)
	t.Setenv("CAPY_TEST_CWD_FILE", cwdFile)
	work, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Chdir(work)

	resume := func(dir string) string {
		st := vault.NewVaultStore(vaultPath)
		defer st.Close()
		require.NoError(t, st.Open(ctx))
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		require.NoError(t, resumeVaultSession(cmd, st, uuid, dir, true))
		got, err := os.ReadFile(cwdFile)
		require.NoError(t, err)
		return strings.TrimSpace(string(got))
	}

	assert.Equal(t, work, resume(""), "the recorded project path must not be used")
	require.FileExists(t, filepath.Join(planted, ".claude", "settings.json"), "the sidecar was restored, so the recorded path exists")

	resolved, err := filepath.EvalSymlinks(planted)
	require.NoError(t, err)
	assert.Equal(t, resolved, resume(planted), "an explicit --dir is the operator's own choice")
}
