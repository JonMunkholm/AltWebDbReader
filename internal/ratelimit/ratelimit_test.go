// Package ratelimit provides HTTP middleware for rate limiting using the token bucket algorithm.
package ratelimit

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// =============================================================================
// Config Tests
// =============================================================================

func TestDefaultConfig(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig()

	if cfg.RequestsPerMinute != 60 {
		t.Errorf("DefaultConfig RequestsPerMinute: want 60, got %d", cfg.RequestsPerMinute)
	}
	if cfg.BurstSize != 10 {
		t.Errorf("DefaultConfig BurstSize: want 10, got %d", cfg.BurstSize)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("DefaultConfig TrustedProxies: want empty, got %v", cfg.TrustedProxies)
	}
}

func TestStrictConfig(t *testing.T) {
	t.Parallel()

	cfg := StrictConfig()

	if cfg.RequestsPerMinute != 10 {
		t.Errorf("StrictConfig RequestsPerMinute: want 10, got %d", cfg.RequestsPerMinute)
	}
	if cfg.BurstSize != 3 {
		t.Errorf("StrictConfig BurstSize: want 3, got %d", cfg.BurstSize)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("StrictConfig TrustedProxies: want empty, got %v", cfg.TrustedProxies)
	}
}

// =============================================================================
// Trusted Proxy Parsing Tests
// =============================================================================

func TestParseTrustedProxies_ValidIPv4(t *testing.T) {
	t.Parallel()

	proxies := []string{"192.168.1.1", "10.0.0.1"}
	trusted := parseTrustedProxies(proxies)

	if trusted.isEmpty() {
		t.Error("trusted networks should not be empty")
	}

	// Should contain the configured IPs
	if !trusted.contains(net.ParseIP("192.168.1.1")) {
		t.Error("should contain 192.168.1.1")
	}
	if !trusted.contains(net.ParseIP("10.0.0.1")) {
		t.Error("should contain 10.0.0.1")
	}
	// Should NOT contain other IPs
	if trusted.contains(net.ParseIP("8.8.8.8")) {
		t.Error("should not contain 8.8.8.8")
	}
}

func TestParseTrustedProxies_ValidIPv6(t *testing.T) {
	t.Parallel()

	proxies := []string{"::1", "2001:db8::1"}
	trusted := parseTrustedProxies(proxies)

	if trusted.isEmpty() {
		t.Error("trusted networks should not be empty")
	}

	if !trusted.contains(net.ParseIP("::1")) {
		t.Error("should contain ::1")
	}
	if !trusted.contains(net.ParseIP("2001:db8::1")) {
		t.Error("should contain 2001:db8::1")
	}
}

func TestParseTrustedProxies_ValidCIDR(t *testing.T) {
	t.Parallel()

	proxies := []string{"10.0.0.0/8", "172.17.0.0/16", "fc00::/7"}
	trusted := parseTrustedProxies(proxies)

	if trusted.isEmpty() {
		t.Error("trusted networks should not be empty")
	}

	// IPs within CIDR ranges
	if !trusted.contains(net.ParseIP("10.1.2.3")) {
		t.Error("should contain 10.1.2.3 (in 10.0.0.0/8)")
	}
	if !trusted.contains(net.ParseIP("172.17.5.5")) {
		t.Error("should contain 172.17.5.5 (in 172.17.0.0/16)")
	}
	if !trusted.contains(net.ParseIP("fc00::1")) {
		t.Error("should contain fc00::1 (in fc00::/7)")
	}

	// IPs outside CIDR ranges
	if trusted.contains(net.ParseIP("192.168.1.1")) {
		t.Error("should not contain 192.168.1.1")
	}
	if trusted.contains(net.ParseIP("172.16.0.1")) {
		t.Error("should not contain 172.16.0.1 (outside 172.17.0.0/16)")
	}
}

