package swarm

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/tools"
)

type SubagentTask struct {
	ID            string `json:"id"`
	Task          string `json:"task"`
	Label         string `json:"label"`
	OriginChannel string `json:"origin_channel"`
	OriginChatID  string `json:"origin_chat_id"`
	Status        string `json:"status"` // running, completed, failed, cancelled, timed_out, interrupted, lapsed
	Result        string `json:"result,omitempty"`
	TokensUsed    int    `json:"tokens_used,omitempty"`
	Created       int64  `json:"created"`
	Finished      int64  `json:"finished,omitempty"`
	TimeoutMS     int64  `json:"timeout_ms,omitempty"`
	cancel        context.CancelFunc
}

// cloneTask returns a race-free shallow copy of a SubagentTask without exposing its cancel func.
func cloneTask(t *SubagentTask) *SubagentTask {
	if t == nil {
		return nil
	}
	cp := *t
	cp.cancel = nil
	return &cp
}

// Manager coordinates swarm agents.
type Manager struct {
	tasks         map[string]*SubagentTask
	mu            sync.RWMutex
	provider      providers.LLMProvider
	defaultModel  string
	bus           *bus.MessageBus
	workspace     string
	registry      *tools.ToolRegistry
	maxIterations int
	persistence   *Persistence
	nextID        int
}

// NewManager creates a new swarm manager.
func NewManager(provider providers.LLMProvider, defaultModel, workspace string, bus *bus.MessageBus) *Manager {
	persistence := NewPersistence(workspace)
	m := &Manager{
		tasks:         make(map[string]*SubagentTask),
		provider:      provider,
		defaultModel:  defaultModel,
		bus:           bus,
		workspace:     workspace,
		registry:      tools.NewToolRegistry(),
		maxIterations: 10,
		persistence:   persistence,
		nextID:        1,
	}

	// Try to recover any existing tasks
	if recovered, err := persistence.LoadTasks(); err == nil {
		m.tasks = recovered
		// Find highest ID to avoid collisions
		maxID := 0
		for idStr := range recovered {
			var id int
			if _, err := fmt.Sscanf(idStr, "agent-%d", &id); err == nil {
				if id > maxID {
					maxID = id
				}
			}
		}
		m.nextID = maxID + 1
	}

	return m
}

// snapshotTasksLocked creates a deep-enough copy of the task map for persistence.
// Caller must hold at least sm.mu.RLock().
func (sm *Manager) snapshotTasksLocked() map[string]*SubagentTask {
	snap := make(map[string]*SubagentTask, len(sm.tasks))
	for id, t := range sm.tasks {
		snap[id] = cloneTask(t)
	}
	return snap
}

// save persists a consistent snapshot of tasks to disk without holding sm.mu during I/O.
func (sm *Manager) save() {
	sm.mu.RLock()
	snap := sm.snapshotTasksLocked()
	sm.mu.RUnlock()

	if err := sm.persistence.SaveTasks(snap); err != nil {
		fmt.Printf("[ERROR] swarm: failed to save tasks: %v\n", err)
	}
}

// SetToolRegistry sets the tool registry available to subagents.
func (sm *Manager) SetToolRegistry(registry *tools.ToolRegistry) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.registry = registry
}

// Spawn starts a new subagent task asynchronously without a per-task timeout.
func (sm *Manager) Spawn(ctx context.Context, task, label, originChannel, originChatID string, callback tools.AsyncCallback) (string, error) {
	return sm.SpawnWithTimeout(ctx, task, label, originChannel, originChatID, 0, callback)
}

