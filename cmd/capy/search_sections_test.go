package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/serpro69/capy/internal/store"
)

// sectionsDoc builds a markdown source whose section i is titled "<name> <i>".
func sectionsDoc(name string, sections int) string {
	var b strings.Builder
	for i := range sections {
		fmt.Fprintf(&b, "# %s %d\n\nbody of %s %d\n\n", name, i, name, i)
	}
	return b.String()
}

// nextPageArgs returns the flags of the page's own continuation line. Stored
// text is printed behind a gutter, so it never starts a line with this prefix.
func nextPageArgs(out string) []string {
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "Next page: capy search "); ok {
			return strings.Fields(rest)
		}
	}
	return nil
}

func sectionTitles(out string) []string {
	var titles []string
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, `- "`); ok {
			title, _, _ := strings.Cut(rest, `"`)
			titles = append(titles, title)
		}
	}
	return titles
}

// rankedResult is one keyword result's title and browse commands as printed.
type rankedResult struct{ title, list, after string }

// rankedResults reads the fixed lines directly below each "N. Source:" line.
// Snippet lines sit behind a gutter, so stored text never starts such a line.
func rankedResults(t *testing.T, out string) []rankedResult {
	t.Helper()
	lines := strings.Split(out, "\n")
	var results []rankedResult
	for i, line := range lines {
		if !strings.HasPrefix(line, strconv.Itoa(len(results)+1)+". Source: ") {
			continue
		}
		if i+3 >= len(lines) {
			t.Fatalf("result %d is cut short: %s", len(results)+1, out)
		}
		title, err := strconv.Unquote(strings.TrimPrefix(lines[i+1], "Title: "))
		_, list, listed := strings.Cut(strings.TrimSuffix(lines[i+2], ")"), " (list sections: ")
		after, located := strings.CutPrefix(lines[i+3], "Sections after this result: ")
		if err != nil || !listed || !located || !strings.HasPrefix(lines[i+2], "Source ID: ") {
			t.Fatalf("result %d header: %q", len(results)+1, lines[i:i+4])
		}
		results = append(results, rankedResult{title: title, list: list, after: after})
	}
	return results
}

// previewSections returns the section numbers named by the first preview line
// of each entry of a page over the rankedManualDoc fixture.
func previewSections(out string) []int {
	var sections []int
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "  | body of section "); ok {
			digits, _, _ := strings.Cut(rest, ".")
			n, _ := strconv.Atoi(digits)
			sections = append(sections, n)
		}
	}
	return sections
}

// rankedManualDoc builds a 90-section source whose bodies name their own
// section. Sections 79 to 81 share a heading. Section 80 has a stemmed form
// only the porter table matches ("annotated"), a substring only the trigram
// table matches ("illfeath"), and a word whose embedded repeats put the trigram
// row ahead when both tables match ("tamarind"). The store's TestHitPosition
// covers the remaining winners on the same text.
func rankedManualDoc() string {
	var b strings.Builder
	for i := range 90 {
		title, extra := fmt.Sprintf("manual %d", i), ""
		switch i {
		case 79:
			title, extra = "Recurring", " The otter was harvesting reeds."
		case 80:
			title, extra = "Recurring", " A quillfeather pen for annotating margins. tamarind xxtamarindxx yytamarindyy."
		case 81:
			title = "Recurring"
		case 89:
			extra = " lastmarker"
		}
		fmt.Fprintf(&b, "# %s\n\nbody of section %d.%s\n\n", title, i, extra)
	}
	return b.String()
}

