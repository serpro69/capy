package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"github.com/serpro69/capy/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// syntheticGitHubToken matches the sanitizer's ghp_ pattern; it is not a real
// credential.
var syntheticGitHubToken = "ghp_" + strings.Repeat("A1b2C3", 6)

func TestConvertHTMLToMarkdown_ArticleSelection(t *testing.T) {
	tests := []struct {
		name    string
		html    string
		want    []string
		notWant []string
	}{
		{
			name: "table and indented example under main, sidebar outside",
			html: `<html><head><title>Manual</title></head><body>
<aside>sidebar wombat wombat wombat</aside>
<main><h1>Options</h1>
<table><tr><th>Flag</th><th>Meaning</th></tr><tr><td>--quiet</td><td>suppress output</td></tr></table>
<pre><code>func main() {
    run()
}</code></pre></main></body></html>`,
			want:    []string{"# Options", "| Flag", "--quiet", "func main() {\n    run()\n}"},
			notWant: []string{"wombat", "# Manual"},
		},
		{
			name: "hidden duplicate main is skipped",
			html: `<body><main hidden><p>stale duplicate wombat</p></main>
<main aria-hidden="true"><p>aria duplicate wombat</p></main>
<main><p>visible article text</p></main></body>`,
			want:    []string{"visible article text"},
			notWant: []string{"wombat"},
		},
		{
			name:    "empty main falls back to visible body text",
			html:    `<body><main> <div></div> </main><div><p>text outside the empty main</p></div></body>`,
			want:    []string{"text outside the empty main"},
			notWant: nil,
		},
		{
			name: "sole article inside main wins over file listing",
			html: `<body><main>
<table><tr><td>package.json</td><td>initial commit</td></tr></table>
<article><header><h1>Express</h1></header><p>Fast web framework.</p>
<table><tr><th>Method</th></tr><tr><td>app.listen</td></tr></table></article>
</main></body>`,
			want:    []string{"# Express", "Fast web framework.", "app.listen"},
			notWant: []string{"package.json", "initial commit"},
		},
		{
			name: "two sibling articles keep the outer root",
			html: `<body><main><p>intro paragraph</p>
<article><h2>First</h2><p>first body</p></article>
<article><h2>Second</h2><p>second body</p></article></main></body>`,
			want: []string{"intro paragraph", "first body", "second body"},
		},
		{
			name:    "nested comment articles do not break a sole article",
			html:    `<body><article><h1>Post</h1><p>post body</p><article><p>a comment</p></article></article><p>outside text</p></body>`,
			want:    []string{"# Post", "post body", "a comment"},
			notWant: []string{"outside text"},
		},
		{
			name:    "short valid page with title",
			html:    `<html><head><title>  Tiny   Spec </title></head><body><p>Returns 42.</p></body></html>`,
			want:    []string{"# Tiny Spec", "Returns 42."},
			notWant: nil,
		},
		{
			name:    "existing h1 suppresses the title",
			html:    `<html><head><title>Site Title</title></head><body><h1>Page Heading</h1><p>body</p></body></html>`,
			want:    []string{"# Page Heading"},
			notWant: []string{"Site Title"},
		},
		{
			name: "chrome, inline hiding, navigation role and form controls are removed",
			html: `<body><header>site banner</header><nav>menu</nav>
<div role="search navigation">role nav</div>
<div style="color: red; DISPLAY : none !important">inline hidden</div>
<div style="visibility:hidden">invisible</div>
<p>kept text <button>Copy</button><input value="typed"><select><option>opt</option></select></p>
<div hidden="until-found">findable section</div>
<template><p>template text</p></template><iframe>frame</iframe>
<footer>copyright</footer></body>`,
			want:    []string{"kept text", "findable section"},
			notWant: []string{"site banner", "menu", "role nav", "inline hidden", "invisible", "Copy", "typed", "opt", "template text", "frame", "copyright"},
		},
		{
			name:    "loading placeholder is a short page",
			html:    `<body><div id="root"><p>Loading…</p></div><script>boot()</script></body>`,
			want:    []string{"Loading…"},
			notWant: []string{"boot"},
		},
		{
			name:    "private block is redacted on the tree",
			html:    `<body><p>public text</p><private><p>private sentinel</p></private></body>`,
			want:    []string{"public text", "REDACTED]"},
			notWant: []string{"private sentinel"},
		},
		{
			name:    "private table rows foster-parented out of the wrapper stay redacted",
			html:    `<body><p>pub</p><table><private><tr><td>rowsecret</td></tr></private></table></body>`,
			want:    []string{"pub", "REDACTED]"},
			notWant: []string{"rowsecret"},
		},
		{
			name:    "nested private regions are redacted whole",
			html:    `<body><p>pub</p><private>outer1 <private>inner</private> outerTail</private><p>after</p></body>`,
			want:    []string{"pub", "REDACTED]", "after"},
			notWant: []string{"outer1", "inner", "outerTail"},
		},
		{
			name:    "private wrapper with attributes around table rows is redacted",
			html:    `<body><p>pub</p><table><PRIVATE class="x"><tr><td>rowsecret</td></tr></PRIVATE></table></body>`,
			want:    []string{"pub"},
			notWant: []string{"rowsecret"},
		},
		{
			name:    "self-closing private opens a region",
			html:    `<body><p>pub</p><private/>secret text</private><p>after</p></body>`,
			want:    []string{"pub", "after"},
			notWant: []string{"secret text"},
		},
		{
			name:    "custom element named like private is ordinary markup",
			html:    `<body><private-note>visible note</private-note><svg><![CDATA[x]]></svg><p>after</p></body>`,
			want:    []string{"visible note", "after"},
			notWant: []string{"REDACTED"},
		},
		{
			name:    "svg sprite definitions are not rendered",
			html:    `<body><p>diagram caption</p><svg><defs><symbol id="n"><text>node label</text></symbol></defs><use href="#n"/></svg></body>`,
			want:    []string{"diagram caption"},
			notWant: []string{"node label"},
		},
		{
			name:    "self-closing private in a table keeps rows inside the region",
			html:    `<body><p>pub</p><table><private/><tr><td>rowsecret</td></tr></private></table><p>after</p></body>`,
			want:    []string{"pub", "after"},
			notWant: []string{"rowsecret"},
		},
		{
			name:    "self-closing private nested in a region counts as an open element",
			html:    `<body><p>pub</p><private>a <private/> b</private> tail text</private><p>after</p></body>`,
			want:    []string{"pub", "after"},
			notWant: []string{"tail text"},
		},
		{
			name:    "private markers inside script text are not regions",
			html:    `<body><script>var s = "<private>";</script><p>visible paragraph</p></body>`,
			want:    []string{"visible paragraph"},
			notWant: []string{"REDACTED"},
		},
		{
			name:    "secret split by a pruned element is redacted",
			html:    `<body><p>` + syntheticGitHubToken[:10] + `<span hidden>x</span>` + syntheticGitHubToken[10:] + `</p></body>`,
			notWant: []string{"A1b2C3A1b2C3"},
		},
		{
			name:    "secret split by body meta and link is redacted",
			html:    `<body><p>` + syntheticGitHubToken[:8] + `<meta itemprop="x">` + syntheticGitHubToken[8:20] + `<link rel="x">` + syntheticGitHubToken[20:] + `</p></body>`,
			notWant: []string{"A1b2C3A1b2C3"},
		},
		{
			name:    "secret split by a comment is redacted",
			html:    `<body><p>` + syntheticGitHubToken[:10] + `<!-- c -->` + syntheticGitHubToken[10:] + `</p></body>`,
			notWant: []string{"A1b2C3A1b2C3"},
		},
		{
			name:    "template title in head is not the document title",
			html:    `<html><head><template><title>Inert</title></template><title>Real</title></head><body><p>b</p></body></html>`,
			want:    []string{"# Real"},
			notWant: []string{"Inert"},
		},
		{
			name:    "hidden private element leaves no marker that could win selection",
			html:    `<body><main><private hidden><p>x</p></private></main><article><p>real article</p></article></body>`,
			want:    []string{"real article"},
			notWant: []string{"REDACTED"},
		},
		{
			name: "inactive tab panels stay, aria-hidden panels do not",
			html: `<body><h1>Install</h1><div role="tabpanel"><pre><code>npm i capy</code></pre></div>
<div role="tabpanel" hidden><pre><code>yarn add capy</code></pre></div>
<div role="tabpanel" aria-hidden="true"><pre><code>pnpm add capy</code></pre></div></body>`,
			want:    []string{"npm i capy", "yarn add capy"},
			notWant: []string{"pnpm add capy"},
		},
		{
			name: "token-bearing attributes keep markup intact",
			html: `<body><script src="https://x.test/e.js?token=abcdefghijklmnopqrstuvwxyz"></script>
<main><p><a href="https://api.test/v1?access_token=abcdefghijklmnopqrstuvwxyz">example</a> following text</p>
<p><img src="https://m.test/t.png?access_token=abcdefghijklmnopqrstuvwxyz" alt="map"> caption text</p><p class="x">next para</p></main></body>`,
			want:    []string{"[example](", "following text", "caption text", "next para", "REDACTED"},
			notWant: []string{"abcdefghijklmnopqrstuvwxyz", "%3C", "<p"},
		},
		{
			name: "secrets are redacted before Markdown escaping",
			html: `<body><p>token ` + syntheticGitHubToken + `</p><pre><code>export T=` + syntheticGitHubToken + `</code></pre>
<p><a href="https://example.test/?k=` + syntheticGitHubToken + `" title="` + syntheticGitHubToken + `">link</a></p></body>`,
			want:    []string{"token", "export T=", "link"},
			notWant: []string{"A1b2C3A1b2C3"},
		},
		{
			name: "a token split across inline elements is redacted after escaping",
			html: `<body><p>Key <span>ghp_</span><span>` + syntheticGitHubToken[4:] + `</span> rotates.</p>
<p>Escaped <span>\</span><span>ghp_</span><span>` + syntheticGitHubToken[4:] + `</span> too.</p></body>`,
			// The literal backslash keeps its escape; the token's escape is replaced.
			want:    []string{`Key \[REDACTED\_SECRET\] rotates.`, `Escaped \\\[REDACTED\_SECRET\] too.`},
			notWant: []string{"A1b2C3A1b2C3"},
		},
		{
			name: "the tail of a token whose head was redacted on the tree goes too",
			html: `<body><p>Key <span>sk-ant-` + strings.Repeat("A", 24) + `</span><span>TAILSECRET99</span> end.</p>
<p>Whole ` + syntheticGitHubToken + `. Next sentence.</p></body>`,
			want:    []string{`Key \[REDACTED\_SECRET\] end.`, `Whole \[REDACTED\_SECRET]. Next sentence.`},
			notWant: []string{"TAILSECRET99"},
		},
		{
			name:    "a redacted split token cannot become a link",
			html:    `<body><p>Key <span>ghp_</span><span>` + syntheticGitHubToken[4:] + `</span>(appendix) end.</p></body>`,
			want:    []string{`Key \[REDACTED\_SECRET\](appendix) end.`},
			notWant: []string{"A1b2C3A1b2C3", "[REDACTED_SECRET](appendix)"},
		},
		{
			name: "a redacted split token cannot close an earlier bracket",
			html: `<body><p>[1 <span>ghp_</span><span>` + syntheticGitHubToken[4:] + `</span>(javascript:alert(1)) end.</p></body>`,
			want: []string{`\[REDACTED\_SECRET\](javascript:alert(1))`},
			// Only an unescaped "]" could close the page's "[".
			notWant: []string{"A1b2C3A1b2C3", "SECRET](javascript"},
		},
		{
			name:    "a dotted tail after a redacted head goes too",
			html:    `<body><p>Set <span>token=` + strings.Repeat("a", 24) + `</span><span>..tail..secret99</span> now.</p></body>`,
			want:    []string{`Set \[REDACTED\_SECRET\] now.`},
			notWant: []string{"tail", "secret99"},
		},
		{
			name:    "a split token without escapes is redacted before admission",
			html:    `<body><p>Key <span>AKIA</span><span>ABCDEFGHIJKLMNOP</span> end.</p></body>`,
			want:    []string{`Key \[REDACTED\_SECRET\] end.`},
			notWant: []string{"ABCDEFGHIJKLMNOP"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md, err := convertHTMLToMarkdown(tt.html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
			require.NoError(t, err)
			for _, w := range tt.want {
				assert.Contains(t, md, w)
			}
			for _, nw := range tt.notWant {
				assert.NotContains(t, md, nw)
			}
		})
	}
}

func TestConvertHTMLToMarkdown_AmbiguousPrivate(t *testing.T) {
	tests := []struct {
		name string
		html string
	}{
		{"missing end tag", `<body><p>pub</p><private><p>secret</p></body>`},
		{"end tag hidden by tokenizer raw text", `<body><p>pub</p><private><svg><title/></svg>secret</private><p>rest of article</p></body>`},
		{"opener hidden by tokenizer raw text", `<body><p>pub</p><svg><title>icon</svg><private>secret text</private><p>after</p></body>`},
		{"opener hidden before foster-parented rows", `<body><p>pub</p><svg><title/></svg><table><private><tr><td>rowsecret</td></tr></private></table></body>`},
		{"stray end tag", `<body><p>pub</p></private><p>after</p></body>`},
		{"cdata with a closing marker and no real closer", `<body><private>s<svg><![CDATA[a></private>]]></svg> tail</body>`},
		{"cdata with a closing marker before the real closer", `<body><private><svg><![CDATA[</private>]]></svg>secret</private><p>after</p></body>`},
		{"cdata read as raw text by the tokenizer", `<body><private>s<svg><title/><![CDATA[</title></private>]]></svg> tail</body>`},
		// Accepted conservative cost: both markers as script string literals.
		{"private and cdata markers in script text", `<body><script>var a = "<private>", b = "<![CDATA[";</script><p>visible</p></body>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md, err := convertHTMLToMarkdown(tt.html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
			require.ErrorIs(t, err, errPrivateBoundary)
			assert.Empty(t, md)
		})
	}
}

func TestConvertHTMLToMarkdown_NoReadableContent(t *testing.T) {
	tests := []struct {
		name string
		html string
	}{
		{"application shell with title", `<html><head><title>App</title></head><body><div id="root"></div><script>render()</script></body></html>`},
		{"only hidden and chrome text", `<body><nav>menu</nav><div hidden>secret page</div><footer>footer</footer></body>`},
		{"whitespace and nbsp only", "<body> \n  </body>"},
		{"hidden body with title", `<html><head><title>App</title></head><body hidden><p>x</p></body></html>`},
		{"display:none body with title", `<html><head><title>App</title></head><body style="display:none"><p>x</p></body></html>`},
		{"icon-only shell with svg metadata", `<html><head><title>App</title></head><body><div id="root"><svg><title>logo</title><desc>d</desc></svg></div></body></html>`},
		{"only private content", `<body><private><p>all of it</p></private></body>`},
		{"private region completed by removing an image", `<html><head><title>App</title></head><body><main><p>&lt;private&gt;<img src="x.png">hidden&lt;/private&gt;</p></main></body></html>`},
		{"svg sprite definitions only", `<body><svg><defs><text id="a">defs text</text></defs><symbol id="b"><text>symbol text</text></symbol></svg></body>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md, err := convertHTMLToMarkdown(tt.html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
			require.ErrorIs(t, err, errNoReadableContent)
			assert.Empty(t, md)
		})
	}
}

func utf16LEWithBOM(s string) string {
	b := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b)
}