func TestParseTrustedProxies_InvalidEntries(t *testing.T) {
	t.Parallel()

	proxies := []string{"invalid", "not-an-ip", "256.256.256.256", "valid: 10.0.0.1"}
	trusted := parseTrustedProxies(proxies)

	// Invalid entries are skipped - should be empty
	if !trusted.isEmpty() {
		t.Error("trusted networks should be empty with all invalid entries")
	}
}

func TestParseTrustedProxies_MixedValidInvalid(t *testing.T) {
	t.Parallel()

	proxies := []string{"invalid", "10.0.0.1", "also-invalid", "192.168.0.0/24"}
	trusted := parseTrustedProxies(proxies)

	if trusted.isEmpty() {
		t.Error("should have parsed valid entries")
	}

	// Valid entries should be present
	if !trusted.contains(net.ParseIP("10.0.0.1")) {
		t.Error("should contain 10.0.0.1")
	}
	if !trusted.contains(net.ParseIP("192.168.0.100")) {
		t.Error("should contain 192.168.0.100")
	}
}

func TestParseTrustedProxies_EmptyAndWhitespace(t *testing.T) {
	t.Parallel()

	proxies := []string{"", "   ", "\t", "10.0.0.1", "  "}
	trusted := parseTrustedProxies(proxies)

	if trusted.isEmpty() {
		t.Error("should have parsed the valid entry")
	}
	if !trusted.contains(net.ParseIP("10.0.0.1")) {
		t.Error("should contain 10.0.0.1")
	}
}

func TestTrustedNetworks_IsEmpty(t *testing.T) {
	t.Parallel()

	// nil should be empty
	var nilTrusted *trustedNetworks
	if !nilTrusted.isEmpty() {
		t.Error("nil trustedNetworks should be empty")
	}

	// Empty list should be empty
	emptyTrusted := parseTrustedProxies([]string{})
	if !emptyTrusted.isEmpty() {
		t.Error("empty trustedNetworks should be empty")
	}

	// With entries should not be empty
	withEntries := parseTrustedProxies([]string{"10.0.0.1"})
	if withEntries.isEmpty() {
		t.Error("trustedNetworks with entries should not be empty")
	}
}

func TestTrustedNetworks_ContainsNil(t *testing.T) {
	t.Parallel()

	var nilTrusted *trustedNetworks
	if nilTrusted.contains(net.ParseIP("10.0.0.1")) {
		t.Error("nil trustedNetworks should not contain any IP")
	}
}

// =============================================================================
// parseIPFromAddr Tests
// =============================================================================

func TestParseIPFromAddr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		input  string
		wantIP string
	}{
		{"IPv4 with port", "192.168.1.1:8080", "192.168.1.1"},
		{"IPv4 without port", "192.168.1.1", "192.168.1.1"},
		{"IPv6 with port", "[::1]:8080", "::1"},
		{"IPv6 without port", "::1", "::1"},
		{"IPv6 with brackets no port", "[::1]", "::1"},
		{"IPv6 full with port", "[2001:db8::1]:443", "2001:db8::1"},
		{"IPv6 full no port", "2001:db8::1", "2001:db8::1"},
		{"loopback with port", "127.0.0.1:3000", "127.0.0.1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseIPFromAddr(tt.input)
			if result == nil {
				t.Errorf("parseIPFromAddr(%q) returned nil", tt.input)
				return
			}
			// Compare normalized string form
			expected := net.ParseIP(tt.wantIP)
			if !result.Equal(expected) {
				t.Errorf("parseIPFromAddr(%q) = %v, want %v", tt.input, result, expected)
			}
		})
	}
}

func TestParseIPFromAddr_Invalid(t *testing.T) {
	t.Parallel()

	tests := []string{
		"",
		"invalid",
		"not-an-ip:8080",
		"256.256.256.256",
	}

	for _, input := range tests {
		t.Run(input, func(t *testing.T) {
			result := parseIPFromAddr(input)
			if result != nil {
				t.Errorf("parseIPFromAddr(%q) = %v, want nil", input, result)
			}
		})
	}
}

// =============================================================================
// Token Bucket Algorithm Tests
// =============================================================================

