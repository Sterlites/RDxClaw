package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubLLMProvider struct {
	mu      sync.Mutex
	calls   int
	handler func(call int, model string) (*LLMResponse, error)
}

func (s *stubLLMProvider) Chat(ctx context.Context, messages []Message, tools []ToolDefinition, model string, options map[string]interface{}) (*LLMResponse, error) {
	s.mu.Lock()
	s.calls++
	c := s.calls
	s.mu.Unlock()
	return s.handler(c, model)
}

func (s *stubLLMProvider) GetDefaultModel() string { return "stub-model" }

func (s *stubLLMProvider) CallCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestFailoverRouter_Cascade429_500_Timeout_AndRecoveryProbe(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	nowFn := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	var p1Recovered atomic.Bool
	p1 := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		if !p1Recovered.Load() {
			return nil, &APIError{StatusCode: http.StatusTooManyRequests, Body: "rate limit exceeded", RetryAfter: 45 * time.Second}
		}
		return &LLMResponse{Content: "recovered-from-p1"}, nil
	}}
	p2 := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return nil, &APIError{StatusCode: http.StatusInternalServerError, Body: "upstream 500"}
	}}
	p3 := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return nil, context.DeadlineExceeded
	}}
	p4 := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return &LLMResponse{Content: "served-by-p4:" + model}, nil
	}}

	var events []FailoverEvent
	var evMu sync.Mutex
	router, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "nvidia:1", ProviderName: "nvidia", Model: "kimi-k2.5", KeyMasked: MaskAPIKey("nvapi-secret-1111"), Priority: 0, Provider: p1},
		{ID: "groq:1", ProviderName: "groq", Model: "llama-3.3-70b", KeyMasked: MaskAPIKey("gsk-secret-2222"), Priority: 1, Provider: p2},
		{ID: "openrouter:1", ProviderName: "openrouter", Model: "claude-3.5", KeyMasked: MaskAPIKey("sk-or-secret-3333"), Priority: 2, Provider: p3},
		{ID: "gemini:1", ProviderName: "gemini", Model: "gemini-2.5-flash", KeyMasked: MaskAPIKey("AIza-secret-4444"), Priority: 3, Provider: p4},
	}, RouterOptions{
		NowFunc: nowFn,
		OnFailover: func(e FailoverEvent) {
			evMu.Lock()
			events = append(events, e)
			evMu.Unlock()
		},
	})
	require.NoError(t, err)

	// 1. First request cascades p1 (429 Retry-After 45s) -> p2 (500) -> p3 (timeout) -> p4 (200 OK)
	resp, err := router.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, "kimi-k2.5", nil)
	require.NoError(t, err)
	assert.Equal(t, "served-by-p4:gemini-2.5-flash", resp.Content)
	assert.Equal(t, "gemini", resp.Provider)
	assert.Equal(t, "gemini-2.5-flash", resp.Model)

	// 2. Second request 5s later MUST skip p1/p2/p3 (all in cooldown) and go straight to p4 without hammering them
	advance(5 * time.Second)
	resp2, err := router.Chat(context.Background(), []Message{{Role: "user", Content: "hi again"}}, nil, "kimi-k2.5", nil)
	require.NoError(t, err)
	assert.Equal(t, "served-by-p4:gemini-2.5-flash", resp2.Content)
	assert.Equal(t, 1, p1.CallCount(), "p1 must NOT be hammered during 45s Retry-After cooldown")
	assert.Equal(t, 1, p2.CallCount(), "p2 must NOT be hammered during cooldown")
	assert.Equal(t, 1, p3.CallCount(), "p3 must NOT be hammered during cooldown")
	assert.Equal(t, 2, p4.CallCount())

	// 3. Advance past p1's 45s Retry-After -> p1 enters Half-Open, probe succeeds, returns to Healthy!
	p1Recovered.Store(true)
	advance(42 * time.Second)
	resp3, err := router.Chat(context.Background(), []Message{{Role: "user", Content: "probe"}}, nil, "kimi-k2.5", nil)
	require.NoError(t, err)
	assert.Equal(t, "recovered-from-p1", resp3.Content)
	assert.Equal(t, 2, p1.CallCount())

	// 4. Snapshot exposes redacted keys & failover count, never leaking raw secrets
	snap := router.Snapshot()
	assert.Equal(t, "nvidia", snap.ActiveProvider)
	assert.Equal(t, int64(3), snap.TotalFailovers)
	for _, ep := range snap.Endpoints {
		assert.NotContains(t, ep.KeyMasked, "secret")
	}
	evMu.Lock()
	assert.Len(t, events, 3)
	evMu.Unlock()
}