func TestConvertHTMLToMarkdown_Charset(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		contentType string
		want        string
		wantErr     string
	}{
		{"content-type windows-1252", "<p>caf\xe9 cr\xe8me</p>", "text/html; charset=windows-1252", "café crème", ""},
		{"content-type iso-8859-1 uppercase", "<p>na\xefve</p>", "TEXT/HTML; Charset=ISO-8859-1", "naïve", ""},
		{"meta charset", `<html><head><meta charset="windows-1252"></head><body><p>r` + "\xe9sum\xe9" + `</p></body></html>`, "text/html", "résumé", ""},
		{"meta http-equiv", `<html><head><meta http-equiv="Content-Type" content="text/html; charset=iso-8859-1"></head><body><p>d` + "\xe9j\xe0" + `</p></body></html>`, "text/html", "déjà", ""},
		{"meta http-equiv single-quoted", `<html><head><meta http-equiv="content-type" content="text/html; charset='windows-1252'"></head><body><p>caf` + "\xe9" + `</p></body></html>`, "text/html", "café", ""},
		{"meta utf-16 means utf-8", `<html><head><meta charset="utf-16"></head><body><p>ok é</p></body></html>`, "text/html", "ok é", ""},
		{"utf-16le BOM overrides header", utf16LEWithBOM("<p>wide café</p>"), "text/html; charset=windows-1252", "wide café", ""},
		{"utf-8 BOM stripped", "\xEF\xBB\xBF<p>bom text</p>", "text/html", "bom text", ""},
		{"undeclared passes through as utf-8", "<p>plain é</p>", "text/html", "plain é", ""},
		{"unknown label is not echoed", "<p>x</p>", "text/html; charset=x" + syntheticGitHubToken, "", "unsupported HTML charset declared in Content-Type"},
		{"unknown meta label is not echoed", `<html><head><meta charset="x-made-up"></head><body><p>x</p></body></html>`, "text/html", "", "unsupported HTML charset declared in <meta>"},
		{"replacement label is not echoed", "<p>x</p>", "text/html; charset=iso-2022-kr", "", "unsupported HTML charset declared in Content-Type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md, err := convertHTMLToMarkdown(tt.body, tt.contentType, testPageURL, store.DefaultMaxSourceBytes)
			if tt.wantErr != "" {
				// Exact match: no remote label may be appended.
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, md, tt.want)
			assert.NotContains(t, md, "\uFEFF")
		})
	}
}

