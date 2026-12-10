package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/serpro69/capy/internal/config"
	"github.com/serpro69/capy/internal/executor"
	"github.com/serpro69/capy/internal/platform"
	"github.com/serpro69/capy/internal/security"
	"github.com/serpro69/capy/internal/vault"
	"github.com/spf13/cobra"
)

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check capy installation and environment",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectDir, err := commandProjectDir(cmd)
			if err != nil {
				return err
			}

			target, configErr := loadKnowledgeTarget(cmd)
			// Defaults are only for independent runtime discovery. An invalid
			// config must never select a fallback knowledge target.
			maxOutputBytes := config.DefaultConfig().Executor.MaxOutputBytes
			configCheck := platform.CheckResult{Name: "Config", Status: platform.Fail}
			if configErr != nil {
				configCheck.Detail = configErr.Error()
			} else {
				maxOutputBytes = target.cfg.Executor.MaxOutputBytes
				configCheck = platform.CheckConfig(projectDir, target.dbPath)
			}

			// Detect runtimes
			exec := executor.NewExecutor(projectDir, maxOutputBytes)
			runtimes := exec.Runtimes()
			runtimeStrs := make(map[string]string, len(runtimes))
			for lang, path := range runtimes {
				runtimeStrs[string(lang)] = path
			}

			// Security policies
			policies, policyErr := security.ReadBashPolicies(projectDir, "")
			totalDeny := 0
			for _, p := range policies {
				totalDeny += len(p.Deny)
			}
			securityCheck := platform.CheckSecurity(totalDeny, len(policies))
			if policyErr != nil {
				securityCheck = platform.CheckSecurityLoadError(policyErr)
			}

			// Run checks
			results := []platform.CheckResult{
				platform.CheckVersion(),
				platform.CheckRuntimes(runtimeStrs, executor.TotalLanguages),
				platform.CheckFTS5(),
				configCheck,
			}
			results = append(results, platform.CheckPlatformRegistrations(projectDir)...)
			results = append(results, securityCheck)
			if configErr != nil {
				results = append(results, platform.CheckKnowledgeBaseSkipped("configuration failed; credential selection was not run"))
			} else {
				results = append(results, knowledgeBaseChecks(target)...)
			}
			results = append(results, vaultChecks(cmd.Context())...)
			results = append(results, runChecks(cmd)...)
			results = append(results,
				platform.CheckResult{Name: "Project", Status: platform.Pass, Detail: projectDir},
			)

			fmt.Println(platform.FormatDiagnostics(results))
			return nil
		},
	}
}

func runChecks(cmd *cobra.Command) []platform.CheckResult {
	target, err := runTarget(cmd)
	if err != nil {
		return []platform.CheckResult{platform.CheckRunCapability(), {Name: "Run store", Status: platform.Fail,
			Detail: "cannot resolve run owner/configuration; check installation bindings and --project-dir; no fallback store was inspected"}}
	}
	key, _, err := resolveKnowledgeKey(target)
	if err != nil {
		key = ""
	}
	return platform.CheckRuns(cmd.Context(), target.projectDir, key, target.cfg.Runs)
}

// knowledgeBaseChecks mirrors the capy_doctor MCP tool's knowledge-base
// reporting: live source/chunk counts plus the "Legacy sessions" warning for
// leftover knowledge.db session rows (the vault is the session store, ADR-027).
// A DB that does not exist yet is reported without opening the store, which
// would otherwise create it as a side effect of a diagnostic.
func knowledgeBaseChecks(target *knowledgeTarget) []platform.CheckResult {
	key, source, err := resolveKnowledgeKey(target)
	results := []platform.CheckResult{platform.CheckKnowledgeCredential(source.String(), err)}
	if err != nil {
		return append(results, platform.CheckKnowledgeBaseSkipped("credential selection failed"))
	}
	if _, err := os.Stat(target.dbPath); err != nil {
		if os.IsNotExist(err) {
			return append(results, platform.CheckKnowledgeBase(target.dbPath))
		}
		return append(results, platform.CheckResult{
			Name:   "Knowledge base",
			Status: platform.Fail,
			Detail: fmt.Sprintf("cannot access database (%v)", err),
		})
	}

	st := newKnowledgeStore(target, key, source.String())
	defer st.Close()

	cfg := target.cfg
	ephemeralTTL := time.Duration(cfg.Store.Cleanup.EphemeralTTLHours) * time.Hour
	sessionTTL := time.Duration(cfg.Store.Cleanup.SessionTTLDays) * 24 * time.Hour
	kbStats, err := st.Stats(ephemeralTTL, sessionTTL)
	if err != nil {
		return append(results, platform.CheckKnowledgeBaseError(err))
	}

	results = append(results, platform.CheckKnowledgeBaseStats(kbStats.SourceCount, kbStats.ChunkCount))
	if kbStats.SessionSourceCount > 0 {
		results = append(results, platform.CheckLegacySessions(kbStats.SessionSourceCount, "capy cleanup --kind session --force"))
	}
	return results
}

// vaultChecks mirrors the capy_doctor MCP tool's vault reporting: disabled
// (opt-in key unset), unreadable, or enabled with the session count and any
// reindex backlog, followed by the per-platform roots check. A vault DB that
// does not exist yet is reported as empty rather than created by the
// diagnostic — its platforms check then shows the roots with 0 archived, so a
// user can already see which roots the first sweep will walk.
func vaultChecks(ctx context.Context) []platform.CheckResult {
	if _, err := vault.RequireVaultKey(); err != nil {
		return []platform.CheckResult{platform.CheckVaultDisabled()}
	}
	path := vault.VaultDBPath()
	if _, err := os.Stat(path); err != nil {
		return []platform.CheckResult{
			{
				Name:   "Vault",
				Status: platform.Pass,
				Detail: fmt.Sprintf("enabled — no sessions archived yet (%s not created)", path),
			},
			vaultPlatformsCheck(nil),
		}
	}

	vs := vault.NewVaultStore(path)
	defer vs.Close()
	stats, err := vs.Stats(ctx)
	if err != nil {
		return []platform.CheckResult{platform.CheckVault(0, 0, 0, err)}
	}
	return []platform.CheckResult{
		platform.CheckVault(stats.Sessions, stats.OutdatedSessions, stats.IndexVersion, nil),
		vaultPlatformsCheck(stats),
	}
}

// vaultPlatformsCheck adapts vault.PlatformRoots to the strings-only input of
// platform.CheckVaultPlatforms. The capy_doctor MCP tool carries the same
// adapter (internal/server/tool_doctor.go) — the two surfaces must describe
// the roots identically (issue #82).
func vaultPlatformsCheck(stats *vault.VaultStats) platform.CheckResult {
	roots, err := vault.PlatformRoots(stats)
	if err != nil {
		return platform.CheckVaultPlatforms(nil, err)
	}
	out := make([]platform.VaultPlatformRoot, 0, len(roots))
	for _, r := range roots {
		out = append(out, platform.VaultPlatformRoot{
			Name: string(r.Platform), Root: r.Root, RootExists: r.RootExists, Archived: r.Archived,
		})
	}
	return platform.CheckVaultPlatforms(out, nil)
}
