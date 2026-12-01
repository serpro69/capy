package main

import (
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/serpro69/capy/internal/config"
	"github.com/serpro69/capy/internal/sanitize"
	"github.com/serpro69/capy/internal/store"
	"github.com/spf13/cobra"
)

// knowledgeTarget keeps target selection separate from credential resolution
// and lazy store construction. A caller can inspect an absent DB without
// requiring credentials or creating its directory/marker.
type knowledgeTarget struct {
	cfg          *config.Config
	projectDir   string
	dbProjectDir string
	dbPath       string
}

func commandProjectDir(cmd *cobra.Command) (string, error) {
	projectDir, err := cmd.Flags().GetString("project-dir")
	if err != nil {
		return "", fmt.Errorf("reading project directory flag: %w", err)
	}
	if projectDir == "" {
		projectDir = config.DetectProjectRoot()
	}
	return projectDir, nil
}

// projectHint tells a printed capy command how to select this invocation's
// knowledge database again. Source IDs and section positions are local to one
// database, so a printed command that silently selected another project could
// show an unrelated source with the same number.
type projectHint struct {
	// arg is " --project-dir <absolute path>" when the project was selected by
	// flag and its path can be printed as one shell word; otherwise empty.
	arg string
	// manual is set when the project was selected by flag but its path cannot
	// be printed. No runnable command is shown then, only its arguments.
	manual bool
}

// shellSafePath matches paths that need no shell quoting. Other paths are not
// quoted for the reader: the hint falls back to instructions instead.
var shellSafePath = regexp.MustCompile(`^/[A-Za-z0-9_@%+=:,./-]*$`)

// commandProjectHint reports how to repeat an explicit --project-dir. A project
// detected from the working directory or environment needs no flag: the same
// shell selects it again. A path the secret redactor would change is not
// printed either.
func commandProjectHint(cmd *cobra.Command) projectHint {
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil || !flag.Changed || flag.Value.String() == "" {
		return projectHint{}
	}
	dir, err := filepath.Abs(flag.Value.String())
	if err != nil || !shellSafePath.MatchString(dir) || sanitize.StripSecrets(dir) != dir {
		return projectHint{manual: true}
	}
	return projectHint{arg: " --project-dir " + dir}
}

// searchCommand renders how to run capy search with the given flags against
// this invocation's database: a command that can be pasted as printed, or,
// when the project path cannot be printed, wording that is not a command.
func (h projectHint) searchCommand(flags string) string {
	if h.manual {
		return "run capy search with " + flags + " and this command's --project-dir"
	}
	return "capy search " + flags + h.arg
}

func loadKnowledgeTarget(cmd *cobra.Command) (*knowledgeTarget, error) {
	projectDir, err := commandProjectDir(cmd)
	if err != nil {
		return nil, err
	}
	return loadProjectKnowledgeTarget(projectDir)
}

func loadProjectKnowledgeTarget(projectDir string) (*knowledgeTarget, error) {
	cfg, err := config.Load(projectDir)
	if err != nil {
		return nil, fmt.Errorf("loading configuration: %w", err)
	}
	return &knowledgeTarget{
		cfg:          cfg,
		projectDir:   projectDir,
		dbProjectDir: cfg.DBProjectDir(projectDir),
		dbPath:       cfg.ResolveDBPath(projectDir),
	}, nil
}

func resolveKnowledgeKey(target *knowledgeTarget) (string, config.KeySource, error) {
	key, source, err := target.cfg.ResolveStoreKey(target.projectDir)
	if err != nil {
		return "", source, fmt.Errorf("resolving knowledge credential for %q: %w", target.dbPath, err)
	}
	return key, source, nil
}

func newKnowledgeStore(target *knowledgeTarget, key, source string) *store.ContentStore {
	return store.NewContentStore(
		target.dbPath,
		target.dbProjectDir,
		target.cfg.Store.TitleWeight,
		target.cfg.Store.MaxSourceBytes,
		store.WithEncryptionKey(key, source),
	)
}
