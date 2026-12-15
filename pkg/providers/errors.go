package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// FailureKind categorizes upstream LLM errors for intelligent routing and circuit breaking.
type FailureKind string

const (
	FailureNone            FailureKind = "none"
	FailureRateLimit       FailureKind = "rate_limit"
	FailureQuota           FailureKind = "quota_exceeded"
	FailureTransient       FailureKind = "transient"
	FailureAuth            FailureKind = "auth"
	FailureNotFound        FailureKind = "endpoint_or_model_not_found"
	FailureContextOverflow FailureKind = "context_overflow"
	FailureBadRequest      FailureKind = "bad_request"
	FailureCanceled        FailureKind = "canceled"
)

// APIError is a structured upstream HTTP error that preserves Retry-After metadata
// while maintaining backward-compatible Error() formatting.
type APIError struct {
	StatusCode int
	Body       string
	RetryAfter time.Duration
	Err        error
}

func (e *APIError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("API request failed:\n  Status: %d\n  Body:   %s", e.StatusCode, e.Body)
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "API request failed"
}

func (e *APIError) Unwrap() error { return e.Err }

// ParseRetryAfter parses an HTTP Retry-After header (seconds or RFC1123 date).
func ParseRetryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// FailureClassification holds the routing decision for a failed LLM attempt.
type FailureClassification struct {
	Kind              FailureKind
	Rotatable         bool
	RequireLargerCtx  bool
	OpenCircuitNow    bool
	SuggestedCooldown time.Duration
	StatusCode        int
}