func TestFailoverRouter_NonRotatableBadRequestAndAuthCircuitOpen(t *testing.T) {
	pBadReq := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return nil, &APIError{StatusCode: http.StatusBadRequest, Body: "malformed tool schema"}
	}}
	pBackup := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return &LLMResponse{Content: "should-not-run"}, nil
	}}

	router, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "p1", ProviderName: "openai", Model: "gpt-4o", Priority: 0, Provider: pBadReq},
		{ID: "p2", ProviderName: "groq", Model: "llama", Priority: 1, Provider: pBackup},
	}, RouterOptions{})
	require.NoError(t, err)

	// 400 Bad Request must NOT rotate to backup
	_, err = router.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, "gpt-4o", nil)
	require.Error(t, err)
	assert.Equal(t, 0, pBackup.CallCount(), "non-rotatable 400 error must not burn backup provider")

	// 401 Auth failure MUST open circuit immediately and rotate to healthy backup
	pAuthFail := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return nil, &APIError{StatusCode: http.StatusUnauthorized, Body: "invalid_api_key"}
	}}
	router2, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "p1", ProviderName: "openai", Model: "gpt-4o", Priority: 0, Provider: pAuthFail},
		{ID: "p2", ProviderName: "groq", Model: "llama", Priority: 1, Provider: pBackup},
	}, RouterOptions{})
	require.NoError(t, err)

	resp, err := router2.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, "gpt-4o", nil)
	require.NoError(t, err)
	assert.Equal(t, "should-not-run", resp.Content)
	assert.Equal(t, StateOpen, router2.Snapshot().Endpoints[0].State)
}

func TestFailoverRouter_ContextOverflowRotatesOnlyToLargerContextWindow(t *testing.T) {
	pSmall := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return nil, &APIError{StatusCode: http.StatusBadRequest, Body: "context_length_exceeded: maximum context length"}
	}}
	pEqual := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return &LLMResponse{Content: "equal-ctx"}, nil
	}}
	pLarge := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return &LLMResponse{Content: "large-ctx-ok"}, nil
	}}

	// Case 1: Only equal context window available -> do NOT rotate (let AgentLoop compact)
	rNoLarger, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "p1", ProviderName: "groq", Model: "m1", ContextWindow: 32000, Priority: 0, Provider: pSmall},
		{ID: "p2", ProviderName: "openai", Model: "m2", ContextWindow: 32000, Priority: 1, Provider: pEqual},
	}, RouterOptions{})
	require.NoError(t, err)
	_, err = rNoLarger.Chat(context.Background(), nil, nil, "m1", nil)
	assert.Error(t, err)
	assert.Equal(t, 0, pEqual.CallCount())

	// Case 2: Larger context window fallback exists (e.g. Gemini 1M) -> rotate cleanly!
	rWithLarger, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "p1", ProviderName: "groq", Model: "m1", ContextWindow: 32000, Priority: 0, Provider: pSmall},
		{ID: "p2", ProviderName: "gemini", Model: "gemini-2.5-flash", ContextWindow: 1000000, Priority: 1, Provider: pLarge},
	}, RouterOptions{})
	require.NoError(t, err)
	resp, err := rWithLarger.Chat(context.Background(), nil, nil, "m1", nil)
	require.NoError(t, err)
	assert.Equal(t, "large-ctx-ok", resp.Content)
}

