package tools

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type midLoopStubProvider struct {
	fn func(messages []providers.Message, model string) (*providers.LLMResponse, error)
}

func (m *midLoopStubProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]interface{}) (*providers.LLMResponse, error) {
	return m.fn(messages, model)
}

func (m *midLoopStubProvider) GetDefaultModel() string { return "stub" }

// TestRunToolLoop_MidTaskFailoverPreservesToolResults verifies that when the primary
// provider succeeds on iteration 1 (issuing a tool call) and hits HTTP 429 on iteration 2
// after tool execution, FailoverRouter transparently routes iteration 2 to the backup
// provider with the complete tool result history intact.
func TestRunToolLoop_MidTaskFailoverPreservesToolResults(t *testing.T) {
	ws := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ws, "status.txt"), []byte("REVENUE_OK_999"), 0600))

	reg := NewToolRegistry()
	reg.Register(NewReadFileTool(ws, true))

	primaryCalls := 0
	primary := &midLoopStubProvider{fn: func(messages []providers.Message, model string) (*providers.LLMResponse, error) {
		primaryCalls++
		if primaryCalls == 1 {
			return &providers.LLMResponse{
				Content: "",
				ToolCalls: []providers.ToolCall{
					{
						ID:        "tc_read_1",
						Name:      "read_file",
						Arguments: map[string]interface{}{"path": "status.txt"},
					},
				},
			}, nil
		}
		// Rate-limited right after the tool finishes!
		return nil, &providers.APIError{
			StatusCode: http.StatusTooManyRequests,
			Body:       "429 rate limit exceeded on primary",
		}
	}}

	backupSawToolOutput := false
	backup := &midLoopStubProvider{fn: func(messages []providers.Message, model string) (*providers.LLMResponse, error) {
		for _, m := range messages {
			if m.Role == "tool" && m.ToolCallID == "tc_read_1" && m.Content == "REVENUE_OK_999" {
				backupSawToolOutput = true
			}
		}
		return &providers.LLMResponse{
			Content: "Verified from backup provider: REVENUE_OK_999",
		}, nil
	}}

	router, err := providers.NewFailoverRouter([]*providers.RouteEndpoint{
		{ID: "nvidia:1", ProviderName: "nvidia", Model: "kimi-k2.5", Priority: 0, Provider: primary},
		{ID: "groq:1", ProviderName: "groq", Model: "llama-3.3-70b", Priority: 1, Provider: backup},
	}, providers.RouterOptions{})
	require.NoError(t, err)

	res, err := RunToolLoop(context.Background(), ToolLoopConfig{
		Provider:      router,
		Model:         "kimi-k2.5",
		Tools:         reg,
		MaxIterations: 5,
	}, []providers.Message{
		{Role: "user", Content: "Read status.txt and report back"},
	}, "cli", "direct")

	require.NoError(t, err)
	assert.True(t, backupSawToolOutput, "backup provider must receive full conversation + tool result from iteration 1")
	assert.Equal(t, "Verified from backup provider: REVENUE_OK_999", res.Content)
	assert.Equal(t, 2, res.Iterations)
	assert.Equal(t, int64(1), router.Snapshot().TotalFailovers)
}
