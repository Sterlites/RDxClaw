package business

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
)

// VerifyAction is the deterministic outcome of pre-execution policy verification.
type VerifyAction string

const (
	ActionAllow         VerifyAction = "allow"
	ActionAutoRepair    VerifyAction = "auto_repair"
	ActionBlockBudget   VerifyAction = "block_budget"
	ActionAwaitApproval VerifyAction = "await_approval"

	HITLModeOff            = "off"
	HITLModeExternalWrites = "external_writes"
	HITLModeStrict         = "strict"

	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalRejected = "rejected"
)

// VerifyDecision describes the policy verdict for a tool invocation.
type VerifyDecision struct {
	Action       VerifyAction     `json:"action"`
	Reason       string           `json:"reason,omitempty"`
	Approval     *ApprovalRequest `json:"approval,omitempty"`
	CheckLatency time.Duration    `json:"check_latency_ns"`
}

// ApprovalRequest captures a suspended high-risk tool call awaiting operator HITL decision.
type ApprovalRequest struct {
	ID           string                 `json:"id"`
	CreatedAt    time.Time              `json:"created_at"`
	SessionKey   string                 `json:"session_key"`
	ToolName     string                 `json:"tool_name"`
	Arguments    map[string]interface{} `json:"arguments"`
	Reason       string                 `json:"reason"`
	RiskLevel    string                 `json:"risk_level"` // medium | high | critical
	Status       string                 `json:"status"`     // pending | approved | rejected
	OperatorNote string                 `json:"operator_note,omitempty"`
	ModifiedArgs map[string]interface{} `json:"modified_args,omitempty"`
	ResolvedAt   time.Time              `json:"resolved_at,omitempty"`
}

// BudgetTracker tracks per-mission or per-subagent spend & tokens using lock-free atomics.
type BudgetTracker struct {
	costMicroUSD atomic.Int64 // USD * 1,000,000
	tokensUsed   atomic.Int64
	isSubAgent   bool
}

func NewBudgetTracker(isSubAgent bool) *BudgetTracker {
	return &BudgetTracker{isSubAgent: isSubAgent}
}

func (b *BudgetTracker) AddUsage(tokens int, costUSD float64) {
	if tokens > 0 {
		b.tokensUsed.Add(int64(tokens))
	}
	if costUSD > 0 {
		b.costMicroUSD.Add(int64(costUSD * 1_000_000))
	}
}

func (b *BudgetTracker) Tokens() int64    { return b.tokensUsed.Load() }
func (b *BudgetTracker) CostUSD() float64 { return float64(b.costMicroUSD.Load()) / 1_000_000.0 }

// EventCallback broadcasts real-time business/HITL events over SSE.
type EventCallback func(eventType string, data interface{})

// Verifier enforces deterministic schema validation, atomic budget caps, and persistent HITL gates.
type Verifier struct {
	mu           sync.RWMutex
	policy       config.BusinessEngineConfig
	approvalPath string
	approvals    map[string]*ApprovalRequest
	waiters      map[string]chan *ApprovalRequest
	onEvent      EventCallback
	seq          atomic.Uint64

	// Atomic counters for telemetry
	autoRepairCount atomic.Int64
	hitlGateCount   atomic.Int64
}

// NewVerifier creates a deterministic business verifier persisted in workspace/business/approvals.json.
func NewVerifier(workspace string, policy config.BusinessEngineConfig) *Verifier {
	if policy.HITLMode == "" {
		policy.HITLMode = HITLModeExternalWrites
	}
	var ap string
	if workspace != "" {
		ap = filepath.Join(workspace, "business", "approvals.json")
	}
	v := &Verifier{
		policy:       policy,
		approvalPath: ap,
		approvals:    make(map[string]*ApprovalRequest, 16),
		waiters:      make(map[string]chan *ApprovalRequest, 8),
	}
	if ap != "" {
		_ = v.loadApprovals()
	}
	return v
}

