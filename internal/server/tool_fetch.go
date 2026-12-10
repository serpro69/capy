package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/serpro69/capy/internal/giturl"
	"github.com/serpro69/capy/internal/sanitize"
	"github.com/serpro69/capy/internal/store"
	"golang.org/x/net/html/charset"
	"golang.org/x/sync/errgroup"
)

const (
	fetchTimeout     = 30 * time.Second
	fetchMaxRedirect = 10
	fetchMaxBody     = 10 * 1024 * 1024 // 10MB
	fetchPreviewLen  = 3072
	fetchUserAgent   = "capy/1.0 (MCP knowledge indexer)"

	// fetchAccept prefers the page a browser would show when a URL offers both
	// HTML and JSON; the wildcard keeps vendor +json-only APIs from answering
	// 406. The client copies it, like the User-Agent, to every redirect.
	fetchAccept = "text/html, application/xhtml+xml;q=0.9, application/json;q=0.8, text/plain;q=0.7, */*;q=0.1"

	// fetchBatchPreviewLen caps each per-URL preview in batch mode so the
	// aggregate stays small (~3KB for a full 8-URL batch); the single-URL path
	// keeps the larger fetchPreviewLen.
	fetchBatchPreviewLen = 384

	// maxFetchBatchRequests bounds how many URLs a single batch may fetch. The
	// concurrency clamp limits in-flight fetches, but every body is buffered until
	// the serial index phase, so the request COUNT — not the worker count — is what
	// caps peak memory. Guards against an unbounded-batch OOM/DoS (see ADR-022).
	maxFetchBatchRequests = 20
)

