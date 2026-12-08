package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/agent"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/skills"
	"github.com/Sterlites/RDxClaw/pkg/triggers"
)

func TestInboundHooksAPI_AuthBypassHMACExecutionAndSecretRedaction(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = dir

	hookSecret := "whsec_API_TEST_SECRET_123456"
	prov := &recordingProvider{}
	msgBus := bus.NewMessageBus()
	loop := agent.NewAgentLoop(cfg, msgBus, prov)
	srv := NewServer(loop, msgBus, skills.NewSkillsLoader(dir, "", ""), dir, ServerConfig{
		APIKey: "mission-control-secret",
		Triggers: []config.TriggerConfig{
			{
				ID:             "stripe-invoice",
				Name:           "Stripe Invoice",
				Enabled:        true,
				Secret:         hookSecret,
				PromptTemplate: "Process Stripe event: {{payload}}",
				SessionPrefix:  "hook-stripe",
			},
		},
	})

	// Build a mux with AuthMiddleware to verify POST /v1/hooks/{id} accepts HMAC without Bearer,
	// while GET /v1/hooks still requires Mission Control Bearer auth.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/hooks/{trigger_id}", srv.handleInboundHook)
	mux.HandleFunc("GET /v1/hooks", srv.handleListHooks)
	handler := AuthMiddleware("mission-control-secret", mux)

	// 1. GET /v1/hooks without Bearer -> 401
	unauthGet := httptest.NewRequest(http.MethodGet, "/v1/hooks", nil)
	unauthRR := httptest.NewRecorder()
	handler.ServeHTTP(unauthRR, unauthGet)
	if unauthRR.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated GET /v1/hooks, got %d", unauthRR.Code)
	}

	// 2. POST /v1/hooks/stripe-invoice with valid HMAC (and NO Mission Control Bearer) -> 202 Accepted
	payload := []byte(`{"invoice_id":"inv_999","amount":5000}`)
	mac := hmac.New(sha256.New, []byte(hookSecret))
	mac.Write(payload)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	postReq := httptest.NewRequest(http.MethodPost, "/v1/hooks/stripe-invoice", bytes.NewReader(payload))
	postReq.Header.Set("X-RDxClaw-Signature", sig)
	postRR := httptest.NewRecorder()
	handler.ServeHTTP(postRR, postReq)
	if postRR.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on valid HMAC hook, got %d: %s", postRR.Code, postRR.Body.String())
	}

	var accepted map[string]interface{}
	if err := json.Unmarshal(postRR.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode 202 response: %v", err)
	}
	sessKey, _ := accepted["session_key"].(string)
	if !strings.HasPrefix(sessKey, "hook-stripe-") {
		t.Fatalf("expected isolated session key with prefix hook-stripe-, got %q", sessKey)
	}

	// Wait briefly for async execution to persist session history
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sess, ok := loop.GetSessionManager().GetSession(sessKey); ok && len(sess.Messages) >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	sess, ok := loop.GetSessionManager().GetSession(sessKey)
	if !ok || len(sess.Messages) < 2 {
		t.Fatalf("expected isolated trigger session %q to contain persisted turn, got ok=%v msgs=%d", sessKey, ok, len(sess.Messages))
	}

	// 3. Authenticated GET /v1/hooks returns trigger summary & run history without leaking hookSecret
	authGet := httptest.NewRequest(http.MethodGet, "/v1/hooks", nil)
	authGet.Header.Set("Authorization", "Bearer mission-control-secret")
	authRR := httptest.NewRecorder()
	handler.ServeHTTP(authRR, authGet)
	if authRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on authenticated GET /v1/hooks, got %d", authRR.Code)
	}
	if strings.Contains(authRR.Body.String(), hookSecret) {
		t.Fatalf("raw webhook secret leaked in GET /v1/hooks")
	}
	var snap triggers.Snapshot
	if err := json.Unmarshal(authRR.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode triggers.Snapshot: %v", err)
	}
	if !snap.Enabled || len(snap.Triggers) != 1 || len(snap.RecentRuns) < 1 {
		t.Fatalf("unexpected triggers snapshot: %+v", snap)
	}
}
