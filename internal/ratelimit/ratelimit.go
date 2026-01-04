// Package ratelimit provides HTTP middleware for rate limiting using the token bucket algorithm.
//
// The token bucket algorithm is simple and effective: each client has a "bucket" that
// refills at a configured rate (e.g., 60 requests per minute = 1 token/second). Each
// request costs 1 token. If the bucket is empty, the request is rejected.
// Clients with bursty traffic can exceed the average rate briefly (controlled by BurstSize).
//
// Features:
// - Per-IP rate limiting (prevents single client from overwhelming the server)
// - Support for trusted proxies (extracts real client IP from X-Forwarded-For)
// - Memory-efficient (stale clients are periodically cleaned up)
// - Graceful shutdown support (cleanup goroutine can be cancelled)
// - Detailed error responses (429 Too Many Requests with Retry-After header)
//
// Typical usage:
//   - Global rate limit: 60 requests/min with burst of 10 (DefaultConfig)
//   - LLM endpoint: 10 requests/min with burst of 3 (StrictConfig)
//
// Trusted Proxies:
// By default, X-Forwarded-For is never trusted (secure default). To enable X-Forwarded-For
// processing, you must explicitly list trusted proxy IPs/CIDR ranges. This prevents
// attackers from spoofing their IP by adding fake X-Forwarded-For headers.
//
// Example: Behind a local nginx reverse proxy:
//
//	cfg := ratelimit.DefaultConfig()
//	cfg.TrustedProxies = []string{"127.0.0.1", "::1"}
//	middleware := ratelimit.New(cfg)
//
// Configuration sources:
// - DefaultConfig(): General API endpoints (60 req/min, burst 10)
// - StrictConfig(): Expensive endpoints like LLM (10 req/min, burst 3)
// - Custom: Create a Config struct directly for custom limits
//
// Response headers when rate limited:
// - HTTP 429 Too Many Requests
// - X-RateLimit-Limit: The rate limit (requests per minute)
// - X-RateLimit-Remaining: 0 (no more capacity)
// - Retry-After: 60 (suggested wait time in seconds)
package ratelimit

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config holds rate limiter settings.
// Use DefaultConfig() for general endpoints, StrictConfig() for expensive endpoints,
// or create a custom Config for specific requirements.
type Config struct {
	// RequestsPerMinute is the rate limit in requests per minute.
	// The rate is internally converted to tokens/second.
	// Example: 60 requests/min = 1 token/second.
	RequestsPerMinute int

	// BurstSize allows temporary bursts above the rate limit.
	// It controls how many requests can be made in rapid succession.
	// Example: 60 req/min with burst of 10 allows 10 fast requests, then throttles.
	// A burst bucket is created per unique client IP.
	BurstSize int

	// TrustedProxies is a list of trusted proxy IP addresses or CIDR ranges.
	// Only requests directly from these addresses will have their X-Forwarded-For
	// headers trusted for client IP extraction.
	// If empty, X-Forwarded-For is NEVER trusted (secure by default).
	//
	// This prevents IP spoofing: attackers cannot add fake X-Forwarded-For headers
	// unless the request actually comes through a trusted proxy.
	//
	// IP Address Examples:
	//   - "10.0.0.1"         - single IPv4 address
	//   - "10.0.0.0/8"       - IPv4 CIDR range (10.0.0.0 to 10.255.255.255)
	//   - "::1"              - single IPv6 address (localhost)
	//   - "fc00::/7"         - IPv6 CIDR range (unique local)
	//   - "172.17.0.0/16"    - Docker default bridge network
	//
	// Common configurations:
	//   - Behind nginx on same host: []string{"127.0.0.1", "::1"}
	//   - Behind Docker reverse proxy: []string{"172.17.0.0/16"}
	//   - Behind Cloudflare: []string{} then add their IP ranges (see https://www.cloudflare.com/ips/)
	//   - Behind AWS ELB: []string{} then add VPC CIDR (e.g., "10.0.0.0/8")
	TrustedProxies []string

	// MaxClients limits the number of tracked client IPs to prevent memory exhaustion.
	// When the limit is reached, a random existing entry is evicted to make room.
	// Set to 0 to disable the limit (not recommended for public-facing services).
	// Default: 100,000 clients (~4MB memory).
	MaxClients int
}

