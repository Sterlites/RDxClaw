package triggers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func signPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestTriggerManager_HMACAuthSizeLimitsRateLimitAndIsolation(t *testing.T) {
	secret := "whsec_SUPER_SECRET_HMAC_KEY_999"
	bearer := "tok_SUPER_SECRET_BEARER_888"

	var mu sync.Mutex
	var executed []struct {
		sessionKey string
		prompt     string
	}
	doneCh := make(chan struct{}, 4)

	mgr := NewManager([]config.TriggerConfig{
		{
			ID:              "github-pr",
			Name:            "GitHub PR Triage",
			Enabled:         true,
			Secret:          secret,
			PromptTemplate:  "Handle {{trigger_id}} ({{event}}): {{payload}}",
			Skill:           "pr_review",
			SessionPrefix:   "hook-gh",
			MaxPayloadBytes: 128,
			RateLimitPerMin: 2,
		},
		{
			ID:          "disabled-hook",
			Enabled:     false,
			BearerToken: bearer,
		},
	}, Options{
		ServerAPIKey: "server-secret",
		Runner: func(ctx context.Context, sessionKey, channel, chatID, prompt string) (string, error) {
			mu.Lock()
			executed = append(executed, struct {
				sessionKey string
				prompt     string
			}{sessionKey: sessionKey, prompt: prompt})
			mu.Unlock()
			doneCh <- struct{}{}
			return "ok", nil
		},
	})

	// 1. Valid HMAC -> 202 Accepted and async isolated session execution
	payload := []byte(`{"action":"opened","pr":42}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/github-pr", bytes.NewReader(payload))
	req.Header.Set("X-Hub-Signature-256", signPayload(secret, payload))
	req.Header.Set("X-GitHub-Event", "pull_request")
	rr := httptest.NewRecorder()
	mgr.HandleHTTP(rr, req, "github-pr")
	assert.Equal(t, http.StatusAccepted, rr.Code)

	var resp map[string]interface{}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["accepted"])
	assert.True(t, strings.HasPrefix(resp["session_key"].(string), "hook-gh-"))

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async trigger runner")
	}

	mu.Lock()
	require.Len(t, executed, 1)
	assert.Contains(t, executed[0].prompt, "Use skill `pr_review`")
	assert.Contains(t, executed[0].prompt, "Handle github-pr (pull_request)")
	assert.Contains(t, executed[0].prompt, `"pr":42`)
	mu.Unlock()

	// 2. Invalid HMAC -> 401 Unauthorized
	badReq := httptest.NewRequest(http.MethodPost, "/v1/hooks/github-pr", bytes.NewReader(payload))
	badReq.Header.Set("X-Hub-Signature-256", "sha256="+strings.Repeat("0", 64))
	badRR := httptest.NewRecorder()
	mgr.HandleHTTP(badRR, badReq, "github-pr")
	assert.Equal(t, http.StatusUnauthorized, badRR.Code)

	// 3. Rate limit exceeded (RateLimitPerMin = 2, already had 2 attempts) -> 429 Too Many Requests
	rlReq := httptest.NewRequest(http.MethodPost, "/v1/hooks/github-pr", bytes.NewReader(payload))
	rlReq.Header.Set("X-Hub-Signature-256", signPayload(secret, payload))
	rlRR := httptest.NewRecorder()
	mgr.HandleHTTP(rlRR, rlReq, "github-pr")
	assert.Equal(t, http.StatusTooManyRequests, rlRR.Code)

	// 4. Disabled trigger -> 404 Not Found
	disReq := httptest.NewRequest(http.MethodPost, "/v1/hooks/disabled-hook", bytes.NewReader(payload))
	disReq.Header.Set("Authorization", "Bearer "+bearer)
	disRR := httptest.NewRecorder()
	mgr.HandleHTTP(disRR, disReq, "disabled-hook")
	assert.Equal(t, http.StatusNotFound, disRR.Code)

	// 5. Missing trigger -> 404 Not Found
	missReq := httptest.NewRequest(http.MethodPost, "/v1/hooks/nonexistent", bytes.NewReader(payload))
	missRR := httptest.NewRecorder()
	mgr.HandleHTTP(missRR, missReq, "nonexistent")
	assert.Equal(t, http.StatusNotFound, missRR.Code)

	// 6. Snapshot never exposes raw secrets or bearer tokens
	snap := mgr.Snapshot()
	snapBytes, _ := json.Marshal(snap)
	assert.NotContains(t, string(snapBytes), secret)
	assert.NotContains(t, string(snapBytes), bearer)
	assert.True(t, snap.Enabled)
	assert.Len(t, snap.Triggers, 2)
}

func TestTriggerManager_OversizedPayloadAndUnconfiguredZeroRegression(t *testing.T) {
	// Oversized payload -> 413 Payload Too Large
	mgr := NewManager([]config.TriggerConfig{
		{
			ID:              "small-hook",
			Enabled:         true,
			Secret:          "s1",
			MaxPayloadBytes: 32,
		},
	}, Options{})

	bigPayload := bytes.Repeat([]byte("x"), 64)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/small-hook", bytes.NewReader(bigPayload))
	req.Header.Set("X-Hub-Signature-256", signPayload("s1", bigPayload))
	rr := httptest.NewRecorder()
	mgr.HandleHTTP(rr, req, "small-hook")
	assert.Equal(t, http.StatusRequestEntityTooLarge, rr.Code)

	// Unconfigured manager -> zero-regression no-op
	emptyMgr := NewManager(nil, Options{})
	assert.Equal(t, 0, emptyMgr.Count())
	snap := emptyMgr.Snapshot()
	assert.False(t, snap.Enabled)
	assert.Empty(t, snap.Triggers)

	req2 := httptest.NewRequest(http.MethodPost, "/v1/hooks/anything", bytes.NewReader([]byte(`{}`)))
	rr2 := httptest.NewRecorder()
	emptyMgr.HandleHTTP(rr2, req2, "anything")
	assert.Equal(t, http.StatusNotFound, rr2.Code)
}