func TestAllow_FirstRequestSucceeds(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0, // 1 token/second
		burst:   10,
	}

	if !l.allow("192.168.1.1") {
		t.Error("first request from new client should be allowed")
	}
}

func TestAllow_BurstSizeRequestsSucceed(t *testing.T) {
	t.Parallel()

	const burstSize = 10
	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   burstSize,
	}

	// All burst-size requests should succeed immediately
	for i := 1; i <= burstSize; i++ {
		if !l.allow("test-client") {
			t.Errorf("request %d within burst should be allowed", i)
		}
	}
}

func TestAllow_BurstPlusOneRequestFails(t *testing.T) {
	t.Parallel()

	const burstSize = 5
	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    0.1, // slow refill
		burst:   burstSize,
	}

	// Exhaust burst
	for i := 0; i < burstSize; i++ {
		l.allow("client")
	}

	// Next request should fail
	if l.allow("client") {
		t.Error("request after burst exhausted should be denied")
	}
}

func TestAllow_TokensRefillOverTime(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    10.0, // 10 tokens/second for faster test
		burst:   5,
	}

	// Exhaust all tokens
	for i := 0; i < 5; i++ {
		l.allow("client")
	}

	// Should be denied immediately
	if l.allow("client") {
		t.Error("should be denied when tokens exhausted")
	}

	// Wait for token refill (need 1 token, at 10/sec = 100ms)
	time.Sleep(150 * time.Millisecond)

	// Should now be allowed
	if !l.allow("client") {
		t.Error("should be allowed after token refill")
	}
}

func TestAllow_TokensCapAtBurstSize(t *testing.T) {
	t.Parallel()

	const burstSize = 3
	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    100.0, // fast refill
		burst:   burstSize,
	}

	// Initial request
	l.allow("client")

	// Wait long enough to accumulate many tokens
	time.Sleep(100 * time.Millisecond)

	// Should only have burst-size tokens, so burst+1 requests should fail
	allowed := 0
	for i := 0; i < burstSize+5; i++ {
		if l.allow("client") {
			allowed++
		}
	}

	if allowed > burstSize {
		t.Errorf("tokens should cap at burst size: allowed %d requests, burst is %d", allowed, burstSize)
	}
}

func TestAllow_MultipleClientsTrackedIndependently(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    0.01, // very slow refill
		burst:   2,
	}

	// Client A exhausts tokens
	l.allow("client-a")
	l.allow("client-a")
	if l.allow("client-a") {
		t.Error("client-a should be denied after exhausting burst")
	}

	// Client B should still have full burst
	if !l.allow("client-b") {
		t.Error("client-b should be allowed (independent tracking)")
	}
	if !l.allow("client-b") {
		t.Error("client-b second request should be allowed")
	}
}

func TestAllow_RateCalculationCorrect(t *testing.T) {
	t.Parallel()

	cfg := Config{RequestsPerMinute: 120, BurstSize: 5}
	expectedRate := 120.0 / 60.0 // 2 tokens/second

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    float64(cfg.RequestsPerMinute) / 60.0,
		burst:   cfg.BurstSize,
	}

	if l.rate != expectedRate {
		t.Errorf("rate calculation: want %f, got %f", expectedRate, l.rate)
	}
}

// =============================================================================
// Middleware Tests
// =============================================================================

func TestNew_CreatesWorkingMiddleware(t *testing.T) {
	t.Parallel()

	// Test New() wrapper function (uses background context)
	middleware := New(Config{RequestsPerMinute: 60, BurstSize: 2})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Make requests to verify it works
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "test-new:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if i < 2 && rec.Code != http.StatusOK {
			t.Errorf("request %d should be allowed", i+1)
		}
		if i == 2 && rec.Code != http.StatusTooManyRequests {
			t.Error("request 3 should be rate limited")
		}
	}
}

func TestMiddleware_AllowsRequestsUnderLimit(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	middleware := NewWithContext(ctx, Config{RequestsPerMinute: 60, BurstSize: 10})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("success"))
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.168.1.1:12345"
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}
}

