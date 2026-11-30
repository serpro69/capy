package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/serpro69/capy/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Repository-style pages put a file listing inside <main> next to the
// rendered README. The listing and the API table share no searchable terms.
const (
	articleFileListing = `<table class="files"><tr><th>Name</th><th>Last commit</th></tr>
<tr><td>.github/dependabot.yml</td><td>Bump wallaby toolchain</td></tr>
<tr><td>Makefile</td><td>Add dingo target</td></tr></table>`
	numbatArticle = `<h1>Numbat API</h1><p>The client exposes two calls.</p>
<table><tr><th>Call</th><th>Returns</th></tr>
<tr><td>numbat.burrow()</td><td>a termite ledger</td></tr>
<tr><td>numbat.forage()</td><td>an echidna receipt</td></tr></table>`
	bilbyArticle = `<h1>Bilby API</h1><p>The bilby client returns a desert almanac.</p>`
)

func articlePage(mainBody string) string {
	return `<html><head><title>example/numbat · Repository</title></head><body>
<nav><a href="/explore">Explore</a> <a href="/pulls">Pull requests</a></nav>
<main><div class="breadcrumbs">numbat / docs / api.md</div>` + mainBody + `</main>
<footer>© Example hosting</footer></body></html>`
}

// fetchedPreview returns the preview part of a fetch response: the text
// after the separator, minus the batch heading.
func fetchedPreview(t *testing.T, text string, batch bool) string {
	t.Helper()
	_, preview, ok := strings.Cut(text, "\n\n---\n\n")
	require.True(t, ok, text)
	if batch {
		preview = strings.TrimPrefix(preview, "## freshness\n")
	}
	return preview
}

func searchSource(t *testing.T, srv *Server, query string) string {
	t.Helper()
	results, err := srv.getStore().SearchWithFallback(query, 5, store.SearchOptions{Source: "freshness"})
	require.NoError(t, err)
	var sb strings.Builder
	for _, r := range results {
		sb.WriteString(r.Content)
		sb.WriteString("\n")
	}
	return sb.String()
}

// The acceptance fixture for article selection: a sole article inside <main>
// wins over the file listing beside it, in both previews and search. A main
// without an article and a main with two articles keep the whole main.
func TestFetchArticleSelection_Search(t *testing.T) {
	tests := []struct {
		name         string
		mainBody     string
		previewStart string
		found        map[string]string // query → text the source-scoped search returns
		absent       []string          // queries with no result
	}{
		{
			name:         "sole article inside main",
			mainBody:     articleFileListing + `<article class="markdown-body">` + numbatArticle + `</article>`,
			previewStart: "# Numbat API",
			found:        map[string]string{"numbat burrow": "termite ledger"},
			absent:       []string{"wallaby", "dependabot", "Explore", "hosting"},
		},
		{
			name:         "control: main without an article",
			mainBody:     articleFileListing + `<div class="markdown-body">` + numbatArticle + `</div>`,
			previewStart: "numbat / docs / api.md",
			found:        map[string]string{"numbat burrow": "termite ledger", "wallaby": "dependabot.yml"},
			absent:       []string{"Explore", "hosting"},
		},
		{
			name:         "control: two articles keep the outer main",
			mainBody:     articleFileListing + `<article>` + numbatArticle + `</article><article>` + bilbyArticle + `</article>`,
			previewStart: "numbat / docs / api.md",
			found:        map[string]string{"numbat burrow": "termite ledger", "bilby almanac": "desert almanac", "wallaby": "dependabot.yml"},
			absent:       []string{"Explore", "hosting"},
		},
	}
	for _, tt := range tests {
		for _, batch := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/batch=%t", tt.name, batch), func(t *testing.T) {
				disableSSRFValidation(t)
				page := articlePage(tt.mainBody)
				ts := htmlServer(t, "text/html; charset=utf-8", &page)
				srv := newTestServer(t, nil)

				r := callFetchAndIndex(t, srv, fetchArgs(ts.URL, batch, true))
				require.False(t, r.IsError, resultText(r))
				require.NotContains(t, resultText(r), "✗")
				preview := fetchedPreview(t, resultText(r), batch)
				assert.True(t, strings.HasPrefix(preview, tt.previewStart), "preview starts %q", truncateRunes(preview, 80))

				for query, want := range tt.found {
					assert.Contains(t, searchSource(t, srv, query), want, query)
				}
				for _, query := range tt.absent {
					assert.Empty(t, searchSource(t, srv, query), query)
				}
			})
		}
	}
}

