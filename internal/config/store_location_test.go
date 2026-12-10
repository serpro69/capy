package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLoadConfinesProjectStorePaths pins that a repository cannot use its own
// configuration files to point the knowledge database or key file outside the
// project. A cloned project with path = "../../.ssh/config" used to rename the
// user's SSH config aside and put an encrypted database in its place.
func TestLoadConfinesProjectStorePaths(t *testing.T) {
	outside := t.TempDir()
	for _, tc := range []struct {
		name, file, text, wantErr string
	}{
		{name: "parent escape", file: ".capy.toml", text: "[store]\npath = '../../.ssh/config'", wantErr: `[store] path "../../.ssh/config" must be a relative path inside the project`},
		{name: "inner escape", file: ".capy.toml", text: "[store]\npath = 'data/../../x.db'", wantErr: "must be a relative path inside the project"},
		{name: "absolute path", file: ".capy.toml", text: fmt.Sprintf("[store]\npath = %q", filepath.Join(outside, "knowledge.db")), wantErr: "must be a relative path inside the project"},
		{name: "middle layer", file: ".capy/config.toml", text: "[store]\npath = '../x.db'", wantErr: "must be a relative path inside the project"},
		{name: "key file escape", file: ".capy.toml", text: "[store]\nkey_file = '../../bin/tool'", wantErr: `[store] key_file "../../bin/tool" must be a relative path inside the project`},
		{name: "absolute key file", file: ".capy/config.toml", text: fmt.Sprintf("[store]\nkey_file = %q", filepath.Join(outside, "db.key")), wantErr: "must be a relative path inside the project"},
		// A higher layer cannot excuse a lower project layer's value.
		{name: "overridden escape", file: ".capy/config.toml", text: "[store]\npath = '../x.db'", wantErr: "must be a relative path inside the project"},
		{name: "relative path", file: ".capy.toml", text: "[store]\npath = '.capy/knowledge.db'\nkey_file = '.capy/db.key'"},
		{name: "missing directories", file: ".capy.toml", text: "[store]\npath = 'data/new/knowledge.db'\nkey_file = 'secrets/db.key'"},
		{name: "explicit clear", file: ".capy.toml", text: "[store]\nkey_file = ''"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			writeKeyFixture(t, filepath.Join(project, tc.file), tc.text)
			if tc.name == "overridden escape" {
				writeKeyFixture(t, filepath.Join(project, ".capy.toml"), "[store]\npath = '.capy/knowledge.db'")
			}
			_, err := Load(project)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			assert.Contains(t, err.Error(), filepath.Join(project, tc.file), "names the offending file")
		})
	}
}

func TestLoadAllowsGlobalStorePathsOutsideProject(t *testing.T) {
	project, outside, xdg := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	for _, text := range []string{
		fmt.Sprintf("[store]\npath = %q\nkey_file = %q", filepath.Join(outside, "knowledge.db"), filepath.Join(outside, "db.key")),
		"[store]\npath = '../shared/knowledge.db'\nkey_file = '../shared/db.key'",
	} {
		writeKeyFixture(t, filepath.Join(xdg, "capy", "config.toml"), text)
		cfg, err := Load(project)
		require.NoError(t, err, text)
		assert.NotEmpty(t, cfg.Store.Path)
	}

	// A project key file next to a global database outside the project stays
	// confined to the owner, which is the project in absolute mode.
	writeKeyFixture(t, filepath.Join(xdg, "capy", "config.toml"), fmt.Sprintf("[store]\npath = %q", filepath.Join(outside, "knowledge.db")))
	writeKeyFixture(t, filepath.Join(project, ".capy.toml"), "[store]\nkey_file = '../db.key'")
	_, err := Load(project)
	require.ErrorContains(t, err, "must be a relative path inside the project")
}

// TestLoadConfinesProjectStorePathsThroughSymlinks covers a repository that
// commits a directory symlink so a lexically local path lands elsewhere, and
// keeps the documented layout of a database file linked from a DB repository.
func TestLoadConfinesProjectStorePathsThroughSymlinks(t *testing.T) {
	t.Run("directory symlink", func(t *testing.T) {
		for _, setting := range []string{"path = '.capy/config'", "key_file = '.capy/db.key'", "path = 'link/sub/knowledge.db'"} {
			project, outside := t.TempDir(), t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			require.NoError(t, os.Symlink(outside, filepath.Join(project, ".capy")))
			require.NoError(t, os.Symlink(outside, filepath.Join(project, "link")))
			writeKeyFixture(t, filepath.Join(project, ".capy.toml"), "[store]\n"+setting)
			_, err := Load(project)
			require.Error(t, err, setting)
			assert.Contains(t, err.Error(), "outside the project")
		}
	})

	t.Run("dangling directory symlink", func(t *testing.T) {
		project := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "missing"), filepath.Join(project, ".capy")))
		writeKeyFixture(t, filepath.Join(project, ".capy.toml"), "[store]\npath = '.capy/knowledge.db'")
		_, err := Load(project)
		require.ErrorContains(t, err, "resolving")
	})

	t.Run("linked database file", func(t *testing.T) {
		project, dbRepo := t.TempDir(), t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(project, ".capy"), 0o755))
		require.NoError(t, os.Symlink(filepath.Join(dbRepo, "knowledge.db"), filepath.Join(project, ".capy", "knowledge.db")))
		require.NoError(t, os.Symlink(filepath.Join(dbRepo, "db.key"), filepath.Join(project, ".capy", "db.key")))
		writeKeyFixture(t, filepath.Join(project, ".capy.toml"), "[store]\npath = '.capy/knowledge.db'\nkey_file = '.capy/db.key'")
		cfg, err := Load(project)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(project, ".capy", "knowledge.db"), cfg.ResolveDBPath(project))
	})

	t.Run("project reached through a symlink", func(t *testing.T) {
		real := t.TempDir()
		project := filepath.Join(t.TempDir(), "project")
		require.NoError(t, os.Symlink(real, project))
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(real, ".capy"), 0o755))
		writeKeyFixture(t, filepath.Join(real, ".capy.toml"), "[store]\npath = '.capy/knowledge.db'\nkey_file = '.capy/db.key'")
		_, err := Load(project)
		require.NoError(t, err)
	})

	t.Run("linked worktree", func(t *testing.T) {
		mainDir, linked := makeLinkedWorktree(t, true)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		// The owner of a relative path is the main checkout, and the key file
		// is resolved there.
		require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(mainDir, "keys")))
		writeKeyFixture(t, filepath.Join(linked, ".capy.toml"), "[store]\npath = '.capy/knowledge.db'\nkey_file = 'keys/db.key'")
		_, err := Load(linked)
		require.ErrorContains(t, err, "outside the project")
	})
}