// handleFetchAndIndex fetches a URL and indexes the content.
// Unlike the TS reference (which uses a Node subprocess to bypass executor stdout
// truncation), Go uses native net/http directly — no truncation constraint applies.
func (s *Server) handleFetchAndIndex(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	rawURL := req.GetString("url", "")
	source := req.GetString("source", "")
	force, err := boolArg(args, "force", false)
	if err != nil {
		return errorResult(err.Error()), nil
	}
	ttl, err := fetchTTLArg(args, s.config.Store.Cache.FetchTTLHours)
	if err != nil {
		return errorResult(err.Error()), nil
	}
	kindStr := req.GetString("kind", "")
	requests := coerceFetchRequests(args["requests"])

	// Validate kind once at the boundary — it applies to both the single-URL and
	// batch paths. The store also validates at write time as defense-in-depth.
	kind := store.KindEphemeral
	if kindStr != "" {
		k := store.SourceKind(kindStr)
		if k != store.KindDurable && k != store.KindEphemeral {
			return errorResult(fmt.Sprintf("Invalid kind %q: accepted values are \"durable\" and \"ephemeral\"", kindStr)), nil
		}
		kind = k
	}

	// Batch mode takes precedence when `requests` is provided; `url`+`source`
	// remain the single-URL path for backward compatibility.
	if len(requests) > 0 {
		concurrency := int(req.GetFloat("concurrency", 1))
		return s.handleFetchBatch(ctx, requests, kind, force, ttl, concurrency)
	}
	// `requests` was supplied but yielded no usable entries (not an array, or every
	// entry missing a url) — fail loud rather than emitting the confusing
	// "missing url" error below, which hides that the batch param was the problem.
	if args["requests"] != nil {
		return errorResult("Invalid requests: provide an array of {url, source?} objects, each with a non-empty url"), nil
	}

	if rawURL == "" {
		return errorResult("Missing required parameter: url (or requests for batch mode)"), nil
	}

	// SSRF protection (scheme gate): reject non-http(s) URLs cheaply before any
	// cache or network work. IP-level classification happens at connect time in
	// the SSRF-safe transport below, closing the DNS-rebinding TOCTOU window.
	if err := validateFetchScheme(rawURL); err != nil {
		return errorResult(fmt.Sprintf("Blocked URL: %v", err)), nil
	}

	// Git platform issue/PR/MR URLs should use platform CLI for comprehension,
	// not BM25-fragmented indexing. Block at the server level so this works for
	// ALL MCP clients (Claude Code, Codex, Cursor, etc.), not just those running hooks.
	if info, ok := giturl.ParsePlatformURL(rawURL); ok {
		return s.trackToolResponse("capy_fetch_and_index", textResult(gitPlatformRedirectMessage(info))), nil
	}
	if err := ctx.Err(); err != nil {
		return errorResult(fmt.Sprintf("Fetch canceled: %v", err)), nil
	}
	outcome := fetchNotAttempted
	var estimatedBytes int64
	defer func() { s.stats.recordFetchOutcome(outcome, estimatedBytes) }()

	label := source
	if label == "" {
		label = rawURL
	}

	// Cache/storage key includes the URL so two distinct URLs sharing one label
	// don't collide — without it, the first URL's cached response would mask the
	// second's. Used as both the GetSourceMeta lookup key and the storage label.
	cacheKey := composeFetchCacheKey(label, rawURL)
	// Every success path shows the friendly label as bounded display text. A
	// source: hint is printed only for a label that text spells exactly; without
	// one, an ephemeral page needs its kind named, because default search
	// excludes it.
	shownLabel, labelCopyable := receiptLabel(label)
	sourceArg := ""
	switch {
	case labelCopyable:
		sourceArg = ", source: " + shownLabel
	case kind == store.KindEphemeral:
		sourceArg = `, include_kinds: ["durable","ephemeral"]`
	}

	// TTL cache check — only successful remote validation establishes freshness.
	if !force && ttl > 0 {
		st := s.getStore()
		meta, err := st.GetSourceMeta(cacheKey)
		if err != nil {
			slog.Warn("cache check failed, proceeding with fetch", "label", label, "error", err)
		}
		now := s.fetchTime()
		if err == nil && fetchCacheFresh(meta, kind, now, ttl) {
			outcome = fetchCacheHit
			estimatedBytes = int64(meta.ChunkCount) * 1600 // ~1.6KB per chunk estimate
			kindInfo := string(meta.Kind)
			if meta.Kind == store.KindEphemeral {
				kindInfo += ", excluded from default search"
			}
			// Surface the friendly label (not the composite key): a search source
			// filter is LIKE-based, so the short label still matches the stored key.
			// The ID is the cached row's own, so two URLs under one label differ.
			text := fmt.Sprintf(
				"**Cache hit** — source %s was validated %s (%d chunks, %s).\n%s\n%s\nUse search(queries: [...]%s) for lookups.",
				shownLabel, formatAge(now.Sub(time.UnixMilli(*meta.FetchValidatedAtMS))), meta.ChunkCount, kindInfo,
				sourceIDLine(meta.ID), s.fetchFreshnessNote(ttl, force, kind), sourceArg,
			)
			if !labelCopyable {
				text += " " + labelNotCopyable
			}
			return s.trackToolResponse("capy_fetch_and_index", textResult(text)), nil
		}
	}

	// Fetch the remote content (SSRF-safe transport, redirect cap, size limit).
	page, outcome, fetchErr := s.fetchRemoteContent(ctx, rawURL)
	if fetchErr != "" {
		return errorResult(fetchErr), nil
	}

	// Track raw bytes
	s.stats.AddBytesIndexed(int64(len(page.content)))

	// Index via the content-type-aware strategy. content is the sanitized (and,
	// for HTML, converted) text used for the preview below.
	st := s.getStore()
	content, indexed, err := indexFetchedContent(st, page, cacheKey, kind)
	if err != nil {
		if errors.Is(err, errNoReadableContent) {
			return errorResult(fmt.Sprintf("No readable content in %s: %s.", rawURL, noReadableContentDetail)), nil
		}
		return errorResult(fmt.Sprintf("Index error: %v", err)), nil
	}

	// Build preview (rune-safe — a raw byte cut can split a multibyte UTF-8 rune)
	preview := content
	if len(preview) > fetchPreviewLen {
		preview = truncateRunes(preview, fetchPreviewLen) + "\n\n…[truncated — use search() for full content]"
	}
	totalKB := fmt.Sprintf("%.1f", float64(len(content))/1024)

	kindNote := fmt.Sprintf("Indexed as **%s**", kind)
	switch {
	case kind != store.KindEphemeral:
	case labelCopyable:
		kindNote += fmt.Sprintf(
			" (excluded from default search — use `source: %s` or `include_kinds: [\"durable\",\"ephemeral\"]` for follow-up queries)",
			shownLabel,
		)
	default:
		kindNote += " (excluded from default search — use `include_kinds: [\"durable\",\"ephemeral\"]` for follow-up queries)"
	}

	// Surface the friendly label rather than the composite cache key (label|url):
	// the search source filter is LIKE-based, so the short label still matches.
	// The ID and count are those of the transaction that stored or kept the page.
	indexOutcome := "Fetched and indexed"
	if indexed.AlreadyIndexed {
		indexOutcome = "Revalidated, unchanged — retained"
	}
	lookups := fmt.Sprintf("Use search(queries: [...]%s) for specific lookups.", sourceArg)
	if !labelCopyable {
		lookups += " " + labelNotCopyable
	}
	text := fmt.Sprintf(
		"%s **%d sections** (%sKB) from: %s\n%s\n%s\n%s\n%s\n\n---\n\n%s",
		indexOutcome, indexed.RetainedChunks, totalKB, shownLabel, sourceIDLine(indexed.SourceID), kindNote, s.fetchFreshnessNote(ttl, force, kind), lookups, preview,
	)

	return s.trackToolResponse("capy_fetch_and_index", textResult(text)), nil
}

