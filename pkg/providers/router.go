package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/logger"
)

// EndpointState represents the circuit-breaker health state of a provider+key route.
type EndpointState string

const (
	StateHealthy  EndpointState = "healthy"
	StateCooldown EndpointState = "cooldown"
	StateOpen     EndpointState = "open"
	StateHalfOpen EndpointState = "half_open"

	maxFailoverHistory = 50
)

// RouteEndpoint represents a single concrete provider + model + API key credential in the routing pool.
type RouteEndpoint struct {
	ID            string
	ProviderName  string
	Model         string
	APIBase       string
	KeyMasked     string
	Priority      int // Lower is preferred (0 = primary)
	Weight        int // Relative weight for weighted / round-robin selection within same priority
	ContextWindow int // Optional context window size in tokens (enables overflow-aware failover)
	Provider      LLMProvider

	// Runtime health & circuit-breaker state (guarded by FailoverRouter.mu)
	state               EndpointState
	consecutiveFailures int
	totalRequests       int64
	totalSuccesses      int64
	totalFailures       int64
	cooldownUntil       time.Time
	lastError           string
	lastErrorKind       FailureKind
	lastUsed            time.Time
}

// EndpointStatus is the JSON-safe, secret-free health snapshot exposed to Mission Control.
type EndpointStatus struct {
	ID                   string        `json:"id"`
	Provider             string        `json:"provider"`
	Model                string        `json:"model"`
	KeyMasked            string        `json:"key_masked"`
	Priority             int           `json:"priority"`
	Weight               int           `json:"weight"`
	ContextWindow        int           `json:"context_window,omitempty"`
	State                EndpointState `json:"state"`
	ConsecutiveFailures  int           `json:"consecutive_failures"`
	TotalRequests        int64         `json:"total_requests"`
	TotalSuccesses       int64         `json:"total_successes"`
	TotalFailures        int64         `json:"total_failures"`
	CooldownRemainingSec int64         `json:"cooldown_remaining_sec"`
	LastError            string        `json:"last_error,omitempty"`
	LastErrorKind        FailureKind   `json:"last_error_kind,omitempty"`
	LastUsed             time.Time     `json:"last_used,omitempty"`
}

// FailoverEvent records a provider/key rotation for structured observability and Mission Control SSE.
type FailoverEvent struct {
	Timestamp   time.Time   `json:"timestamp"`
	FromID      string      `json:"from_id"`
	ToID        string      `json:"to_id"`
	Reason      FailureKind `json:"reason"`
	StatusCode  int         `json:"status_code,omitempty"`
	CooldownSec int64       `json:"cooldown_sec"`
	Detail      string      `json:"detail,omitempty"`
}

// RouterSnapshot summarizes the live multi-provider routing pool for Mission Control.
type RouterSnapshot struct {
	Strategy         string           `json:"strategy"`
	ActiveEndpointID string           `json:"active_endpoint_id"`
	ActiveProvider   string           `json:"active_provider"`
	ActiveModel      string           `json:"active_model"`
	TotalEndpoints   int              `json:"total_endpoints"`
	HealthyEndpoints int              `json:"healthy_endpoints"`
	TotalFailovers   int64            `json:"total_failovers"`
	Endpoints        []EndpointStatus `json:"endpoints"`
	RecentFailovers  []FailoverEvent  `json:"recent_failovers"`
}

// RouterOptions configures cooldowns, circuit breaker thresholds, and routing strategy.
type RouterOptions struct {
	Strategy                string // priority | round_robin | weighted
	CooldownBase            time.Duration
	CooldownMax             time.Duration
	AuthCooldown            time.Duration
	CircuitBreakerThreshold int
	NowFunc                 func() time.Time
	OnFailover              func(FailoverEvent)
}