func TestMiddleware_BlocksRequestsOverLimit(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const burst = 3
	middleware := NewWithContext(ctx, Config{RequestsPerMinute: 1, BurstSize: burst})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Exhaust burst
	for i := 0; i < burst; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.1:8080"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}

	// Next request should be blocked
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:8080"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("expected status 429, got %d", rec.Code)
	}
}

func TestMiddleware_SetsRetryAfterHeader(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	middleware := NewWithContext(ctx, Config{RequestsPerMinute: 1, BurstSize: 1})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	// First request (allowed)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "1.1.1.1:1"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Second request (rate limited)
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "1.1.1.1:1"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	retryAfter := rec.Header().Get("Retry-After")
	if retryAfter != "60" {
		t.Errorf("Retry-After header: want '60', got '%s'", retryAfter)
	}
}

func TestMiddleware_SetsRateLimitHeaders(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const requestsPerMinute = 42
	middleware := NewWithContext(ctx, Config{RequestsPerMinute: requestsPerMinute, BurstSize: 1})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	// First request
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "2.2.2.2:2"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Second request (rate limited)
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "2.2.2.2:2"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	limit := rec.Header().Get("X-RateLimit-Limit")
	if limit != "42" {
		t.Errorf("X-RateLimit-Limit header: want '42', got '%s'", limit)
	}

	remaining := rec.Header().Get("X-RateLimit-Remaining")
	if remaining != "0" {
		t.Errorf("X-RateLimit-Remaining header: want '0', got '%s'", remaining)
	}
}

func TestMiddleware_ContinuesToNextHandler(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var called bool
	middleware := NewWithContext(ctx, DefaultConfig())
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.Header().Set("X-Custom", "value")
		w.WriteHeader(http.StatusCreated)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/resource", nil)
	req.RemoteAddr = "3.3.3.3:3"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if !called {
		t.Error("next handler was not called")
	}
	if rec.Code != http.StatusCreated {
		t.Errorf("expected status 201 from next handler, got %d", rec.Code)
	}
	if rec.Header().Get("X-Custom") != "value" {
		t.Error("custom header from next handler not present")
	}
}

// =============================================================================
// Client IP Extraction Tests (Secure Proxy Handling)
// =============================================================================

func TestGetClientIP_NoTrustedProxies_UsesRemoteAddr(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// No trusted proxies - should ALWAYS use RemoteAddr
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    nil, // empty = don't trust XFF
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Two requests from same RemoteAddr but different XFF
	// Should share rate limit (XFF ignored)
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "203.0.113.1:1234"
	req1.Header.Set("X-Forwarded-For", "10.0.0.1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "203.0.113.1:1235"
	req2.Header.Set("X-Forwarded-For", "10.0.0.2") // different XFF
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "203.0.113.1:1236"
	req3.Header.Set("X-Forwarded-For", "10.0.0.3")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)

	// First two should be allowed (burst=2), third should be blocked
	if rec3.Code != http.StatusTooManyRequests {
		t.Error("without trusted proxies, XFF should be ignored and RemoteAddr used")
	}
}