// ClassifyFailure inspects an LLM error (structured *APIError or plain error) and determines
// whether the router should rotate to another endpoint, open the circuit, or return immediately.
func ClassifyFailure(err error) FailureClassification {
	if err == nil {
		return FailureClassification{Kind: FailureNone}
	}

	// Caller explicitly cancelled context -> never rotate
	if errors.Is(err, context.Canceled) {
		return FailureClassification{Kind: FailureCanceled, Rotatable: false}
	}

	var apiErr *APIError
	statusCode := 0
	var retryAfter time.Duration
	if errors.As(err, &apiErr) {
		statusCode = apiErr.StatusCode
		retryAfter = apiErr.RetryAfter
	}

	// Network timeout or context deadline exceeded -> rotatable transient
	if errors.Is(err, context.DeadlineExceeded) {
		return FailureClassification{
			Kind:              FailureTransient,
			Rotatable:         true,
			StatusCode:        statusCode,
			SuggestedCooldown: 20 * time.Second,
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return FailureClassification{
			Kind:              FailureTransient,
			Rotatable:         true,
			StatusCode:        statusCode,
			SuggestedCooldown: 20 * time.Second,
		}
	}

	msg := strings.ToLower(err.Error())

	// HTTP 413 Payload Too Large / TPM rate-limit exceeded (e.g., Groq 8000 TPM rate_limit_exceeded):
	// Always rotatable so FailoverRouter immediately rotates to the next healthy provider/model.
	if statusCode == http.StatusRequestEntityTooLarge ||
		strings.Contains(msg, "status: 413") ||
		strings.Contains(msg, "413 payload too large") ||
		strings.Contains(msg, "413 request entity too large") ||
		strings.Contains(msg, "rate_limit_exceeded") ||
		strings.Contains(msg, "tokens per minute") {
		cd := retryAfter
		if cd <= 0 {
			cd = 30 * time.Second
		}
		return FailureClassification{
			Kind:              FailureRateLimit,
			Rotatable:         true,
			SuggestedCooldown: cd,
			StatusCode:        statusCode,
		}
	}

	// Context length overflow: only rotate if a fallback has a strictly larger ContextWindow
	contextPatterns := []string{
		"context_length_exceeded",
		"context length",
		"context window",
		"maximum context",
		"token limit",
		"maximum token",
		"max token",
		"too many tokens",
		"prompt is too long",
		"request too large",
		"content_too_large",
	}
	for _, p := range contextPatterns {
		if strings.Contains(msg, p) {
			return FailureClassification{
				Kind:             FailureContextOverflow,
				Rotatable:        false,
				RequireLargerCtx: true,
				StatusCode:       statusCode,
			}
		}
	}

	// Quota / credit exhaustion
	if statusCode == http.StatusPaymentRequired ||
		strings.Contains(msg, "insufficient_quota") ||
		strings.Contains(msg, "quota exceeded") ||
		strings.Contains(msg, "out of credits") ||
		strings.Contains(msg, "billing") ||
		strings.Contains(msg, "credit balance") {
		cd := retryAfter
		if cd <= 0 {
			cd = 5 * time.Minute
		}
		return FailureClassification{
			Kind:              FailureQuota,
			Rotatable:         true,
			OpenCircuitNow:    true,
			SuggestedCooldown: cd,
			StatusCode:        statusCode,
		}
	}

	// Rate limits (HTTP 429)
	if statusCode == http.StatusTooManyRequests ||
		strings.Contains(msg, "429") ||
		strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "rate_limit") ||
		strings.Contains(msg, "too many requests") ||
		strings.Contains(msg, "throttl") {
		cd := retryAfter
		if cd <= 0 {
			cd = 30 * time.Second
		}
		return FailureClassification{
			Kind:              FailureRateLimit,
			Rotatable:         true,
			SuggestedCooldown: cd,
			StatusCode:        statusCode,
		}
	}

	// Auth / revoked key (401 / 403)
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden ||
		strings.Contains(msg, "401") || strings.Contains(msg, "403") ||
		strings.Contains(msg, "unauthorized") || strings.Contains(msg, "invalid api key") ||
		strings.Contains(msg, "invalid_api_key") || strings.Contains(msg, "authentication") {
		return FailureClassification{
			Kind:              FailureAuth,
			Rotatable:         true,
			OpenCircuitNow:    true,
			SuggestedCooldown: 30 * time.Minute,
			StatusCode:        statusCode,
		}
	}

	// Model / endpoint misconfiguration or retirement (404 / 410)
	if statusCode == http.StatusNotFound || statusCode == http.StatusGone ||
		strings.Contains(msg, "model not found") ||
		strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "status: 404") ||
		strings.Contains(msg, "status: 410") {
		return FailureClassification{
			Kind:              FailureNotFound,
			Rotatable:         true,
			OpenCircuitNow:    true,
			SuggestedCooldown: 15 * time.Minute,
			StatusCode:        statusCode,
		}
	}

	// Transient upstream 5xx / network failures
	if statusCode >= 500 || statusCode == http.StatusRequestTimeout ||
		strings.Contains(msg, "500") || strings.Contains(msg, "502") ||
		strings.Contains(msg, "503") || strings.Contains(msg, "504") ||
		strings.Contains(msg, "overloaded") || strings.Contains(msg, "capacity") ||
		strings.Contains(msg, "bad gateway") || strings.Contains(msg, "service unavailable") ||
		strings.Contains(msg, "timeout") || strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "eof") || strings.Contains(msg, "reset by peer") {
		cd := retryAfter
		if cd <= 0 {
			cd = 20 * time.Second
		}
		return FailureClassification{
			Kind:              FailureTransient,
			Rotatable:         true,
			SuggestedCooldown: cd,
			StatusCode:        statusCode,
		}
	}

	// Malformed 400 Bad Request / invalid tool schema -> do NOT rotate
	if statusCode == http.StatusBadRequest ||
		strings.Contains(msg, "bad request") ||
		strings.Contains(msg, "invalid_request_error") ||
		strings.Contains(msg, "malformed") {
		return FailureClassification{
			Kind:       FailureBadRequest,
			Rotatable:  false,
			StatusCode: statusCode,
		}
	}

	// Unknown transport/provider error -> cautiously allow rotation with short cooldown
	return FailureClassification{
		Kind:              FailureTransient,
		Rotatable:         true,
		SuggestedCooldown: 15 * time.Second,
		StatusCode:        statusCode,
	}
}

// MaskAPIKey returns a safe fingerprint of an API key for logs and telemetry (never leaks secrets).
func MaskAPIKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return "none"
	}
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "..." + key[len(key)-4:]
}