func defaultRouterOptions(cfg config.RoutingConfig) RouterOptions {
	opts := RouterOptions{
		Strategy:                strings.ToLower(strings.TrimSpace(cfg.Strategy)),
		CooldownBase:            time.Duration(cfg.CooldownBaseSec) * time.Second,
		CooldownMax:             time.Duration(cfg.CooldownMaxSec) * time.Second,
		AuthCooldown:            time.Duration(cfg.AuthCooldownSec) * time.Second,
		CircuitBreakerThreshold: cfg.CircuitBreakerThreshold,
		NowFunc:                 time.Now,
	}
	if opts.Strategy == "" {
		opts.Strategy = "priority"
	}
	if opts.CooldownBase <= 0 {
		opts.CooldownBase = 30 * time.Second
	}
	if opts.CooldownMax <= 0 {
		opts.CooldownMax = 10 * time.Minute
	}
	if opts.AuthCooldown <= 0 {
		opts.AuthCooldown = 30 * time.Minute
	}
	if opts.CircuitBreakerThreshold <= 0 {
		opts.CircuitBreakerThreshold = 3
	}
	return opts
}

// FailoverRouter implements LLMProvider with transparent multi-provider & multi-key routing,
// smart error classification, Retry-After cooldowns, circuit breaking, and automatic recovery probes.
type FailoverRouter struct {
	mu              sync.RWMutex
	endpoints       []*RouteEndpoint
	opts            RouterOptions
	activeID        string
	activeProvider  string
	activeModel     string
	rrCursor        int
	totalFailovers  int64
	recentFailovers []FailoverEvent
}

// NewFailoverRouter builds a thread-safe multi-provider router from an ordered slice of endpoints.
func NewFailoverRouter(endpoints []*RouteEndpoint, opts RouterOptions) (*FailoverRouter, error) {
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("failover router requires at least one endpoint")
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	if opts.CooldownBase <= 0 {
		opts.CooldownBase = 30 * time.Second
	}
	if opts.CooldownMax <= 0 {
		opts.CooldownMax = 10 * time.Minute
	}
	if opts.AuthCooldown <= 0 {
		opts.AuthCooldown = 30 * time.Minute
	}
	if opts.CircuitBreakerThreshold <= 0 {
		opts.CircuitBreakerThreshold = 3
	}
	if opts.Strategy == "" {
		opts.Strategy = "priority"
	}

	cloned := make([]*RouteEndpoint, len(endpoints))
	for i, ep := range endpoints {
		cp := *ep
		if cp.ID == "" {
			cp.ID = fmt.Sprintf("%s:%d", cp.ProviderName, i+1)
		}
		if cp.Weight <= 0 {
			cp.Weight = 1
		}
		cp.state = StateHealthy
		cloned[i] = &cp
	}

	// Deterministic sort by Priority ascending, then Weight descending
	sort.SliceStable(cloned, func(i, j int) bool {
		if cloned[i].Priority != cloned[j].Priority {
			return cloned[i].Priority < cloned[j].Priority
		}
		return cloned[i].Weight > cloned[j].Weight
	})

	return &FailoverRouter{
		endpoints:       cloned,
		opts:            opts,
		activeID:        cloned[0].ID,
		activeProvider:  cloned[0].ProviderName,
		activeModel:     cloned[0].Model,
		recentFailovers: make([]FailoverEvent, 0, 16),
	}, nil
}

// SetFailoverCallback registers an optional callback invoked on every failover rotation.
func (r *FailoverRouter) SetFailoverCallback(cb func(FailoverEvent)) {
	r.mu.Lock()
	r.opts.OnFailover = cb
	r.mu.Unlock()
}

// GetDefaultModel returns the active endpoint's configured model.
func (r *FailoverRouter) GetDefaultModel() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.activeModel
}

// ActiveInfo returns the currently active provider name and model.
func (r *FailoverRouter) ActiveInfo() (provider, model string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.activeProvider, r.activeModel
}

