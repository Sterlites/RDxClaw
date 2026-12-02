package business

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	roiLedgerFilename = "roi.jsonl"
	maxRecentMissions = 500
)

// MissionROI records FinOps, SLA, and business value metrics for a single mission/turn.
type MissionROI struct {
	MissionID              string    `json:"mission_id"`
	Timestamp              time.Time `json:"timestamp"`
	SessionKey             string    `json:"session_key"`
	Provider               string    `json:"provider"`
	Model                  string    `json:"model"`
	PromptCacheHitEstimate float64   `json:"prompt_cache_hit_estimate"` // 0.0 - 1.0
	TokensIn               int       `json:"tokens_in"`
	TokensOut              int       `json:"tokens_out"`
	EstimatedCostUSD       float64   `json:"estimated_cost_usd"`
	ProviderFailovers      int       `json:"provider_failovers"`
	VerifierAutoRepairs    int       `json:"verifier_auto_repairs"`
	DurationMs             int64     `json:"duration_ms"`
	SLATargetMs            int64     `json:"sla_target_ms"`
	SLACompliant           bool      `json:"sla_compliant"`
	EstimatedMinutesSaved  float64   `json:"estimated_minutes_saved"`
	EstimatedValueSavedUSD float64   `json:"estimated_value_saved_usd"`
}

// ROISummary holds cumulative KPI aggregates exposed to Mission Control.
type ROISummary struct {
	TotalMissions          int64        `json:"total_missions"`
	TotalTokensIn          int64        `json:"total_tokens_in"`
	TotalTokensOut         int64        `json:"total_tokens_out"`
	TotalCostUSD           float64      `json:"total_cost_usd"`
	AvgCacheEfficiencyPct  float64      `json:"avg_cache_efficiency_pct"`
	SLACompliancePct       float64      `json:"sla_compliance_pct"`
	TotalAutoRepairs       int64        `json:"total_auto_repairs"`
	TotalProviderFailovers int64        `json:"total_provider_failovers"`
	TotalMinutesSaved      float64      `json:"total_minutes_saved"`
	TotalValueSavedUSD     float64      `json:"total_value_saved_usd"`
	NetROIMultiple         float64      `json:"net_roi_multiple"`
	RecentMissions         []MissionROI `json:"recent_missions"`
}

// ROILedger persists enterprise FinOps & SLA telemetry in workspace/business/roi.jsonl
// while keeping O(1) bounded in-memory aggregates.
type ROILedger struct {
	mu         sync.RWMutex
	ledgerPath string
	recent     []MissionROI
	seq        atomic.Uint64

	totalMissions     int64
	totalTokensIn     int64
	totalTokensOut    int64
	totalCostUSD      float64
	sumCacheHit       float64
	slaCompliantCount int64
	totalAutoRepairs  int64
	totalFailovers    int64
	totalMinutesSaved float64
	totalValueSaved   float64
}

// NewROILedger initializes or loads an ROILedger inside workspace/business/roi.jsonl.
func NewROILedger(workspace string) *ROILedger {
	var lp string
	if workspace != "" {
		lp = filepath.Join(workspace, "business", roiLedgerFilename)
	}
	l := &ROILedger{
		ledgerPath: lp,
		recent:     make([]MissionROI, 0, 64),
	}
	if lp != "" {
		_ = l.load()
	}
	return l
}

// EstimateCostUSD calculates a lightweight blended token cost estimate in USD.
func EstimateCostUSD(model string, tokensIn, tokensOut int, cacheHitRatio float64) float64 {
	// Default conservative blended pricing ($2.50 / 1M input, $10.00 / 1M output)
	inPerM := 2.50
	outPerM := 10.00
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "flash") || strings.Contains(m, "mini") || strings.Contains(m, "haiku") || strings.Contains(m, "llama"):
		inPerM = 0.25
		outPerM = 1.00
	case strings.Contains(m, "claude-3.5") || strings.Contains(m, "sonnet"):
		inPerM = 3.00
		outPerM = 15.00
	case strings.Contains(m, "opus"):
		inPerM = 15.00
		outPerM = 75.00
	case strings.Contains(m, "ollama") || strings.Contains(m, "qwen"):
		inPerM = 0.0
		outPerM = 0.0
	}
	if cacheHitRatio < 0 {
		cacheHitRatio = 0
	}
	if cacheHitRatio > 0.95 {
		cacheHitRatio = 0.95
	}
	// Cached prompt tokens typically enjoy ~75% discount
	effectiveIn := float64(tokensIn) * (1.0 - 0.75*cacheHitRatio)
	return (effectiveIn/1_000_000.0)*inPerM + (float64(tokensOut)/1_000_000.0)*outPerM
}