// Fetched HTML is measured after HTML-level redaction (ADR-022 amendment): a
// page over max_source_bytes only before redaction is admitted with its
// secrets and private text gone from preview and storage; a page still over
// the limit afterwards fails and keeps the prior copy, while the next batch
// item indexes.
func TestFetchArticleAdmission_AfterRedaction(t *testing.T) {
	const limit = 4096
	var tokens strings.Builder
	for range 150 {
		tokens.WriteString(syntheticGitHubToken + " ")
	}
	privateText := strings.Repeat("private platypus note ", 300)
	tests := []struct {
		name    string
		article string
		rawSize int // visible text bytes before redaction
		admit   bool
	}{
		{"private region larger than the limit", `<h1>Echidna</h1><p>Public echidna intro.</p><private><p>` + privateText + `</p></private>`, len(privateText), true},
		{"secrets whose placeholders fit", `<h1>Echidna</h1><p>Public echidna intro.</p><p>` + tokens.String() + `</p>`, tokens.Len(), true},
		{"visible text over the limit", `<h1>Echidna</h1><p>Public echidna intro.</p><p>` + strings.Repeat("visible kowari text ", 300) + `</p>`, 20 * 300, false},
	}
	for _, tt := range tests {
		for _, batch := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/batch=%t", tt.name, batch), func(t *testing.T) {
				require.Greater(t, tt.rawSize, limit, "the unredacted page must exceed the limit")
				disableSSRFValidation(t)
				page := `<html><body><main><article>` + tt.article + `</article></main></body></html>`
				ts := htmlServer(t, "text/html", &page)
				good := `<body><p>sibling article</p></body>`
				sibling := htmlServer(t, "text/html", &good)
				srv := newTestServer(t, nil)
				srv.config.Store.MaxSourceBytes = limit
				require.Equal(t, limit, srv.getStore().MaxSourceBytes())
				key := composeFetchCacheKey("freshness", ts.URL)
				_, err := srv.getStore().IndexFetched("retained wombat content", key, "plaintext", store.KindDurable, time.Now().Add(-48*time.Hour))
				require.NoError(t, err)
				before, err := srv.getStore().GetSourceMeta(key)
				require.NoError(t, err)

				args := fetchArgs(ts.URL, batch, true)
				if batch {
					args["requests"] = []any{
						map[string]any{"url": ts.URL, "source": "freshness"},
						map[string]any{"url": sibling.URL, "source": "sibling"},
					}
				}
				r := callFetchAndIndex(t, srv, args)
				text := resultText(r)
				after, err := srv.getStore().GetSourceMeta(key)
				require.NoError(t, err)

				if !tt.admit {
					if batch {
						require.False(t, r.IsError, text)
						assert.Contains(t, text, "✗ "+ts.URL+" — index error: source too large")
						assert.Contains(t, text, "✓ sibling — indexed")
					} else {
						require.True(t, r.IsError)
						assert.Contains(t, text, "Index error: source too large")
					}
					assert.Contains(t, text, fmt.Sprintf("exceeds %d byte limit", limit))
					assert.Equal(t, before, after, "prior copy and validation time must not move")
					assert.Contains(t, searchSource(t, srv, "wombat"), "retained wombat content")
					return
				}

				require.False(t, r.IsError, text)
				require.NotContains(t, text, "✗", text)
				assert.NotEqual(t, before.FetchValidatedAtMS, after.FetchValidatedAtMS)
				info := fetchSourceInfo(t, srv, key)
				chunks, err := srv.getStore().GetChunksBySource(info.ID)
				require.NoError(t, err)
				var stored strings.Builder
				for _, c := range chunks {
					stored.WriteString(c.Content)
				}
				assert.LessOrEqual(t, stored.Len(), limit)
				assert.Contains(t, stored.String(), "Public echidna intro.")
				for _, got := range []string{text, stored.String()} {
					assert.NotContains(t, got, "platypus")
					assert.NotContains(t, got, syntheticGitHubToken[4:])
				}
				assert.Empty(t, searchSource(t, srv, "wombat"), "the new copy replaced the old one")
			})
		}
	}
}