func (v *Verifier) SetEventCallback(cb EventCallback) {
	v.mu.Lock()
	v.onEvent = cb
	v.mu.Unlock()
}

func (v *Verifier) GetPolicy() config.BusinessEngineConfig {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.policy
}

func (v *Verifier) UpdatePolicy(p config.BusinessEngineConfig) {
	if p.HITLMode == "" {
		p.HITLMode = HITLModeExternalWrites
	}
	v.mu.Lock()
	v.policy = p
	cb := v.onEvent
	v.mu.Unlock()
	if cb != nil {
		cb("BUSINESS_CONFIG_UPDATED", p)
	}
}

func (v *Verifier) AutoRepairCount() int64 { return v.autoRepairCount.Load() }
func (v *Verifier) HITLGateCount() int64   { return v.hitlGateCount.Load() }

// VerifyToolCall evaluates a tool call in <0.2ms. Read-only tools bypass policy overhead immediately.
func (v *Verifier) VerifyToolCall(
	sessionKey string,
	toolName string,
	schema map[string]interface{},
	args map[string]interface{},
	isReadOnly bool,
	budget *BudgetTracker,
) VerifyDecision {
	start := time.Now()
	if isReadOnly {
		return VerifyDecision{Action: ActionAllow, CheckLatency: time.Since(start)}
	}

	v.mu.RLock()
	policy := v.policy
	v.mu.RUnlock()

	// 1. Atomic Mission & Subagent Budget Cap Enforcement
	if budget != nil {
		if policy.MaxTokensPerMission > 0 && budget.Tokens() >= int64(policy.MaxTokensPerMission) {
			return VerifyDecision{
				Action:       ActionBlockBudget,
				Reason:       fmt.Sprintf("mission token budget exceeded (%d / %d tokens)", budget.Tokens(), policy.MaxTokensPerMission),
				CheckLatency: time.Since(start),
			}
		}
		capUSD := policy.MaxCostUSDPerMission
		if budget.isSubAgent && policy.MaxSubAgentBudgetUSD > 0 {
			capUSD = policy.MaxSubAgentBudgetUSD
		}
		if capUSD > 0 && budget.CostUSD() >= capUSD {
			return VerifyDecision{
				Action:       ActionBlockBudget,
				Reason:       fmt.Sprintf("cost budget exceeded ($%.4f / $%.2f USD)", budget.CostUSD(), capUSD),
				CheckLatency: time.Since(start),
			}
		}
	}

	// 2. Deterministic Payload & Schema Contract Validation (1-pass auto-repair)
	if policy.SchemaVerifierEnabled && schema != nil {
		if errMsg := validateArgsAgainstSchema(schema, args); errMsg != "" {
			if policy.AutoRepairEnabled {
				v.autoRepairCount.Add(1)
				return VerifyDecision{
					Action:       ActionAutoRepair,
					Reason:       fmt.Sprintf("schema validation failed for %s: %s — fix parameters and retry once", toolName, errMsg),
					CheckLatency: time.Since(start),
				}
			}
			return VerifyDecision{
				Action:       ActionAutoRepair,
				Reason:       fmt.Sprintf("schema validation failed for %s: %s", toolName, errMsg),
				CheckLatency: time.Since(start),
			}
		}
	}

	// 3. Human-in-the-Loop (HITL) Risk Gate
	if requiresHITL, riskLevel, reason := evaluateHITLRisk(policy.HITLMode, toolName, args); requiresHITL {
		req := v.createApproval(sessionKey, toolName, args, riskLevel, reason)
		v.hitlGateCount.Add(1)
		return VerifyDecision{
			Action:       ActionAwaitApproval,
			Reason:       reason,
			Approval:     req,
			CheckLatency: time.Since(start),
		}
	}

	return VerifyDecision{Action: ActionAllow, CheckLatency: time.Since(start)}
}