// Record appends a MissionROI entry to the JSONL ledger and updates aggregates.
func (l *ROILedger) Record(entry MissionROI) (MissionROI, error) {
	if entry.MissionID == "" {
		entry.MissionID = fmt.Sprintf("msn-%d-%d", time.Now().UnixMilli(), l.seq.Add(1))
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	if entry.SLATargetMs > 0 {
		entry.SLACompliant = entry.DurationMs <= entry.SLATargetMs
	} else {
		entry.SLACompliant = true
	}

	l.mu.Lock()
	l.applyLocked(entry)
	var err error
	if l.ledgerPath != "" {
		err = l.appendLocked(entry)
	}
	l.mu.Unlock()
	return entry, err
}

// Summary returns cumulative KPIs and the most recent limit missions (newest first).
func (l *ROILedger) Summary(limit int) ROISummary {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if limit <= 0 {
		limit = 50
	}
	if limit > len(l.recent) {
		limit = len(l.recent)
	}
	recent := make([]MissionROI, limit)
	for i := 0; i < limit; i++ {
		recent[i] = l.recent[len(l.recent)-1-i]
	}

	avgCache := 0.0
	slaPct := 100.0
	if l.totalMissions > 0 {
		avgCache = (l.sumCacheHit / float64(l.totalMissions)) * 100.0
		slaPct = (float64(l.slaCompliantCount) / float64(l.totalMissions)) * 100.0
	}
	roiMultiple := 0.0
	if l.totalCostUSD > 0 {
		roiMultiple = l.totalValueSaved / l.totalCostUSD
	}

	return ROISummary{
		TotalMissions:          l.totalMissions,
		TotalTokensIn:          l.totalTokensIn,
		TotalTokensOut:         l.totalTokensOut,
		TotalCostUSD:           l.totalCostUSD,
		AvgCacheEfficiencyPct:  avgCache,
		SLACompliancePct:       slaPct,
		TotalAutoRepairs:       l.totalAutoRepairs,
		TotalProviderFailovers: l.totalFailovers,
		TotalMinutesSaved:      l.totalMinutesSaved,
		TotalValueSavedUSD:     l.totalValueSaved,
		NetROIMultiple:         roiMultiple,
		RecentMissions:         recent,
	}
}

func (l *ROILedger) applyLocked(e MissionROI) {
	l.totalMissions++
	l.totalTokensIn += int64(e.TokensIn)
	l.totalTokensOut += int64(e.TokensOut)
	l.totalCostUSD += e.EstimatedCostUSD
	l.sumCacheHit += e.PromptCacheHitEstimate
	if e.SLACompliant {
		l.slaCompliantCount++
	}
	l.totalAutoRepairs += int64(e.VerifierAutoRepairs)
	l.totalFailovers += int64(e.ProviderFailovers)
	l.totalMinutesSaved += e.EstimatedMinutesSaved
	l.totalValueSaved += e.EstimatedValueSavedUSD

	if len(l.recent) >= maxRecentMissions {
		copy(l.recent, l.recent[1:])
		l.recent[len(l.recent)-1] = e
	} else {
		l.recent = append(l.recent, e)
	}
}

func (l *ROILedger) load() error {
	f, err := os.Open(l.ledgerPath) // #nosec G304
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var e MissionROI
		if err := json.Unmarshal([]byte(line), &e); err == nil && e.MissionID != "" {
			l.applyLocked(e)
		}
	}
	return scanner.Err()
}

func (l *ROILedger) appendLocked(e MissionROI) error {
	if err := os.MkdirAll(filepath.Dir(l.ledgerPath), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.OpenFile(l.ledgerPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600) // #nosec G304
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}