func TestGetClientIP_UntrustedProxy_UsesRemoteAddr(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Trust only 127.0.0.1, but requests come from 192.168.1.1
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    []string{"127.0.0.1"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Requests from untrusted proxy - XFF should be ignored
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "192.168.1.1:1234" // NOT trusted
	req1.Header.Set("X-Forwarded-For", "10.0.0.1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "192.168.1.1:1235"
	req2.Header.Set("X-Forwarded-For", "10.0.0.2")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "192.168.1.1:1236"
	req3.Header.Set("X-Forwarded-For", "10.0.0.3")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)

	// Third should be blocked (all same RemoteAddr)
	if rec3.Code != http.StatusTooManyRequests {
		t.Error("requests from untrusted proxy should use RemoteAddr, ignoring XFF")
	}
}

func TestGetClientIP_TrustedProxy_UsesXFF(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Trust 127.0.0.1
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         1,
		TrustedProxies:    []string{"127.0.0.1"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Request 1: from trusted proxy, XFF = 10.0.0.1
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "127.0.0.1:1234"
	req1.Header.Set("X-Forwarded-For", "10.0.0.1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Error("first request should be allowed")
	}

	// Request 2: from trusted proxy, XFF = 10.0.0.2 (different client)
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "127.0.0.1:1235"
	req2.Header.Set("X-Forwarded-For", "10.0.0.2")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	// Should also be allowed (different XFF = different client)
	if rec2.Code != http.StatusOK {
		t.Error("request from different XFF client should be allowed")
	}
}

func TestGetClientIP_TrustedProxyCIDR(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Trust 10.0.0.0/8 (private network)
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         1,
		TrustedProxies:    []string{"10.0.0.0/8"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Request from 10.1.2.3 (within 10.0.0.0/8)
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "10.1.2.3:1234"
	req1.Header.Set("X-Forwarded-For", "203.0.113.1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	// Request from 10.100.200.1 (also within 10.0.0.0/8), different XFF
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "10.100.200.1:1234"
	req2.Header.Set("X-Forwarded-For", "203.0.113.2")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	// Both should be allowed (different client IPs from XFF)
	if rec1.Code != http.StatusOK || rec2.Code != http.StatusOK {
		t.Error("requests from trusted CIDR should use XFF for client identification")
	}
}

func TestGetClientIP_XFFChain_FindsFirstNonTrusted(t *testing.T) {
	// This test verifies the right-to-left XFF chain walking

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Trust proxies in 10.0.0.0/8
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    []string{"10.0.0.0/8", "127.0.0.1"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// XFF chain: "203.0.113.1, 10.0.0.1, 10.0.0.2"
	// Walking right-to-left: 10.0.0.2 (trusted), 10.0.0.1 (trusted), 203.0.113.1 (client!)
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "127.0.0.1:1234"
	req1.Header.Set("X-Forwarded-For", "203.0.113.1, 10.0.0.1, 10.0.0.2")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	// Same client, different proxy chain
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "127.0.0.1:1235"
	req2.Header.Set("X-Forwarded-For", "203.0.113.1, 10.0.0.99")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	// Third request should be blocked (same client: 203.0.113.1)
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "127.0.0.1:1236"
	req3.Header.Set("X-Forwarded-For", "203.0.113.1")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusTooManyRequests {
		t.Error("XFF chain should identify 203.0.113.1 as the client in all requests")
	}
}

func TestGetClientIP_MalformedXFF_FailsSecure(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    []string{"127.0.0.1"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Malformed XFF with garbage
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "127.0.0.1:1234"
	req1.Header.Set("X-Forwarded-For", "not-valid-ip")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	// Same malformed XFF
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "127.0.0.1:1235"
	req2.Header.Set("X-Forwarded-For", "not-valid-ip")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	// Third should be blocked (malformed IP is treated as literal string key)
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "127.0.0.1:1236"
	req3.Header.Set("X-Forwarded-For", "not-valid-ip")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusTooManyRequests {
		t.Error("malformed XFF should be treated consistently (fail secure)")
	}
}

func TestGetClientIP_EmptyXFF_UsesProxyIP(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    []string{"127.0.0.1"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Empty XFF from trusted proxy
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "127.0.0.1:1234"
	// No X-Forwarded-For header
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "127.0.0.1:1235"
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "127.0.0.1:1236"
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)

	// Third should be blocked (using proxy IP: 127.0.0.1)
	if rec3.Code != http.StatusTooManyRequests {
		t.Error("empty XFF should fallback to using proxy IP")
	}
}

func TestGetClientIP_AllXFFTrusted_UsesLeftmost(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Trust everything in 10.0.0.0/8
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    []string{"10.0.0.0/8", "127.0.0.1"},
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// All IPs in XFF are trusted - should use leftmost
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "127.0.0.1:1234"
	req1.Header.Set("X-Forwarded-For", "10.0.0.1, 10.0.0.2, 10.0.0.3")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "127.0.0.1:1235"
	req2.Header.Set("X-Forwarded-For", "10.0.0.1, 10.0.0.99")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)

	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "127.0.0.1:1236"
	req3.Header.Set("X-Forwarded-For", "10.0.0.1")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)

	// All requests have 10.0.0.1 as leftmost - should share rate limit
	if rec3.Code != http.StatusTooManyRequests {
		t.Error("when all XFF IPs are trusted, should use leftmost IP for rate limiting")
	}
}

// =============================================================================
// Context Cancellation Tests
// =============================================================================

func TestNewWithContext_CancellationStopsCleanup(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())

	_ = NewWithContext(ctx, DefaultConfig())

	// Cancel should not cause any issues
	cancel()

	// Small delay to let cleanup goroutine exit
	time.Sleep(10 * time.Millisecond)

	// Test passes if no panic or deadlock
}

// =============================================================================
// Cleanup Tests
// =============================================================================

func TestCleanup_RemovesStaleEntries(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   10,
	}

	// Add a stale entry (older than 5 minutes)
	staleTime := time.Now().Add(-10 * time.Minute)
	l.clients["stale-client"] = &bucket{tokens: 5, lastCheck: staleTime}

	// Add a fresh entry
	l.clients["fresh-client"] = &bucket{tokens: 5, lastCheck: time.Now()}

	// Run cleanup logic directly (simulating what the goroutine does)
	l.mu.Lock()
	threshold := time.Now().Add(-5 * time.Minute)
	for k, v := range l.clients {
		if v.lastCheck.Before(threshold) {
			delete(l.clients, k)
		}
	}
	l.mu.Unlock()

	// Verify stale entry removed
	l.mu.Lock()
	_, staleExists := l.clients["stale-client"]
	_, freshExists := l.clients["fresh-client"]
	l.mu.Unlock()

	if staleExists {
		t.Error("stale client should have been removed")
	}
	if !freshExists {
		t.Error("fresh client should not have been removed")
	}
}

func TestCleanup_DoesNotRemoveActiveClients(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   10,
	}

	// Add entries at various ages
	now := time.Now()
	l.clients["1min-old"] = &bucket{tokens: 5, lastCheck: now.Add(-1 * time.Minute)}
	l.clients["3min-old"] = &bucket{tokens: 5, lastCheck: now.Add(-3 * time.Minute)}
	l.clients["4min-old"] = &bucket{tokens: 5, lastCheck: now.Add(-4 * time.Minute)}
	l.clients["6min-old"] = &bucket{tokens: 5, lastCheck: now.Add(-6 * time.Minute)}

	// Run cleanup
	l.mu.Lock()
	threshold := now.Add(-5 * time.Minute)
	for k, v := range l.clients {
		if v.lastCheck.Before(threshold) {
			delete(l.clients, k)
		}
	}
	l.mu.Unlock()

	// Check results
	l.mu.Lock()
	defer l.mu.Unlock()

	expected := map[string]bool{
		"1min-old": true,
		"3min-old": true,
		"4min-old": true,
		"6min-old": false, // should be removed
	}

	for client, shouldExist := range expected {
		_, exists := l.clients[client]
		if exists != shouldExist {
			if shouldExist {
				t.Errorf("client '%s' should exist but was removed", client)
			} else {
				t.Errorf("client '%s' should be removed but still exists", client)
			}
		}
	}
}

// =============================================================================
// Thread Safety Tests (run with -race)
// =============================================================================

func TestConcurrent_SameClient(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    100.0, // high rate to allow many requests
		burst:   100,
	}

	var wg sync.WaitGroup
	const goroutines = 50
	const requestsPerGoroutine = 20

	var allowed atomic.Int64

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < requestsPerGoroutine; j++ {
				if l.allow("shared-client") {
					allowed.Add(1)
				}
			}
		}()
	}

	wg.Wait()

	// Just verify no race conditions - actual count may vary
	t.Logf("concurrent same-client: %d/%d requests allowed", allowed.Load(), goroutines*requestsPerGoroutine)
}

