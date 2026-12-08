package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/serpro69/capy/internal/security"
	"github.com/serpro69/capy/internal/store"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/spf13/cobra"
)

const searchSnippetBytes = 1500

func newSearchCmd() *cobra.Command {
	opts := store.SearchOptions{FailOnError: true}
	var limit int
	var kinds []string
	var sectionsOf, afterSection string
	cmd := &cobra.Command{
		Use:   "search <query...>",
		Short: "Search the selected project's knowledge base",
		Long: `Search knowledge in the selected project's encrypted database.
Query arguments are joined with spaces. Results include a source, title and a
snippet of at most 1,500 bytes; long snippets show a prefix with an ellipsis.
Each result also prints its source ID with a command that lists that source's
sections from the start, and a command that lists the sections after the
result. Snippet lines start with "  | ": they are stored text, never commands.
That prefix is not counted in the 1,500 bytes.

Only durable knowledge is included by default. Repeat --include-kind to select
durable and/or ephemeral content. A nonempty --source is a literal substring
selector (%, _ and backslash are literal) and bypasses kind filtering.
--type selects code or prose chunks. There is no MCP search throttle.

This command searches knowledge only. Use capy vault search for sessions.
Bounded stale-file checks use the selected project's Read policy and persist
progress across invocations; cached content remains searchable if a refresh is
denied or deferred. A search does not validate every backing file.

Results and no matches both return exit 0. Invalid arguments, credential, policy,
storage, output or close failures and cancellation return exit 1.

--sections-of <id> lists one stored source's sections in order instead of
searching: each entry shows its title, stored size and the start of its text.
The ID comes from a capy index receipt or a search result. --after-section
<position> continues after a position printed by a search result or an earlier
page. Pages hold three sections unless --limit sets 1 to 8. This mode takes no
query and none of --source, --type or --include-kind; it reads stored content
only. IDs and positions belong to one knowledge database. Printed commands
repeat an explicit --project-dir when its path can be printed safely, and
otherwise say to add it; a command typed by hand needs the same one. An empty
page, including the one after a source's last section, returns exit 0. An ID
that is no longer stored, or a position from another source, returns exit 1.`,
		Example: `  capy search connection pooling
  capy search timeout --source 'project-docs:' --limit 10
  capy search handler --type code
  capy search build --include-kind durable --include-kind ephemeral
  capy search migrations --project-dir /path/to/project
  capy search --sections-of 42
  capy search --sections-of 42 --after-section p.17 --limit 5`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("sections-of") {
				request, err := parseSectionRequest(cmd, args, sectionsOf, afterSection, limit)
				if err != nil {
					return err
				}
				request.project = commandProjectHint(cmd)
				return runSections(cmd, request)
			}
			if cmd.Flags().Changed("after-section") {
				return fmt.Errorf("--after-section requires --sections-of")
			}
			if len(args) == 0 {
				return fmt.Errorf("a query is required; use --sections-of to list a source's sections")
			}
			query := strings.TrimSpace(strings.Join(args, " "))
			if query == "" {
				return fmt.Errorf("query must be nonempty")
			}
			if limit < 1 || limit > 100 {
				return fmt.Errorf("limit must be between 1 and 100")
			}
			if cmd.Flags().Changed("type") && opts.ContentType != "code" && opts.ContentType != "prose" {
				return fmt.Errorf("type must be code or prose")
			}
			opts.IncludeKinds = nil
			for _, kind := range kinds {
				if kind != string(store.KindDurable) && kind != string(store.KindEphemeral) {
					return fmt.Errorf("include-kind must be durable or ephemeral; use capy vault search for sessions")
				}
				opts.IncludeKinds = append(opts.IncludeKinds, store.SourceKind(kind))
			}
			return runSearch(cmd, query, limit, opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.Source, "source", "", "literal source-label substring; bypasses kind filtering")
	flags.IntVar(&limit, "limit", 3, "maximum results (1–100), or sections per page with --sections-of (1–8)")
	flags.StringVar(&opts.ContentType, "type", "", "chunk type: code or prose (default: both)")
	flags.StringArrayVar(&kinds, "include-kind", []string{"durable"}, "knowledge kind: durable or ephemeral (repeatable; replaces the default)")
	flags.StringVar(&sectionsOf, "sections-of", "", "list the sections of this source ID instead of searching")
	flags.StringVar(&afterSection, "after-section", "", "with --sections-of: continue after this position (p.<rowid> or t.<rowid>)")
	return cmd
}

func runSearch(cmd *cobra.Command, query string, limit int, opts store.SearchOptions) (runErr error) {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := loadKnowledgeTarget(cmd)
	if err != nil {
		return err
	}
	policy, err := security.LoadReadPolicy(security.FilePolicyContext{ProjectDir: target.projectDir})
	if err != nil {
		return fmt.Errorf("preparing Read policy: %w", err)
	}
	for _, warning := range policy.Warnings() {
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), warning); err != nil {
			return fmt.Errorf("write policy warning: %w", err)
		}
	}
	key, keySource, err := resolveKnowledgeKey(target)
	if err != nil {
		return err
	}
	st := newKnowledgeStore(target, key, keySource.String())
	defer closeSearchStore(ctx, st, &runErr)
	st.SetDenyChecker(func(path string) bool {
		if err := policy.Check(path); err != nil {
			slog.Warn("stale refresh: Read policy blocked file", "error", err)
			return true
		}
		return false
	})
	results, err := st.SearchWithFallbackContext(ctx, query, limit, opts)
	if err != nil {
		return fmt.Errorf("search knowledge: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeKnowledgeSearch(cmd.OutOrStdout(), results, commandProjectHint(cmd))
}

// writeKnowledgeSearch renders ranked results. A result's browse commands are
// built only from its numeric source ID, the position of the row that supplied
// its snippet and the project hint.
func writeKnowledgeSearch(w io.Writer, results []store.SearchResult, project projectHint) error {
	if len(results) == 0 {
		_, err := fmt.Fprintln(w, "No knowledge results found.")
		return err
	}
	for i, result := range results {
		sections := fmt.Sprintf("--sections-of %d", result.SourceID)
		browse := fmt.Sprintf("Source ID: %d (list sections: %s)\n", result.SourceID, project.searchCommand(sections))
		// The position says where to resume. It does not promise that the
		// source has a later section.
		if position := store.HitPosition(result); !position.IsZero() {
			browse += fmt.Sprintf("Sections after this result: %s\n", project.searchCommand(sections+" --after-section "+position.String()))
		}
		var snippet strings.Builder
		// The gutter marks stored text as content, so a stored line cannot pose
		// as a browse command or as another result.
		for _, line := range terminal.PreviewLines(result.Content, searchSnippetBytes) {
			snippet.WriteString("  | ")
			snippet.WriteString(line)
			snippet.WriteByte('\n')
		}
		_, err := fmt.Fprintf(w, "%d. Source: %q\nTitle: %q\n%s%s\n", i+1,
			terminal.BoundedText(result.Label, 512), terminal.BoundedText(result.Title, 256),
			browse, snippet.String())
		if err != nil {
			return fmt.Errorf("write search results: %w", err)
		}
	}
	return nil
}

// closeSearchStore joins a close failure and a late cancellation into the
// command's result. Checkpointing can finish after cancellation.
func closeSearchStore(ctx context.Context, st *store.ContentStore, runErr *error) {
	if err := st.Close(); err != nil {
		*runErr = errors.Join(*runErr, fmt.Errorf("close knowledge store: %w", err))
	}
	if err := ctx.Err(); err != nil && !errors.Is(*runErr, err) {
		*runErr = errors.Join(*runErr, err)
	}
}

// sectionRequest is a validated --sections-of invocation.
type sectionRequest struct {
	sourceID int64
	after    store.SectionPosition
	limit    int
	// explicitLimit is repeated on the continuation.
	explicitLimit bool
	// project is repeated on the continuation.
	project projectHint
}

// parseSectionRequest validates the whole invocation before any project,
// credential or storage work. Its errors name the flag and never echo input.
func parseSectionRequest(cmd *cobra.Command, args []string, sectionsOf, afterSection string, limit int) (sectionRequest, error) {
	flags := cmd.Flags()
	if len(args) > 0 {
		return sectionRequest{}, fmt.Errorf("--sections-of takes no query arguments")
	}
	// A filter is rejected even at its default value: presence, not value.
	for _, name := range []string{"source", "type", "include-kind"} {
		if flags.Changed(name) {
			return sectionRequest{}, fmt.Errorf("--%s cannot be combined with --sections-of", name)
		}
	}
	sourceID, err := store.ParseSourceID(sectionsOf)
	if err != nil {
		return sectionRequest{}, fmt.Errorf("--sections-of %w", err)
	}
	request := sectionRequest{sourceID: sourceID, limit: store.DefaultSectionPageLimit}
	if flags.Changed("after-section") {
		if request.after, err = store.ParseSectionPosition(afterSection); err != nil {
			return sectionRequest{}, fmt.Errorf("--after-section %w", err)
		}
	}
	if flags.Changed("limit") {
		if limit < 1 || limit > store.MaxSectionPageLimit {
			return sectionRequest{}, fmt.Errorf("--limit must be between 1 and %d with --sections-of", store.MaxSectionPageLimit)
		}
		request.limit, request.explicitLimit = limit, true
	}
	return request, nil
}

// runSections reads one page of stored sections. It prepares no Read policy:
// a page never opens a backing file.
func runSections(cmd *cobra.Command, request sectionRequest) (runErr error) {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := loadKnowledgeTarget(cmd)
	if err != nil {
		return err
	}
	key, keySource, err := resolveKnowledgeKey(target)
	if err != nil {
		return err
	}
	st := newKnowledgeStore(target, key, keySource.String())
	defer closeSearchStore(ctx, st, &runErr)
	page, err := st.GetSectionPage(ctx, request.sourceID, request.after, request.limit)
	switch {
	case errors.Is(err, store.ErrSourceUnavailable):
		return fmt.Errorf("source %d is not stored in this knowledge database; it may have been replaced or removed. Get the current ID from a new capy index receipt or search result", request.sourceID)
	case errors.Is(err, store.ErrPositionNotInSource):
		return fmt.Errorf("position %s is not a section of source %d; start again: %s", request.after, request.sourceID,
			request.project.searchCommand(fmt.Sprintf("--sections-of %d", request.sourceID)))
	case err != nil:
		return fmt.Errorf("read knowledge sections: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeSectionPage(cmd.OutOrStdout(), page, request)
}

// writeSectionPage renders a page that the store has finished reading. Every
// stored value is display text; the continuation is built only from the
// numeric ID, the store's position, the validated limit and the project hint.
func writeSectionPage(w io.Writer, page *store.SectionPage, request sectionRequest) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Source %d %s (%s): %d stored sections\n", page.SourceID,
		terminal.QuotedField(page.Label, store.SourceLabelDisplayBytes), sectionKindText(page.Kind), page.Total)
	for _, section := range page.Sections {
		fmt.Fprintf(&b, "\n- %s (%d bytes)\n", terminal.QuotedField(section.Title, store.SectionTitleDisplayBytes), len(section.Body))
		// The gutter marks stored text as content, so a stored line cannot pose
		// as the continuation below.
		for _, line := range terminal.PreviewLines(section.Body, store.SectionPreviewBytes) {
			b.WriteString("  | ")
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	switch {
	case len(page.Sections) > 0:
	case request.after.IsZero():
		b.WriteString("\nThis source has no sections.\n")
	default:
		b.WriteString("\nNo sections after this position.\n")
	}
	if !page.Continuation.IsZero() {
		flags := fmt.Sprintf("--sections-of %d --after-section %s", page.SourceID, page.Continuation)
		if request.explicitLimit {
			flags += fmt.Sprintf(" --limit %d", request.limit)
		}
		fmt.Fprintf(&b, "\nNext page: %s\n", request.project.searchCommand(flags))
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write sections: %w", err)
	}
	return nil
}

// sectionKindText names the stored kind. A session row here is a transcript
// kept in knowledge from before the vault owned sessions, not a vault session.
func sectionKindText(kind store.SourceKind) string {
	switch kind {
	case store.KindDurable, store.KindEphemeral:
		return string(kind)
	case store.KindSession:
		return "legacy session knowledge"
	}
	return "unknown kind"
}