func fetchSourceInfo(t *testing.T, srv *Server, key string) store.SourceInfo {
	t.Helper()
	sources, err := srv.getStore().ListSources()
	require.NoError(t, err)
	for _, s := range sources {
		if s.Label == key {
			return s
		}
	}
	t.Fatalf("source %q not indexed", key)
	return store.SourceInfo{}
}

func htmlServer(t *testing.T, contentType string, body *string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		fmt.Fprint(w, *body)
	}))
	t.Cleanup(ts.Close)
	return ts
}

// A converted short page is indexed as Markdown, so its only heading stays the
// section title, and preview and stored chunks carry the same redacted text.
func TestFetchReadablePage_IndexedAsMarkdownAndSanitized(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%t", batch), func(t *testing.T) {
			disableSSRFValidation(t)
			page := `<html><head><title>Ignored</title></head><body><nav>menu wombat</nav>
<main><h1>Quokka Reference</h1><p>Token ` + syntheticGitHubToken + ` rotates daily.</p>
<p>Split <span>ghp_</span><span>` + syntheticGitHubToken[4:] + `</span> token.</p>
<private><p>private sentinel</p></private></main></body></html>`
			ts := htmlServer(t, "text/html; charset=utf-8", &page)
			srv := newTestServer(t, nil)
			r := callFetchAndIndex(t, srv, fetchArgs(ts.URL, batch, true))
			require.False(t, r.IsError, resultText(r))
			text := resultText(r)
			assert.Contains(t, text, "Quokka Reference")
			// Tree-level placeholders pass through Markdown escaping.
			assert.Contains(t, text, `REDACTED\_SECRET`)
			assert.Contains(t, text, `REDACTED]`)
			// The suffix alone: a split token renders escaped (ghp\_…).
			assert.NotContains(t, text, syntheticGitHubToken[4:])
			assert.NotContains(t, text, "private sentinel")
			assert.NotContains(t, text, "wombat")

			info := fetchSourceInfo(t, srv, composeFetchCacheKey("freshness", ts.URL))
			assert.Equal(t, "markdown", info.ContentType)
			chunks, err := srv.getStore().GetChunksBySource(info.ID)
			require.NoError(t, err)
			require.NotEmpty(t, chunks)
			assert.Equal(t, "Quokka Reference", chunks[0].Title)
			var stored strings.Builder
			for _, c := range chunks {
				stored.WriteString(c.Content)
			}
			assert.NotContains(t, stored.String(), syntheticGitHubToken[4:])
			assert.NotContains(t, stored.String(), "private sentinel")
			assert.NotContains(t, stored.String(), "wombat")
		})
	}
}

