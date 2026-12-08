package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
)

const (
	DefaultMaxPayloadBytes int64 = 256 * 1024 // 256 KB
	DefaultRateLimitPerMin       = 30
	maxRecentRuns                = 50
)

// Runner executes a trigger's rendered prompt inside an isolated session.
type Runner func(ctx context.Context, sessionKey, channel, chatID, prompt string) (string, error)

// SessionRegistrar optionally creates and titles the isolated session before async execution.
type SessionRegistrar func(sessionKey, title string) error

// EventObserver receives lifecycle updates for SSE / activity feeds without exposing secrets.
type EventObserver func(run TriggerRun)

// TriggerRun records a single webhook invocation (secret-free).
type TriggerRun struct {
	RunID      string    `json:"run_id"`
	TriggerID  string    `json:"trigger_id"`
	Event      string    `json:"event,omitempty"`
	SessionKey string    `json:"session_key"`
	Status     string    `json:"status"` // accepted | completed | failed
	StartedAt  time.Time `json:"started_at"`
	DurationMs int64     `json:"duration_ms,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// TriggerSummary exposes secret-free trigger metadata for Mission Control observability.
type TriggerSummary struct {
	ID            string    `json:"id"`
	Name          string    `json:"name,omitempty"`
	Enabled       bool      `json:"enabled"`
	AuthMode      string    `json:"auth_mode"` // hmac_sha256 | bearer | server_key
	Skill         string    `json:"skill,omitempty"`
	Channel       string    `json:"channel"`
	SessionPrefix string    `json:"session_prefix"`
	TotalRuns     int64     `json:"total_runs"`
	LastStatus    string    `json:"last_status,omitempty"`
	LastRunAt     time.Time `json:"last_run_at,omitempty"`
}

// Snapshot is returned by GET /v1/hooks (never contains secrets).
type Snapshot struct {
	Enabled    bool             `json:"enabled"`
	Triggers   []TriggerSummary `json:"triggers"`
	RecentRuns []TriggerRun     `json:"recent_runs"`
}

type triggerRateWindow struct {
	count   int
	resetAt time.Time
}

type triggerState struct {
	cfg        config.TriggerConfig
	totalRuns  int64
	lastStatus string
	lastRunAt  time.Time
	rateWin    triggerRateWindow
}

// Manager handles opt-in inbound HTTP event triggers cleanly isolated from AgentLoop internals.
type Manager struct {
	mu               sync.RWMutex
	triggers         map[string]*triggerState
	order            []string
	recentRuns       []TriggerRun
	serverAPIKey     string
	runner           Runner
	sessionRegistrar SessionRegistrar
	observer         EventObserver
	runTimeout       time.Duration
	nowFunc          func() time.Time
	seq              atomic.Uint64
}

// Options configures the isolated Trigger Manager.
type Options struct {
	ServerAPIKey     string
	Runner           Runner
	SessionRegistrar SessionRegistrar
	Observer         EventObserver
	RunTimeout       time.Duration
	NowFunc          func() time.Time
}

// NewManager creates a new inbound trigger manager from config.
// When cfgs is empty, the manager is a zero-overhead no-op.
func NewManager(cfgs []config.TriggerConfig, opts Options) *Manager {
	if opts.RunTimeout <= 0 {
		opts.RunTimeout = 10 * time.Minute
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	m := &Manager{
		triggers:         make(map[string]*triggerState, len(cfgs)),
		order:            make([]string, 0, len(cfgs)),
		recentRuns:       make([]TriggerRun, 0, 16),
		serverAPIKey:     strings.TrimSpace(opts.ServerAPIKey),
		runner:           opts.Runner,
		sessionRegistrar: opts.SessionRegistrar,
		observer:         opts.Observer,
		runTimeout:       opts.RunTimeout,
		nowFunc:          opts.NowFunc,
	}
	for _, c := range cfgs {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			continue
		}
		c.ID = id
		if strings.TrimSpace(c.Channel) == "" {
			c.Channel = "trigger"
		}
		if strings.TrimSpace(c.SessionPrefix) == "" {
			c.SessionPrefix = "hook-" + sanitizeID(id)
		}
		if c.MaxPayloadBytes <= 0 {
			c.MaxPayloadBytes = DefaultMaxPayloadBytes
		}
		if c.RateLimitPerMin <= 0 {
			c.RateLimitPerMin = DefaultRateLimitPerMin
		}
		if _, exists := m.triggers[id]; !exists {
			m.order = append(m.order, id)
		}
		m.triggers[id] = &triggerState{cfg: c}
	}
	return m
}

// Count returns the number of configured triggers.
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.triggers)
}

// Snapshot returns secret-free metadata and recent run history for Mission Control.
func (m *Manager) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	summaries := make([]TriggerSummary, 0, len(m.order))
	for _, id := range m.order {
		st := m.triggers[id]
		authMode := "server_key"
		if st.cfg.Secret != "" {
			authMode = "hmac_sha256"
		} else if st.cfg.BearerToken != "" {
			authMode = "bearer"
		}
		summaries = append(summaries, TriggerSummary{
			ID:            st.cfg.ID,
			Name:          st.cfg.Name,
			Enabled:       st.cfg.Enabled,
			AuthMode:      authMode,
			Skill:         st.cfg.Skill,
			Channel:       st.cfg.Channel,
			SessionPrefix: st.cfg.SessionPrefix,
			TotalRuns:     st.totalRuns,
			LastStatus:    st.lastStatus,
			LastRunAt:     st.lastRunAt,
		})
	}
	runs := make([]TriggerRun, len(m.recentRuns))
	copy(runs, m.recentRuns)

	return Snapshot{
		Enabled:    len(summaries) > 0,
		Triggers:   summaries,
		RecentRuns: runs,
	}
}

// HandleHTTP processes POST /v1/hooks/{trigger_id}.
func (m *Manager) HandleHTTP(w http.ResponseWriter, r *http.Request, triggerID string) {
	triggerID = strings.TrimSpace(triggerID)
	if triggerID == "" {
		writeJSONError(w, http.StatusNotFound, "trigger_not_found", "trigger not found")
		return
	}

	m.mu.Lock()
	st, ok := m.triggers[triggerID]
	if !ok || !st.cfg.Enabled {
		m.mu.Unlock()
		writeJSONError(w, http.StatusNotFound, "trigger_not_found", "trigger not found or disabled")
		return
	}

	// Per-trigger rate limiting
	now := m.nowFunc()
	if now.After(st.rateWin.resetAt) {
		st.rateWin.count = 0
		st.rateWin.resetAt = now.Add(time.Minute)
	}
	if st.rateWin.count >= st.cfg.RateLimitPerMin {
		m.mu.Unlock()
		writeJSONError(w, http.StatusTooManyRequests, "trigger_rate_limited", "trigger rate limit exceeded")
		return
	}
	st.rateWin.count++
	cfg := st.cfg
	m.mu.Unlock()

	// Enforce payload size limit before reading body into memory
	limited := io.LimitReader(r.Body, cfg.MaxPayloadBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_body", "failed to read webhook payload")
		return
	}
	if int64(len(body)) > cfg.MaxPayloadBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large",
			fmt.Sprintf("payload exceeds max_payload_bytes (%d)", cfg.MaxPayloadBytes))
		return
	}

	// Authenticate request (HMAC-SHA256 or bearer fallback)
	if !m.verifyAuth(r, cfg, body) {
		writeJSONError(w, http.StatusUnauthorized, "invalid_signature", "webhook signature or bearer token verification failed")
		return
	}

	eventType := firstNonEmpty(
		r.Header.Get("X-GitHub-Event"),
		r.Header.Get("X-Event-Type"),
		r.Header.Get("X-Webhook-Event"),
	)
	seq := m.seq.Add(1)
	sessionKey := fmt.Sprintf("%s-%d-%d", cfg.SessionPrefix, now.UnixMilli(), seq)
	runID := fmt.Sprintf("trig-%d-%d", now.UnixMilli(), seq)
	prompt := BuildPrompt(cfg, eventType, string(body))

	// Register session with readable title for Mission Control // TERMINAL & // MISSION_LOGS
	if m.sessionRegistrar != nil {
		title := cfg.Name
		if title == "" {
			title = cfg.ID
		}
		if eventType != "" {
			title = fmt.Sprintf("[HOOK] %s (%s)", title, eventType)
		} else {
			title = fmt.Sprintf("[HOOK] %s", title)
		}
		_ = m.sessionRegistrar(sessionKey, title)
	}

	run := TriggerRun{
		RunID:      runID,
		TriggerID:  cfg.ID,
		Event:      eventType,
		SessionKey: sessionKey,
		Status:     "accepted",
		StartedAt:  now.UTC(),
	}
	m.recordRun(cfg.ID, run)

	if m.runner != nil {
		go m.executeAsync(cfg, run, prompt)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"accepted":    true,
		"run_id":      runID,
		"trigger_id":  cfg.ID,
		"session_key": sessionKey,
	})
}

func (m *Manager) executeAsync(cfg config.TriggerConfig, run TriggerRun, prompt string) {
	ctx, cancel := context.WithTimeout(context.Background(), m.runTimeout)
	defer cancel()

	start := m.nowFunc()
	_, err := m.runner(ctx, run.SessionKey, cfg.Channel, cfg.ID, prompt)
	run.DurationMs = m.nowFunc().Sub(start).Milliseconds()
	if err != nil {
		run.Status = "failed"
		errStr := err.Error()
		if len(errStr) > 200 {
			errStr = errStr[:200] + "..."
		}
		run.Error = errStr
	} else {
		run.Status = "completed"
	}
	m.recordRun(cfg.ID, run)
}

func (m *Manager) recordRun(triggerID string, run TriggerRun) {
	m.mu.Lock()
	if st, ok := m.triggers[triggerID]; ok {
		if run.Status == "accepted" {
			st.totalRuns++
		}
		st.lastStatus = run.Status
		st.lastRunAt = run.StartedAt
	}
	// Update existing run entry if present, otherwise append to bounded ring buffer
	updated := false
	for i := len(m.recentRuns) - 1; i >= 0; i-- {
		if m.recentRuns[i].RunID == run.RunID {
			m.recentRuns[i] = run
			updated = true
			break
		}
	}
	if !updated {
		if len(m.recentRuns) >= maxRecentRuns {
			copy(m.recentRuns, m.recentRuns[1:])
			m.recentRuns[len(m.recentRuns)-1] = run
		} else {
			m.recentRuns = append(m.recentRuns, run)
		}
	}
	obs := m.observer
	m.mu.Unlock()

	if obs != nil {
		obs(run)
	}
}

func (m *Manager) verifyAuth(r *http.Request, cfg config.TriggerConfig, body []byte) bool {
	// 1. If HMAC secret is configured, verify constant-time HMAC-SHA256 signature.
	if cfg.Secret != "" {
		sigHeader := ""
		if cfg.SignatureHeader != "" {
			sigHeader = strings.TrimSpace(r.Header.Get(cfg.SignatureHeader))
		}
		if sigHeader == "" {
			sigHeader = firstNonEmpty(
				r.Header.Get("X-Hub-Signature-256"),
				r.Header.Get("X-RDxClaw-Signature"),
				r.Header.Get("X-Signature-256"),
			)
		}
		if sigHeader != "" && VerifyHMACSHA256(cfg.Secret, body, sigHeader) {
			return true
		}
		// Optional bearer fallback only if explicitly configured on the trigger
		if cfg.BearerToken != "" && verifyBearer(r, cfg.BearerToken) {
			return true
		}
		return false
	}

	// 2. Per-trigger bearer token
	if cfg.BearerToken != "" {
		return verifyBearer(r, cfg.BearerToken)
	}

	// 3. Fallback to server API key (never allow unauthenticated execution)
	if m.serverAPIKey != "" {
		return verifyBearer(r, m.serverAPIKey)
	}
	return false
}

// VerifyHMACSHA256 verifies a hex-encoded HMAC-SHA256 signature (with optional "sha256=" prefix) in constant time.
func VerifyHMACSHA256(secret string, payload []byte, signatureHeader string) bool {
	sig := strings.TrimSpace(signatureHeader)
	if strings.HasPrefix(strings.ToLower(sig), "sha256=") {
		sig = sig[7:]
	}
	decoded, err := hex.DecodeString(sig)
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	expected := mac.Sum(nil)
	return subtle.ConstantTimeCompare(decoded, expected) == 1
}

func verifyBearer(r *http.Request, expected string) bool {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	parts := strings.SplitN(auth, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	tok := strings.TrimSpace(parts[1])
	if len(tok) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(expected)) == 1
}

// BuildPrompt renders a trigger's prompt template or produces a structured default prompt.
func BuildPrompt(cfg config.TriggerConfig, eventType, payload string) string {
	var b strings.Builder
	if strings.TrimSpace(cfg.Skill) != "" {
		fmt.Fprintf(&b, "Use skill `%s` to handle this inbound webhook event.\n\n", strings.TrimSpace(cfg.Skill))
	}
	if strings.TrimSpace(cfg.PromptTemplate) != "" {
		rendered := cfg.PromptTemplate
		rendered = strings.ReplaceAll(rendered, "{{trigger_id}}", cfg.ID)
		rendered = strings.ReplaceAll(rendered, "{{event}}", eventType)
		rendered = strings.ReplaceAll(rendered, "{{payload}}", payload)
		b.WriteString(rendered)
		return b.String()
	}

	fmt.Fprintf(&b, "[Inbound Event Trigger: %s]\n", cfg.ID)
	if eventType != "" {
		fmt.Fprintf(&b, "Event: %s\n", eventType)
	}
	fmt.Fprintf(&b, "Payload:\n%s", payload)
	return b.String()
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "event"
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"error": map[string]string{
			"code":    code,
			"message": msg,
		},
	})
}
