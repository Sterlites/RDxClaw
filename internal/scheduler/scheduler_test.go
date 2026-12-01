package scheduler

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScheduler_OneOffReminderAndPersistence(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "scheduler", "tasks.json")
	fired := make(chan ScheduledTask, 2)

	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	sched, err := New(storePath, func(ctx context.Context, task ScheduledTask) {
		fired <- task
	})
	require.NoError(t, err)
	sched.nowFunc = func() time.Time { return now }

	task, err := sched.AddReminder("Standup", "Join daily standup call", "telegram", "12345", now.Add(5*time.Minute))
	require.NoError(t, err)
	assert.True(t, task.Enabled)

	// Not due yet
	assert.Equal(t, 0, sched.Tick(context.Background(), now.Add(4*time.Minute)))

	// Due now -> fires once and disables itself
	assert.Equal(t, 1, sched.Tick(context.Background(), now.Add(5*time.Minute)))

	select {
	case got := <-fired:
		assert.Equal(t, task.ID, got.ID)
		assert.Equal(t, "telegram", got.Channel)
		assert.Equal(t, "12345", got.ChatID)
		assert.Equal(t, 1, got.RunCount)
	case <-time.After(time.Second):
		t.Fatal("expected reminder trigger")
	}

	// Should not fire a second time
	assert.Equal(t, 0, sched.Tick(context.Background(), now.Add(10*time.Minute)))

	// Verify persistence across reload
	reloaded, err := New(storePath, nil)
	require.NoError(t, err)
	tasks := reloaded.List()
	require.Len(t, tasks, 1)
	assert.False(t, tasks[0].Enabled)
	assert.Equal(t, 1, tasks[0].RunCount)
}

func TestScheduler_RecurringCronAndRemove(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "tasks.json")
	fired := make(chan ScheduledTask, 4)

	now := time.Date(2026, 12, 1, 8, 55, 0, 0, time.UTC)
	sched, err := New(storePath, func(ctx context.Context, task ScheduledTask) {
		fired <- task
	})
	require.NoError(t, err)
	sched.nowFunc = func() time.Time { return now }

	// Invalid cron expression must fail
	_, err = sched.AddRecurring("Bad", "test", "not-a-cron", "whatsapp", "15551234567")
	assert.Error(t, err)

	// Daily at 09:00 UTC
	task, err := sched.AddRecurring("Daily Brief", "Send morning digest", "0 9 * * *", "whatsapp", "15551234567")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), task.NextRun)

	// Trigger at 09:00
	assert.Equal(t, 1, sched.Tick(context.Background(), time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)))
	select {
	case got := <-fired:
		assert.Equal(t, "whatsapp", got.Channel)
		assert.Equal(t, time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), got.NextRun)
	case <-time.After(time.Second):
		t.Fatal("expected recurring trigger")
	}

	// Remove task
	require.NoError(t, sched.Remove(task.ID))
	assert.Empty(t, sched.List())
}
