package providers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunDoctor_HTTPStatusesTimeoutAndSecretRedaction(t *testing.T) {
	secretOK := "gsk_SUPER_SECRET_OK_KEY_111111"
	secret401 := "nvapi-SUPER_SECRET_401_KEY_222222"
	secret404 := "sk-or-SUPER_SECRET_404_KEY_333333"
	secretTimeout := "sk-SUPER_SECRET_TIMEOUT_444444"

	srv200 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer srv200.Close()

	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		// Intentionally echo the raw secret in error body to verify scrubbing!
		_, _ = w.Write([]byte(`{"error":"invalid api key ` + secret401 + `"}`))
	}))
	defer srv401.Close()

	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"model moonshotai/nonexistent not found"}`))
	}))
	defer srv404.Close()

	srvSlow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer srvSlow.Close()

	endpoints := []*RouteEndpoint{
		{
			ID:           "primary:groq:1",
			ProviderName: "groq",
			Model:        "llama-3.3-70b-versatile",
			APIBase:      srv200.URL,
			KeyMasked:    MaskAPIKey(secretOK),
			Provider:     NewHTTPProvider(secretOK, srv200.URL, "", 5),
		},
		{
			ID:           "fallback-1:nvidia:1",
			ProviderName: "nvidia",
			Model:        "kimi-k2.5",
			APIBase:      srv401.URL,
			KeyMasked:    MaskAPIKey(secret401),
			Provider:     NewHTTPProvider(secret401, srv401.URL, "", 5),
		},
		{
			ID:           "fallback-2:openrouter:1",
			ProviderName: "openrouter",
			Model:        "moonshotai/nonexistent",
			APIBase:      srv404.URL,
			KeyMasked:    MaskAPIKey(secret404),
			Provider:     NewHTTPProvider(secret404, srv404.URL, "", 5),
		},
		{
			ID:           "fallback-3:openai:1",
			ProviderName: "openai",
			Model:        "gpt-4o",
			APIBase:      srvSlow.URL,
			KeyMasked:    MaskAPIKey(secretTimeout),
			Provider:     NewHTTPProvider(secretTimeout, srvSlow.URL, "", 5),
		},
	}

	// Default mode (strict=false): 1 passed + 3 failed -> Healthy() == true
	report := RunDoctor(context.Background(), endpoints, DoctorOptions{
		Timeout:   250 * time.Millisecond,
		Strict:    false,
		Prompt:    "Reply with OK",
		MaxTokens: 5,
	})

	require.Len(t, report.Results, 4)
	assert.Equal(t, 1, report.Passed)
	assert.Equal(t, 3, report.Failed)
	assert.True(t, report.Healthy(), "default mode should succeed when at least 1 endpoint passes")

	// Verify individual probe outcomes
	assert.True(t, report.Results[0].Success)
	assert.Equal(t, http.StatusOK, report.Results[0].StatusCode)
	assert.Equal(t, "OK", report.Results[0].ResponsePreview)
	assert.Equal(t, srv200.URL+"/chat/completions", report.Results[0].EndpointURL)

	assert.False(t, report.Results[1].Success)
	assert.Equal(t, http.StatusUnauthorized, report.Results[1].StatusCode)

	assert.False(t, report.Results[2].Success)
	assert.Equal(t, http.StatusNotFound, report.Results[2].StatusCode)
	assert.Contains(t, report.Results[2].ErrorSnippet, "nonexistent")

	assert.False(t, report.Results[3].Success)
	assert.Equal(t, 0, report.Results[3].StatusCode)
	assert.True(t, strings.Contains(strings.ToLower(report.Results[3].ErrorSnippet), "deadline") ||
		strings.Contains(strings.ToLower(report.Results[3].ErrorSnippet), "timeout"),
		"expected timeout/deadline error, got %q", report.Results[3].ErrorSnippet)

	// Verify formatted report NEVER leaks raw API keys
	var buf bytes.Buffer
	FormatDoctorReport(&buf, report)
	rendered := buf.String()
	for _, secret := range []string{secretOK, secret401, secret404, secretTimeout} {
		assert.NotContains(t, rendered, secret, "raw API key must never appear in doctor report")
	}
	assert.Contains(t, rendered, "nvap...2222")
	assert.Contains(t, rendered, "HTTP 401")
	assert.Contains(t, rendered, "HTTP 404")
	assert.Contains(t, rendered, "1/4 endpoints passed")

	// Strict mode (strict=true): 1 passed + 3 failed -> Healthy() == false
	strictReport := RunDoctor(context.Background(), endpoints, DoctorOptions{
		Timeout:   250 * time.Millisecond,
		Strict:    true,
		Prompt:    "Reply with OK",
		MaxTokens: 5,
	})
	assert.False(t, strictReport.Healthy(), "strict mode must fail when any endpoint fails")

	// All failing in default mode -> Healthy() == false
	allFailReport := RunDoctor(context.Background(), endpoints[1:3], DoctorOptions{
		Timeout: 250 * time.Millisecond,
		Strict:  false,
	})
	assert.Equal(t, 0, allFailReport.Passed)
	assert.Equal(t, 2, allFailReport.Failed)
	assert.False(t, allFailReport.Healthy(), "default mode must fail when all endpoints fail")

	// All passing in strict mode -> Healthy() == true
	allPassStrict := RunDoctor(context.Background(), endpoints[:1], DoctorOptions{
		Timeout: 2 * time.Second,
		Strict:  true,
	})
	assert.Equal(t, 1, allPassStrict.Passed)
	assert.Equal(t, 0, allPassStrict.Failed)
	assert.True(t, allPassStrict.Healthy(), "strict mode should pass when all endpoints succeed")
}

func TestResolveEndpoints_PopulatesResolvedBaseURLs(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Provider = "groq"
	cfg.Agents.Defaults.Model = "llama-3.3-70b-versatile"
	cfg.Providers.Groq.APIKey = "gsk_test_key_123456"
	cfg.Agents.Defaults.Routing.FallbacksEnv = "nvidia:kimi-k2.5:nvapi-test-999999:https://integrate.api.nvidia.com/v1"

	eps, err := ResolveEndpoints(cfg)
	require.NoError(t, err)
	require.Len(t, eps, 2)
	assert.Equal(t, "https://api.groq.com/openai/v1", eps[0].APIBase)
	assert.Equal(t, "https://integrate.api.nvidia.com/v1", eps[1].APIBase)
}

func TestRunDoctor_RetriesOnlyTransientFailuresAndHandlesHTTP410(t *testing.T) {
	var timeoutCalls, srv503Calls, srv404Calls, srv410Calls, srv401Calls atomic.Int32

	srvFlakyTimeout := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if timeoutCalls.Add(1) == 1 {
			select {
			case <-time.After(1 * time.Second):
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer srvFlakyTimeout.Close()

	srvFlaky503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if srv503Calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"overloaded"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer srvFlaky503.Close()

	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv404Calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"model_not_found"}}`))
	}))
	defer srv404.Close()

	srv410 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv410Calls.Add(1)
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"status":410,"detail":"model end of life"}`))
	}))
	defer srv410.Close()

	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv401Calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_api_key"}`))
	}))
	defer srv401.Close()

	endpoints := []*RouteEndpoint{
		{ID: "flaky-timeout", ProviderName: "nvidia", Model: "kimi", APIBase: srvFlakyTimeout.URL, Provider: NewHTTPProvider("k1", srvFlakyTimeout.URL, "", 5)},
		{ID: "flaky-503", ProviderName: "nvidia", Model: "kimi", APIBase: srvFlaky503.URL, Provider: NewHTTPProvider("k2", srvFlaky503.URL, "", 5)},
		{ID: "perm-404", ProviderName: "groq", Model: "retired-model", APIBase: srv404.URL, Provider: NewHTTPProvider("k3", srv404.URL, "", 5)},
		{ID: "perm-410", ProviderName: "nvidia", Model: "eol-model", APIBase: srv410.URL, Provider: NewHTTPProvider("k4", srv410.URL, "", 5)},
		{ID: "perm-401", ProviderName: "openai", Model: "gpt-4o", APIBase: srv401.URL, Provider: NewHTTPProvider("k5", srv401.URL, "", 5)},
	}

	report := RunDoctor(context.Background(), endpoints, DoctorOptions{
		Timeout:      120 * time.Millisecond,
		Retries:      2,
		RetryBackoff: 10 * time.Millisecond,
	})

	require.Len(t, report.Results, 5)
	assert.Equal(t, 2, report.Passed)
	assert.Equal(t, 3, report.Failed)
	assert.True(t, report.Healthy())

	assert.True(t, report.Results[0].Success)
	assert.Equal(t, 2, report.Results[0].Attempts)
	assert.Equal(t, int32(2), timeoutCalls.Load())
	assert.Empty(t, report.Results[0].ErrorSnippet)

	assert.True(t, report.Results[1].Success)
	assert.Equal(t, 2, report.Results[1].Attempts)
	assert.Equal(t, int32(2), srv503Calls.Load())

	assert.False(t, report.Results[2].Success)
	assert.Equal(t, 1, report.Results[2].Attempts)
	assert.Equal(t, int32(1), srv404Calls.Load())

	assert.False(t, report.Results[3].Success)
	assert.Equal(t, http.StatusGone, report.Results[3].StatusCode)
	assert.Equal(t, 1, report.Results[3].Attempts)
	assert.Equal(t, int32(1), srv410Calls.Load())

	assert.False(t, report.Results[4].Success)
	assert.Equal(t, 1, report.Results[4].Attempts)
	assert.Equal(t, int32(1), srv401Calls.Load())

	// Verify HTTP 410 classification opens circuit immediately as FailureNotFound
	c410 := ClassifyFailure(&APIError{StatusCode: http.StatusGone, Body: "end of life"})
	assert.Equal(t, FailureNotFound, c410.Kind)
	assert.True(t, c410.Rotatable)
	assert.True(t, c410.OpenCircuitNow)

	var buf bytes.Buffer
	FormatDoctorReport(&buf, report)
	rendered := buf.String()
	assert.Contains(t, rendered, "attempts=2")
	assert.Contains(t, rendered, "HTTP 410")
	assert.Contains(t, rendered, "unavailable/deprecated")
}
