package swarm

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MockProvider satisfies providers.LLMProvider for testing
type MockProvider struct {
	Response string
}

func (m *MockProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{
		Content: m.Response,
		Usage: &providers.UsageInfo{
			TotalTokens: 100,
		},
	}, nil
}

func (m *MockProvider) GetDefaultModel() string {
	return "test-model"
}

func (m *MockProvider) EstimateTokens(messages []providers.Message) int {
	return 100
}

// BlockingMockProvider blocks until context is cancelled or timed out.
type BlockingMockProvider struct {
	started chan struct{}
	once    sync.Once
}

func (m *BlockingMockProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	if m.started != nil {
		m.once.Do(func() { close(m.started) })
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (m *BlockingMockProvider) GetDefaultModel() string {
	return "test-model"
}

func (m *BlockingMockProvider) EstimateTokens(messages []providers.Message) int {
	return 100
}

func TestManager_Lifecycle(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &MockProvider{Response: "Task complete."}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	ctx := context.Background()

	// Test Spawn
	msg, err := manager.Spawn(ctx, "Test task", "test-agent", "test-channel", "test-chat", nil)
	assert.NoError(t, err)
	assert.Contains(t, msg, "Spawned agent 'test-agent'")

	agents := manager.ListAgents()
	assert.Len(t, agents, 1)
	agentID := agents[0].ID
	assert.Equal(t, "test-agent", agents[0].Label)

	// Wait for agent to finish (it runs in background)
	maxWait := 20
	for i := 0; i < maxWait; i++ {
		agent, _ := manager.GetAgent(agentID)
		if agent.Status == "completed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	agent, ok := manager.GetAgent(agentID)
	assert.True(t, ok)
	assert.Equal(t, "completed", agent.Status)
	assert.Equal(t, "Task complete.", agent.Result)
	assert.True(t, agent.Finished > 0)

	// Allow goroutine I/O to flush completely before TempDir cleanup
	time.Sleep(100 * time.Millisecond)
}

func TestManager_Kill(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &BlockingMockProvider{started: make(chan struct{})}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	_, err := manager.Spawn(context.Background(), "Long task", "kill-me", "ch", "chat", nil)
	require.NoError(t, err)

	// Wait until the background goroutine has actually entered Chat
	select {
	case <-provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for agent to start")
	}

	agentID := "agent-1"
	err = manager.KillAgent(agentID)
	assert.NoError(t, err)

	agent, ok := manager.GetAgent(agentID)
	require.True(t, ok)
	assert.Equal(t, "cancelled", agent.Status)

	// Allow goroutine I/O to flush completely before TempDir cleanup
	time.Sleep(100 * time.Millisecond)
}

func TestManager_SpawnWithTimeout(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &BlockingMockProvider{started: make(chan struct{})}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	callbackCalled := make(chan *tools.ToolResult, 1)
	cb := func(ctx context.Context, res *tools.ToolResult) {
		callbackCalled <- res
	}

	_, err := manager.SpawnWithTimeout(context.Background(), "Slow task", "timeout-agent", "ch", "chat", 80*time.Millisecond, cb)
	require.NoError(t, err)

	select {
	case res := <-callbackCalled:
		assert.True(t, res.IsError)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for timeout callback")
	}

	// Poll briefly for final status persistence
	var agent *SubagentTask
	for i := 0; i < 20; i++ {
		agent, _ = manager.GetAgent("agent-1")
		if agent != nil && agent.Status != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.NotNil(t, agent)
	assert.Equal(t, "timed_out", agent.Status)
	assert.Equal(t, int64(80), agent.TimeoutMS)

	time.Sleep(100 * time.Millisecond)
}

func TestManager_KillAll(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &BlockingMockProvider{}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	for i := 0; i < 3; i++ {
		_, err := manager.Spawn(context.Background(), fmt.Sprintf("Task %d", i), fmt.Sprintf("worker-%d", i), "ch", "chat", nil)
		require.NoError(t, err)
	}

	assert.Equal(t, 3, manager.CountRunning())
	killed := manager.KillAll()
	assert.Equal(t, 3, killed)
	assert.Equal(t, 0, manager.CountRunning())

	// Also verify via SwarmTool kill_all action
	st := NewSwarmTool(manager)
	res := st.Execute(context.Background(), map[string]interface{}{"action": "kill_all"})
	assert.False(t, res.IsError)
	assert.Contains(t, res.ForLLM, "Cancelled 0 running swarm agent(s)")

	time.Sleep(100 * time.Millisecond)
}

func TestManager_ConcurrentAccess(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &MockProvider{Response: "ok"}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _ = manager.Spawn(context.Background(), fmt.Sprintf("concurrent-%d", idx), "lbl", "ch", "chat", nil)
			_ = manager.ListAgents()
			_ = manager.CountRunning()
			_, _ = manager.GetAgent(fmt.Sprintf("agent-%d", idx+1))
		}(i)
	}
	wg.Wait()
	time.Sleep(150 * time.Millisecond)
}

// FailingMockProvider always returns an error (simulates 504 Gateway Timeout)
type FailingMockProvider struct{}

func (m *FailingMockProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	return nil, fmt.Errorf("API request failed: Status: 504")
}

func (m *FailingMockProvider) GetDefaultModel() string {
	return "test-model"
}

func (m *FailingMockProvider) EstimateTokens(messages []providers.Message) int {
	return 100
}

// TestManager_SpawnWithError verifies that when RunToolLoop returns an error (nil result),
// the Spawn goroutine doesn't panic and correctly marks the task as failed.
func TestManager_SpawnWithError(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &FailingMockProvider{}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	ctx := context.Background()

	callbackCalled := make(chan *tools.ToolResult, 1)
	callback := func(ctx context.Context, result *tools.ToolResult) {
		callbackCalled <- result
	}

	msg, err := manager.Spawn(ctx, "Test failing task", "fail-agent", "test-channel", "test-chat", callback)
	assert.NoError(t, err)
	assert.Contains(t, msg, "Spawned agent 'fail-agent'")

	// Wait for agent to finish
	maxWait := 10
	agentID := "agent-1"
	for i := 0; i < maxWait; i++ {
		agent, _ := manager.GetAgent(agentID)
		if agent.Status != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Verify task is marked as failed, not crashed
	agent, ok := manager.GetAgent(agentID)
	assert.True(t, ok)
	assert.Equal(t, "failed", agent.Status)
	assert.Contains(t, agent.Result, "Error:")
	assert.True(t, agent.Finished > 0)

	// Verify callback was called with error
	select {
	case result := <-callbackCalled:
		assert.True(t, result.IsError)
		assert.NotNil(t, result.Err)
		assert.Contains(t, result.ForLLM, "Agent failed")
	case <-time.After(2 * time.Second):
		t.Fatal("Callback was not called within timeout")
	}

	// Allow goroutine I/O to flush completely before TempDir cleanup
	time.Sleep(100 * time.Millisecond)
}

// PanickingMockProvider panics during Chat (simulates unexpected crash)
type PanickingMockProvider struct{}

func (m *PanickingMockProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	panic("unexpected nil pointer in provider")
}

func (m *PanickingMockProvider) GetDefaultModel() string {
	return "test-model"
}

func (m *PanickingMockProvider) EstimateTokens(messages []providers.Message) int {
	return 100
}

// TestManager_PanicRecovery verifies that a panic during task execution is
// caught and the task is marked as failed instead of crashing the server.
func TestManager_PanicRecovery(t *testing.T) {
	msgBus := bus.NewMessageBus()
	provider := &PanickingMockProvider{}
	manager := NewManager(provider, "test-model", t.TempDir(), msgBus)

	ctx := context.Background()

	callbackCalled := make(chan *tools.ToolResult, 1)
	callback := func(ctx context.Context, result *tools.ToolResult) {
		callbackCalled <- result
	}

	msg, err := manager.Spawn(ctx, "Panicking task", "panic-agent", "test-channel", "test-chat", callback)
	assert.NoError(t, err)
	assert.Contains(t, msg, "Spawned agent 'panic-agent'")

	agentID := "agent-1"

	// Wait for agent to finish (should recover from panic, not crash)
	maxWait := 10
	for i := 0; i < maxWait; i++ {
		agent, _ := manager.GetAgent(agentID)
		if agent.Status != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Verify task is marked as failed, NOT that the process crashed
	agent, ok := manager.GetAgent(agentID)
	assert.True(t, ok)
	assert.Equal(t, "failed", agent.Status)
	assert.Contains(t, agent.Result, "panic")
	assert.True(t, agent.Finished > 0)

	// Verify callback was called with error
	select {
	case result := <-callbackCalled:
		assert.True(t, result.IsError)
	case <-time.After(2 * time.Second):
		t.Fatal("Callback was not called within timeout after panic recovery")
	}

	// Verify the manager is still functional (can spawn more agents)
	msg2, err2 := manager.Spawn(ctx, "Post-panic task", "survivor", "ch", "chat", nil)
	assert.NoError(t, err2)
	assert.Contains(t, msg2, "Spawned agent 'survivor'")

	// Allow goroutine I/O to flush completely before TempDir cleanup
	time.Sleep(100 * time.Millisecond)
}