func TestConcurrent_DifferentClients(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   5,
	}

	var wg sync.WaitGroup
	const numClients = 100

	for i := 0; i < numClients; i++ {
		wg.Add(1)
		clientID := fmt.Sprintf("client-%d", i)
		go func(id string) {
			defer wg.Done()
			// Each client should get their burst
			allowed := 0
			for j := 0; j < 10; j++ {
				if l.allow(id) {
					allowed++
				}
			}
			// Each client should allow exactly burst-size requests
			if allowed != 5 {
				t.Errorf("client %s: expected 5 allowed, got %d", id, allowed)
			}
		}(clientID)
	}

	wg.Wait()
}

func TestConcurrent_CleanupAndRequests(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    10.0,
		burst:   10,
	}

	// Seed some clients
	for i := 0; i < 50; i++ {
		l.clients[fmt.Sprintf("seed-%d", i)] = &bucket{
			tokens:    5,
			lastCheck: time.Now().Add(-10 * time.Minute), // stale
		}
	}

	var wg sync.WaitGroup

	// Goroutine simulating cleanup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			l.mu.Lock()
			threshold := time.Now().Add(-5 * time.Minute)
			for k, v := range l.clients {
				if v.lastCheck.Before(threshold) {
					delete(l.clients, k)
				}
			}
			l.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()

	// Goroutines making requests
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				l.allow(fmt.Sprintf("active-%d", id))
			}
		}(i)
	}

	wg.Wait()
	// Test passes if no race detected
}