func (s *Server) fetchFreshnessNote(ttl time.Duration, force bool, kind store.SourceKind) string {
	note := fmt.Sprintf("Fetch freshness: %d ms", ttl.Milliseconds())
	switch {
	case force:
		note += " (cache bypassed by force: true)."
	case ttl == 0:
		note += " (cache bypassed by ttl: 0)."
	default:
		note += ". Use force: true to re-fetch."
	}
	if kind == store.KindEphemeral {
		return note + fmt.Sprintf(" Retention: %s from indexing; unchanged revalidation does not extend it.", s.ephemeralTTL())
	}
	return note + " General cleanup preserves this source while it is durable."
}

func (s *Server) fetchTime() time.Time {
	if s.fetchNow != nil {
		return s.fetchNow()
	}
	return time.Now()
}

func fetchCacheFresh(meta *store.SourceMeta, kind store.SourceKind, now time.Time, ttl time.Duration) bool {
	if meta == nil || meta.Kind != kind || meta.FetchValidatedAtMS == nil {
		return false
	}
	validated := *meta.FetchValidatedAtMS
	nowMS := now.UnixMilli()
	// Reject absent, invalid and future markers. With positive timestamps the
	// subtraction cannot overflow; compare integer milliseconds, not seconds.
	return validated > 0 && nowMS >= validated && nowMS-validated < ttl.Milliseconds()
}

// composeFetchCacheKey derives the cache/storage key for a fetched URL by joining
// the (user-chosen or URL-defaulted) label with the URL. Two distinct URLs sharing
// the same label therefore get distinct keys, so one URL's cached response can no
// longer mask another's.
//
// The composite is treated as an opaque key — nothing ever splits it back into its
// (label, url) parts — so a '|' inside a user-chosen label is harmless: distinct
// (label, url) pairs always yield distinct keys regardless of the separator.
//
// The composite is used as BOTH the GetSourceMeta cache-lookup key and the storage
// label, so a later fetch of the same label+url hits the same entry. Callers can
// still recover the source with capy_search(source: "<label>") because the search
// source filter is LIKE-based — the friendly label is a substring of the key.
func composeFetchCacheKey(label, rawURL string) string {
	return label + "|" + rawURL
}