// DefaultMaxClients is the default maximum number of tracked client IPs.
const DefaultMaxClients = 100000

// DefaultConfig returns settings suitable for general API endpoints.
// Rate limit: 60 requests per minute with a burst of 10.
// This allows average load of 1 req/sec with occasional spikes.
func DefaultConfig() Config {
	return Config{
		RequestsPerMinute: 60,
		BurstSize:         10,
		MaxClients:        DefaultMaxClients,
		// TrustedProxies intentionally empty - secure by default
	}
}

// StrictConfig returns settings for expensive endpoints like LLM calls.
// Rate limit: 10 requests per minute with a burst of 3.
// This is 6x stricter than DefaultConfig to protect resource-intensive operations.
// Used for endpoints that consume significant server resources (API calls, computation).
func StrictConfig() Config {
	return Config{
		RequestsPerMinute: 10,
		BurstSize:         3,
		MaxClients:        DefaultMaxClients,
		// TrustedProxies intentionally empty - secure by default
	}
}

// trustedNetworks holds parsed CIDR networks for efficient IP lookups.
type trustedNetworks struct {
	networks []*net.IPNet
}

// parseTrustedProxies parses a list of IP addresses and CIDR ranges.
// Invalid entries are silently skipped to allow partial configuration.
func parseTrustedProxies(proxies []string) *trustedNetworks {
	t := &trustedNetworks{
		networks: make([]*net.IPNet, 0, len(proxies)),
	}

	for _, p := range proxies {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}

		// Try parsing as CIDR first
		_, network, err := net.ParseCIDR(p)
		if err == nil {
			t.networks = append(t.networks, network)
			continue
		}

		// Parse as single IP, convert to /32 or /128 CIDR
		ip := net.ParseIP(p)
		if ip == nil {
			continue // Invalid entry, skip
		}

		// Create a single-host CIDR
		bits := 32
		if ip.To4() == nil {
			bits = 128
		}
		t.networks = append(t.networks, &net.IPNet{
			IP:   ip,
			Mask: net.CIDRMask(bits, bits),
		})
	}

	return t
}

// contains checks if the given IP is within any trusted network.
func (t *trustedNetworks) contains(ip net.IP) bool {
	if t == nil || len(t.networks) == 0 {
		return false
	}
	for _, network := range t.networks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// isEmpty returns true if no trusted networks are configured.
func (t *trustedNetworks) isEmpty() bool {
	return t == nil || len(t.networks) == 0
}

type limiter struct {
	mu         sync.Mutex
	clients    map[string]*bucket
	rate       float64 // tokens per second
	burst      int
	maxClients int
	trusted    *trustedNetworks
	done       chan struct{} // signals cleanup goroutine to stop
}

type bucket struct {
	tokens    float64
	lastCheck time.Time
}

// cleanupThreshold defines how long a client bucket must be inactive
// before being removed from memory during periodic cleanup.
const cleanupThreshold = 5 * time.Minute

// New creates rate limiting middleware with the given configuration.
// The cleanup goroutine runs indefinitely until the process exits.
//
// For graceful shutdown support (e.g., in tests or service shutdown),
// use NewWithContext instead to pass a cancellable context.
//
// Usage:
//
//	cfg := ratelimit.DefaultConfig()
//	middleware := ratelimit.New(cfg)
//	router.Use(middleware)
func New(cfg Config) func(http.Handler) http.Handler {
	return NewWithContext(context.Background(), cfg)
}

// NewWithContext creates rate limiting middleware with context cancellation support.
// When ctx is cancelled, the cleanup goroutine stops gracefully, preventing goroutine leaks.
//
// This is useful in tests and graceful shutdown scenarios where you need to ensure
// all goroutines are cleaned up. In production, you can typically use New() instead.
//
// Usage:
//
//	ctx, cancel := context.WithCancel(context.Background())
//	defer cancel()
//	middleware := ratelimit.NewWithContext(ctx, ratelimit.DefaultConfig())
//	router.Use(middleware)
func NewWithContext(ctx context.Context, cfg Config) func(http.Handler) http.Handler {
	l := &limiter{
		clients:    make(map[string]*bucket),
		rate:       float64(cfg.RequestsPerMinute) / 60.0,
		burst:      cfg.BurstSize,
		maxClients: cfg.MaxClients,
		trusted:    parseTrustedProxies(cfg.TrustedProxies),
		done:       make(chan struct{}),
	}

	go l.cleanup(ctx)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := l.getClientIP(r)

			if !l.allow(ip) {
				w.Header().Set("Retry-After", "60")
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(cfg.RequestsPerMinute))
				w.Header().Set("X-RateLimit-Remaining", "0")
				http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	b, exists := l.clients[key]
	if !exists {
		// Evict a random entry if at capacity (prevents memory exhaustion)
		if l.maxClients > 0 && len(l.clients) >= l.maxClients {
			for k := range l.clients {
				delete(l.clients, k)
				break // Map iteration is random in Go; delete just one
			}
		}
		l.clients[key] = &bucket{tokens: float64(l.burst) - 1, lastCheck: now}
		return true
	}

	// Refill tokens based on elapsed time
	elapsed := now.Sub(b.lastCheck).Seconds()
	b.tokens += elapsed * l.rate
	if b.tokens > float64(l.burst) {
		b.tokens = float64(l.burst)
	}
	b.lastCheck = now

	if b.tokens < 1 {
		return false
	}

	b.tokens--
	return true
}

// cleanup removes stale client entries periodically.
// Stops when ctx is cancelled.
func (l *limiter) cleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.mu.Lock()
			threshold := time.Now().Add(-cleanupThreshold)
			for k, v := range l.clients {
				if v.lastCheck.Before(threshold) {
					delete(l.clients, k)
				}
			}
			l.mu.Unlock()
		}
	}
}

