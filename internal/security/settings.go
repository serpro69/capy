package security

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
)

// SecurityPolicy holds Bash permission patterns from a single settings file.
type SecurityPolicy struct {
	SourcePath string // settings file that supplied these patterns; empty for in-memory policies
	Allow      []string
	Deny       []string
	Ask        []string
}

// settingsFile represents the structure of a Claude settings JSON file.
type settingsFile struct {
	Permissions *settingsPermissions `json:"permissions"`
}

type settingsPermissions struct {
	Allow []any `json:"allow"`
	Deny  []any `json:"deny"`
	Ask   []any `json:"ask"`
}

// filterBashPatterns filters an array to only Bash(...) patterns.
func filterBashPatterns(arr []string) []string {
	var result []string
	for _, s := range arr {
		if parseBashPattern(s) != "" {
			result = append(result, s)
		}
	}
	return result
}

// ReadBashPolicies reads Bash permission policies from the Claude Code settings
// files, in this order:
//  1. .claude/settings.local.json (project-local)
//  2. .claude/settings.json (project-shared)
//  3. user settings: globalSettingsPath, or DefaultUserSettingsPath when empty
//  4. managed settings: managed-settings.json, then managed-settings.d/*.json
//     (see ManagedSettingsPaths)
//
// Order only affects which matched pattern is reported: a deny in any file
// wins, and capy never grants an allow. Missing files contribute nothing. A
// file that exists but is unreadable, is not a JSON object, or has malformed
// permissions fails the whole load, like LoadReadPolicy: callers must refuse
// policy-checked work rather than continue with fewer rules. Claude Code skips
// such a user or project file after its Settings Error dialog, which leaves
// capy the only enforcer of its rules.
func ReadBashPolicies(projectDir, globalSettingsPath string) ([]SecurityPolicy, error) {
	var paths []string
	if projectDir != "" {
		paths = append(paths,
			filepath.Join(projectDir, ".claude", "settings.local.json"),
			filepath.Join(projectDir, ".claude", "settings.json"))
	}
	if globalSettingsPath == "" {
		var err error
		if globalSettingsPath, err = DefaultUserSettingsPath(); err != nil {
			return nil, err
		}
	}
	paths = append(paths, globalSettingsPath)
	managed, err := ManagedSettingsPaths()
	if err != nil {
		return nil, err
	}
	paths = append(paths, managed...)

	var policies []SecurityPolicy
	for _, path := range paths {
		permissions, err := readFilePermissions(path)
		if err != nil {
			return nil, err
		}
		if permissions == nil {
			continue
		}
		policies = append(policies, SecurityPolicy{
			SourcePath: path,
			Allow:      filterBashPatterns(permissions["allow"]),
			Deny:       filterBashPatterns(permissions["deny"]),
			Ask:        filterBashPatterns(permissions["ask"]),
		})
	}
	return policies, nil
}

// DefaultUserSettingsPath returns Claude Code's user settings file:
// $CLAUDE_CONFIG_DIR/settings.json when that variable is set, otherwise
// ~/.claude/settings.json.
func DefaultUserSettingsPath() (string, error) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve policy home: %w", err)
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// managedSettingsDir is Claude Code's system directory for file-based managed
// settings. It is a variable only so tests can point it at a temporary tree;
// there is deliberately no environment override, because managed policy must
// not be redirectable by the user it constrains. MDM profiles (the macOS
// com.anthropic.claudecode domain) and server-managed settings are not read.
var managedSettingsDir = func() string {
	switch runtime.GOOS {
	case "linux":
		return "/etc/claude-code"
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	}
	return ""
}

// ManagedSettingsPaths lists the file-based managed settings in the order
// Claude Code merges them: managed-settings.json, then every non-hidden *.json
// in managed-settings.d in lexical order. Missing files and directories are
// absent policy; a directory that exists but cannot be listed is an error,
// since Claude Code also treats a present but unreadable document as present.
func ManagedSettingsPaths() ([]string, error) {
	dir := managedSettingsDir()
	if dir == "" {
		return nil, nil
	}
	var paths []string
	main := filepath.Join(dir, "managed-settings.json")
	if _, err := os.Lstat(main); err == nil {
		paths = append(paths, main)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read managed policy settings %q: %w", main, err)
	}
	dropins := filepath.Join(dir, "managed-settings.d")
	entries, err := os.ReadDir(dropins)
	if errors.Is(err, os.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read managed policy settings %q: %w", dropins, err)
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		paths = append(paths, filepath.Join(dropins, name))
	}
	return paths, nil
}

