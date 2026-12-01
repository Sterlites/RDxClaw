package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/adhocore/gronx"
	"github.com/google/uuid"
)

// Kind distinguishes one-off reminders from recurring cron schedules.
type Kind string

const (
	KindOnce      Kind = "once"
	KindRecurring Kind = "recurring"
)

// ScheduledTask represents a persistent proactive reminder or recurring task.
type ScheduledTask struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      Kind      `json:"kind"`
	Prompt    string    `json:"prompt"`
	CronExpr  string    `json:"cron_expr,omitempty"`
	Channel   string    `json:"channel"`
	ChatID    string    `json:"chat_id"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	NextRun   time.Time `json:"next_run"`
	LastRun   time.Time `json:"last_run,omitempty"`
	RunCount  int       `json:"run_count"`
}

// TriggerFunc is invoked when a scheduled task becomes due.
type TriggerFunc func(ctx context.Context, task ScheduledTask)

// Scheduler is a lightweight, persistent proactive cron and reminder engine.
type Scheduler struct {
	mu       sync.RWMutex
	store    string
	tasks    map[string]*ScheduledTask
	trigger  TriggerFunc
	interval time.Duration
	nowFunc  func() time.Time
	stopCh   chan struct{}
	stopOnce sync.Once
	running  bool
}

// New creates a persistent Scheduler backed by storePath (e.g. ~/.rdxclaw/workspace/scheduler/tasks.json).
func New(storePath string, trigger TriggerFunc) (*Scheduler, error) {
	s := &Scheduler{
		store:    storePath,
		tasks:    make(map[string]*ScheduledTask),
		trigger:  trigger,
		interval: 1 * time.Second,
		nowFunc:  time.Now,
		stopCh:   make(chan struct{}),
	}
	if storePath != "" {
		if err := s.load(); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("load scheduler tasks: %w", err)
		}
	}
	return s, nil
}

// AddReminder schedules a one-off proactive reminder at runAt.
func (s *Scheduler) AddReminder(name, prompt, channel, chatID string, runAt time.Time) (*ScheduledTask, error) {
	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	if runAt.IsZero() {
		return nil, fmt.Errorf("runAt time is required")
	}
	task := &ScheduledTask{
		ID:        "rem-" + uuid.NewString()[:8],
		Name:      name,
		Kind:      KindOnce,
		Prompt:    prompt,
		Channel:   channel,
		ChatID:    chatID,
		Enabled:   true,
		CreatedAt: s.nowFunc(),
		NextRun:   runAt,
	}

	s.mu.Lock()
	s.tasks[task.ID] = task
	err := s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	cp := *task
	return &cp, nil
}

// AddRecurring schedules a recurring task using a 5-field cron expression (e.g. "0 9 * * *").
func (s *Scheduler) AddRecurring(name, prompt, cronExpr, channel, chatID string) (*ScheduledTask, error) {
	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	g := gronx.New()
	if !g.IsValid(cronExpr) {
		return nil, fmt.Errorf("invalid cron expression %q", cronExpr)
	}
	now := s.nowFunc()
	nextRun, err := gronx.NextTickAfter(cronExpr, now, false)
	if err != nil {
		return nil, fmt.Errorf("compute next tick for %q: %w", cronExpr, err)
	}

	task := &ScheduledTask{
		ID:        "cron-" + uuid.NewString()[:8],
		Name:      name,
		Kind:      KindRecurring,
		Prompt:    prompt,
		CronExpr:  cronExpr,
		Channel:   channel,
		ChatID:    chatID,
		Enabled:   true,
		CreatedAt: now,
		NextRun:   nextRun,
	}

	s.mu.Lock()
	s.tasks[task.ID] = task
	saveErr := s.saveLocked()
	s.mu.Unlock()
	if saveErr != nil {
		return nil, saveErr
	}
	cp := *task
	return &cp, nil
}

// List returns copies of all scheduled tasks sorted by NextRun ascending.
func (s *Scheduler) List() []ScheduledTask {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ScheduledTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].NextRun.Before(out[j].NextRun)
	})
	return out
}

// Remove deletes a scheduled task by ID.
func (s *Scheduler) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[id]; !ok {
		return fmt.Errorf("scheduled task %q not found", id)
	}
	delete(s.tasks, id)
	return s.saveLocked()
}

// Start begins the background tick loop until ctx is cancelled or Stop is called.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	interval := s.interval
	s.mu.Unlock()

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.Tick(ctx, s.nowFunc())
			}
		}
	}()
}

// Stop halts the background tick loop idempotently.
func (s *Scheduler) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
}

// Tick evaluates all enabled tasks against now and fires due tasks asynchronously.
func (s *Scheduler) Tick(ctx context.Context, now time.Time) int {
	s.mu.Lock()
	var due []ScheduledTask
	dirty := false

	for _, t := range s.tasks {
		if !t.Enabled || now.Before(t.NextRun) {
			continue
		}
		t.LastRun = now
		t.RunCount++
		dirty = true

		if t.Kind == KindOnce {
			t.Enabled = false
		} else if t.Kind == KindRecurring {
			if next, err := gronx.NextTickAfter(t.CronExpr, now, false); err == nil {
				t.NextRun = next
			} else {
				t.Enabled = false
			}
		}
		due = append(due, *t)
	}

	if dirty {
		_ = s.saveLocked()
	}
	trigger := s.trigger
	s.mu.Unlock()

	if trigger != nil {
		for _, task := range due {
			t := task
			go trigger(ctx, t)
		}
	}
	return len(due)
}

func (s *Scheduler) load() error {
	data, err := os.ReadFile(s.store) // #nosec G304
	if err != nil {
		return err
	}
	var list []*ScheduledTask
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	for _, t := range list {
		if t != nil && t.ID != "" {
			s.tasks[t.ID] = t
		}
	}
	return nil
}

func (s *Scheduler) saveLocked() error {
	if s.store == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.store), 0700); err != nil {
		return err
	}
	list := make([]*ScheduledTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		list = append(list, t)
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.store + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.store)
}