// truncateRunes returns s truncated to at most n bytes without splitting a
// multibyte UTF-8 rune — it backtracks to the nearest rune boundary at or before
// n. Slicing a Go string at a raw byte index can cut a rune in half and emit an
// invalid UTF-8 sequence (a garbled U+FFFD once JSON-serialized into the MCP
// response), so any byte-length cap on user/remote display text must go through
// here.
func truncateRunes(s string, n int) string {
	if n >= len(s) {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// fetchedPage is an admitted response body with what conversion and indexing
// need: its Content-Type, the final URL after redirects (the base for relative
// references; the requested URL stays the cache identity) and the time the body
// was completely read.
type fetchedPage struct {
	content     string
	contentType string
	finalURL    *url.URL
	validatedAt time.Time
}

// fetchRemoteContent performs the HTTP GET for a single URL using the SSRF-safe
// transport, redirect cap, and body-size limit, returning the decoded text body
// as a fetchedPage plus the typed cache outcome.
// The last return is a non-empty, user-facing error
// message on any failure (empty means success) — kept as a plain string rather
// than an error so the pre-formatted messages reach the caller verbatim. Binary
// and empty responses are rejected here. It performs no store I/O, so callers may
// invoke it concurrently. The request honors ctx, so a client cancellation aborts
// the in-flight fetch (in addition to the fetchTimeout ceiling) — important for
// the batch path, where up to maxFetchBatchRequests fetches may be in flight.
func (s *Server) fetchRemoteContent(ctx context.Context, rawURL string) (page fetchedPage, outcome fetchCacheOutcome, errMsg string) {
	// Fetch with timeout, redirect limit, and SSRF-safe transport. The transport's
	// DialContext resolves DNS and classifies every IP at connect time, so each
	// redirect to a new host is re-validated (DNS-rebinding defense).
	client := &http.Client{
		Timeout:   fetchTimeout,
		Transport: newFetchTransport(),
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= fetchMaxRedirect {
				return fmt.Errorf("too many redirects (%d)", fetchMaxRedirect)
			}
			return nil
		},
	}

	httpReq, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return fetchedPage{}, fetchNotAttempted, fmt.Sprintf("Invalid URL: %v", err)
	}
	httpReq.Header.Set("User-Agent", fetchUserAgent)
	httpReq.Header.Set("Accept", fetchAccept)
	if err := ctx.Err(); err != nil {
		return fetchedPage{}, fetchNotAttempted, fmt.Sprintf("Fetch canceled: %v", err)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		outcome = fetchCacheMiss
		var policyError *fetchPolicyError
		if errors.As(err, &policyError) {
			outcome = fetchNotAttempted
		}
		retryable := transientFetchError(ctx, err)
		message := fmt.Sprintf("Failed to fetch %s: %v", rawURL, err)
		if retryable {
			message += fetchRetryHint
		}
		if outcome == fetchCacheMiss && ctx.Err() == nil && fetchProxyConfigured() {
			message += fetchProxyNote
		}
		return fetchedPage{}, outcome, message
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fetchedPage{}, fetchCacheMiss, fmt.Sprintf("Failed to fetch %s: HTTP %d", rawURL, resp.StatusCode)
	}

	// Read body with size limit
	limited := io.LimitReader(resp.Body, fetchMaxBody+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return fetchedPage{}, fetchCacheMiss, fmt.Sprintf("Failed to read response from %s: %v", rawURL, err)
	}
	if len(body) > fetchMaxBody {
		return fetchedPage{}, fetchCacheMiss, fmt.Sprintf("Response too large (>%dMB)", fetchMaxBody/(1024*1024))
	}
	if len(body) == 0 {
		return fetchedPage{}, fetchCacheMiss, fmt.Sprintf("Fetched %s but got empty content", rawURL)
	}

	ct := resp.Header.Get("Content-Type")
	if isBinaryContent(ct, body) {
		return fetchedPage{}, fetchCacheMiss, fmt.Sprintf("Cannot index binary content from %s (Content-Type: %s)", rawURL, displayMediaType(ct))
	}

	// resp.Request is the last request in the redirect chain.
	return fetchedPage{content: string(body), contentType: ct, finalURL: resp.Request.URL, validatedAt: s.fetchTime()}, fetchCacheMiss, ""
}