// Snapshot returns a secret-free observability snapshot of the routing pool.
func (r *FailoverRouter) Snapshot() RouterSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()

	now := r.opts.NowFunc()
	eps := make([]EndpointStatus, len(r.endpoints))
	healthy := 0

	for i, ep := range r.endpoints {
		st := ep.state
		var remSec int64
		if st == StateCooldown || st == StateOpen {
			if now.Before(ep.cooldownUntil) {
				remSec = int64(ep.cooldownUntil.Sub(now).Seconds())
				if remSec == 0 {
					remSec = 1
				}
			} else {
				st = StateHalfOpen
			}
		}
		if st == StateHealthy || st == StateHalfOpen {
			healthy++
		}
		eps[i] = EndpointStatus{
			ID:                   ep.ID,
			Provider:             ep.ProviderName,
			Model:                ep.Model,
			KeyMasked:            ep.KeyMasked,
			Priority:             ep.Priority,
			Weight:               ep.Weight,
			ContextWindow:        ep.ContextWindow,
			State:                st,
			ConsecutiveFailures:  ep.consecutiveFailures,
			TotalRequests:        ep.totalRequests,
			TotalSuccesses:       ep.totalSuccesses,
			TotalFailures:        ep.totalFailures,
			CooldownRemainingSec: remSec,
			LastError:            ep.lastError,
			LastErrorKind:        ep.lastErrorKind,
			LastUsed:             ep.lastUsed,
		}
	}

	failovers := make([]FailoverEvent, len(r.recentFailovers))
	for i := range r.recentFailovers {
		failovers[i] = r.recentFailovers[len(r.recentFailovers)-1-i]
	}

	return RouterSnapshot{
		Strategy:         r.opts.Strategy,
		ActiveEndpointID: r.activeID,
		ActiveProvider:   r.activeProvider,
		ActiveModel:      r.activeModel,
		TotalEndpoints:   len(r.endpoints),
		HealthyEndpoints: healthy,
		TotalFailovers:   r.totalFailovers,
		Endpoints:        eps,
		RecentFailovers:  failovers,
	}
}

// Chat transparently routes the LLM call across healthy/half-open endpoints, automatically
// failing over on rotatable errors (429/quota/5xx/timeout/401/403/404) without losing state.
func (r *FailoverRouter) Chat(ctx context.Context, messages []Message, tools []ToolDefinition, model string, options map[string]interface{}) (*LLMResponse, error) {
	candidates := r.selectCandidates(0)
	if len(candidates) == 0 {
		// All endpoints are currently in cooldown; try the one whose cooldown expires soonest as last resort
		candidates = r.selectSoonestCooldown()
	}

	attempted := make(map[string]bool, len(candidates))
	var lastErr error
	var prevFailed *RouteEndpoint
	var prevClass FailureClassification

	for idx := 0; idx < len(candidates); idx++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		ep := candidates[idx]
		if attempted[ep.ID] {
			continue
		}
		attempted[ep.ID] = true

		// Use the endpoint's own configured model (critical when rotating e.g. NVIDIA -> Groq -> Gemini)
		targetModel := ep.Model
		if targetModel == "" {
			targetModel = model
		}

		if prevFailed != nil {
			r.recordFailover(prevFailed, ep, prevClass, lastErr)
		}

		callStart := r.opts.NowFunc()
		resp, err := ep.Provider.Chat(ctx, messages, tools, targetModel, options)
		if err == nil {
			r.recordSuccess(ep, callStart)
			if resp != nil {
				if resp.DurationMS == 0 {
					resp.DurationMS = int(r.opts.NowFunc().Sub(callStart).Milliseconds())
				}
				resp.Provider = ep.ProviderName
				resp.Model = targetModel
			}
			return resp, nil
		}

		lastErr = err
		classification := ClassifyFailure(err)

		// Context overflow: only rotate if another endpoint has a strictly larger ContextWindow
		if classification.RequireLargerCtx {
			larger := r.selectCandidates(ep.ContextWindow)
			foundLarger := false
			for _, l := range larger {
				if !attempted[l.ID] {
					candidates = append(candidates, l)
					foundLarger = true
				}
			}
			if !foundLarger {
				return nil, err
			}
			prevFailed = ep
			prevClass = classification
			continue
		}

		// Non-rotatable errors (caller cancel, 400 malformed tool schema) -> return immediately
		if !classification.Rotatable {
			return nil, err
		}

		// Rotatable failure -> mark cooldown / open circuit and advance to next candidate
		r.recordFailure(ep, classification, err)
		prevFailed = ep
		prevClass = classification
	}

	if lastErr != nil {
		return nil, fmt.Errorf("all %d configured LLM endpoints failed (last error: %w)", len(attempted), lastErr)
	}
	return nil, fmt.Errorf("no healthy LLM provider endpoints available")
}

