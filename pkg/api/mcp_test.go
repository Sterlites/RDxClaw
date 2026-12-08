package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/agent"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/mcp"
	"github.com/Sterlites/RDxClaw/pkg/skills"
)

func TestMCPStatusEndpoint_AuthAndUnconfiguredZeroRegression(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = dir

	msgBus := bus.NewMessageBus()
	loop := agent.NewAgentLoop(cfg, msgBus, &recordingProvider{})
	defer loop.Stop()

	srv := NewServer(loop, msgBus, skills.NewSkillsLoader(dir, "", ""), dir, ServerConfig{APIKey: "secret"})
	handler := AuthMiddleware("secret", http.HandlerFunc(srv.handleMCPStatus))

	// Unauthenticated -> 401
	reqUnauth := httptest.NewRequest(http.MethodGet, "/v1/mcp", nil)
	rrUnauth := httptest.NewRecorder()
	handler.ServeHTTP(rrUnauth, reqUnauth)
	if rrUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", rrUnauth.Code)
	}

	// Authenticated -> 200 with Enabled:false when no MCP servers configured
	reqAuth := httptest.NewRequest(http.MethodGet, "/v1/mcp", nil)
	reqAuth.Header.Set("Authorization", "Bearer secret")
	rrAuth := httptest.NewRecorder()
	handler.ServeHTTP(rrAuth, reqAuth)
	if rrAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid auth, got %d", rrAuth.Code)
	}
	var snap mcp.Snapshot
	if err := json.Unmarshal(rrAuth.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode mcp.Snapshot: %v", err)
	}
	if snap.Enabled || snap.TotalTools != 0 || len(snap.Servers) != 0 {
		t.Fatalf("expected empty disabled MCP snapshot when unconfigured, got %+v", snap)
	}
}
