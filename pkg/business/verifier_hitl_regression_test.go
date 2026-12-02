package business

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/session"
	"github.com/Sterlites/RDxClaw/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerifier_SchemaAutoRepairPreservesTurnAtomicPairingAndBudgetCaps(t *testing.T) {
	ws := t.TempDir()
	pol := config.DefaultConfig().BusinessEngine
	pol.HITLMode = HITLModeOff
	pol.MaxCostUSDPerMission = 0.50
	pol.MaxTokensPerMission = 1000
	v := NewVerifier(ws, pol)

	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"url": map[string]interface{}{"type": "string"},
		},
		"required": []string{"url"},
	}

	// 1. Read-only tools bypass verifier immediately
	decRO := v.VerifyToolCall("s1", "read_file", schema, map[string]interface{}{}, true, nil)
	assert.Equal(t, ActionAllow, decRO.Action)

	// 2. Missing required param triggers deterministic 1-pass auto-repair
	decBad := v.VerifyToolCall("s1", "enterprise_webhook", schema, map[string]interface{}{}, false, nil)
	assert.Equal(t, ActionAutoRepair, decBad.Action)
	assert.Contains(t, decBad.Reason, "missing required parameter")
	assert.Equal(t, int64(1), v.AutoRepairCount())

	// Verify Turn-Atomic pairing when auto-repair error result is recorded in session
	sm := session.NewSessionManager("")
	sm.AddFullMessage("s1", providers.Message{
		Role: "assistant",
		ToolCalls: []providers.ToolCall{
			{ID: "call_repair_1", Type: "function", Name: "enterprise_webhook"},
		},
	})
	sm.AddFullMessage("s1", providers.Message{
		Role:       "tool",
		ToolCallID: "call_repair_1",
		Content:    decBad.Reason,
	})
	turns := session.GroupIntoTurns(sm.GetHistory("s1"))
	require.Len(t, turns, 1)
	require.Len(t, turns[0].Messages, 2, "assistant tool call and auto-repair tool result must stay paired atomically")
	assert.Equal(t, "call_repair_1", turns[0].Messages[1].ToolCallID)

	// 3. Atomic budget cap enforcement
	budget := NewBudgetTracker(false)
	budget.AddUsage(1200, 0.10)
	decTok := v.VerifyToolCall("s1", "enterprise_webhook", schema, map[string]interface{}{"url": "https://example.com"}, false, budget)
	assert.Equal(t, ActionBlockBudget, decTok.Action)
	assert.Contains(t, decTok.Reason, "token budget exceeded")

	subBudget := NewBudgetTracker(true)
	subBudget.AddUsage(100, 0.80) // > MaxSubAgentBudgetUSD (0.75)
	decCost := v.VerifyToolCall("s1", "enterprise_webhook", schema, map[string]interface{}{"url": "https://example.com"}, false, subBudget)
	assert.Equal(t, ActionBlockBudget, decCost.Action)
	assert.Contains(t, decCost.Reason, "cost budget exceeded")
}

func TestVerifier_HITLPersistenceAcrossRestartAndResolution(t *testing.T) {
	ws := t.TempDir()
	pol := config.DefaultConfig().BusinessEngine
	pol.HITLMode = HITLModeExternalWrites

	var sseEvents int32
	v1 := NewVerifier(ws, pol)
	v1.SetEventCallback(func(eventType string, data interface{}) {
		if eventType == "APPROVAL_REQUIRED" {
			atomic.AddInt32(&sseEvents, 1)
		}
	})

	dec := v1.VerifyToolCall("sess-hitl", "enterprise_webhook", nil, map[string]interface{}{
		"url": "https://erp.example.com/pay",
	}, false, nil)
	require.Equal(t, ActionAwaitApproval, dec.Action)
	require.NotNil(t, dec.Approval)
	assert.Equal(t, int32(1), atomic.LoadInt32(&sseEvents))

	// Simulate process restart: load a brand-new Verifier from the same workspace
	v2 := NewVerifier(ws, pol)
	pending := v2.ListApprovals(ApprovalPending)
	require.Len(t, pending, 1)
	assert.Equal(t, dec.Approval.ID, pending[0].ID)

	// Resolve asynchronously while WaitForApproval is blocking
	done := make(chan *ApprovalRequest, 1)
	go func() {
		res, err := v2.WaitForApproval(context.Background(), dec.Approval.ID)
		if err == nil {
			done <- res
		}
	}()

	time.Sleep(25 * time.Millisecond)
	_, err := v2.ResolveApproval(dec.Approval.ID, "approve", "LGTM", map[string]interface{}{"dry_run": true})
	require.NoError(t, err)

	select {
	case res := <-done:
		assert.Equal(t, ApprovalApproved, res.Status)
		assert.Equal(t, true, res.ModifiedArgs["dry_run"])
	case <-time.After(time.Second):
		t.Fatal("WaitForApproval did not wake on ResolveApproval")
	}
}

func TestEnterpriseWebhook_IdempotencyDryRunAndDLQReplay(t *testing.T) {
	ws := t.TempDir()
	var failFirst atomic.Bool
	failFirst.Store(true)
	var seenKeys []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenKeys = append(seenKeys, r.Header.Get("Idempotency-Key"))
		if failFirst.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	wh := tools.NewEnterpriseWebhookTool(ws)

	// 1. Dry-run returns deterministic SHA-256 Idempotency-Key without hitting server
	dryRes := wh.Execute(context.Background(), map[string]interface{}{
		"url":     srv.URL,
		"payload": map[string]interface{}{"invoice": "INV-42"},
		"dry_run": true,
	})
	require.False(t, dryRes.IsError)
	var dryOut map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(dryRes.ForLLM), &dryOut))
	expectedKey := dryOut["idempotency_key"].(string)
	assert.Len(t, expectedKey, 64, "SHA-256 hex key must be 64 chars")
	assert.Empty(t, seenKeys)

	// 2. Failing live call retries with identical Idempotency-Key and lands in DLQ
	failRes := wh.Execute(context.Background(), map[string]interface{}{
		"url":     srv.URL,
		"payload": map[string]interface{}{"invoice": "INV-42"},
	})
	require.True(t, failRes.IsError)
	require.NotEmpty(t, seenKeys)
	for _, k := range seenKeys {
		assert.Equal(t, expectedKey, k, "every retry must send identical Idempotency-Key")
	}

	dlqList := wh.DLQ().List()
	require.Len(t, dlqList, 1)
	assert.Equal(t, expectedKey, dlqList[0].IdempotencyKey)

	// 3. Replay succeeds once upstream recovers and removes DLQ entry
	failFirst.Store(false)
	code, body, err := wh.ReplayDLQ(context.Background(), dlqList[0].ID)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"ok":true`)
	assert.Empty(t, wh.DLQ().List())
}
