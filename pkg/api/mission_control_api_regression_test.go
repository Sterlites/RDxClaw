package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/business"
	"github.com/Sterlites/RDxClaw/pkg/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMissionControlAPI_AuthMemoryBusinessAndSSE(t *testing.T) {
	ws := t.TempDir()
	apiKey := "mc-regression-key-99"
	srv := NewServer(nil, nil, nil, ws, ServerConfig{APIKey: apiKey})
	srv.ensureSubsystems()

	mux := http.NewServeMux()
	srv.registerBusinessAndMemoryRoutes(mux)
	handler := AuthMiddleware(apiKey, mux)

	// 1. Auth enforcement: 401 without RDXCLAW_SERVER_API_KEY
	for _, path := range []string{
		"/v1/memory/episodes",
		"/v1/memory/skills-fitness",
		"/v1/business/roi",
		"/v1/business/config",
		"/v1/business/approvals",
		"/v1/business/dlq",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code, "endpoint %s must require API key", path)
	}

	doAuthReq := func(method, path string, body interface{}) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rBody = bytes.NewReader(b)
		} else {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rBody)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// Attach SSE client to verify real-time event emission
	sseCh := make(chan string, 16)
	srv.clientsMu.Lock()
	srv.clients[sseCh] = true
	srv.clientsMu.Unlock()

	// 2. Episode CRUD + XSS payload storage safety
	xssPayload := `<img src=x onerror=alert('xss')>`
	rr := doAuthReq(http.MethodPost, "/v1/memory/episodes", map[string]interface{}{
		"task_intent":     "XSS Test " + xssPayload,
		"verified_lesson": "Always escape DOM " + xssPayload,
		"outcome":         "failed",
	})
	require.Equal(t, http.StatusCreated, rr.Code)
	var created memory.Episode
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &created))
	assert.NotEmpty(t, created.ID)

	// PATCH pin & lesson
	rrPatch := doAuthReq(http.MethodPatch, "/v1/memory/episodes/"+created.ID, map[string]interface{}{
		"pinned":          true,
		"verified_lesson": "Updated safe lesson",
	})
	require.Equal(t, http.StatusOK, rrPatch.Code)

	// GET list
	rrList := doAuthReq(http.MethodGet, "/v1/memory/episodes?q=Updated", nil)
	require.Equal(t, http.StatusOK, rrList.Code)
	assert.Contains(t, rrList.Body.String(), "Updated safe lesson")

	// DELETE episode
	rrDel := doAuthReq(http.MethodDelete, "/v1/memory/episodes/"+created.ID, nil)
	require.Equal(t, http.StatusOK, rrDel.Code)

	// 3. Business Config live GET / PUT
	rrCfg := doAuthReq(http.MethodPut, "/v1/business/config", BusinessRuntimeConfig{
		ReasoningMemoryEnabled: true,
		ReasoningMaxTokens:     1200,
		SchemaVerifierEnabled:  true,
		AutoRepairEnabled:      true,
		HITLMode:               business.HITLModeStrict,
		MaxCostUSDPerMission:   5.0,
		MaxTokensPerMission:    150000,
		SLATargetMs:            10000,
		HumanBaselineMinutes:   15.0,
	})
	require.Equal(t, http.StatusOK, rrCfg.Code)

	rrCfgGet := doAuthReq(http.MethodGet, "/v1/business/config", nil)
	require.Equal(t, http.StatusOK, rrCfgGet.Code)
	assert.Contains(t, rrCfgGet.Body.String(), `"hitl_mode":"strict"`)

	// 4. HITL Approval Queue + SSE broadcast + Resolve
	dec := srv.verifier.VerifyToolCall("sess-api", "write_file", nil, map[string]interface{}{"path": "a.md"}, false, nil)
	require.Equal(t, business.ActionAwaitApproval, dec.Action)
	require.NotNil(t, dec.Approval)

	rrAprList := doAuthReq(http.MethodGet, "/v1/business/approvals?status=pending", nil)
	require.Equal(t, http.StatusOK, rrAprList.Code)
	assert.Contains(t, rrAprList.Body.String(), dec.Approval.ID)

	rrResolve := doAuthReq(http.MethodPost, "/v1/business/approvals/"+dec.Approval.ID+"/resolve", map[string]interface{}{
		"decision": "approve",
		"note":     "verified",
	})
	require.Equal(t, http.StatusOK, rrResolve.Code)

	// 5. ROI & Webhook Dry-Run Test & Skills Fitness
	rrROI := doAuthReq(http.MethodGet, "/v1/business/roi", nil)
	require.Equal(t, http.StatusOK, rrROI.Code)

	rrFit := doAuthReq(http.MethodGet, "/v1/memory/skills-fitness", nil)
	require.Equal(t, http.StatusOK, rrFit.Code)

	rrWH := doAuthReq(http.MethodPost, "/v1/business/webhook/test", map[string]interface{}{
		"url":     "https://hooks.example.com/test",
		"payload": map[string]interface{}{"ping": true},
		"dry_run": true,
	})
	require.Equal(t, http.StatusOK, rrWH.Code)
	assert.Contains(t, rrWH.Body.String(), "idempotency_key")

	// Verify SSE channel received EPISODE_UPDATED & APPROVAL_REQUIRED events
	var received []string
	for len(sseCh) > 0 {
		received = append(received, <-sseCh)
	}
	joinedSSE := strings.Join(received, "\n")
	assert.Contains(t, joinedSSE, "EPISODE_UPDATED")
	assert.Contains(t, joinedSSE, "APPROVAL_REQUIRED")
}
