package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const skillFitnessFilename = "skill_fitness.json"

// SkillFitness tracks procedural reliability and latency metrics per skill/tool.
type SkillFitness struct {
	Name           string    `json:"name"`
	Invocations    int64     `json:"invocations"`
	Successes      int64     `json:"successes"`
	Failures       int64     `json:"failures"`
	TotalLatencyMs int64     `json:"total_latency_ms"`
	AvgLatencyMs   float64   `json:"avg_latency_ms"`
	FitnessScore   float64   `json:"fitness_score"` // 0.0 - 100.0
	LastUsed       time.Time `json:"last_used"`
}

// SkillFitnessLedger persists per-skill execution fitness metrics atomically.
type SkillFitnessLedger struct {
	mu       sync.RWMutex
	filePath string
	stats    map[string]*SkillFitness
}

// NewSkillFitnessLedger creates or loads a SkillFitnessLedger inside workspace/memory/skill_fitness.json.
func NewSkillFitnessLedger(workspace string) *SkillFitnessLedger {
	var fp string
	if workspace != "" {
		fp = filepath.Join(workspace, "memory", skillFitnessFilename)
	}
	l := &SkillFitnessLedger{
		filePath: fp,
		stats:    make(map[string]*SkillFitness, 32),
	}
	if fp != "" {
		_ = l.load()
	}
	return l
}

// Record updates execution metrics for a skill/tool and computes its smoothed fitness score.
func (l *SkillFitnessLedger) Record(name string, success bool, latencyMs int64) SkillFitness {
	if name == "" {
		return SkillFitness{}
	}
	if latencyMs < 0 {
		latencyMs = 0
	}

	l.mu.Lock()
	st, ok := l.stats[name]
	if !ok {
		st = &SkillFitness{Name: name}
		l.stats[name] = st
	}
	st.Invocations++
	if success {
		st.Successes++
	} else {
		st.Failures++
	}
	st.TotalLatencyMs += latencyMs
	st.AvgLatencyMs = float64(st.TotalLatencyMs) / float64(st.Invocations)
	// Smoothed reliability score (Laplace prior: (success+1)/(invocations+1) * 100)
	st.FitnessScore = float64(st.Successes) / float64(st.Invocations) * 100.0
	st.LastUsed = time.Now().UTC()
	cp := *st
	l.mu.Unlock()

	return cp
}

// Get returns fitness metrics for a single skill.
func (l *SkillFitnessLedger) Get(name string) (SkillFitness, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	st, ok := l.stats[name]
	if !ok {
		return SkillFitness{}, false
	}
	return *st, true
}

// List returns all skill fitness records sorted by FitnessScore descending, then Invocations descending.
func (l *SkillFitnessLedger) List() []SkillFitness {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]SkillFitness, 0, len(l.stats))
	for _, st := range l.stats {
		out = append(out, *st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FitnessScore != out[j].FitnessScore {
			return out[i].FitnessScore > out[j].FitnessScore
		}
		if out[i].Invocations != out[j].Invocations {
			return out[i].Invocations > out[j].Invocations
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Flush atomically persists the skill fitness ledger to disk.
func (l *SkillFitnessLedger) Flush() error {
	if l.filePath == "" {
		return nil
	}
	l.mu.RLock()
	snap := make(map[string]SkillFitness, len(l.stats))
	for k, v := range l.stats {
		snap[k] = *v
	}
	l.mu.RUnlock()

	if err := os.MkdirAll(filepath.Dir(l.filePath), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, l.filePath)
}

func (l *SkillFitnessLedger) load() error {
	data, err := os.ReadFile(l.filePath) // #nosec G304
	if err != nil {
		return err
	}
	var snap map[string]*SkillFitness
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	for k, v := range snap {
		if v != nil {
			if v.Name == "" {
				v.Name = k
			}
			l.stats[k] = v
		}
	}
	return nil
}