const fetchRetryHint = "\nThis may be a transient network failure. You may retry the same capy_fetch_and_index call once."

// fetchProxyNote explains a network failure on a host that may only reach the
// web through a proxy: the SSRF-safe transport never uses one (see ssrf.go).
const fetchProxyNote = "\ncapy_fetch_and_index connects directly and does not use HTTP_PROXY or HTTPS_PROXY."

// fetchProxyConfigured reports whether the environment names a proxy that
// net/http's ProxyFromEnvironment would otherwise have used.
func fetchProxyConfigured() bool {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

// Only transport failures reach this classifier. HTTP status, body validation,
// conversion and indexing failures must never gain a network retry hint.
func transientFetchError(ctx context.Context, err error) bool {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, os.ErrPermission) {
		return false
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return !dns.IsNotFound && (dns.IsTimeout || dns.IsTemporary)
	}
	if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return true
	}
	// url.Error.Timeout only examines its direct cause. Continue through wrappers
	// so a contextual fmt.Errorf cannot hide a deeper typed network timeout.
	for err != nil {
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

// noReadableContentDetail explains an errNoReadableContent outcome in tool
// responses.
const noReadableContentDetail = "the page has no visible text after article selection (possibly a client-rendered shell); " +
	"any previously indexed copy and its validation time are unchanged"

// indexFetchedContent routes fetched content to the correct index strategy based
// on its Content-Type and returns the preview text alongside the index result.
// The preview is the sanitized form of exactly the text handed to the store,
// which applies the same sanitizer after its size check, so previews and stored
// chunks agree. Conversion failures return before any store write, so a failed
// revalidation keeps the previous copy and its validation time. Validation time
// stays paired with these bytes even if conversion or the store's write lock
// delays indexing. HTML links resolve against the final URL, and their
// destinations share the store's source size limit.
func indexFetchedContent(st *store.ContentStore, page fetchedPage, cacheKey string, kind store.SourceKind) (string, *store.IndexResult, error) {
	content := page.content
	mediaType := fetchMediaType(page.contentType)
	indexType := "plaintext"
	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		indexType = "json"

	case mediaType == "text/html" || mediaType == "application/xhtml+xml":
		md, err := convertHTMLToMarkdown(content, page.contentType, page.finalURL, st.MaxSourceBytes())
		if err != nil {
			return "", nil, fmt.Errorf("converting fetched HTML: %w", err)
		}
		// Rendered output is Markdown by construction; auto-detection would
		// classify a short page with a single heading as plaintext and drop its
		// section title.
		content, indexType = md, "markdown"
	}
	indexed, err := st.IndexFetched(content, cacheKey, indexType, kind, page.validatedAt)
	if err != nil {
		return "", nil, err
	}
	return sanitize.StripSecrets(content), indexed, nil
}

// fetchMediaType returns the lowercase media type of a Content-Type header
// without parameters.
func fetchMediaType(contentType string) string {
	mediaType, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(mediaType))
}

// displayMediaType returns a remote Content-Type's media type for a tool
// message: a valid type/subtype of at most 64 bytes, otherwise "unrecognized"
// (mime.ParseMediaType also accepts a bare token such as "attachment"),
// so a hostile header cannot flood the response.
func displayMediaType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if (err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter)) || len(mediaType) > 64 || !strings.Contains(mediaType, "/") {
		return "unrecognized"
	}
	return mediaType
}