// getClientIP extracts the real client IP from the request.
//
// Security model:
//  1. If no trusted proxies configured: always use RemoteAddr (secure default)
//  2. If RemoteAddr is not from a trusted proxy: use RemoteAddr (don't trust XFF)
//  3. If RemoteAddr IS trusted: walk X-Forwarded-For from right to left,
//     returning the first IP that is NOT a trusted proxy
//
// This prevents attackers from spoofing their IP by:
//   - Ignoring XFF entirely when not behind a trusted proxy
//   - Only trusting the part of the XFF chain added by trusted infrastructure
func (l *limiter) getClientIP(r *http.Request) string {
	// Parse the direct connection IP
	remoteIP := parseIPFromAddr(r.RemoteAddr)
	if remoteIP == nil {
		// Fallback: return raw RemoteAddr if parsing fails
		return r.RemoteAddr
	}

	// Security check: only trust XFF if configured AND connection is from trusted proxy
	if l.trusted.isEmpty() || !l.trusted.contains(remoteIP) {
		return remoteIP.String()
	}

	// Connection is from a trusted proxy - examine X-Forwarded-For
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return remoteIP.String()
	}

	// Parse XFF chain: "client, proxy1, proxy2"
	// Walk from RIGHT to LEFT, finding the first non-trusted IP
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ipStr := strings.TrimSpace(parts[i])
		if ipStr == "" {
			continue
		}

		ip := net.ParseIP(ipStr)
		if ip == nil {
			// Malformed entry - treat as the client IP (fail secure)
			// Attacker can't bypass by sending garbage
			return ipStr
		}

		if !l.trusted.contains(ip) {
			// Found the real client IP
			return ip.String()
		}
		// This IP is trusted, continue walking left
	}

	// All IPs in XFF were trusted proxies - use the leftmost as client
	// (This shouldn't happen in normal operation but handles edge cases)
	if len(parts) > 0 {
		return strings.TrimSpace(parts[0])
	}

	return remoteIP.String()
}

// parseIPFromAddr extracts the IP from an address string.
// Handles formats: "ip", "ip:port", "[ipv6]", "[ipv6]:port"
func parseIPFromAddr(addr string) net.IP {
	// Try parsing as host:port first
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		return net.ParseIP(host)
	}

	// No port, try parsing directly
	// Handle IPv6 with brackets but no port: "[::1]"
	if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") {
		addr = addr[1 : len(addr)-1]
	}

	return net.ParseIP(addr)
}