func TestCreateProvider_BackwardCompatibilityAndMultiKeyPool(t *testing.T) {
	// 1. Single provider + single key -> returns concrete *HTTPProvider (100% backward compatible)
	singleCfg := config.DefaultConfig()
	singleCfg.Agents.Defaults.Provider = "groq"
	singleCfg.Agents.Defaults.Model = "llama-3.3-70b-versatile"
	singleCfg.Providers.Groq.APIKey = "gsk_single_key"
	pSingle, err := CreateProvider(singleCfg)
	require.NoError(t, err)
	_, isHTTP := pSingle.(*HTTPProvider)
	assert.True(t, isHTTP, "single provider config must return concrete *HTTPProvider")

	// 2. Multiple keys + RDXCLAW_FALLBACKS env -> returns *FailoverRouter with 4 endpoints
	multiCfg := config.DefaultConfig()
	multiCfg.Agents.Defaults.Provider = "groq"
	multiCfg.Agents.Defaults.Model = "llama-3.3-70b-versatile"
	multiCfg.Providers.Groq.APIKey = "gsk_key_one"
	multiCfg.Providers.Groq.APIKeys = []string{"gsk_key_two"}
	multiCfg.Agents.Defaults.Routing.FallbacksEnv = "nvidia:moonshotai/kimi-k2.5:nvapi-key-3;openrouter:openai/gpt-4o-mini:sk-or-key-4"

	pMulti, err := CreateProvider(multiCfg)
	require.NoError(t, err)
	router, ok := pMulti.(*FailoverRouter)
	require.True(t, ok, "multi-key/fallback config must return *FailoverRouter")
	snap := router.Snapshot()
	assert.Equal(t, 4, snap.TotalEndpoints)
	assert.Equal(t, "groq", snap.ActiveProvider)
}

func TestHTTPProvider_ParsesRetryAfterHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "42")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limit"}`))
	}))
	defer srv.Close()

	hp := NewHTTPProvider("test-key", srv.URL, "", 10)
	_, err := hp.Chat(context.Background(), []Message{{Role: "user", Content: "ping"}}, nil, "test-model", nil)
	require.Error(t, err)

	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.Equal(t, 42*time.Second, apiErr.RetryAfter)
}

func TestFailoverRouter_ConcurrentRaceSafety(t *testing.T) {
	var toggle atomic.Int32
	p1 := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		if toggle.Add(1)%2 == 0 {
			return nil, fmt.Errorf("API request failed: Status: 429 rate limit")
		}
		return &LLMResponse{Content: "ok-1"}, nil
	}}
	p2 := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		return &LLMResponse{Content: "ok-2"}, nil
	}}

	router, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "p1", ProviderName: "groq", Model: "m1", Priority: 0, Provider: p1},
		{ID: "p2", ProviderName: "nvidia", Model: "m2", Priority: 1, Provider: p2},
	}, RouterOptions{
		Strategy:     "round_robin",
		CooldownBase: 5 * time.Millisecond,
	})
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				resp, err := router.Chat(context.Background(), []Message{{Role: "user", Content: "go"}}, nil, "m1", nil)
				assert.NoError(t, err)
				assert.NotNil(t, resp)
				_ = router.Snapshot()
			}
		}()
	}
	wg.Wait()
}

