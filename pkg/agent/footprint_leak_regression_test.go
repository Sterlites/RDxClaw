package agent

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fastMockProvider struct{}

func (m *fastMockProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]interface{}) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{
		Content: "Completed mission cleanly with verified results.",
		Usage: &providers.UsageInfo{
			PromptTokens:     120,
			CompletionTokens: 25,
			TotalTokens:      145,
		},
	}, nil
}

func (m *fastMockProvider) GetDefaultModel() string { return "gpt-4o-mini" }

func TestFootprintAndGoroutineLeak_100Missions(t *testing.T) {
	ws := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = ws
	cfg.Agents.Defaults.Model = "gpt-4o-mini"
	cfg.Agents.Defaults.Provider = "openai"
	cfg.ReasoningMemory.MaxEntries = 256

	msgBus := bus.NewMessageBus()
	defer msgBus.Close()

	al := NewAgentLoop(cfg, msgBus, &fastMockProvider{})

	// Warm up runtime and capture baseline HeapAlloc + goroutine count
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	var beforeMem runtime.MemStats
	runtime.ReadMemStats(&beforeMem)
	beforeGoroutines := runtime.NumGoroutine()

	ctx := context.Background()
	for i := 0; i < 100; i++ {
		sessKey := fmt.Sprintf("bench-sess-%d", i%10)
		resp, err := al.ProcessDirectWithChannel(ctx, fmt.Sprintf("Analyze report batch %d", i), sessKey, "cli", "direct")
		require.NoError(t, err)
		require.NotEmpty(t, resp)

		// Exercise turn-atomic compaction periodically
		if i%10 == 9 {
			al.forceCompression(sessKey)
		}
	}

	// Ensure SIGUSR2 FlushAllState drains all async episodic writes cleanly
	al.FlushAllState()

	// Allow any transient background persistence goroutines to finish
	time.Sleep(100 * time.Millisecond)
	runtime.GC()
	var afterMem runtime.MemStats
	runtime.ReadMemStats(&afterMem)
	afterGoroutines := runtime.NumGoroutine()

	var heapDelta uint64
	if afterMem.HeapAlloc > beforeMem.HeapAlloc {
		heapDelta = afterMem.HeapAlloc - beforeMem.HeapAlloc
	}
	const maxAllowedHeapDelta = 10 * 1024 * 1024 // 10 MB ceiling

	t.Logf("100 missions complete: HeapAlloc before=%dKB after=%dKB delta=%dKB | goroutines before=%d after=%d | episodes=%d | roi_missions=%d",
		beforeMem.HeapAlloc/1024, afterMem.HeapAlloc/1024, heapDelta/1024,
		beforeGoroutines, afterGoroutines,
		al.GetEpisodicStore().Count(),
		al.GetROILedger().Summary(10).TotalMissions,
	)

	assert.Less(t, heapDelta, uint64(maxAllowedHeapDelta), "HeapAlloc delta must stay under 10MB after 100 missions")
	assert.LessOrEqual(t, afterGoroutines, beforeGoroutines+4, "no unbounded goroutine leaks allowed")
	assert.Equal(t, int64(100), al.GetROILedger().Summary(10).TotalMissions)
	assert.Equal(t, 100, al.GetEpisodicStore().Count())
}