// Revalidating a good source against an application shell reports the outcome
// and keeps the retained hash, kind and validation clock. In a batch, a later
// readable URL still indexes.
func TestFetchReadablePage_EmptyShellKeepsGoodSource(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%t", batch), func(t *testing.T) {
			disableSSRFValidation(t)
			page := `<html><body><main><h1>Manual</h1><p>Original wombat manual.</p></main></body></html>`
			ts := htmlServer(t, "text/html", &page)
			good := `<body><p>sibling article</p></body>`
			sibling := htmlServer(t, "text/html", &good)
			srv := newTestServer(t, nil)
			srv.config.Store.Cache.FetchTTLHours = 1
			clock := time.Now()
			srv.fetchNow = func() time.Time { return clock }
			key := composeFetchCacheKey("freshness", ts.URL)

			r := callFetchAndIndex(t, srv, fetchArgs(ts.URL, batch, false))
			require.False(t, r.IsError, resultText(r))
			before := fetchSourceInfo(t, srv, key)
			beforeMeta, err := srv.getStore().GetSourceMeta(key)
			require.NoError(t, err)

			page = `<html><head><title>App</title></head><body><div id="root"></div><script>boot()</script></body></html>`
			clock = clock.Add(2 * time.Hour)
			args := fetchArgs(ts.URL, batch, false)
			if batch {
				args["requests"] = []any{
					map[string]any{"url": ts.URL, "source": "freshness"},
					map[string]any{"url": sibling.URL, "source": "sibling"},
				}
			}
			r = callFetchAndIndex(t, srv, args)
			text := resultText(r)
			if batch {
				require.False(t, r.IsError, text)
				assert.Contains(t, text, "✗ "+ts.URL+" — no readable content")
				assert.Contains(t, text, "✓ sibling — indexed")
			} else {
				require.True(t, r.IsError)
				assert.Contains(t, text, "No readable content in "+ts.URL)
			}
			assert.Contains(t, text, "previously indexed copy and its validation time are unchanged")

			after := fetchSourceInfo(t, srv, key)
			afterMeta, err := srv.getStore().GetSourceMeta(key)
			require.NoError(t, err)
			assert.Equal(t, before.ContentHash, after.ContentHash)
			assert.Equal(t, store.KindDurable, after.Kind)
			assert.Equal(t, beforeMeta, afterMeta, "validation clock and kind must not move")

			results, err := srv.getStore().SearchWithFallback("wombat", 5, store.SearchOptions{Source: "freshness"})
			require.NoError(t, err)
			require.NotEmpty(t, results, "the last good copy must stay searchable")
		})
	}
}