func (r *FailoverRouter) selectCandidates(minContextWindow int) []*RouteEndpoint {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.opts.NowFunc()
	eligible := make([]*RouteEndpoint, 0, len(r.endpoints))
	for _, ep := range r.endpoints {
		if minContextWindow > 0 && ep.ContextWindow <= minContextWindow {
			continue
		}
		if ep.state == StateCooldown || ep.state == StateOpen {
			if now.Before(ep.cooldownUntil) {
				continue
			}
			// Cooldown expired -> transition to half-open recovery probe
			ep.state = StateHalfOpen
		}
		eligible = append(eligible, ep)
	}

	if len(eligible) <= 1 {
		return eligible
	}

	// For round_robin or weighted strategies, rotate starting index within the highest-priority tier
	if r.opts.Strategy == "round_robin" || r.opts.Strategy == "weighted" {
		topPrio := eligible[0].Priority
		topEnd := 0
		for topEnd < len(eligible) && eligible[topEnd].Priority == topPrio {
			topEnd++
		}
		if topEnd > 1 {
			shift := r.rrCursor % topEnd
			r.rrCursor++
			rotated := make([]*RouteEndpoint, 0, len(eligible))
			rotated = append(rotated, eligible[shift:topEnd]...)
			rotated = append(rotated, eligible[:shift]...)
			rotated = append(rotated, eligible[topEnd:]...)
			return rotated
		}
	}

	return eligible
}

func (r *FailoverRouter) selectSoonestCooldown() []*RouteEndpoint {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]*RouteEndpoint, len(r.endpoints))
	copy(out, r.endpoints)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].cooldownUntil.Before(out[j].cooldownUntil)
	})
	return out
}

func (r *FailoverRouter) recordSuccess(ep *RouteEndpoint, usedAt time.Time) {
	r.mu.Lock()
	ep.totalRequests++
	ep.totalSuccesses++
	ep.consecutiveFailures = 0
	ep.state = StateHealthy
	ep.cooldownUntil = time.Time{}
	ep.lastError = ""
	ep.lastErrorKind = FailureNone
	ep.lastUsed = usedAt
	r.activeID = ep.ID
	r.activeProvider = ep.ProviderName
	r.activeModel = ep.Model
	r.mu.Unlock()
}

func (r *FailoverRouter) recordFailure(ep *RouteEndpoint, c FailureClassification, err error) {
	r.mu.Lock()
	now := r.opts.NowFunc()
	ep.totalRequests++
	ep.totalFailures++
	ep.consecutiveFailures++
	ep.lastUsed = now
	ep.lastErrorKind = c.Kind
	ep.lastError = sanitizeErrorString(err.Error())

	cooldown := r.computeCooldownLocked(ep, c)
	ep.cooldownUntil = now.Add(cooldown)
	if c.OpenCircuitNow || ep.consecutiveFailures >= r.opts.CircuitBreakerThreshold {
		ep.state = StateOpen
	} else {
		ep.state = StateCooldown
	}
	consec := ep.consecutiveFailures
	stateStr := string(ep.state)
	r.mu.Unlock()

	logger.WarnCF("providers", "LLM endpoint entered cooldown", map[string]interface{}{
		"endpoint":             ep.ID,
		"provider":             ep.ProviderName,
		"model":                ep.Model,
		"key":                  ep.KeyMasked,
		"failure_kind":         string(c.Kind),
		"status_code":          c.StatusCode,
		"consecutive_failures": consec,
		"cooldown_sec":         int64(cooldown.Seconds()),
		"state":                stateStr,
	})
}