// fetchItemResult is the per-URL outcome of the concurrent fetch phase in batch
// mode. Exactly one terminal state is set: errMsg (validation/fetch failure),
// redirect (git platform URL — not fetched), cacheMeta (TTL cache hit, already
// indexed), or page (freshly fetched, to be indexed in the serial phase).
type fetchItemResult struct {
	url       string
	label     string
	cacheKey  string
	errMsg    string
	redirect  bool
	cacheMeta *store.SourceMeta
	page      fetchedPage
	outcome   fetchCacheOutcome
}

// fetchOne validates, cache-checks, and fetches a single batch request. It only
// READS from the shared store (the TTL cache lookup), so it is safe to run
// concurrently; the SQLite write happens later in handleFetchBatch's serial
// phase. The store is passed in (resolved once by the caller) rather than fetched
// per goroutine. ctx is the parent request context — a client cancellation aborts
// every in-flight fetch.
func (s *Server) fetchOne(ctx context.Context, st *store.ContentStore, rq fetchRequest, kind store.SourceKind, force bool, ttl time.Duration) fetchItemResult {
	label := rq.Source
	if label == "" {
		label = rq.URL
	}
	res := fetchItemResult{url: rq.URL, label: label, cacheKey: composeFetchCacheKey(label, rq.URL)}

	// SSRF scheme gate (per URL — never skipped in batch mode).
	if err := validateFetchScheme(rq.URL); err != nil {
		res.errMsg = fmt.Sprintf("Blocked URL: %v", err)
		return res
	}

	// Git platform issue/PR/MR URLs are not BM25-fragment-friendly; flag them for
	// a redirect note instead of fetching, matching the single-URL behavior.
	if _, ok := giturl.ParsePlatformURL(rq.URL); ok {
		res.redirect = true
		return res
	}
	if err := ctx.Err(); err != nil {
		res.errMsg = fmt.Sprintf("Fetch canceled: %v", err)
		return res
	}

	// TTL cache check, keyed by the same composite as the single-URL path.
	if !force && ttl > 0 {
		meta, err := st.GetSourceMeta(res.cacheKey)
		if err != nil {
			slog.Warn("cache check failed, proceeding with fetch", "label", label, "error", err)
		}
		if err == nil && fetchCacheFresh(meta, kind, s.fetchTime(), ttl) {
			res.cacheMeta = meta
			res.outcome = fetchCacheHit
			return res
		}
	}

	page, outcome, errMsg := s.fetchRemoteContent(ctx, rq.URL)
	res.outcome = outcome
	if errMsg != "" {
		res.errMsg = errMsg
		return res
	}
	res.page = page
	return res
}