// UTF-16 XHTML passes the binary gate and is decoded by the HTML path in both
// fetch modes.
func TestFetchReadablePage_UTF16XHTML(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%t", batch), func(t *testing.T) {
			disableSSRFValidation(t)
			page := utf16LEWithBOM(`<html xmlns="http://www.w3.org/1999/xhtml"><body><p>wide numbat text</p></body></html>`)
			ts := htmlServer(t, "application/xhtml+xml; charset=utf-16", &page)
			srv := newTestServer(t, nil)
			r := callFetchAndIndex(t, srv, fetchArgs(ts.URL, batch, true))
			require.False(t, r.IsError, resultText(r))
			assert.Contains(t, resultText(r), "wide numbat text")
			assert.NotContains(t, resultText(r), "✗")
		})
	}
}

func raggedTable(cols, rows int) string {
	var sb strings.Builder
	sb.WriteString("<body><table><tr>")
	for range cols {
		sb.WriteString("<td>h</td>")
	}
	sb.WriteString("</tr>")
	for range rows {
		sb.WriteString("<tr><td>r</td></tr>")
	}
	sb.WriteString("</table></body>")
	return sb.String()
}

// tableCharge normalizes and expands a parsed page the way conversion does
// and returns the charged table bytes.
func tableCharge(t *testing.T, page string) (int, bool) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(page))
	require.NoError(t, err)
	normalizeStructure(doc)
	return expandTables(doc, store.DefaultMaxSourceBytes)
}

// pluginMarkdown renders page with the pinned table plugin alone, spans and
// all, for comparison with capy's expansion.
func pluginMarkdown(t *testing.T, page string) string {
	t.Helper()
	conv := converter.NewConverter(converter.WithPlugins(base.NewBasePlugin(), commonmark.NewCommonmarkPlugin(),
		table.NewTablePlugin(table.WithCellPaddingBehavior(table.CellPaddingBehaviorMinimal))))
	md, err := conv.ConvertString(page)
	require.NoError(t, err)
	return strings.TrimSpace(md)
}