func (r *FailoverRouter) computeCooldownLocked(ep *RouteEndpoint, c FailureClassification) time.Duration {
	if c.Kind == FailureAuth {
		return r.opts.AuthCooldown
	}
	base := c.SuggestedCooldown
	if base <= 0 {
		base = r.opts.CooldownBase
	}
	// Exponential multiplier for repeated consecutive failures: 1x, 2x, 4x... capped at CooldownMax
	shift := ep.consecutiveFailures - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 5 {
		shift = 5
	}
	d := base * time.Duration(1<<shift)
	if d > r.opts.CooldownMax && c.Kind != FailureAuth {
		d = r.opts.CooldownMax
	}
	return d
}

func (r *FailoverRouter) recordFailover(from, to *RouteEndpoint, c FailureClassification, err error) {
	r.mu.Lock()
	now := r.opts.NowFunc()
	var cdSec int64
	if now.Before(from.cooldownUntil) {
		cdSec = int64(from.cooldownUntil.Sub(now).Seconds())
	}
	evt := FailoverEvent{
		Timestamp:   now.UTC(),
		FromID:      from.ID,
		ToID:        to.ID,
		Reason:      c.Kind,
		StatusCode:  c.StatusCode,
		CooldownSec: cdSec,
		Detail:      sanitizeErrorString(err.Error()),
	}
	r.totalFailovers++
	if len(r.recentFailovers) >= maxFailoverHistory {
		copy(r.recentFailovers, r.recentFailovers[1:])
		r.recentFailovers[len(r.recentFailovers)-1] = evt
	} else {
		r.recentFailovers = append(r.recentFailovers, evt)
	}
	cb := r.opts.OnFailover
	r.mu.Unlock()

	logger.WarnCF("providers", "Failover rotating LLM endpoint", map[string]interface{}{
		"from_endpoint": from.ID,
		"to_endpoint":   to.ID,
		"reason":        string(c.Kind),
		"status_code":   c.StatusCode,
		"cooldown_sec":  cdSec,
	})
	if cb != nil {
		cb(evt)
	}
}

func sanitizeErrorString(s string) string {
	if len(s) > 220 {
		s = s[:220] + "..."
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", "")
}

// ParseFallbacksEnv parses RDXCLAW_FALLBACKS from either JSON array or compact semicolon-delimited form:
// "groq:llama-3.3-70b-versatile:gsk_xxx;nvidia:moonshotai/kimi-k2.5:nvapi-xxx"
func ParseFallbacksEnv(raw string) []config.FallbackConfig {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var parsed []config.FallbackConfig
		if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
			return parsed
		}
	}
	var out []config.FallbackConfig
	for i, entry := range strings.Split(raw, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, ":", 4)
		if len(parts) < 2 {
			continue
		}
		fb := config.FallbackConfig{
			Provider: strings.TrimSpace(parts[0]),
			Model:    strings.TrimSpace(parts[1]),
			Priority: i + 1,
		}
		if len(parts) >= 3 {
			fb.APIKey = strings.TrimSpace(parts[2])
		}
		if len(parts) >= 4 {
			fb.APIBase = strings.TrimSpace(parts[3])
		}
		if fb.Provider != "" && fb.Model != "" {
			out = append(out, fb)
		}
	}
	return out
}