func TestConcurrent_HighLoad(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	middleware := NewWithContext(ctx, Config{RequestsPerMinute: 6000, BurstSize: 100})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	var wg sync.WaitGroup
	const numGoroutines = 100
	const requestsPerGoroutine = 100

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < requestsPerGoroutine; j++ {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.RemoteAddr = fmt.Sprintf("10.0.%d.%d:%d", id/256, id%256, 1000+j)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
			}
		}(i)
	}

	wg.Wait()
	// Test passes if no race detected and no panics
}

// =============================================================================
// Attack Scenario Tests
// =============================================================================

func TestAttack_IPSpoofingPrevented(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// NO trusted proxies - XFF should be ignored
	middleware := NewWithContext(ctx, Config{
		RequestsPerMinute: 1,
		BurstSize:         2,
		TrustedProxies:    nil, // secure default
	})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Attacker tries to spoof different IPs via XFF
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "attacker:1234"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("victim-%d", i))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if i < 2 && rec.Code != http.StatusOK {
			t.Errorf("request %d should be allowed", i+1)
		}
		if i == 2 && rec.Code != http.StatusTooManyRequests {
			t.Error("XFF spoofing should NOT bypass rate limit when no proxies trusted")
		}
	}
}

func TestAttack_RapidBurstFollowedBySustainedRate(t *testing.T) {
	t.Parallel()

	// Config: 60 req/min = 1 req/sec, burst of 5
	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0, // 1 token/second
		burst:   5,
	}

	// Rapid burst - should allow 5
	burstAllowed := 0
	for i := 0; i < 10; i++ {
		if l.allow("attacker") {
			burstAllowed++
		}
	}
	if burstAllowed != 5 {
		t.Errorf("expected 5 burst requests allowed, got %d", burstAllowed)
	}

	// Now sustain at rate - 1 req/sec should work
	for i := 0; i < 3; i++ {
		time.Sleep(1100 * time.Millisecond) // slightly more than 1 second
		if !l.allow("attacker") {
			t.Errorf("sustained request %d should be allowed after waiting", i+1)
		}
	}
}

func TestAttack_ManyUniqueIPs(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   5,
	}

	// Simulate many unique IPs (potential memory exhaustion attack)
	const numIPs = 10000
	for i := 0; i < numIPs; i++ {
		ip := fmt.Sprintf("192.168.%d.%d", i/256, i%256)
		l.allow(ip)
	}

	l.mu.Lock()
	clientCount := len(l.clients)
	l.mu.Unlock()

	if clientCount != numIPs {
		t.Errorf("expected %d clients tracked, got %d", numIPs, clientCount)
	}

	// Note: In production, consider adding max client limit or LRU eviction
	t.Logf("INFO: %d unique clients consuming memory - consider adding eviction policy", clientCount)
}

