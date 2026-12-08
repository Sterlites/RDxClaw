package api

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// constantTimeEqual compares two strings in constant time to prevent timing attacks.
func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// --- API Key Authentication ---

// AuthMiddleware validates the API key from the Authorization header.
func AuthMiddleware(apiKey string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Public endpoints that don't require auth
		if r.URL.Path == "/v1/status" || r.URL.Path == "/health" || r.URL.Path == "/healthz" || r.URL.Path == "/ready" ||
			(r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/hooks/")) ||
			r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/css/") || strings.HasPrefix(r.URL.Path, "/js/") {
			next.ServeHTTP(w, r)
			return
		}

		if apiKey == "" {
			// No API key configured — for security, block all non-public requests
			writeError(w, http.StatusUnauthorized, "api_key_not_set", "API key is not configured on server. Please set RDXCLAW_SERVER_API_KEY or RDXCLAW_API_KEY.")
			return
		}

		// Try Authorization header first (constant-time comparison)
		authHeader := r.Header.Get("Authorization")
		authenticated := false

		if authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && constantTimeEqual(parts[1], apiKey) {
				authenticated = true
			}
		}

		// Fallback: check query parameter (required for SSE/EventSource which cannot set headers)
		if !authenticated {
			if qKey := r.URL.Query().Get("api_key"); qKey != "" && constantTimeEqual(qKey, apiKey) {
				authenticated = true
			}
		}

		if !authenticated {
			writeError(w, http.StatusUnauthorized, "invalid_api_key", "Valid API key required via Authorization header or api_key query parameter")
			return
		}

		next.ServeHTTP(w, r)
	})
}

// --- CORS ---

// CORSMiddleware adds CORS headers for browser-based clients.
func CORSMiddleware(origins []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		allowed := false
		for _, o := range origins {
			if o == "*" || o == origin {
				allowed = true
				break
			}
		}

		if allowed && origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Max-Age", "86400")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// --- Rate Limiting ---

// RateLimiter implements a simple per-IP token bucket rate limiter.
type RateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*bucket
	rate     int           // requests per window
	window   time.Duration // window duration
	cleanup  time.Duration // cleanup interval
	stopCh   chan struct{}
	stopOnce sync.Once
}

type bucket struct {
	tokens    int
	lastReset time.Time
}

// NewRateLimiter creates a rate limiter allowing `rate` requests per `window` per IP.
func NewRateLimiter(rate int, window time.Duration) *RateLimiter {
	rl := &RateLimiter{
		buckets: make(map[string]*bucket),
		rate:    rate,
		window:  window,
		cleanup: 5 * time.Minute,
		stopCh:  make(chan struct{}),
	}
	go rl.cleanupLoop()
	return rl
}

// Stop terminates the background cleanup goroutine cleanly.
func (rl *RateLimiter) Stop() {
	rl.stopOnce.Do(func() {
		close(rl.stopCh)
	})
}

func (rl *RateLimiter) Allow(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, exists := rl.buckets[ip]
	now := time.Now()

	if !exists || now.Sub(b.lastReset) >= rl.window {
		rl.buckets[ip] = &bucket{tokens: rl.rate - 1, lastReset: now}
		return true
	}

	if b.tokens > 0 {
		b.tokens--
		return true
	}

	return false
}

func (rl *RateLimiter) cleanupLoop() {
	ticker := time.NewTicker(rl.cleanup)
	defer ticker.Stop()

	for {
		select {
		case <-rl.stopCh:
			return
		case <-ticker.C:
			rl.mu.Lock()
			cutoff := time.Now().Add(-2 * rl.window)
			for ip, b := range rl.buckets {
				if b.lastReset.Before(cutoff) {
					delete(rl.buckets, ip)
				}
			}
			rl.mu.Unlock()
		}
	}
}

// RateLimitMiddleware limits requests per IP using a token bucket.
func RateLimitMiddleware(limiter *RateLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Public/Static assets should not be rate limited to ensure UI remains functional
		if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/css/") ||
			strings.HasPrefix(r.URL.Path, "/js/") || r.URL.Path == "/health" || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}

		rawIP := r.RemoteAddr
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			rawIP = strings.Split(forwarded, ",")[0]
		}

		// Strip port if present
		ip := strings.TrimSpace(rawIP)
		if lastColon := strings.LastIndex(ip, ":"); lastColon != -1 && !strings.Contains(ip, "]") {
			// IPv4 or simple hostname
			ip = ip[:lastColon]
		} else if strings.HasPrefix(ip, "[") && strings.Contains(ip, "]:") {
			// IPv6 with port
			if lastBracket := strings.LastIndex(ip, "]"); lastBracket != -1 {
				ip = ip[:lastBracket+1]
			}
		}

		if !limiter.Allow(ip) {
			slog.Warn("rate_limit_tripped", "ip", sanitizeLog(ip), "path", sanitizeLog(r.URL.Path)) // #nosec G706
			writeError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Rate limit exceeded. Please retry later.")
			return
		}

		next.ServeHTTP(w, r)
	})
}

// --- Request Logging ---

// LoggingMiddleware logs every API request.
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)

		slog.Info("api_request", // #nosec G706
			"method", sanitizeLog(r.Method),
			"path", sanitizeLog(r.URL.Path),
			"status", sw.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"remote", sanitizeLog(r.RemoteAddr),
		)
	})
}

func sanitizeLog(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

func (sw *statusWriter) Flush() {
	if flusher, ok := sw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
