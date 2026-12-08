package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/business"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHelperMCPStdioServer acts as a real subprocess MCP stdio server when invoked with GO_WANT_MCP_STDIO_HELPER=1.
func TestHelperMCPStdioServer(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_STDIO_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.ID == nil {
			// notification (e.g. notifications/initialized) -> no response
			continue
		}
		var result interface{}
		switch req.Method {
		case "initialize":
			result = map[string]interface{}{
				"protocolVersion": protocolVersion,
				"serverInfo":      map[string]string{"name": "mock-stdio", "version": "1.0"},
			}
		case "tools/list":
			ro := true
			result = map[string]interface{}{
				"tools": []map[string]interface{}{
					{
						"name":        "read_issue",
						"description": "Read an issue",
						"inputSchema": map[string]interface{}{
							"type":       "object",
							"properties": map[string]interface{}{"id": map[string]interface{}{"type": "string"}},
							"required":   []string{"id"},
						},
						"annotations": map[string]interface{}{"readOnlyHint": ro},
					},
					{
						"name":        "create_issue",
						"description": "Create an issue",
						"inputSchema": map[string]interface{}{
							"type":       "object",
							"properties": map[string]interface{}{"title": map[string]interface{}{"type": "string"}},
							"required":   []string{"title"},
						},
					},
					{
						"name":        "delete_repo",
						"description": "Dangerous op",
					},
				},
			}
		case "tools/call":
			var p struct {
				Name      string                 `json:"name"`
				Arguments map[string]interface{} `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.Name == "read_issue" {
				result = map[string]interface{}{
					"content": []map[string]string{
						{"type": "text", "text": fmt.Sprintf("issue:%v env_ok:%v", p.Arguments["id"], os.Getenv("MCP_TEST_SECRET") != "")},
					},
				}
			} else {
				result = map[string]interface{}{
					"content": []map[string]string{
						{"type": "text", "text": fmt.Sprintf("created:%v", p.Arguments["title"])},
					},
				}
			}
		}
		respBytes, _ := json.Marshal(map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      *req.ID,
			"result":  result,
		})
		fmt.Println(string(respBytes))
	}
	os.Exit(0)
}

func TestMCPManager_StdioAndHTTPAndFaultIsolationAndGovernance(t *testing.T) {
	httpSecret := "Bearer mcp_SUPER_SECRET_TOKEN_999"
	stdioSecret := "stdio_SUPER_SECRET_ENV_888"

	// 1. Mock Streamable HTTP + SSE MCP server
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != httpSecret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`unauthorized ` + httpSecret))
			return
		}
		var req struct {
			ID     *int64                 `json:"id"`
			Method string                 `json:"method"`
			Params map[string]interface{} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Mcp-Session-Id", "sess-http-42")
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      *req.ID,
				"result":  map[string]interface{}{"protocolVersion": protocolVersion},
			})
		case "tools/list":
			// Return SSE stream response to test SSE parsing!
			w.Header().Set("Content-Type", "text/event-stream")
			payload, _ := json.Marshal(map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      *req.ID,
				"result": map[string]interface{}{
					"tools": []map[string]interface{}{
						{
							"name":        "query_metrics",
							"description": "Query remote metrics",
							"inputSchema": map[string]interface{}{
								"type":       "object",
								"properties": map[string]interface{}{"metric": map[string]interface{}{"type": "string"}},
							},
						},
						{
							"name":        "slow_op",
							"description": "Times out",
						},
					},
				},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
		case "tools/call":
			name, _ := req.Params["name"].(string)
			if name == "slow_op" {
				select {
				case <-time.After(3 * time.Second):
				case <-r.Context().Done():
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      *req.ID,
				"result": map[string]interface{}{
					"content": []map[string]string{
						// Echo secret to verify scrubbing
						{"type": "text", "text": "metric_ok leaked=" + httpSecret},
					},
				},
			})
		}
	}))
	defer httpSrv.Close()

	// 2. Configure 3 MCP servers: working stdio, working HTTP/SSE, and broken/unreachable server (fault isolation)
	mgr := NewManager([]config.MCPServerConfig{
		{
			Name:      "github",
			Enabled:   true,
			Transport: "stdio",
			Command:   os.Args[0],
			Args:      []string{"-test.run=TestHelperMCPStdioServer"},
			Env: map[string]string{
				"GO_WANT_MCP_STDIO_HELPER": "1",
				"MCP_TEST_SECRET":          stdioSecret,
			},
			TimeoutSec: 5,
			DenyTools:  []string{"delete_repo"},
		},
		{
			Name:       "linear",
			Enabled:    true,
			Transport:  "http",
			URL:        httpSrv.URL,
			Headers:    map[string]string{"Authorization": httpSecret},
			TimeoutSec: 1,
		},
		{
			Name:       "broken",
			Enabled:    true,
			Transport:  "stdio",
			Command:    "/nonexistent/mcp-binary-12345",
			TimeoutSec: 2,
		},
	})
	defer mgr.Close()

	mgr.ConnectAll(context.Background())

	reg := tools.NewToolRegistry()
	count := mgr.RegisterTools(reg)
	// github: read_issue + create_issue (delete_repo denied) = 2
	// linear: query_metrics + slow_op = 2
	// broken: 0 (isolated failure)
	assert.Equal(t, 4, count)

	// Verify namespacing & deny_tools enforcement
	_, hasDenied := reg.Get("mcp_github_delete_repo")
	assert.False(t, hasDenied, "denied tool must not be registered")

	readTool, ok := reg.Get("mcp_github_read_issue")
	require.True(t, ok)
	roTool, isRO := readTool.(tools.ReadOnlyTool)
	require.True(t, isRO)
	assert.True(t, roTool.IsReadOnly(), "readOnlyHint=true should mark tool read-only")

	res := readTool.Execute(context.Background(), map[string]interface{}{"id": "42"})
	assert.False(t, res.IsError)
	assert.Contains(t, res.ForLLM, "issue:42 env_ok:true")

	// Verify HTTP/SSE tool execution + secret scrubbing
	metricTool, ok := reg.Get("mcp_linear_query_metrics")
	require.True(t, ok)
	mRes := metricTool.Execute(context.Background(), map[string]interface{}{"metric": "cpu"})
	assert.False(t, mRes.IsError)
	assert.Contains(t, mRes.ForLLM, "metric_ok")
	assert.NotContains(t, mRes.ForLLM, httpSecret)
	assert.Contains(t, mRes.ForLLM, "[REDACTED]")

	// Verify timeout handling on slow_op
	slowTool, ok := reg.Get("mcp_linear_slow_op")
	require.True(t, ok)
	sRes := slowTool.Execute(context.Background(), nil)
	assert.True(t, sRes.IsError)

	// Verify HITL governance: non-read-only mcp_* tool requires approval in external_writes mode,
	// while read-only mcp_* tool is allowed immediately.
	verifier := business.NewVerifier(t.TempDir(), config.BusinessEngineConfig{
		SchemaVerifierEnabled: true,
		HITLMode:              business.HITLModeExternalWrites,
	})
	createTool, ok := reg.Get("mcp_github_create_issue")
	require.True(t, ok)
	decWrite := verifier.VerifyToolCall("sess-1", createTool.Name(), createTool.Parameters(), map[string]interface{}{"title": "Bug"}, false, nil)
	assert.Equal(t, business.ActionAwaitApproval, decWrite.Action)

	decRead := verifier.VerifyToolCall("sess-1", readTool.Name(), readTool.Parameters(), map[string]interface{}{"id": "42"}, true, nil)
	assert.Equal(t, business.ActionAllow, decRead.Action)

	// Verify secret-free Snapshot
	snap := mgr.Snapshot()
	snapJSON, _ := json.Marshal(snap)
	assert.NotContains(t, string(snapJSON), httpSecret)
	assert.NotContains(t, string(snapJSON), stdioSecret)
	assert.True(t, snap.Enabled)
	assert.Equal(t, 4, snap.TotalTools)
	require.Len(t, snap.Servers, 3)
	assert.True(t, snap.Servers[0].Connected)
	assert.True(t, snap.Servers[1].Connected)
	assert.False(t, snap.Servers[2].Connected)
	assert.NotEmpty(t, snap.Servers[2].LastError)
}

func TestMCPManager_UnconfiguredZeroOverhead(t *testing.T) {
	mgr := NewManager(nil)
	mgr.ConnectAll(context.Background())
	defer mgr.Close()

	snap := mgr.Snapshot()
	assert.False(t, snap.Enabled)
	assert.Equal(t, 0, snap.TotalTools)
	assert.Empty(t, snap.Servers)
}
