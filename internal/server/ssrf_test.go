package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateFetchScheme(t *testing.T) {
	t.Run("allowed schemes", func(t *testing.T) {
		for _, u := range []string{
			"http://example.com",
			"https://example.com/path?q=1",
			"HTTP://example.com", // url.Parse lowercases the scheme
		} {
			assert.NoError(t, validateFetchScheme(u), u)
		}
	})

	t.Run("blocked schemes", func(t *testing.T) {
		for _, u := range []string{
			"file:///etc/passwd",
			"gopher://evil.example/x",
			"data:text/html,<script>alert(1)</script>",
			"javascript:alert(1)",
			"ftp://example.com/file",
			"example.com/path", // empty scheme
		} {
			err := validateFetchScheme(u)
			assert.Error(t, err, u)
		}
	})

	t.Run("malformed URL returns error", func(t *testing.T) {
		assert.Error(t, validateFetchScheme("://not-a-url"))
	})
}

func TestClassifyIP_Blocked(t *testing.T) {
	// Each entry maps an IP to a substring its error message must contain.
	cases := map[string]string{
		// IPv4 hard-block ranges
		"0.0.0.0":         "current-network",
		"0.1.2.3":         "current-network",
		"127.0.0.1":       "loopback",
		"169.254.169.254": "link-local", // AWS/GCP IMDS
		"224.0.0.1":       "multicast",
		"240.0.0.1":       "reserved",
		// IPv4 private (RFC1918)
		"10.0.0.1":       "private",
		"172.16.0.1":     "private",
		"172.31.255.255": "private",
		"192.168.1.1":    "private",
		// IPv6
		"::":      "unspecified",
		"::1":     "loopback",
		"fe80::1": "link-local",
		"ff02::1": "multicast",
		"fc00::1": "private",
		// Zone-ID stripping (RFC 6874) — must classify after stripping %eth0
		"fe80::1%eth0":   "link-local",
		"fe80::1%25eth0": "link-local", // URL-encoded zone
		// IPv4-mapped IPv6 — must unwrap and classify as IPv4
		"::ffff:127.0.0.1": "loopback",
		"::ffff:10.0.0.1":  "private",
		// IPv4-compatible IPv6 (::a.b.c.d) — To4 does NOT unwrap these; embedded
		// IPv4 must still be classified.
		"::127.0.0.1": "loopback",
		"::10.0.0.1":  "private",
		// NAT64 (64:ff9b::/96) — embedded IPv4 routed through a translator.
		"64:ff9b::169.254.169.254": "link-local", // IMDS via NAT64
		"64:ff9b::10.0.0.1":        "private",
		// Other IPv4 ranges the IANA registry marks not globally reachable.
		"100.64.0.1":      "shared address space", // CGNAT, Tailscale
		"100.100.100.200": "shared address space", // Alibaba Cloud metadata
		"100.127.255.255": "shared address space",
		"192.0.0.1":       "IETF protocol assignment",
		"192.0.0.170":     "IETF protocol assignment", // NAT64 discovery
		"192.0.2.1":       "documentation",
		"198.18.0.1":      "benchmarking",
		"198.19.255.255":  "benchmarking",
		"198.51.100.1":    "documentation",
		"203.0.113.1":     "documentation",
		// The same ranges behind an IPv4 embedding.
		"::ffff:100.100.100.200":   "shared address space",
		"64:ff9b::100.100.100.200": "shared address space",
		// 6to4 (2002:a.b.c.d::/48) — embedded IPv4 is classified.
		"2002:7f00:1::1":    "loopback",
		"2002:a00:1::1":     "private",
		"2002:a9fe:a9fe::1": "link-local", // IMDS via 6to4
		"2002:6464:64c8::1": "shared address space",
		// IPv6 ranges refused whole.
		"::ffff:0:10.0.0.1":                    "IPv4-translated", // SIIT
		"::ffff:0:8.8.8.8":                     "IPv4-translated",
		"64:ff9b:1::a00:1":                     "local-use NAT64",
		"64:ff9b:1::808:808":                   "local-use NAT64",
		"100::1":                               "discard-only",
		"100:0:0:1::1":                         "dummy prefix",
		"2001::1":                              "IETF protocol assignment", // Teredo
		"2001:0:4136:e378:8000:63bf:f5ff:fffe": "IETF protocol assignment", // Teredo, client 10.0.0.1
		"2001:2::1":                            "IETF protocol assignment", // benchmarking
		"2001:1ff:ffff::1":                     "IETF protocol assignment",
		"2001:db8::1":                          "documentation",
		"3fff::1":                              "documentation",
		"3fff:fff:ffff::1":                     "documentation",
		"5f00::1":                              "segment routing",
		"fec0::1":                              "site-local",
		"feff:ffff::1":                         "site-local",
		// Malformed / non-IP — fail closed
		"not-an-ip": "malformed",
		"":          "malformed",
		"999.1.1.1": "malformed",
	}

	for ip, want := range cases {
		ip, want := ip, want
		t.Run(ip, func(t *testing.T) {
			err := classifyIP(ip)
			require.Error(t, err, "expected %q to be blocked", ip)
			assert.Contains(t, err.Error(), want, "ip %q", ip)
		})
	}
}

