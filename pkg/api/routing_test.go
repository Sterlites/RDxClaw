package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/agent"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/skills"
)

type stubRoutingProvider struct {
	model string
}

func (s *stubRoutingProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]interface{}) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "ok", FinishReason: "stop"}, nil
}

func (s *stubRoutingProvider) GetDefaultModel() string { return s.model }

func TestProviderRoutingEndpoint_AuthAndSecretRedaction(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = dir

	rawSecret1 := "nvapi-SUPER-SECRET-KEY-999999"
	rawSecret2 := "gsk-ANOTHER-SECRET-KEY-888888"

	router, err := providers.NewFailoverRouter([]*providers.RouteEndpoint{
		{
			ID:           "nvidia:1",
			ProviderName: "nvidia",
			Model:        "kimi-k2.5",
			KeyMasked:    providers.MaskAPIKey(rawSecret1),
			Priority:     10,
			Weight:       1,
			Provider:     &stubRoutingProvider{model: "kimi-k2.5"},
		},
		{
			ID:           "groq:1",
			ProviderName: "groq",
			Model:        "llama-3.3-70b",
			KeyMasked:    providers.MaskAPIKey(rawSecret2),
			Priority:     20,
			Weight:       1,
			Provider:     &stubRoutingProvider{model: "llama-3.3-70b"},
		},
	}, providers.RouterOptions{Strategy: "priority"})
	if err != nil {
		t.Fatalf("NewFailoverRouter failed: %v", err)
	}

	msgBus := bus.NewMessageBus()
	loop := agent.NewAgentLoop(cfg, msgBus, router)
	srv := NewServer(loop, msgBus, skills.NewSkillsLoader(dir, "", ""), dir, ServerConfig{APIKey: "test-server-secret"})

	// 1. Unauthenticated request must be rejected by authMiddleware.
	handler := AuthMiddleware("test-server-secret", http.HandlerFunc(srv.handleProviderRouting))
	reqUnauth := httptest.NewRequest(http.MethodGet, "/v1/providers/routing", nil)
	recUnauth := httptest.NewRecorder()
	handler.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth header, got %d", recUnauth.Code)
	}

	// 2. Authenticated request returns routing snapshot without leaking raw keys.
	req := httptest.NewRequest(http.MethodGet, "/v1/providers/routing", nil)
	req.Header.Set("Authorization", "Bearer test-server-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid auth, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	if strings.Contains(body, rawSecret1) || strings.Contains(body, rawSecret2) {
		t.Fatalf("raw API key leaked in /v1/providers/routing response: %s", body)
	}

	var snap providers.RouterSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("failed to decode RouterSnapshot: %v", err)
	}
	if snap.Strategy != "priority" {
		t.Fatalf("expected strategy=priority, got %q", snap.Strategy)
	}
	if len(snap.Endpoints) != 2 {
		t.Fatalf("expected 2 endpoints, got %d", len(snap.Endpoints))
	}
	if snap.Endpoints[0].KeyMasked != "nvap...9999" {
		t.Fatalf("expected masked fingerprint nvap...9999, got %q", snap.Endpoints[0].KeyMasked)
	}

	// 3. /v1/status includes routing summary without leaking secrets.
	reqStatus := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	recStatus := httptest.NewRecorder()
	srv.handleStatus(recStatus, reqStatus)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("expected 200 on /v1/status, got %d", recStatus.Code)
	}
	statusBody := recStatus.Body.String()
	if strings.Contains(statusBody, rawSecret1) || strings.Contains(statusBody, rawSecret2) {
		t.Fatalf("raw API key leaked in /v1/status response")
	}
	var statusResp StatusResponse
	if err := json.Unmarshal(recStatus.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("failed to decode StatusResponse: %v", err)
	}
	if statusResp.Routing == nil || len(statusResp.Routing.Endpoints) != 2 {
		t.Fatalf("expected /v1/status to include routing summary with 2 endpoints, got %+v", statusResp.Routing)
	}
}