// SpawnWithTimeout starts a new subagent task asynchronously with an optional timeout.
// If timeout > 0, the task context automatically cancels after timeout and marks status as "timed_out".
func (sm *Manager) SpawnWithTimeout(ctx context.Context, task, label, originChannel, originChatID string, timeout time.Duration, callback tools.AsyncCallback) (string, error) {
	sm.mu.Lock()

	taskID := fmt.Sprintf("agent-%d", sm.nextID)
	sm.nextID++

	// Create a task-scoped context with optional timeout.
	var taskCtx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		taskCtx, cancel = context.WithTimeout(ctx, timeout) // #nosec G118
	} else {
		taskCtx, cancel = context.WithCancel(ctx) // #nosec G118
	}

	subagentTask := &SubagentTask{
		ID:            taskID,
		Task:          task,
		Label:         label,
		OriginChannel: originChannel,
		OriginChatID:  originChatID,
		Status:        "running",
		Created:       time.Now().UnixMilli(),
		TimeoutMS:     timeout.Milliseconds(),
		cancel:        cancel,
	}
	sm.tasks[taskID] = subagentTask
	snap := sm.snapshotTasksLocked()
	sm.mu.Unlock()

	if err := sm.persistence.SaveTasks(snap); err != nil {
		fmt.Printf("[ERROR] swarm: failed to save tasks: %v\n", err)
	}

	// Start task in background
	go func(tCtx context.Context) { // #nosec G118
		defer cancel() // Ensure cancellation function is called to release resources

		// Recover from any panics to prevent crashing the entire server
		defer func() {
			if r := recover(); r != nil {
				errMsg := fmt.Sprintf("Spawn goroutine panic recovered: %v", r)
				sm.mu.Lock()
				subagentTask.Status = "failed"
				subagentTask.Result = errMsg
				subagentTask.Finished = time.Now().UnixMilli()
				sm.mu.Unlock()
				sm.save()

				if callback != nil {
					cbCtx, cbCancel := context.WithTimeout(context.Background(), 10*time.Second) // #nosec G118
					defer cbCancel()
					callback(cbCtx, &tools.ToolResult{
						IsError: true,
						Err:     fmt.Errorf("%s", errMsg),
						ForLLM:  fmt.Sprintf("Agent panicked: %v", r),
					})
				}
			}
		}()

		result, err := sm.RunTask(tCtx, subagentTask)

		// Notify callback if present
		if callback != nil {
			var toolResult *tools.ToolResult
			if err != nil {
				toolResult = &tools.ToolResult{
					IsError: true,
					Err:     err,
					ForLLM:  fmt.Sprintf("Agent failed: %v", err),
				}
			} else {
				content := ""
				if result != nil {
					content = result.Content
				}
				toolResult = &tools.ToolResult{
					ForUser: content,
					ForLLM:  fmt.Sprintf("Agent completed: %s", content),
				}
			}
			// Use a shorter-lived context for the callback execution.
			// Gosec ignored: using Background because this is a post-task notification
			// that should complete even if the spawn request was cancelled.
			cbCtx, cbCancel := context.WithTimeout(context.Background(), 10*time.Second) // #nosec G118
			defer cbCancel()
			callback(cbCtx, toolResult)
		}
	}(taskCtx)

	if label != "" {
		return fmt.Sprintf("Spawned agent '%s' (ID: %s) for task: %s", label, taskID, task), nil
	}
	return fmt.Sprintf("Spawned agent (ID: %s) for task: %s", taskID, task), nil
}

// RunTask executes a task synchronously.
func (sm *Manager) RunTask(ctx context.Context, task *SubagentTask) (loopResult *tools.ToolLoopResult, err error) {
	defer func() {
		sm.mu.Lock()
		task.Finished = time.Now().UnixMilli()
		if task.Status == "running" {
			task.Status = "completed"
		}
		sm.mu.Unlock()
		sm.save()
	}()

	// Recover from panics during task execution, converting them to errors
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("task panic recovered: %v", r)
			loopResult = &tools.ToolLoopResult{Content: err.Error()}
			sm.mu.Lock()
			task.Status = "failed"
			task.Result = err.Error()
			sm.mu.Unlock()
		}
	}()

	// Build system prompt for subagent
	systemPrompt := `You are an autonomous subagent within the RDxClaw Swarm.
Your goal is to complete the assigned task independently.
You have access to a set of tools - use them as needed.
When finished, provide a clear summary of your work.`

	// Read immutable/shared task fields and manager config under lock
	sm.mu.RLock()
	taskText := task.Task
	originChannel := task.OriginChannel
	originChatID := task.OriginChatID
	registry := sm.registry
	maxIter := sm.maxIterations
	sm.mu.RUnlock()

	messages := []providers.Message{
		{
			Role:    "system",
			Content: systemPrompt,
		},
		{
			Role:    "user",
			Content: taskText,
		},
	}

	loopResult, err = tools.RunToolLoop(ctx, tools.ToolLoopConfig{
		Provider:      sm.provider,
		Model:         sm.defaultModel,
		Tools:         registry,
		MaxIterations: maxIter,
		LLMOptions: map[string]any{
			"max_tokens":  4096,
			"temperature": 0.7,
		},
	}, messages, originChannel, originChatID)

	sm.mu.Lock()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			task.Status = "timed_out"
			task.Result = "Task timed out"
		} else if ctx.Err() != nil {
			task.Status = "cancelled"
			task.Result = "Task cancelled"
		} else {
			task.Status = "failed"
			task.Result = fmt.Sprintf("Error: %v", err)
		}
	} else {
		task.Status = "completed"
		task.Result = loopResult.Content
	}
	announceLabel := task.Label
	announceID := task.ID
	announceTask := task.Task
	announceResult := task.Result
	sm.mu.Unlock()
	sm.save()

	// Announce to bus
	if sm.bus != nil {
		announceContent := fmt.Sprintf("Swarm Agent '%s' (%s) finished.\nTask: %s\n\nResult:\n%s",
			announceLabel, announceID, announceTask, announceResult)
		sm.bus.PublishInbound(bus.InboundMessage{
			Channel:  "system",
			SenderID: fmt.Sprintf("swarm:%s", announceID),
			ChatID:   fmt.Sprintf("%s:%s", originChannel, originChatID),
			Content:  announceContent,
		})
	}

	return loopResult, err
}