func TestClassifyIP_AllowedPublic(t *testing.T) {
	for _, ip := range []string{
		"8.8.8.8",
		"1.1.1.1",
		"93.184.216.34",                        // example.com (IPv4)
		"2606:2800:220:1:248:1893:25c8:1946",   // example.com (IPv6)
		"2001:4860:4860::8888",                 // Google DNS (IPv6)
		"64:ff9b::8.8.8.8",                     // NAT64 to a public IPv4 — must stay allowed
		"2002:808:808::1",                      // 6to4 of a public IPv4
		"2001:200:dff:fff1:216:3eff:feb1:44d7", // first prefix after 2001::/23
		"4000::1",                              // after 3fff::/20 and before 5f00::/16
		// Neighbours of the added IPv4 ranges.
		"100.63.255.255",
		"100.128.0.0",
		"192.0.1.1",
		"192.0.3.1",
		"198.17.255.255",
		"198.20.0.0",
		"198.51.99.255",
		"203.0.114.0",
	} {
		ip := ip
		t.Run(ip, func(t *testing.T) {
			assert.NoError(t, classifyIP(ip), ip)
		})
	}
}

// TestSSRFTransport_BlocksLoopbackDial exercises the connect-time classification
// directly: the transport resolves the host, classifies the IP, and refuses to
// dial when the resolved address is forbidden — the core DNS-rebinding defense.
func TestSSRFTransport_BlocksLoopbackDial(t *testing.T) {
	tr := newSSRFSafeTransport()
	t.Cleanup(tr.CloseIdleConnections)
	require.NotNil(t, tr.DialContext)

	// Dial directly to exercise connect-time policy for both ordinary IPv4
	// and mapped literals independently of URL syntax validation.
	for _, addr := range []string{"127.0.0.1:80", "[::ffff:127.0.0.1]:80", "[::ffff:7f00:1]:80"} {
		t.Run(addr, func(t *testing.T) {
			_, err := tr.DialContext(context.Background(), "tcp", addr)
			require.Error(t, err)
			var policyErr *fetchPolicyError
			assert.ErrorAs(t, err, &policyErr)
			assert.Contains(t, err.Error(), "loopback")
		})
	}
}

// TestSSRFTransport_IgnoresProxyEnvironment pins that a configured proxy cannot
// carry a request past the connect-time check. Through a proxy the transport
// dials only the proxy's address, so a proxy would forward requests to blocked
// hosts; the transport therefore never uses one.
func TestSSRFTransport_IgnoresProxyEnvironment(t *testing.T) {
	var proxied atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		_, _ = io.WriteString(w, "instance metadata")
	}))
	t.Cleanup(proxy.Close)
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		t.Setenv(name, proxy.URL)
	}

	tr := newSSRFSafeTransport()
	t.Cleanup(tr.CloseIdleConnections)
	require.Nil(t, tr.Proxy, "net/http caches the proxy environment once per process, so check the field too")

	// Let the loopback proxy itself be dialed, as a proxy on a public address
	// would be, so only the missing proxy setting keeps the request away from it.
	guarded := tr.DialContext
	var dialed []string
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		if addr == proxy.Listener.Addr().String() {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		return guarded(ctx, network, addr)
	}

	resp, err := (&http.Client{Transport: tr}).Get("http://169.254.169.254/latest/meta-data/")
	if resp != nil {
		resp.Body.Close()
	}
	require.Error(t, err)
	var policyErr *fetchPolicyError
	assert.ErrorAs(t, err, &policyErr)
	assert.Contains(t, err.Error(), "link-local")
	assert.Equal(t, []string{"169.254.169.254:80"}, dialed)
	assert.Zero(t, proxied.Load(), "the proxy must not receive the request")
}

func TestSSRFTransport_BlocksLinkLocalDial(t *testing.T) {
	tr := newSSRFSafeTransport()
	_, err := tr.DialContext(context.Background(), "tcp", "169.254.169.254:80")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "link-local")
}

// TestFetchAndIndex_SSRFTransportBlocksLoopback verifies the wiring end-to-end:
// with the real (non-disabled) transport, a loopback httptest URL is rejected at
// connect time rather than fetched.
func TestFetchAndIndex_SSRFTransportBlocksLoopback(t *testing.T) {
	ts := newPlainTextServer(t, "secret internal data")

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url":    ts.URL,
		"source": "ssrf-block",
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "Failed to fetch")
}
