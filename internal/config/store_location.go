package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// checkProjectStorePath rejects a store.path or store.key_file value from a
// project file that is absolute or leaves the database owner lexically. An
// explicit empty value keeps its existing meaning (default path, clear key file).
func checkProjectStorePath(name, value string) error {
	if value == "" || filepath.IsLocal(value) {
		return nil
	}
	return fmt.Errorf("[store] %s %q must be a relative path inside the project when set in a project file; configure a location outside the project in the global capy config", name, value)
}

// checkProjectStoreLocations rejects a project-set store.path or store.key_file
// whose parent directory resolves outside the database owner, for example
// through a committed directory symlink. The final component may itself be a
// symlink: a database linked from a separate repository is the documented
// layout, and capy never renames or chmods through it.
func (c *Config) checkProjectStoreLocations(projectDir string) error {
	owner := c.DBProjectDir(projectDir)
	if c.Store.pathFromProject {
		if err := parentInsideOwner(owner, filepath.Join(owner, c.Store.Path)); err != nil {
			return fmt.Errorf("[store] path %q: %w", c.Store.Path, err)
		}
	}
	if c.Store.keyFileFromProject {
		if err := parentInsideOwner(owner, c.storeKeyFileSource(projectDir).Path); err != nil {
			return fmt.Errorf("[store] key_file %q: %w", c.Store.KeyFile, err)
		}
	}
	return nil
}

// parentInsideOwner checks that the deepest existing directory above target
// resolves inside owner. Missing directories below it are created by capy as
// plain directories, and target is lexically inside owner, so they stay there.
func parentInsideOwner(owner, target string) error {
	dir := filepath.Dir(target)
	for {
		if _, err := os.Lstat(dir); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspecting %s: %w", dir, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}
	if !resolvedInside(owner, resolved) {
		return fmt.Errorf("directory %s resolves to %s, outside the project; configure a location outside the project in the global capy config", dir, resolved)
	}
	return nil
}

// resolvedInside reports whether the already-resolved path lies within owner
// after resolving owner's own symlinks.
func resolvedInside(owner, resolved string) bool {
	root, err := filepath.EvalSymlinks(owner)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, resolved)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