func (sm *Manager) GetAgent(id string) (*SubagentTask, bool) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	task, ok := sm.tasks[id]
	if !ok {
		return nil, false
	}
	return cloneTask(task), true
}

func (sm *Manager) ListAgents() []*SubagentTask {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	tasks := make([]*SubagentTask, 0, len(sm.tasks))
	for _, t := range sm.tasks {
		tasks = append(tasks, cloneTask(t))
	}
	// Sort by creation time (newest first)
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Created > tasks[j].Created
	})
	return tasks
}

func (sm *Manager) CountRunning() int {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	count := 0
	for _, t := range sm.tasks {
		if t.Status == "running" {
			count++
		}
	}
	return count
}

func (sm *Manager) KillAgent(id string) error {
	sm.mu.Lock()

	task, ok := sm.tasks[id]
	if !ok {
		sm.mu.Unlock()
		return fmt.Errorf("agent not found")
	}

	if task.Status != "running" {
		status := task.Status
		sm.mu.Unlock()
		return fmt.Errorf("agent is not running (status: %s)", status)
	}

	cancelFn := task.cancel
	task.Status = "cancelled"
	task.Result = "Task cancelled"
	task.Finished = time.Now().UnixMilli()
	snap := sm.snapshotTasksLocked()
	sm.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}

	if err := sm.persistence.SaveTasks(snap); err != nil {
		fmt.Printf("[ERROR] swarm: failed to save tasks: %v\n", err)
	}
	return nil
}

// KillAll cancels all currently running subagent tasks and returns the number cancelled.
func (sm *Manager) KillAll() int {
	sm.mu.Lock()
	var cancels []context.CancelFunc
	now := time.Now().UnixMilli()
	for _, task := range sm.tasks {
		if task.Status == "running" {
			task.Status = "cancelled"
			task.Result = "Task cancelled"
			task.Finished = now
			if task.cancel != nil {
				cancels = append(cancels, task.cancel)
			}
		}
	}
	count := len(cancels)
	var snap map[string]*SubagentTask
	if count > 0 {
		snap = sm.snapshotTasksLocked()
	}
	sm.mu.Unlock()

	for _, cancelFn := range cancels {
		cancelFn()
	}
	if count > 0 {
		if err := sm.persistence.SaveTasks(snap); err != nil {
			fmt.Printf("[ERROR] swarm: failed to save tasks: %v\n", err)
		}
	}
	return count
}

// DrainAndWait waits for all running subagent tasks to complete, up to the
// given timeout. After the timeout, any still-running tasks are marked as
// "interrupted" so the new process can detect and notify users.
// Returns the number of tasks that were still running when the timeout hit.
func (sm *Manager) DrainAndWait(timeout time.Duration) int {
	// Snapshot running task IDs
	sm.mu.RLock()
	var runningIDs []string
	for id, t := range sm.tasks {
		if t.Status == "running" {
			runningIDs = append(runningIDs, id)
		}
	}
	sm.mu.RUnlock()

	if len(runningIDs) == 0 {
		return 0
	}

	fmt.Printf("[swarm] Draining %d running task(s)...\n", len(runningIDs))

	// Poll until all tasks complete or timeout
	deadline := time.After(timeout)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-deadline:
			// Timeout hit — mark remaining running tasks as interrupted
			sm.mu.Lock()
			interrupted := 0
			for _, id := range runningIDs {
				if t, ok := sm.tasks[id]; ok && t.Status == "running" {
					t.Status = "interrupted"
					t.Result = "Interrupted by graceful upgrade"
					t.Finished = time.Now().UnixMilli()
					interrupted++
				}
			}
			snap := sm.snapshotTasksLocked()
			sm.mu.Unlock()
			if err := sm.persistence.SaveTasks(snap); err != nil {
				fmt.Printf("[ERROR] swarm: failed to save tasks: %v\n", err)
			}
			fmt.Printf("[swarm] Drain timeout: %d task(s) interrupted\n", interrupted)
			return interrupted

		case <-ticker.C:
			sm.mu.RLock()
			stillRunning := 0
			for _, id := range runningIDs {
				if t, ok := sm.tasks[id]; ok && t.Status == "running" {
					stillRunning++
				}
			}
			sm.mu.RUnlock()

			if stillRunning == 0 {
				fmt.Println("[swarm] All tasks drained successfully")
				return 0
			}
		}
	}
}

// FlushState persists the current task state to disk.
// Called during graceful drain to ensure no state is lost.
func (sm *Manager) FlushState() {
	sm.save()
}