func TestParseFallbacksEnv_BaseURLsWithColonsAndJSON(t *testing.T) {
	// 1. Compact format with https:// base URLs (including port numbers) and multiple semicolon-separated entries
	raw := "nvidia:moonshotai/kimi-k2.5:nvapi-111:https://integrate.api.nvidia.com/v1;" +
		"groq:llama-3.3-70b-versatile:gsk_222:https://api.groq.com:443/openai/v1;" +
		"openrouter:anthropic/claude-3.5-sonnet:sk-or-333"

	parsed := ParseFallbacksEnv(raw)
	require.Len(t, parsed, 3)

	assert.Equal(t, "nvidia", parsed[0].Provider)
	assert.Equal(t, "moonshotai/kimi-k2.5", parsed[0].Model)
	assert.Equal(t, "nvapi-111", parsed[0].APIKey)
	assert.Equal(t, "https://integrate.api.nvidia.com/v1", parsed[0].APIBase)
	assert.Equal(t, 1, parsed[0].Priority)

	assert.Equal(t, "groq", parsed[1].Provider)
	assert.Equal(t, "llama-3.3-70b-versatile", parsed[1].Model)
	assert.Equal(t, "gsk_222", parsed[1].APIKey)
	assert.Equal(t, "https://api.groq.com:443/openai/v1", parsed[1].APIBase)
	assert.Equal(t, 2, parsed[1].Priority)

	assert.Equal(t, "openrouter", parsed[2].Provider)
	assert.Equal(t, "anthropic/claude-3.5-sonnet", parsed[2].Model)
	assert.Equal(t, "sk-or-333", parsed[2].APIKey)
	assert.Equal(t, "", parsed[2].APIBase)
	assert.Equal(t, 3, parsed[2].Priority)

	// 2. JSON array format with https:// api_base
	jsonRaw := `[{"provider":"nvidia","model":"kimi-k2.5","api_key":"nvapi-111","api_base":"https://integrate.api.nvidia.com/v1","priority":10,"context_window":131072}]`
	parsedJSON := ParseFallbacksEnv(jsonRaw)
	require.Len(t, parsedJSON, 1)
	assert.Equal(t, "nvidia", parsedJSON[0].Provider)
	assert.Equal(t, "https://integrate.api.nvidia.com/v1", parsedJSON[0].APIBase)
	assert.Equal(t, 131072, parsedJSON[0].ContextWindow)

	// 3. Empty / whitespace-only input returns nil (backward-compatible single-provider mode)
	assert.Nil(t, ParseFallbacksEnv(""))
	assert.Nil(t, ParseFallbacksEnv("   \t\n  "))
}

func TestFailoverRouter_HTTP413GroqTPMRateLimitRotatesToBackup(t *testing.T) {
	groqCalls := 0
	nvidiaCalls := 0

	groqBody := `{"error":{"message":"Request too large for model ` + "`llama-3.3-70b-versatile`" + ` in organization ` + "`org_123`" + ` service tier ` + "`on_demand`" + ` on tokens per minute (TPM): Limit 8000, Requested 9450, please reduce your message size and try again.","type":"tokens","code":"rate_limit_exceeded"}}`

	groqProv := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		groqCalls++
		return nil, &APIError{
			StatusCode: http.StatusRequestEntityTooLarge,
			Body:       groqBody,
			RetryAfter: 25 * time.Second,
		}
	}}
	nvidiaProv := &stubLLMProvider{handler: func(call int, model string) (*LLMResponse, error) {
		nvidiaCalls++
		return &LLMResponse{Content: "recovered-on-nvidia", FinishReason: "stop"}, nil
	}}

	router, err := NewFailoverRouter([]*RouteEndpoint{
		{ID: "primary:groq:1", ProviderName: "groq", Model: "llama-3.3-70b-versatile", Priority: 0, Provider: groqProv},
		{ID: "fallback-1:nvidia:1", ProviderName: "nvidia", Model: "moonshotai/kimi-k2.5", Priority: 1, Provider: nvidiaProv},
	}, RouterOptions{
		Strategy:     "priority",
		CooldownBase: 30 * time.Second,
	})
	require.NoError(t, err)

	// Verify ClassifyFailure treats HTTP 413 Groq TPM error as rotatable FailureRateLimit
	c := ClassifyFailure(&APIError{StatusCode: http.StatusRequestEntityTooLarge, Body: groqBody})
	assert.Equal(t, FailureRateLimit, c.Kind)
	assert.True(t, c.Rotatable)
	assert.Equal(t, http.StatusRequestEntityTooLarge, c.StatusCode)

	// Execute Chat and verify automatic mid-turn failover to NVIDIA
	resp, err := router.Chat(context.Background(), []Message{{Role: "user", Content: "summarize article"}}, nil, "llama-3.3-70b-versatile", nil)
	require.NoError(t, err)
	assert.Equal(t, "recovered-on-nvidia", resp.Content)
	assert.Equal(t, "nvidia", resp.Provider)
	assert.Equal(t, 1, groqCalls)
	assert.Equal(t, 1, nvidiaCalls)
}