// The table renderer fills every row to the widest row and expands spans into
// cells, so grid tables share the output budget with link destinations and
// have their spans expanded before rendering.
func TestConvertHTMLToMarkdown_TableBudget(t *testing.T) {
	row := func(width int) int { return width*tableCellCost + tableRowCost }
	t.Run("grid cost", func(t *testing.T) {
		tests := []struct {
			name string
			html string
			want int
		}{
			{"plain 3x2", `<table><tr><td>a</td><td>b</td></tr><tr><td>c</td><td>d</td></tr><tr><td>e</td><td>f</td></tr></table>`, (3 + 2) * row(2)},
			{"colspan widens", `<table><thead><tr><th colspan="4">h</th></tr></thead><tbody><tr><td>a</td></tr></tbody></table>`, (2 + 2) * row(4)},
			{"rowspan pushes later cells right", `<table><tr><td rowspan="2">a</td><td>b</td></tr><tr><td>c</td></tr></table>`, (2 + 2) * row(2)},
			{"rowspan ends at the last row", `<table><tr><td>a</td></tr><tr><td rowspan="500">b</td></tr></table>`, (2 + 2) * row(1)},
			{"rowspan zero fills its row group", `<table><tbody><tr><td rowspan="0">a</td><td>b</td></tr><tr><td>c</td></tr><tr><td>d</td></tr></tbody><tbody><tr><td>e</td></tr></tbody></table>`, (4 + 2) * row(2)},
			{"spans are clamped as browsers do", `<table><tr><td colspan="10000">a</td></tr>` + strings.Repeat(`<tr><td>b</td></tr>`, 100) + `</table>`, (101 + 2) * row(maxColspan)},
			{"invalid spans count as one", `<table><tr><td colspan="0" rowspan="x">a</td></tr></table>`, (1 + 2) * row(1)},
			// Every table is charged for its own rows; nested ones on their own.
			{"outer and nested table", `<table><tr><td><table><tr><td>x</td></tr></table></td></tr></table>`, 2 * (1 + 2) * row(1)},
			{"table holding a list", `<table><tr><td colspan="9"><ul><li>x</li></ul></td></tr></table>`, (1 + 2) * row(9)},
			{"presentation table", `<table role="presentation"><tr><td colspan="9">x</td></tr></table>`, 0},
			{"row header after a rowspan keeps its column", `<table><tr><td rowspan="2">a</td><td>b</td></tr><tr><th>h</th></tr></table>`, (2 + 2) * row(2)},
			{"colspan over a rowspan uses up its row", `<table><tr><td>x</td><td rowspan="2">a</td></tr><tr><td colspan="2">b</td></tr><tr><td>c</td><td>d</td></tr></table>`, (3 + 2) * row(2)},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, ok := tableCharge(t, tt.html)
				require.True(t, ok)
				assert.Equal(t, tt.want, got)
			})
		}
	})

	t.Run("simple spans render as the plugin renders them", func(t *testing.T) {
		for name, page := range map[string]string{
			"colspan":           `<table><tr><th>a</th><th>b</th><th>c</th></tr><tr><td colspan="2">wide</td><td>z</td></tr></table>`,
			"rowspan first col": `<table><tr><th>k</th><th>v</th></tr><tr><td rowspan="2">key</td><td>one</td></tr><tr><td>two</td></tr></table>`,
			"both":              `<table><tr><th>a</th><th>b</th><th>c</th></tr><tr><td rowspan="2" colspan="2">block</td><td>x</td></tr><tr><td>y</td></tr></table>`,
		} {
			t.Run(name, func(t *testing.T) {
				md, err := convertHTMLToMarkdown(`<body>`+page+`</body>`, "text/html", testPageURL, store.DefaultMaxSourceBytes)
				require.NoError(t, err)
				assert.Equal(t, pluginMarkdown(t, `<body>`+page+`</body>`), strings.TrimSpace(md))
			})
		}
	})

	t.Run("rendered tables stay within the charge", func(t *testing.T) {
		for name, page := range map[string]string{
			"ragged":      raggedTable(60, 60),
			"spans":       `<body><table><tr><td rowspan="40" colspan="40">x</td><td>y</td></tr>` + strings.Repeat(`<tr><td>z</td></tr>`, 40) + `</table></body>`,
			"long column": `<body><table><tr><td>` + strings.Repeat("w", 5000) + `</td></tr>` + strings.Repeat("<tr><td>a</td></tr>", 500) + `</table></body>`,
			"one column":  `<body><table><tr><td>x</td></tr></table></body>`,
		} {
			t.Run(name, func(t *testing.T) {
				charged, ok := tableCharge(t, page)
				require.True(t, ok)
				md, err := convertHTMLToMarkdown(page, "text/html", testPageURL, store.DefaultMaxSourceBytes)
				require.NoError(t, err)
				var text int // visible cell text
				for _, s := range []string{"x", "y", "z", "w", "a", "r", "h"} {
					text += strings.Count(md, s)
				}
				assert.LessOrEqual(t, len(strings.TrimSpace(md)), charged+text, "the grid charge plus the cell text bounds the rendering")
			})
		}
	})

	t.Run("oversized grids fail before rendering", func(t *testing.T) {
		// Spans are clamped to browser limits (colspan 1000), so the span
		// shapes use enough rows to exceed the default limit after clamping.
		for name, page := range map[string]string{
			"ragged rows":         raggedTable(3000, 3000),
			"rowspan and colspan": `<body><table><tr><td rowspan="100000" colspan="100000">x</td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
			// The list keeps the table from rendering as a grid until link
			// rewriting removes the textless link holding it.
			"list in a removed link": `<body><p>text</p><table><tr><td colspan="99999999"><a href="/x"><ul></ul></a>x</td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
			// The renderer's own rewriting removes or renames these before it
			// decides whether to draw a grid.
			"rule in bold":        `<body><p>t</p><table><tr><td colspan="99999999">x<b><hr></b></td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
			"heading in emphasis": `<body><p>t</p><table><tr><td colspan="99999999">x<em><h2>y</h2></em></td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
			"list in bold":        `<body><p>t</p><table><tr><td colspan="99999999">x<b><ul><li>z</li></ul></b></td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
			"rule in code":        `<body><p>t</p><table><tr><td colspan="99999999">x<code><hr></code></td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
			"empty table in code": `<body><p>t</p><table><tr><td colspan="99999999">x<code><table></table></code></td></tr>` + strings.Repeat(`<tr><td>y</td></tr>`, 1000) + `</table></body>`,
		} {
			t.Run(name, func(t *testing.T) {
				start := time.Now()
				md, err := convertHTMLToMarkdown(page, "text/html", testPageURL, store.DefaultMaxSourceBytes)
				require.ErrorContains(t, err, fmt.Sprintf("rendered tables and resolved link destinations exceed the %d-byte source limit", store.DefaultMaxSourceBytes))
				assert.Empty(t, md)
				assert.Less(t, time.Since(start), 5*time.Second)
			})
		}
	})

	t.Run("huge spans are clamped, not overflowed", func(t *testing.T) {
		page := `<body><table><tr><td colspan="9223372036854775807">x</td><td colspan="9223372036854775807">y</td></tr></table></body>`
		charged, ok := tableCharge(t, page)
		require.True(t, ok)
		assert.Equal(t, (1+2)*row(2*maxColspan), charged)
		_, err := convertHTMLToMarkdown(page, "text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
	})

	t.Run("foreign table parts are not cells", func(t *testing.T) {
		for name, page := range map[string]string{
			"svg colspan":      `<body><table><tr><td>a<svg><td colspan="2000000">x</td></svg></td></tr>` + strings.Repeat(`<tr><td>b</td></tr>`, 1000) + `</table></body>`,
			"mathml spans":     `<body><table><tr><td>a<math><td rowspan="100000" colspan="100000">x</td></math></td></tr></table></body>`,
			"nested svg cells": `<body><table><tr><td><svg>` + strings.Repeat("<td>", 200) + strings.Repeat("word ", 2000) + `</svg></td></tr></table></body>`,
			"foreign row":      `<body><table><tr><td>a<svg><tr><td colspan="99999">x</td></tr></svg></td></tr></table></body>`,
		} {
			t.Run(name, func(t *testing.T) {
				start := time.Now()
				md, err := convertHTMLToMarkdown(page, "text/html", testPageURL, store.DefaultMaxSourceBytes)
				require.NoError(t, err)
				assert.Less(t, len(md), 2*len(page))
				assert.Less(t, time.Since(start), 5*time.Second)
			})
		}
	})

	t.Run("deep blockquotes and lists are flattened", func(t *testing.T) {
		lines := strings.Repeat("ab<br>", 2000)
		for name, page := range map[string]string{
			"blockquotes": "<body>" + strings.Repeat("<blockquote>", 200) + lines + strings.Repeat("</blockquote>", 200) + "</body>",
			"lists":       "<body>" + strings.Repeat("<ul><li>", 200) + lines + strings.Repeat("</li></ul>", 200) + "</body>",
			"mixed":       "<body>" + strings.Repeat("<ol><li><blockquote>", 100) + lines + strings.Repeat("</blockquote></li></ol>", 100) + "</body>",
			"bare lists":  "<body>" + strings.Repeat("<ul>", 200) + lines + strings.Repeat("</ul>", 200) + "</body>",
			"stray items": "<body>" + strings.Repeat("<li><blockquote>", 100) + lines + strings.Repeat("</blockquote></li>", 100) + "</body>",
		} {
			t.Run(name, func(t *testing.T) {
				md, err := convertHTMLToMarkdown(page, "text/html", testPageURL, store.DefaultMaxSourceBytes)
				require.NoError(t, err)
				assert.Equal(t, 2000, strings.Count(md, "ab"))
				// At most maxNesting levels of a few prefix bytes per line.
				assert.Less(t, len(md), 2000*(len("ab\n")+4*maxNesting+2))
			})
		}
	})

	t.Run("spans parse like HTML", func(t *testing.T) {
		md, err := convertHTMLToMarkdown(`<body><table><tr><td colspan=" +2x">a</td><td>b</td></tr><tr><td>c</td><td>d</td><td>e</td></tr></table></body>`,
			"text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.Contains(t, md, "| a |  | b |", `colspan=" +2x" spans two columns`)
		for value, want := range map[string]string{
			" -0": "|  | c |", // signed zero is zero: fills the group
			"-1":  "| c |  |", // a negative value is invalid: one row
		} {
			md, err := convertHTMLToMarkdown(`<body><table><tr><td rowspan="`+value+`">a</td><td>b</td></tr><tr><td>c</td></tr></table></body>`,
				"text/html", testPageURL, store.DefaultMaxSourceBytes)
			require.NoError(t, err)
			assert.Contains(t, md, want, "rowspan=%q", value)
		}
		md, err = convertHTMLToMarkdown(`<body><table><tr><td>x</td><td rowspan="2">a</td></tr><tr><td colspan="2">b</td></tr><tr><td>c</td><td>d</td></tr></table></body>`,
			"text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.Contains(t, md, "| c | d |", "a rowspan overlapped by a colspan ends after its declared rows")
		charged, ok := tableCharge(t, `<table><tr><td colspan="99999999999999999999999">a</td></tr></table>`)
		require.True(t, ok)
		assert.Equal(t, (1+2)*row(maxColspan), charged, "a value past the integer range saturates at the clamp")
	})

	t.Run("rowspan zero is not clamped", func(t *testing.T) {
		rows := maxRowspan + 3
		doc, err := html.Parse(strings.NewReader(`<table><tr><td rowspan="0">a</td><td>b</td></tr>` + strings.Repeat(`<tr><td>c</td></tr>`, rows-1) + `</table>`))
		require.NoError(t, err)
		normalizeStructure(doc)
		_, ok := expandTables(doc, store.DefaultMaxSourceBytes)
		require.True(t, ok)
		last := ownRows(findElement(doc, atom.Table))[rows-1]
		first := last.FirstChild
		for first != nil && first.Type != html.ElementNode {
			first = first.NextSibling
		}
		require.NotNil(t, first)
		assert.Nil(t, first.FirstChild, "the last row's first column is still covered by the zero rowspan")
	})

	t.Run("row groups bound rowspans", func(t *testing.T) {
		md, err := convertHTMLToMarkdown(`<body><table><tbody><tr><td rowspan="0">a</td><td>b</td></tr><tr><td>c</td></tr></tbody>`+
			`<tbody><tr><td>d</td><td>e</td></tr></tbody></table></body>`, "text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.Contains(t, md, "|  | c |")
		assert.Contains(t, md, "| d | e |", "a rowspan does not reach into the next row group")
	})

	t.Run("cells outside a row are unwrapped", func(t *testing.T) {
		doc, err := html.Parse(strings.NewReader(`<table><caption>cap</caption><tr><td>y</td></tr></table>`))
		require.NoError(t, err)
		caption := findElement(doc, atom.Caption)
		require.NotNil(t, caption)
		// Foreign content can leave an HTML header cell outside any row; the
		// renderer would take its parent as the header row and read its spans.
		th := &html.Node{Type: html.ElementNode, Data: "th", DataAtom: atom.Th, Attr: []html.Attribute{{Key: "colspan", Val: "99999999"}}}
		th.AppendChild(&html.Node{Type: html.TextNode, Data: "x"})
		caption.AppendChild(th)
		normalizeStructure(doc)
		assert.Nil(t, findElement(caption, atom.Th))
		assert.Contains(t, attrValue(caption, "colspan")+caption.LastChild.Data, "x")
		cost, ok := expandTables(doc, store.DefaultMaxSourceBytes)
		require.True(t, ok)
		assert.Equal(t, (1+2)*row(1), cost)
	})

	t.Run("a promoted row header keeps its column", func(t *testing.T) {
		md, err := convertHTMLToMarkdown(`<body><table><tr><td rowspan="2">a</td><td>b</td></tr><tr><th>h</th></tr></table></body>`, "text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.Contains(t, md, "|  | h |")
	})

	t.Run("cloned link titles and long list starts are dropped", func(t *testing.T) {
		title := strings.Repeat("t", 10000)
		md, err := convertHTMLToMarkdown(`<body><p><a href="https://x.test/" title="`+title+`">link`+strings.Repeat("<p>y", 1000)+`</body>`, "text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.NotContains(t, md, "ttttt")
		md, err = convertHTMLToMarkdown(`<body><p>text <svg><a href="https://x.test/" title="`+title+`"><text>svg link</text></a></svg></p></body>`, "text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.NotContains(t, md, "ttttt", "titles are dropped on SVG anchors too")
		lines := strings.Repeat("ab<br>", 2000)
		page := "<body>" + strings.Repeat(`<ol start="999999999999999999"><li>`, 8) + lines + strings.Repeat("</li></ol>", 8) + "</body>"
		md, err = convertHTMLToMarkdown(page, "text/html", testPageURL, store.DefaultMaxSourceBytes)
		require.NoError(t, err)
		assert.NotContains(t, md, "999999999999999999")
		assert.Less(t, len(md), 2000*(len("ab\n")+4*maxNesting+2))
	})

	t.Run("tables and links share the budget", func(t *testing.T) {
		table := `<table><tr><td>a</td></tr></table>`
		link := `<p><a href="/next">next</a></p>`
		dest := "https://docs.example.test/next"
		tableCost := (1 + 2) * row(1)
		_, err := convertHTMLToMarkdown(`<body>`+table+link+`</body>`, "text/html", testPageURL, tableCost+len(dest))
		require.NoError(t, err)
		_, err = convertHTMLToMarkdown(`<body>`+table+link+`</body>`, "text/html", testPageURL, tableCost+len(dest)-1)
		require.ErrorContains(t, err, "rendered tables and resolved link destinations exceed")
	})
}
