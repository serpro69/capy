package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serpro69/capy/internal/store"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hostileText is what a fetched page, a file or tool output can put into a
// transcript: an OSC 52 clipboard write, a screen clear, a cursor move, and a
// carriage return that would overwrite the line it sits on.
const hostileText = "before \x1b]52;c;ZXZpbA==\x07 \x1b[2J\x1b[H after\rOVERWRITE"

func requireInert(t *testing.T, where, text string) {
	t.Helper()
	for _, bad := range []string{"\x1b", "\x07", "\r", "\u009b"} {
		assert.NotContainsf(t, text, bad, "%s: control character %q reached the terminal", where, bad)
	}
}

// captureOutput runs fn with stdout and stderr redirected to one file. Serial
// tests only: it swaps process-wide streams.
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "output-*")
	require.NoError(t, err)
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = out, out
	func() {
		defer func() { os.Stdout, os.Stderr = stdout, stderr }()
		fn()
	}()
	require.NoError(t, out.Close())
	data, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	return string(data)
}

func hostileJSONL() []byte {
	text := strings.NewReplacer("\x1b", `\u001b`, "\x07", `\u0007`, "\r", `\r`).Replace(hostileText)
	return []byte(`{"type":"user","timestamp":"2026-05-01T10:00:00Z","cwd":"/p","message":{"role":"user","content":"` + text + `"}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-05-01T10:00:05Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"reply ` + text + `"}]}}` + "\n")
}

// `vault show` renders whatever the session read. In both rendered formats the
// text must show an escape sequence, not hand it to the terminal or the pager.
func TestRenderShowEscapesControlSequences(t *testing.T) {
	sess := &vault.Session{
		UUID: "abcd1234-aaaa-bbbb-cccc-1234567890ab", Title: "title\n# injected heading " + hostileText,
		ProjectPath: "/work/proj\x1b[2J", GitBranch: "main\x1b[2J", RawJSONL: hostileJSONL(),
	}
	files := []vault.File{{RelativePath: "subagents/agent-x\x1b[2J.jsonl", RawContent: hostileJSONL()}}
	children := []vault.Session{{UUID: "child\x1b[2J-0000-0000"}}

	for _, markdown := range []bool{false, true} {
		got := renderShow(sess, files, children, markdown)
		requireInert(t, "show", got)
		assert.Contains(t, got, `before \x1b]52;c;ZXZpbA==\a \x1b[2J\x1b[H after\rOVERWRITE`, "the sequence stays readable as text")
		assert.Contains(t, got, `title\n# injected heading`, "a header field stays on one line")
		assert.Equal(t, 2, strings.Count(got, "reply before"), "main transcript and subagent are both rendered")
	}
}

func TestVaultTablesEscapeControlSequences(t *testing.T) {
	custom := "label\x1b[2J"
	end := time.Date(2026, 5, 1, 11, 0, 0, 0, time.UTC)
	sess := vault.Session{
		UUID: "abcd1234\x1b[2J", ParentUUID: "parent\x1b]0;x\x07", Title: hostileText, Platform: "claude\x1b[2J",
		ProjectPath: "/work/proj\x1b[2J", EndTime: end,
	}
	labelled := sess
	labelled.ProjectOverride = &vault.SessionProject{CustomProject: &custom}

	out := captureOutput(t, func() { printSessionTable([]vault.Session{sess, labelled}) })
	requireInert(t, "list", out)
	assert.Contains(t, out, `\x1b]52;c;ZXZpbA==\a`)

	hit := vault.SearchResult{SessionUUID: sess.UUID, Role: "user\x1b[2J", Title: hostileText, Platform: sess.Platform,
		Snippet: hostileText + "\n" + hostileText, Project: sess.ProjectPath, EndTime: end}
	labelledHit := hit
	labelledHit.Project, labelledHit.CustomProject = custom, &custom
	out = captureOutput(t, func() { printSearchResults([]vault.SearchResult{hit, labelledHit}) })
	requireInert(t, "search", out)
	assert.Equal(t, 3, strings.Count(out, "\n"), "one row per hit: a snippet cannot break its row")

	res := vault.ImportResult{
		Errors: 1,
		Sessions: []vault.ImportedSession{
			{UUID: sess.UUID, Title: hostileText, ProjectPath: sess.ProjectPath, Status: vault.StatusNew},
			{UUID: sess.UUID, Title: hostileText, Project: custom, CustomProject: &custom, Status: vault.StatusUpdated},
			{UUID: sess.UUID, Status: vault.StatusExcluded, Reason: "deleted"},
			{UUID: sess.UUID, Status: vault.StatusError, Err: errors.New("bad row " + hostileText)},
		},
		Deletions: []vault.MergedDeletion{{UUID: sess.UUID, Removed: true}},
	}
	requireInert(t, "merge report", captureOutput(t, func() { printImportResult(res, nil, false) }))

	stats := &vault.VaultStats{Sessions: 1, ByEffectiveProject: []vault.EffectiveProjectStat{{Project: custom, Count: 1}}}
	requireInert(t, "stats", captureOutput(t, func() { printStats(stats, 0) }))

	restored := &vault.RestoreResult{
		Root: "/root\x1b[2J", Written: []string{"/root/a\x1b[2J.jsonl"}, Skipped: []string{"/root/b\x1b[2J"},
		Unsafe: []string{"c\x1b[2J"}, Notes: []string{"left /root/d\x1b[2J.zst"},
	}
	requireInert(t, "restore report", captureOutput(t, func() { printRestoreResult(restored) }))
}

// Source labels are stored text too: an agent chooses them, and a fetched
// page's URL can become one.
func TestDBSizeEscapesSourceLabels(t *testing.T) {
	dir, dbPath := newCLIProject(t)
	st := store.NewContentStore(dbPath, dir, 0, 0)
	_, err := st.Index("# Notes\n\nSome indexed text.", "notes\x1b[2J\x1b]52;c;ZXZpbA==\x07", "", store.KindDurable)
	require.NoError(t, err)
	require.NoError(t, st.Close())

	stdout, stderr, code := capy(t, "dbsize", "--project-dir", dir)
	require.Equal(t, 0, code, stderr)
	requireInert(t, "dbsize", stdout)
	assert.Contains(t, stdout, `notes\x1b[2J`)
}