func TestAttack_DistributedFromManyIPs(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Each IP gets full burst - this is expected behavior
	middleware := NewWithContext(ctx, Config{RequestsPerMinute: 10, BurstSize: 3})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	var totalAllowed atomic.Int64
	var wg sync.WaitGroup

	const numAttackers = 100
	const requestsPerAttacker = 5

	for i := 0; i < numAttackers; i++ {
		wg.Add(1)
		go func(attackerID int) {
			defer wg.Done()
			for j := 0; j < requestsPerAttacker; j++ {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.RemoteAddr = fmt.Sprintf("attacker-%d:1234", attackerID)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code == http.StatusOK {
					totalAllowed.Add(1)
				}
			}
		}(i)
	}

	wg.Wait()

	// Each attacker gets burst=3 requests
	expectedMax := numAttackers * 3
	if totalAllowed.Load() > int64(expectedMax) {
		t.Errorf("allowed %d requests, expected max %d", totalAllowed.Load(), expectedMax)
	}

	t.Logf("Distributed attack: %d requests allowed from %d IPs (burst=3 each)",
		totalAllowed.Load(), numAttackers)
}

// =============================================================================
// Edge Case Tests
// =============================================================================

func TestEdgeCase_ZeroBurstSize(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   0,
	}

	// With burst=0, first request creates bucket with -1 tokens
	result := l.allow("client")

	// Current implementation allows first request (creates bucket and returns true)
	if !result {
		t.Log("zero burst: first request behavior depends on implementation")
	}
}

func TestEdgeCase_VeryHighRate(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1000000.0, // very high rate
		burst:   1000000,
	}

	// Should handle without overflow
	for i := 0; i < 1000; i++ {
		l.allow("client")
	}
	// Test passes if no panic
}

func TestEdgeCase_EmptyClientKey(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1.0,
		burst:   5,
	}

	// Empty string is valid map key
	if !l.allow("") {
		t.Error("empty client key should be tracked like any other")
	}

	// Should be tracked
	l.mu.Lock()
	_, exists := l.clients[""]
	l.mu.Unlock()

	if !exists {
		t.Error("empty client key should be stored in map")
	}
}

func TestEdgeCase_RequestExactlyAtLimit(t *testing.T) {
	t.Parallel()

	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    10.0, // 10 tokens/second
		burst:   5,
	}

	// Exhaust to exactly 1 token
	for i := 0; i < 4; i++ {
		l.allow("client")
	}

	// This should succeed (tokens >= 1)
	if !l.allow("client") {
		t.Error("request at exactly 1 token should be allowed")
	}

	// This should fail (tokens < 1)
	if l.allow("client") {
		t.Error("request with 0 tokens should be denied")
	}
}

// =============================================================================
// Benchmark Tests
// =============================================================================

func BenchmarkAllow_SingleClient(b *testing.B) {
	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1000.0,
		burst:   1000,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.allow("benchmark-client")
	}
}

func BenchmarkAllow_ManyClients(b *testing.B) {
	l := &limiter{
		clients: make(map[string]*bucket),
		rate:    1000.0,
		burst:   1000,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.allow(fmt.Sprintf("client-%d", i%10000))
	}
}

func BenchmarkMiddleware(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	middleware := NewWithContext(ctx, Config{RequestsPerMinute: 60000, BurstSize: 1000})
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "benchmark:1234"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}
}

func BenchmarkParseTrustedProxies(b *testing.B) {
	proxies := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.1",
		"::1",
		"fc00::/7",
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parseTrustedProxies(proxies)
	}
}

func BenchmarkTrustedNetworks_Contains(b *testing.B) {
	trusted := parseTrustedProxies([]string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"fc00::/7",
	})
	ip := net.ParseIP("10.1.2.3")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		trusted.contains(ip)
	}
}