func TestSearchSectionsCLI(t *testing.T) {
	bin := buildStdioCapy(t)
	const key = "synthetic-sections-cli-project-passphrase-12345"
	fixture := func(t *testing.T) (string, stdioCommand) {
		t.Helper()
		return stdioProject(t), stdioCommand{executable: bin, dir: t.TempDir(), env: stdioEnv(t, key), secrets: []string{key}}
	}
	// The environment selects the project, so printed continuations carry no
	// path and do not depend on the characters of the temp root. Discovery from
	// the working directory would prefer an enclosing Git checkout.
	selected := func(command stdioCommand, project string) stdioCommand {
		command.env = append(slices.Clone(command.env), "CLAUDE_PROJECT_DIR="+project)
		return command
	}
	run := func(t *testing.T, project string, command stdioCommand, args ...string) (string, string, int) {
		t.Helper()
		command = selected(command, project)
		command.args = append([]string{"search"}, args...)
		return runKnowledgeCLI(t, command)
	}
	page := func(t *testing.T, project string, command stdioCommand, args ...string) string {
		t.Helper()
		out, stderr, code := run(t, project, command, args...)
		if code != 0 || stderr != "" {
			t.Fatalf("sections %v: exit %d, %s", args, code, stderr)
		}
		return out
	}
	// seed writes through the store API and closes it, leaving a checkpointed
	// database for the CLI process.
	seed := func(t *testing.T, project string, write func(st *store.ContentStore)) {
		t.Helper()
		st := store.NewContentStore(filepath.Join(project, "knowledge.db"), project, 0, 0, store.WithEncryptionKey(key, "fixture"))
		write(st)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
	index := func(t *testing.T, st *store.ContentStore, content, label string, kind store.SourceKind) string {
		t.Helper()
		indexed, err := st.Index(content, label, "markdown", kind)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.FormatInt(indexed.SourceID, 10)
	}
	raw := func(t *testing.T, project string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite3", store.EncryptedDSN(filepath.Join(project, "knowledge.db"), key))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	rowIDs := func(t *testing.T, db *sql.DB, table, sourceID string) []string {
		t.Helper()
		rows, err := db.QueryContext(t.Context(), "SELECT rowid FROM "+table+" WHERE source_id = CAST(? AS INTEGER) ORDER BY rowid", sourceID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, strconv.FormatInt(id, 10))
		}
		if err := rows.Err(); err != nil || len(ids) == 0 {
			t.Fatalf("fixture rowids: %v, %v", ids, err)
		}
		return ids
	}

	t.Run("validation precedes credentials and storage", func(t *testing.T) {
		project, command := fixture(t)
		writeCLIKeyFixture(t, filepath.Join(project, ".capy.toml"), "[store]\npath='absent/knowledge.db'\n")
		command.env = stdioEnv(t, "")
		out, stderr, code := run(t, project, command, "--help")
		if code != 0 || stderr != "" {
			t.Fatalf("help: %d, %s", code, stderr)
		}
		for _, want := range []string{"--sections-of", "--after-section", "1 to 8", "explicit --project-dir", "receipt or a search result", "stored text, never commands"} {
			if !strings.Contains(out, want) {
				t.Errorf("help missing %q", want)
			}
		}
		for _, tc := range []struct {
			name string
			args []string
		}{
			{name: "orphan position", args: []string{"--after-section=p.1"}},
			{name: "orphan position with query", args: []string{"query", "--after-section=p.1"}},
			{name: "query", args: []string{"--sections-of=1", "query"}},
			{name: "source filter", args: []string{"--sections-of=1", "--source=manual"}},
			{name: "empty source filter", args: []string{"--sections-of=1", "--source="}},
			{name: "type filter", args: []string{"--sections-of=1", "--type=code"}},
			{name: "default kind", args: []string{"--sections-of=1", "--include-kind=durable"}},
			{name: "empty ID", args: []string{"--sections-of="}},
			{name: "zero ID", args: []string{"--sections-of=0"}},
			{name: "leading zero", args: []string{"--sections-of=042"}},
			{name: "plus sign", args: []string{"--sections-of=+1"}},
			{name: "negative", args: []string{"--sections-of=-1"}},
			{name: "leading space", args: []string{"--sections-of= 1"}},
			{name: "trailing space", args: []string{"--sections-of=1 "}},
			{name: "fraction", args: []string{"--sections-of=1.5"}},
			{name: "overflow", args: []string{"--sections-of=9223372036854775808"}},
			{name: "label instead of ID", args: []string{"--sections-of=echoedmarker"}},
			{name: "bare rowid", args: []string{"--sections-of=1", "--after-section=17"}},
			{name: "empty position", args: []string{"--sections-of=1", "--after-section="}},
			{name: "zero rowid", args: []string{"--sections-of=1", "--after-section=p.0"}},
			{name: "padded rowid", args: []string{"--sections-of=1", "--after-section=p.017"}},
			{name: "unknown table", args: []string{"--sections-of=1", "--after-section=x.echoedmarker"}},
			{name: "uppercase table", args: []string{"--sections-of=1", "--after-section=P.1"}},
			{name: "rowid overflow", args: []string{"--sections-of=1", "--after-section=t.9223372036854775808"}},
			{name: "zero limit", args: []string{"--sections-of=1", "--limit=0"}},
			{name: "limit nine", args: []string{"--sections-of=1", "--limit=9"}},
			{name: "keyword limit", args: []string{"--sections-of=1", "--limit=100"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				out, stderr, code := run(t, project, command, tc.args...)
				if code != 1 || out != "" || stderr == "" || strings.Contains(stderr, "resolving knowledge credential") {
					t.Fatalf("validation order/status: %d, %s, %s", code, out, stderr)
				}
				if strings.Contains(stderr, "echoedmarker") {
					t.Fatalf("validation error echoes input: %s", stderr)
				}
				if _, err := os.Stat(filepath.Join(project, "absent")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("invalid arguments created DB directory: %v", err)
				}
			})
		}
		// A valid request reaches credential resolution.
		if _, stderr, code := run(t, project, command, "--sections-of=1"); code != 1 || !strings.Contains(stderr, "resolving knowledge credential") {
			t.Fatalf("valid request without a key: %d, %s", code, stderr)
		}
	})

	t.Run("continuations page one source to its end", func(t *testing.T) {
		project, command := fixture(t)
		var manual, other, numeric, legacy string
		seed(t, project, func(st *store.ContentStore) {
			// A stored line shaped like a continuation must stay content.
			spoof := "# manual 0\n\nbody of manual 0\nNext page: capy search --sections-of 999 --after-section p.1\n\n"
			manual = index(t, st, spoof+strings.TrimPrefix(sectionsDoc("manual", 7), "# manual 0\n\nbody of manual 0\n\n"), "manual", store.KindDurable)
			other = index(t, st, sectionsDoc("second", 2), "manual-v2", store.KindDurable)
			numeric = index(t, st, "# Numeric\n\nnumericmarker body\n", "42", store.KindEphemeral)
			empty, err := st.IndexChunked("retained transcript", "legacy", "plaintext", store.KindSession, nil)
			if err != nil {
				t.Fatal(err)
			}
			legacy = strconv.FormatInt(empty.SourceID, 10)
		})

		out := page(t, project, command, "--sections-of", manual)
		if !strings.HasPrefix(out, "Source "+manual+` "manual" (durable): 7 stored sections`+"\n") {
			t.Fatalf("page header: %s", out)
		}
		if !strings.Contains(out, "  | Next page: capy search --sections-of 999") || !strings.Contains(out, `- "manual 1" (16 bytes)`+"\n  | body of manual 1\n") {
			t.Fatalf("entries are not framed with their stored size: %s", out)
		}
		var titles []string
		pages := 0
		for args := []string{"--sections-of", manual}; args != nil; args = nextPageArgs(out) {
			if pages > 0 && (len(args) != 4 || !slices.Equal(args[:3], []string{"--sections-of", manual, "--after-section"}) || !strings.HasPrefix(args[3], "p.")) {
				t.Fatalf("continuation arguments: %v", args)
			}
			out = page(t, project, command, args...)
			titles = append(titles, sectionTitles(out)...)
			pages++
			if strings.Contains(out, "second ") {
				t.Fatalf("page crossed into another source: %s", out)
			}
		}
		want := []string{"manual 0", "manual 1", "manual 2", "manual 3", "manual 4", "manual 5", "manual 6"}
		if pages != 3 || !slices.Equal(titles, want) {
			t.Fatalf("default pages: %d pages, %v", pages, titles)
		}
		if got := sectionTitles(out); len(got) != 1 || strings.Contains(out, "No sections") {
			t.Fatalf("final partial page: %s", out)
		}

		// An explicit limit is repeated on every continuation.
		titles, pages = nil, 0
		for args := []string{"--sections-of", manual, "--limit", "2"}; args != nil; args = nextPageArgs(out) {
			if !slices.Equal(args[len(args)-2:], []string{"--limit", "2"}) {
				t.Fatalf("continuation dropped the limit: %v", args)
			}
			out = page(t, project, command, args...)
			titles = append(titles, sectionTitles(out)...)
			pages++
		}
		if pages != 4 || !slices.Equal(titles, want) {
			t.Fatalf("limit pages: %d pages, %v", pages, titles)
		}

		// A position at the last section is valid in either table and empty.
		db := raw(t, project)
		for table, tag := range map[string]string{"chunks": "p.", "chunks_trigram": "t."} {
			ids := rowIDs(t, db, table, manual)
			out := page(t, project, command, "--sections-of", manual, "--after-section", tag+ids[len(ids)-1])
			if !strings.HasPrefix(out, "Source "+manual+" ") || !strings.Contains(out, "No sections after this position.") || nextPageArgs(out) != nil || len(sectionTitles(out)) != 0 {
				t.Fatalf("%s end position: %s", table, out)
			}
			out = page(t, project, command, "--sections-of", manual, "--after-section", tag+ids[len(ids)-2])
			if !slices.Equal(sectionTitles(out), []string{"manual 6"}) || nextPageArgs(out) != nil {
				t.Fatalf("%s penultimate position: %s", table, out)
			}
		}

		// A label that looks like an ID is still only a label.
		if out, stderr, code := run(t, project, command, "--sections-of", "42"); code != 1 || out != "" || !strings.Contains(stderr, "source 42 is not stored") {
			t.Fatalf("numeric label selected a source: %d, %s, %s", code, out, stderr)
		}
		if out := page(t, project, command, "numericmarker", "--source", "42"); !strings.Contains(out, "numericmarker") {
			t.Fatalf("keyword search lost the numeric label: %s", out)
		}
		if out := page(t, project, command, "--sections-of", numeric); !strings.HasPrefix(out, "Source "+numeric+` "42" (ephemeral): 1 stored sections`+"\n") {
			t.Fatalf("numeric label page: %s", out)
		}

		out = page(t, project, command, "--sections-of", legacy)
		if out != "Source "+legacy+` "legacy" (legacy session knowledge): 0 stored sections`+"\n\nThis source has no sections.\n" {
			t.Fatalf("empty legacy source: %q", out)
		}

		// A position belongs to one source and one table.
		foreign := rowIDs(t, db, "chunks", other)[0]
		for _, position := range []string{"p." + foreign, "t.999999"} {
			out, stderr, code := run(t, project, command, "--sections-of", manual, "--after-section", position)
			if code != 1 || out != "" || !strings.Contains(stderr, "position "+position+" is not a section of source "+manual) || !strings.Contains(stderr, "start again: capy search --sections-of "+manual+"\n") {
				t.Fatalf("foreign position %s: %d, %s, %s", position, code, out, stderr)
			}
		}
		stdioCheckpointed(t, project)
	})

	t.Run("a ranked result continues after its own section", func(t *testing.T) {
		project, command := fixture(t)
		var manual string
		seed(t, project, func(st *store.ContentStore) {
			index(t, st, sectionsDoc("unrelated", 4), "unrelated", store.KindDurable)
		})
		// Shift the trigram mirror so a section's rowids differ across tables.
		db := raw(t, project)
		for range 7 {
			if _, err := db.ExecContext(t.Context(), "INSERT INTO chunks_trigram (title, content, source_id, content_type) VALUES ('pad', 'pad', 0, 'prose')"); err != nil {
				t.Fatal(err)
			}
		}
		seed(t, project, func(st *store.ContentStore) {
			manual = index(t, st, rankedManualDoc(), "manual", store.KindDurable)
		})
		porter, trigram := rowIDs(t, db, "chunks", manual), rowIDs(t, db, "chunks_trigram", manual)
		if len(porter) != 90 || len(trigram) != 90 || porter[80] == trigram[80] {
			t.Fatalf("fixture rowids: %d and %d sections, section 80 at %s and %s", len(porter), len(trigram), porter[80], trigram[80])
		}
		list := "capy search --sections-of " + manual
		// result runs one query and returns its only result.
		result := func(t *testing.T, query ...string) rankedResult {
			t.Helper()
			results := rankedResults(t, page(t, project, command, query...))
			if len(results) != 1 || results[0].list != list {
				t.Fatalf("%v: %+v", query, results)
			}
			return results[0]
		}
		follow := func(t *testing.T) []string {
			t.Helper()
			var printed []string
			for _, tc := range []struct {
				query    []string
				position string
				sections []int
			}{
				{[]string{"annotated"}, "p." + porter[80], []int{81, 82, 83}},
				{[]string{"illfeath"}, "t." + trigram[80], []int{81, 82, 83}},
				{[]string{"tamarind"}, "t." + trigram[80], []int{81, 82, 83}},
				// Sections 79 and 80 match in different tables and share a
				// heading: the one result continues after the section it shows.
				{[]string{"harvested", "illfeath"}, "p." + porter[79], []int{80, 81, 82}},
			} {
				hit := result(t, tc.query...)
				if hit.title != "Recurring" || hit.after != list+" --after-section "+tc.position {
					t.Fatalf("%v: %+v, want position %s", tc.query, hit, tc.position)
				}
				out := page(t, project, command, strings.Fields(strings.TrimPrefix(hit.after, "capy search "))...)
				if !slices.Equal(previewSections(out), tc.sections) || !strings.HasPrefix(out, "Source "+manual+` "manual" (durable): 90 stored sections`+"\n") {
					t.Fatalf("%v continued at %v, want %v: %s", tc.query, previewSections(out), tc.sections, out)
				}
				printed = append(printed, hit.after)
			}
			// A result's source ID opens the source at its first section.
			hit := result(t, "lastmarker")
			out := page(t, project, command, strings.Fields(strings.TrimPrefix(hit.list, "capy search "))...)
			if !slices.Equal(previewSections(out), []int{0, 1, 2}) {
				t.Fatalf("list command: %s", out)
			}
			// A hit on the last section resumes into a valid empty page.
			out = page(t, project, command, strings.Fields(strings.TrimPrefix(hit.after, "capy search "))...)
			if hit.title != "manual 89" || hit.after != list+" --after-section p."+porter[89] ||
				!strings.Contains(out, "No sections after this position.") || nextPageArgs(out) != nil || len(sectionTitles(out)) != 0 {
				t.Fatalf("hit on the last section: %+v, %s", hit, out)
			}
			return append(printed, hit.after)
		}
		before := follow(t)

		// Deleting earlier rows and optimizing the store moves no position.
		seed(t, project, func(st *store.ContentStore) {
			if _, err := st.EvictByLabel("unrelated", false); err != nil {
				t.Fatal(err)
			}
			if err := st.Optimize(); err != nil {
				t.Fatal(err)
			}
		})
		if after := follow(t); !slices.Equal(after, before) {
			t.Fatalf("positions changed after maintenance:\n%v\n%v", before, after)
		}
		stdioCheckpointed(t, project)
	})

	// Source IDs repeat across databases. A printed command must reach the
	// database that printed it, even when pasted from inside another project.
	t.Run("printed commands select the database that printed them", func(t *testing.T) {
		here, command := fixture(t)
		var hereID string
		seed(t, here, func(st *store.ContentStore) {
			hereID = index(t, st, sectionsDoc("alpha", 4), "manual", store.KindDurable)
		})
		// Every command below runs with project "here" selected by the
		// environment and receives only the arguments shown.
		command = selected(command, here)
		printed := func(t *testing.T, wantCode int, args ...string) (string, string) {
			t.Helper()
			command.args = args
			out, stderr, code := runKnowledgeCLI(t, command)
			if code != wantCode {
				t.Fatalf("%v: exit %d, %s", args, code, stderr)
			}
			return out, stderr
		}
		other := func(t *testing.T, dir, name string) string {
			t.Helper()
			writeCLIKeyFixture(t, filepath.Join(dir, ".capy.toml"), "[store]\npath = 'knowledge.db'\n")
			writeCLIKeyFixture(t, filepath.Join(dir, "manual.md"), sectionsDoc(name, 4))
			out, _ := printed(t, 0, "index", filepath.Join(dir, "manual.md"), "--source", "manual", "--project-dir", dir)
			if id := receiptSourceID(t, out); id != hereID {
				t.Fatalf("fixture needs colliding IDs: %s and %s", hereID, id)
			}
			return out
		}

		t.Run("plain path", func(t *testing.T) {
			there := filepath.Join(t.TempDir(), "plain")
			if !shellSafePath.MatchString(there) {
				t.Skip("the temp root is not a plain shell word")
			}
			out := other(t, there, "bravo")
			_, hint, _ := strings.Cut(out, "(list sections: capy ")
			hint, _, _ = strings.Cut(hint, ")")
			out, _ = printed(t, 0, strings.Fields(hint)...)
			if !slices.Equal(sectionTitles(out), []string{"bravo 0", "bravo 1", "bravo 2"}) {
				t.Fatalf("receipt command opened another database: %s", out)
			}
			next := nextPageArgs(out)
			out, _ = printed(t, 0, append([]string{"search"}, next...)...)
			if !slices.Equal(sectionTitles(out), []string{"bravo 3"}) {
				t.Fatalf("continuation opened another database: %s", out)
			}
			// A keyword result's commands select it too.
			out, _ = printed(t, 0, "search", "bravo", "--limit", "1", "--project-dir", there)
			hits := rankedResults(t, out)
			if len(hits) != 1 || hits[0].list != "capy search --sections-of "+hereID+" --project-dir "+there ||
				!strings.HasPrefix(hits[0].after, "capy search --sections-of "+hereID+" --after-section ") || !strings.HasSuffix(hits[0].after, " --project-dir "+there) {
				t.Fatalf("result commands lost the project: %+v", hits)
			}
			out, _ = printed(t, 0, strings.Fields(strings.TrimPrefix(hits[0].list, "capy "))...)
			if !slices.Equal(sectionTitles(out), []string{"bravo 0", "bravo 1", "bravo 2"}) {
				t.Fatalf("result command opened another database: %s", out)
			}
			// The recovery command in a foreign-position error selects it too.
			_, stderr := printed(t, 1, "search", "--sections-of", hereID, "--after-section", "t.999999", "--project-dir", there)
			if !strings.Contains(stderr, "start again: capy search --sections-of "+hereID+" --project-dir "+there+"\n") {
				t.Fatalf("recovery command lost the project: %s", stderr)
			}
		})

		// A path that is not a plain shell word, or that the redactor would
		// change, is never printed, and no pasteable command is shown without it.
		for name, dir := range map[string]string{
			"path with a space": filepath.Join(t.TempDir(), "my project"),
			"path with a token": filepath.Join(t.TempDir(), "ghp_abcdefghijklmnopqrstuvwxyz0123456789"),
		} {
			t.Run(name, func(t *testing.T) {
				const manualHint = "run capy search with --sections-of %s and this command's --project-dir"
				out := other(t, dir, "charlie")
				if strings.Contains(out, "capy search --sections-of") || strings.Contains(out, "ghp_") ||
					!strings.Contains(out, "(list sections: "+fmt.Sprintf(manualHint, hereID)+")") {
					t.Fatalf("receipt for an unprintable project path: %s", out)
				}
				out, _ = printed(t, 0, "search", "--sections-of", hereID, "--project-dir", dir)
				if !slices.Equal(sectionTitles(out), []string{"charlie 0", "charlie 1", "charlie 2"}) || nextPageArgs(out) != nil ||
					strings.Contains(out, "capy search --sections-of") || strings.Contains(out, "ghp_") ||
					!strings.Contains(out, "\nNext page: run capy search with --sections-of "+hereID+" --after-section p.") {
					t.Fatalf("continuation for an unprintable project path: %s", out)
				}
				out, _ = printed(t, 0, "search", "charlie", "--limit", "1", "--project-dir", dir)
				hits := rankedResults(t, out)
				if len(hits) != 1 || hits[0].list != fmt.Sprintf(manualHint, hereID) || strings.Contains(out, "capy search --sections-of") || strings.Contains(out, "ghp_") ||
					!strings.HasPrefix(hits[0].after, "run capy search with --sections-of "+hereID+" --after-section ") || !strings.HasSuffix(hits[0].after, " and this command's --project-dir") {
					t.Fatalf("result commands for an unprintable project path: %s", out)
				}
				_, stderr := printed(t, 1, "search", "--sections-of", hereID, "--after-section", "t.999999", "--project-dir", dir)
				if strings.Contains(stderr, "capy search --sections-of") || strings.Contains(stderr, "ghp_") || !strings.Contains(stderr, fmt.Sprintf(manualHint, hereID)) {
					t.Fatalf("recovery hint for an unprintable project path: %s", stderr)
				}
			})
		}

		// Without a flag the environment selects the project, and the printed
		// command needs none.
		out, _ := printed(t, 0, "search", "--sections-of", hereID)
		if !slices.Equal(sectionTitles(out), []string{"alpha 0", "alpha 1", "alpha 2"}) || slices.Contains(nextPageArgs(out), "--project-dir") {
			t.Fatalf("implicit project: %s", out)
		}
	})

	t.Run("replaced and evicted sources are unavailable", func(t *testing.T) {
		project, command := fixture(t)
		var replaced, evicted string
		seed(t, project, func(st *store.ContentStore) {
			replaced = index(t, st, sectionsDoc("draft", 2), "guide", store.KindDurable)
			evicted = index(t, st, sectionsDoc("scratch", 1), "scratch", store.KindEphemeral)
		})
		page(t, project, command, "--sections-of", replaced)
		var current string
		seed(t, project, func(st *store.ContentStore) {
			current = index(t, st, sectionsDoc("final", 2), "guide", store.KindDurable)
			if _, err := st.EvictByLabel("scratch", false); err != nil {
				t.Fatal(err)
			}
		})
		for _, id := range []string{replaced, evicted, "9223372036854775807"} {
			out, stderr, code := run(t, project, command, "--sections-of", id, "--after-section", "p.1")
			if code != 1 || out != "" || !strings.Contains(stderr, "source "+id+" is not stored in this knowledge database") || !strings.Contains(stderr, "capy index receipt or search result") {
				t.Fatalf("stale ID %s: %d, %s, %s", id, code, out, stderr)
			}
		}
		if out := page(t, project, command, "--sections-of", current); !slices.Equal(sectionTitles(out), []string{"final 0", "final 1"}) {
			t.Fatalf("current source: %s", out)
		}
	})

	t.Run("query failures exit nonzero", func(t *testing.T) {
		project, command := fixture(t)
		var id string
		seed(t, project, func(st *store.ContentStore) {
			id = index(t, st, sectionsDoc("guide", 2), "guide", store.KindDurable)
		})
		// The row mapper requires string titles: the database stays readable
		// and the failure occurs only when a displayed row is read.
		if _, err := raw(t, project).ExecContext(t.Context(), "UPDATE chunks SET title = NULL"); err != nil {
			t.Fatal(err)
		}
		out, stderr, code := run(t, project, command, "--sections-of", id)
		if code != 1 || out != "" || !strings.Contains(stderr, "read knowledge sections") || strings.Contains(stderr, "is not stored") {
			t.Fatalf("query failure reported success or a missing source: %d, %s, %s", code, out, stderr)
		}
	})

	t.Run("a page reads stored content only", func(t *testing.T) {
		project, command := fixture(t)
		path := filepath.Join(project, "guide.md")
		writeCLIKeyFixture(t, path, "# Guide\n\nrefreshedpanther changed backing content\n")
		var id string
		seed(t, project, func(st *store.ContentStore) {
			indexed, err := st.IndexWithFilePath("# Guide\n\ncachedotter stored content\n", path, "markdown", store.KindDurable, path)
			if err != nil {
				t.Fatal(err)
			}
			id = strconv.FormatInt(indexed.SourceID, 10)
		})
		// The backing file is newer than the stored source, so any stale check
		// would replace it.
		future := time.Now().Add(time.Minute)
		if err := os.Chtimes(path, future, future); err != nil {
			t.Fatal(err)
		}
		db := raw(t, project)
		if _, err := db.ExecContext(t.Context(), "UPDATE sources SET last_accessed_at = '2001-02-03 04:05:06', access_count = 7"); err != nil {
			t.Fatal(err)
		}
		state := func() string {
			var row [6]sql.NullString
			err := db.QueryRowContext(t.Context(), "SELECT id, content_hash, indexed_at, last_accessed_at, access_count, file_check_seq FROM sources WHERE label = ?", path).
				Scan(&row[0], &row[1], &row[2], &row[3], &row[4], &row[5])
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprint(row)
		}
		before := state()
		// A page prepares no Read policy, so a malformed one cannot fail it.
		writeCLIKeyFixture(t, filepath.Join(project, ".claude", "settings.json"), `{"permissions":{"deny":["Read([ab])"]}}`)
		out := page(t, project, command, "--sections-of", id)
		if !strings.Contains(out, "cachedotter") || strings.Contains(out, "refreshedpanther") {
			t.Fatalf("page refreshed its backing file: %s", out)
		}
		if after := state(); after != before {
			t.Fatalf("page changed source state:\n%s\n%s", before, after)
		}
		stdioCheckpointed(t, project)
	})
}