// handleFetchBatch fetches multiple URLs concurrently (bounded by concurrency)
// and indexes them serially. Per the design: parallel fetches, serial FTS5
// writes. Stats are accumulated once per item in the serial phase; the stats
// mutex also protects updates from overlapping requests. ctx is threaded into
// every fetch so a client cancellation
// aborts in-flight requests instead of leaving up to concurrency goroutines
// blocked on the network until fetchTimeout.
func (s *Server) handleFetchBatch(ctx context.Context, requests []fetchRequest, kind store.SourceKind, force bool, ttl time.Duration, concurrency int) (*mcp.CallToolResult, error) {
	// Cap the batch SIZE, not just the worker count. The concurrency clamp below
	// bounds how many fetches are in-flight at once, but every fetched body (up to
	// fetchMaxBody = 10MB) is retained in `items` until the serial phase — so peak
	// memory grows with len(requests), not with concurrency. Fail loud before
	// buffering an unbounded amount of remote content (OOM/DoS guard; see ADR-022).
	if len(requests) > maxFetchBatchRequests {
		return errorResult(fmt.Sprintf(
			"Batch too large: %d URLs requested (max %d). Split into smaller batches.",
			len(requests), maxFetchBatchRequests,
		)), nil
	}

	// Clamp to [1, min(maxBatchConcurrency, len(requests))] — never more workers
	// than there are URLs.
	concurrency = max(1, min(concurrency, maxBatchConcurrency, len(requests)))

	// Resolve the store once and share it across the fetch goroutines (cache reads)
	// and the serial index phase, rather than re-entering getStore per goroutine.
	st := s.getStore()

	// Concurrent fetch phase — index-keyed slice preserves request order.
	items := make([]fetchItemResult, len(requests))
	var g errgroup.Group
	g.SetLimit(concurrency)
	for i, rq := range requests {
		g.Go(func() error {
			items[i] = s.fetchOne(ctx, st, rq, kind, force, ttl)
			return nil
		})
	}
	// Each closure handles its own outcome in-slot and returns nil, so Wait never
	// reports an error — it only blocks until all fetches finish. If a future edit
	// makes the closure return a non-nil error, this discard must be revisited (and
	// sibling-cancellation semantics reconsidered).
	_ = g.Wait()

	// Serial phase: index fresh fetches (SQLite writes must not run concurrently),
	// accumulate stats, and build the per-URL response.
	var (
		lines      []string
		previews   []string
		okCount    int // URLs whose content is in the index (freshly indexed or cache hit)
		cachedHits int
		unchanged  int
		freshBytes int
	)
	for _, it := range items {
		var estimatedBytes int64
		if it.cacheMeta != nil {
			estimatedBytes = int64(it.cacheMeta.ChunkCount) * 1600 // ~1.6KB per chunk estimate
		}
		s.stats.recordFetchOutcome(it.outcome, estimatedBytes)
		switch {
		case it.errMsg != "":
			lines = append(lines, fmt.Sprintf("✗ %s — %s", it.url, it.errMsg))

		case it.redirect:
			lines = append(lines, fmt.Sprintf("↪ %s — not fetched (git platform issue/PR/MR; use platform CLI or WebSearch)", it.url))

		case it.cacheMeta != nil:
			okCount++
			cachedHits++
			lines = append(lines, fmt.Sprintf("✓ %s — cache hit (%d chunks)", it.label, it.cacheMeta.ChunkCount))

		default:
			s.stats.AddBytesIndexed(int64(len(it.page.content)))
			finalContent, indexed, err := indexFetchedContent(st, it.page, it.cacheKey, kind)
			if err != nil {
				if errors.Is(err, errNoReadableContent) {
					lines = append(lines, fmt.Sprintf("✗ %s — no readable content: %s", it.url, noReadableContentDetail))
				} else {
					lines = append(lines, fmt.Sprintf("✗ %s — index error: %v", it.url, err))
				}
				continue
			}
			okCount++
			freshBytes += len(finalContent)
			if indexed.AlreadyIndexed {
				unchanged++
				lines = append(lines, fmt.Sprintf("✓ %s — revalidated, unchanged (%d sections retained)", it.label, indexed.TotalChunks))
			} else {
				lines = append(lines, fmt.Sprintf("✓ %s — indexed %d sections", it.label, indexed.TotalChunks))
			}

			// Rune-safe truncation — a raw byte cut can split a multibyte UTF-8 rune.
			preview := finalContent
			if len(preview) > fetchBatchPreviewLen {
				preview = truncateRunes(preview, fetchBatchPreviewLen) + "…"
			}
			previews = append(previews, fmt.Sprintf("## %s\n%s", it.label, preview))
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Processed %d/%d URLs — %d newly indexed, %d revalidated unchanged (%.1fKB fetched), %d from cache (kind=%s).\n\n",
		okCount, len(requests), okCount-cachedHits-unchanged, unchanged, float64(freshBytes)/1024, cachedHits, kind)
	out.WriteString(s.fetchFreshnessNote(ttl, force, kind))
	out.WriteString("\n\n")
	out.WriteString(strings.Join(lines, "\n"))
	if len(previews) > 0 {
		out.WriteString("\n\n---\n\n")
		out.WriteString(strings.Join(previews, "\n\n"))
	}
	out.WriteString("\n\nUse search(queries: [...], source: \"<label>\") for follow-up lookups.")

	return s.trackToolResponse("capy_fetch_and_index", textResult(out.String())), nil
}

// newFetchTransport returns the HTTP transport used to fetch remote content.
// It is a package-level var so tests can substitute a transport that permits
// loopback connections (httptest.NewServer binds to 127.0.0.1, which the
// SSRF-safe dialer blocks). Production resolves to getFetchTransport, which
// shares one SSRF-safe transport process-wide so connections pool correctly.
var newFetchTransport = func() http.RoundTripper { return getFetchTransport() }

// isBinaryContent returns true if the content appears to be binary (images, PDFs, etc.)
// based on Content-Type header and byte content inspection.
func isBinaryContent(contentType string, body []byte) bool {
	// Extract media type (strip parameters like charset, boundary, name)
	mediaType := fetchMediaType(contentType)

	binaryTypes := []string{
		"image/", "audio/", "video/", "application/pdf",
		"application/zip", "application/gzip", "application/octet-stream",
		"application/x-tar", "application/x-bzip",
	}
	for _, prefix := range binaryTypes {
		if strings.HasPrefix(mediaType, prefix) {
			return true
		}
	}

	// Skip null-byte heuristic when Content-Type explicitly declares a text type —
	// the header already passed the binary-type check above, so we trust it.
	// This avoids false positives on UTF-16 encoded text which contains null bytes.
	// XHTML is exempt only when UTF-16 explains the NULs; the HTML path decodes it.
	if strings.HasPrefix(mediaType, "text/") || (mediaType == "application/xhtml+xml" && declaresUTF16(contentType, body)) {
		return false
	}

	// Heuristic: check for null bytes in the first 512 bytes
	checkLen := min(512, len(body))
	for _, b := range body[:checkLen] {
		if b == 0 {
			return true
		}
	}

	return false
}

// declaresUTF16 reports whether decodeHTML would read body as UTF-16: a
// byte-order mark wins (a UTF-8 one rules UTF-16 out), otherwise the
// canonical encoding of the Content-Type charset, aliases included.
func declaresUTF16(contentType string, body []byte) bool {
	switch {
	case bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}):
		return false
	case bytes.HasPrefix(body, []byte{0xFF, 0xFE}), bytes.HasPrefix(body, []byte{0xFE, 0xFF}):
		return true
	}
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || params["charset"] == "" {
		return false
	}
	_, name := charset.Lookup(params["charset"])
	return strings.HasPrefix(name, "utf-16")
}

// gitPlatformRedirectMessage returns the redirect text when capy_fetch_and_index
// is called with a git platform issue/PR/MR URL.
func gitPlatformRedirectMessage(info giturl.Info) string {
	alternative := "your platform's CLI or WebSearch"
	if ghCmd := info.GhCommand(); ghCmd != "" {
		alternative = "`" + ghCmd + "`"
	}

	return fmt.Sprintf(
		"**Not fetched** — this URL points to a %s (#%s).\n\n"+
			"For full comprehension, use %s instead.\n"+
			"capy_fetch_and_index BM25-fragments content, losing sequential context.",
		info.KindDisplay(), info.Number, alternative,
	)
}

// formatAge formats a duration as a human-readable age string.
func formatAge(d time.Duration) string {
	if days := int(d.Hours() / 24); days > 0 {
		return fmt.Sprintf("%dd ago", days)
	}
	if hours := int(d.Hours()); hours > 0 {
		return fmt.Sprintf("%dh ago", hours)
	}
	if minutes := int(d.Minutes()); minutes > 0 {
		return fmt.Sprintf("%dm ago", minutes)
	}
	return "just now"
}