// WaitForApproval blocks until the operator resolves approvalID or ctx expires.
func (v *Verifier) WaitForApproval(ctx context.Context, approvalID string) (*ApprovalRequest, error) {
	v.mu.Lock()
	req, ok := v.approvals[approvalID]
	if !ok {
		v.mu.Unlock()
		return nil, fmt.Errorf("approval %q not found", approvalID)
	}
	if req.Status != ApprovalPending {
		cp := cloneApproval(req)
		v.mu.Unlock()
		return cp, nil
	}
	ch, exists := v.waiters[approvalID]
	if !exists {
		ch = make(chan *ApprovalRequest, 1)
		v.waiters[approvalID] = ch
	}
	v.mu.Unlock()

	select {
	case resolved := <-ch:
		return resolved, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ResolveApproval approves or rejects a pending HITL request and wakes any waiting goroutine.
func (v *Verifier) ResolveApproval(id, decision, note string, modifiedArgs map[string]interface{}) (*ApprovalRequest, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != ApprovalApproved && decision != "approve" && decision != ApprovalRejected && decision != "reject" {
		return nil, fmt.Errorf("invalid decision %q (must be approve or reject)", decision)
	}
	if decision == "approve" {
		decision = ApprovalApproved
	} else if decision == "reject" {
		decision = ApprovalRejected
	}

	v.mu.Lock()
	req, ok := v.approvals[id]
	if !ok {
		v.mu.Unlock()
		return nil, fmt.Errorf("approval %q not found", id)
	}
	req.Status = decision
	req.OperatorNote = note
	if modifiedArgs != nil {
		req.ModifiedArgs = cloneMap(modifiedArgs)
	}
	req.ResolvedAt = time.Now().UTC()
	cp := cloneApproval(req)
	ch := v.waiters[id]
	delete(v.waiters, id)
	cb := v.onEvent
	_ = v.saveApprovalsLocked()
	v.mu.Unlock()

	if ch != nil {
		select {
		case ch <- cp:
		default:
		}
	}
	if cb != nil {
		cb("APPROVAL_RESOLVED", cp)
	}
	return cp, nil
}

// ListApprovals returns approval requests optionally filtered by status ("" = all), newest first.
func (v *Verifier) ListApprovals(status string) []*ApprovalRequest {
	v.mu.RLock()
	defer v.mu.RUnlock()
	statusLower := strings.ToLower(strings.TrimSpace(status))
	out := make([]*ApprovalRequest, 0, len(v.approvals))
	for _, req := range v.approvals {
		if statusLower != "" && statusLower != "all" && req.Status != statusLower {
			continue
		}
		out = append(out, cloneApproval(req))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func (v *Verifier) createApproval(sessionKey, toolName string, args map[string]interface{}, riskLevel, reason string) *ApprovalRequest {
	n := v.seq.Add(1)
	req := &ApprovalRequest{
		ID:         fmt.Sprintf("apr-%d-%d", time.Now().UnixMilli(), n),
		CreatedAt:  time.Now().UTC(),
		SessionKey: sessionKey,
		ToolName:   toolName,
		Arguments:  cloneMap(args),
		Reason:     reason,
		RiskLevel:  riskLevel,
		Status:     ApprovalPending,
	}

	v.mu.Lock()
	v.approvals[req.ID] = req
	v.waiters[req.ID] = make(chan *ApprovalRequest, 1)
	cb := v.onEvent
	_ = v.saveApprovalsLocked()
	cp := cloneApproval(req)
	v.mu.Unlock()

	if cb != nil {
		cb("APPROVAL_REQUIRED", cp)
	}
	return cp
}

func (v *Verifier) loadApprovals() error {
	data, err := os.ReadFile(v.approvalPath) // #nosec G304
	if err != nil {
		return err
	}
	var list []*ApprovalRequest
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	for _, req := range list {
		if req != nil && req.ID != "" {
			v.approvals[req.ID] = req
		}
	}
	return nil
}

func (v *Verifier) saveApprovalsLocked() error {
	if v.approvalPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(v.approvalPath), 0700); err != nil {
		return err
	}
	list := make([]*ApprovalRequest, 0, len(v.approvals))
	for _, req := range v.approvals {
		list = append(list, req)
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := v.approvalPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, v.approvalPath)
}

func evaluateHITLRisk(mode, toolName string, args map[string]interface{}) (bool, string, string) {
	if mode == HITLModeOff {
		return false, "", ""
	}
	// Explicit caller flag always triggers HITL unless mode == off
	if reqFlag, ok := args["require_approval"].(bool); ok && reqFlag {
		return true, "high", fmt.Sprintf("explicit require_approval policy on tool %s", toolName)
	}
	// Dry-run webhooks are safe simulations and never need HITL
	if dryRun, ok := args["dry_run"].(bool); ok && dryRun {
		return false, "", ""
	}

	switch mode {
	case HITLModeStrict:
		return true, "high", fmt.Sprintf("strict HITL mode requires approval for mutating tool %s", toolName)
	case HITLModeExternalWrites:
		if toolName == "enterprise_webhook" {
			return true, "high", "outbound enterprise_webhook call requires operator approval"
		}
		if strings.HasPrefix(toolName, "mcp_") {
			return true, "high", fmt.Sprintf("external MCP tool %s requires operator approval", toolName)
		}
		if toolName == "exec" {
			cmd, _ := args["command"].(string)
			lower := strings.ToLower(cmd)
			if strings.Contains(lower, "curl ") || strings.Contains(lower, "wget ") ||
				strings.Contains(lower, "git push") || strings.Contains(lower, "rm ") ||
				strings.Contains(lower, "chmod ") || strings.Contains(lower, "kubectl ") {
				return true, "critical", fmt.Sprintf("high-risk shell command requires approval: %s", cmd)
			}
		}
	}
	return false, "", ""
}

func validateArgsAgainstSchema(schema, args map[string]interface{}) string {
	// Check required parameters
	switch req := schema["required"].(type) {
	case []string:
		for _, k := range req {
			val, exists := args[k]
			if !exists || val == nil {
				return fmt.Sprintf("missing required parameter %q", k)
			}
			if s, ok := val.(string); ok && strings.TrimSpace(s) == "" {
				return fmt.Sprintf("required parameter %q must not be empty", k)
			}
		}
	case []interface{}:
		for _, raw := range req {
			k, _ := raw.(string)
			if k == "" {
				continue
			}
			val, exists := args[k]
			if !exists || val == nil {
				return fmt.Sprintf("missing required parameter %q", k)
			}
		}
	}

	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		return ""
	}
	for k, val := range args {
		if val == nil {
			continue
		}
		propDef, exists := props[k].(map[string]interface{})
		if !exists {
			continue
		}
		expectedType, _ := propDef["type"].(string)
		switch expectedType {
		case "string":
			if _, ok := val.(string); !ok {
				return fmt.Sprintf("parameter %q must be a string", k)
			}
		case "boolean":
			if _, ok := val.(bool); !ok {
				return fmt.Sprintf("parameter %q must be a boolean", k)
			}
		case "integer", "number":
			switch val.(type) {
			case float64, float32, int, int64, int32:
			default:
				return fmt.Sprintf("parameter %q must be a %s", k, expectedType)
			}
		case "object":
			if _, ok := val.(map[string]interface{}); !ok {
				return fmt.Sprintf("parameter %q must be an object", k)
			}
		case "array":
			switch val.(type) {
			case []interface{}, []string:
			default:
				return fmt.Sprintf("parameter %q must be an array", k)
			}
		}
	}
	return ""
}

func cloneApproval(req *ApprovalRequest) *ApprovalRequest {
	if req == nil {
		return nil
	}
	cp := *req
	cp.Arguments = cloneMap(req.Arguments)
	cp.ModifiedArgs = cloneMap(req.ModifiedArgs)
	return &cp
}

func cloneMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return nil
	}
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