// ReadToolDenyPatterns reads deny patterns for a specific tool from settings files.
//
// Returns an array of arrays (one per settings file, in precedence order).
// Each inner array contains the extracted glob strings.
// globalSettingsPath can be empty to use the default.
func ReadToolDenyPatterns(toolName, projectDir, globalSettingsPath string) [][]string {
	var result [][]string

	extractGlobs := func(path string) []string {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		var sf settingsFile
		if err := json.Unmarshal(data, &sf); err != nil {
			return nil
		}

		if sf.Permissions == nil {
			return []string{}
		}

		var globs []string
		for _, v := range sf.Permissions.Deny {
			s, ok := v.(string)
			if !ok {
				continue
			}
			tool, glob := parseToolPattern(s)
			if tool == toolName {
				globs = append(globs, glob)
			}
		}
		return globs
	}

	if projectDir != "" {
		if g := extractGlobs(filepath.Join(projectDir, ".claude", "settings.local.json")); g != nil {
			result = append(result, g)
		}
		if g := extractGlobs(filepath.Join(projectDir, ".claude", "settings.json")); g != nil {
			result = append(result, g)
		}
	}

	if globalSettingsPath == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			globalSettingsPath = filepath.Join(home, ".claude", "settings.json")
		}
	}
	if globalSettingsPath != "" {
		if g := extractGlobs(globalSettingsPath); g != nil {
			result = append(result, g)
		}
	}

	return result
}

// LoadReadPolicy prepares a snapshot of local, shared and user Read rules.
// Unlike the legacy Bash loader, invalid selected settings fail file admission.
// Callers must retain and enforce the error, never substitute an empty policy.
func LoadReadPolicy(ctx FilePolicyContext) (*FilePolicy, error) {
	ctx, err := normalizeFilePolicyContext(ctx)
	if err != nil {
		return nil, err
	}
	policy := &FilePolicy{context: ctx}
	sources := []struct{ path, anchor string }{
		{filepath.Join(ctx.ProjectDir, ".claude", "settings.local.json"), ctx.ProjectDir},
		{filepath.Join(ctx.ProjectDir, ".claude", "settings.json"), ctx.ProjectDir},
		{ctx.GlobalSettingsPath, filepath.Dir(ctx.GlobalSettingsPath)},
	}
	managed, err := ManagedSettingsPaths()
	if err != nil {
		return nil, err
	}
	for _, path := range managed {
		// A legacy "/" deny in a system file cannot mean the system directory;
		// anchor it at the project like the shared settings file.
		sources = append(sources, struct{ path, anchor string }{path, ctx.ProjectDir})
	}
	for _, source := range sources {
		permissions, err := readFilePermissions(source.path)
		if err != nil {
			return nil, err
		}
		for _, action := range []string{"deny", "allow", "ask"} {
			for _, pattern := range permissions[action] {
				if pattern != "Read" && !strings.HasPrefix(pattern, "Read(") {
					continue
				}
				rule, warning, err := prepareReadRule(pattern, action, source.path, source.anchor, ctx)
				if err != nil {
					return nil, fmt.Errorf("invalid Read policy %q in %q: %w", pattern, source.path, err)
				}
				policy.rules = append(policy.rules, rule)
				if warning != "" && !slices.Contains(policy.warnings, warning) {
					policy.warnings = append(policy.warnings, warning)
				}
			}
		}
	}
	return policy, nil
}

func readFilePermissions(path string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		// A dangling selected settings symlink is invalid, not absent policy.
		if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read policy settings %q: %w", path, err)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil || document == nil {
		// Do not echo parser input: settings may contain credentials.
		return nil, fmt.Errorf("invalid policy settings %q: expected JSON object", path)
	}
	raw, exists := document["permissions"]
	if !exists {
		return nil, nil
	}
	var permissions map[string]json.RawMessage
	if err := json.Unmarshal(raw, &permissions); err != nil || permissions == nil {
		return nil, fmt.Errorf("invalid policy settings %q: permissions must be an object", path)
	}
	result := make(map[string][]string)
	for _, action := range []string{"deny", "allow", "ask"} {
		raw, exists := permissions[action]
		if !exists {
			continue
		}
		var values []any
		if err := json.Unmarshal(raw, &values); err != nil || values == nil {
			return nil, fmt.Errorf("invalid policy settings %q: permissions.%s must be an array of strings", path, action)
		}
		for _, value := range values {
			pattern, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("invalid policy settings %q: permissions.%s must contain strings", path, action)
			}
			result[action] = append(result[action], pattern)
		}
	}
	return result, nil
}