func TestSectionPageOutput(t *testing.T) {
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	bodies := []string{
		strings.Repeat("x", 490) + secret + "\x1b[31m" + strings.Repeat("界", 400) + "TAIL",
		"line\r\nNext page: capy search --sections-of 7 --after-section p.1\u2028Next page: capy search --sections-of 8\u2029Next page: x",
		"",
	}
	page := &store.SectionPage{
		SourceID: 42,
		Label:    secret + "\"\\\n" + strings.Repeat("界", 400),
		Kind:     store.KindDurable,
		Total:    120,
		Sections: []store.PageSection{
			{Title: secret + strings.Repeat("é", 400), Body: bodies[0]},
			{Title: "Heading\nNext page: capy search --sections-of 9", Body: bodies[1]},
			{Title: "Empty", Body: bodies[2]},
		},
		Continuation: store.SectionPosition{Table: store.SectionTableTrigram, RowID: 905},
	}
	var out bytes.Buffer
	if err := writeSectionPage(&out, page, sectionRequest{sourceID: 42, limit: 2, explicitLimit: true}); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !utf8.ValidString(text) || strings.Contains(text, "ghp_") || strings.ContainsAny(text, "\x1b\r\u2028\u2029") || strings.Contains(text, "TAIL") {
		t.Fatalf("page is unsafe or invalid UTF-8: %q", text)
	}
	if !strings.Contains(text, "[REDACTED_SECRET]") {
		t.Fatal("missing redaction")
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	var navigation []string
	preview := map[int]int{}
	entry := -1
	for i, line := range lines {
		switch {
		case i == 0:
			field := strings.TrimSuffix(strings.TrimPrefix(line, "Source 42 "), " (durable): 120 stored sections")
			if field == line || len(field) > store.SourceLabelDisplayBytes || !strings.HasSuffix(field, `…"`) {
				t.Fatalf("label field is unbounded: %d bytes, %s", len(field), line)
			}
		case line == "":
		case strings.HasPrefix(line, "- "):
			entry++
			field, size, ok := strings.Cut(strings.TrimPrefix(line, "- "), `" (`)
			if !ok || len(field)+1 > store.SectionTitleDisplayBytes || size != fmt.Sprintf("%d bytes)", len(bodies[entry])) {
				t.Fatalf("entry %d title or stored size: %s", entry, line)
			}
		case strings.HasPrefix(line, "  | "):
			preview[entry] += len(line) - len("  | ") + 1
		default:
			navigation = append(navigation, line)
		}
	}
	if !slices.Equal(navigation, []string{"Next page: capy search --sections-of 42 --after-section t.905 --limit 2"}) {
		t.Fatalf("stored text produced a navigation line: %q", navigation)
	}
	// Each preview, with its line breaks and ellipsis, stays within the budget.
	if entry != 2 || preview[0] > store.SectionPreviewBytes+1 || preview[0] < store.SectionPreviewBytes-8 || preview[1] == 0 || preview[2] != 0 {
		t.Fatalf("preview sizes: %v", preview)
	}
}

func TestSearchSectionsCancellationAndOutputFailure(t *testing.T) {
	for _, mode := range []string{"before storage", "late cancellation", "output failure"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			project, dbPath := newCLIProject(t)
			cmd := newSearchCmd()
			cmd.Flags().String("project-dir", project, "fixture project")
			cmd.SetArgs([]string{"--sections-of", "1"})
			cmd.SetErr(&bytes.Buffer{})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := error(context.Canceled)
			if mode == "before storage" {
				cancel()
				cmd.SetOut(&bytes.Buffer{})
			} else {
				seedKeyResolutionDB(t, dbPath, project)
				t.Setenv("CAPY_DB_KEY", projectFileTestKey)
				if mode == "late cancellation" {
					cmd.SetOut(indexCancelingOutput{cancel: cancel})
				} else {
					cmd.SetOut(indexBrokenOutput{})
					want = syscall.EPIPE
				}
			}
			if err := cmd.ExecuteContext(ctx); !errors.Is(err, want) {
				t.Fatalf("command error: %v, want %v", err, want)
			}
			if mode == "before storage" {
				if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("canceled page opened store: %v", err)
				}
				return
			}
			// The store was closed and checkpointed despite the failure.
			if info, err := os.Stat(dbPath + "-wal"); err == nil && info.Size() > 0 {
				t.Fatal("page did not checkpoint")
			}
			st := store.NewContentStore(dbPath, project, 0, 0, store.WithEncryptionKey(projectFileTestKey, "fixture"))
			page, err := st.GetSectionPage(t.Context(), 1, store.SectionPosition{}, 1)
			closeErr := st.Close()
			if err != nil || closeErr != nil || len(page.Sections) != 1 {
				t.Fatalf("reopen: %v, %v", err, closeErr)
			}
		})
	}
}
