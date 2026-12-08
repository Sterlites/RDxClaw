package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/tools"
)

// RemoteToolAnnotations captures optional MCP tool hints (e.g., readOnlyHint).
type RemoteToolAnnotations struct {
	ReadOnlyHint *bool `json:"readOnlyHint,omitempty"`
}

// RemoteTool represents a tool returned by MCP tools/list.
type RemoteTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	InputSchema map[string]interface{} `json:"inputSchema,omitempty"`
	Annotations *RemoteToolAnnotations `json:"annotations,omitempty"`
}

type listToolsResult struct {
	Tools []RemoteTool `json:"tools"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type callToolResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// Client speaks the core MCP JSON-RPC 2.0 lifecycle over any Transport.
type Client struct {
	transport Transport
}

// NewClient wraps a Transport with MCP lifecycle methods.
func NewClient(transport Transport) *Client {
	return &Client{transport: transport}
}

// Initialize performs the MCP initialize handshake + notifications/initialized.
func (c *Client) Initialize(ctx context.Context) error {
	params := map[string]interface{}{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]interface{}{},
		"clientInfo": map[string]string{
			"name":    "rdxclaw",
			"version": "2.0",
		},
	}
	if _, err := c.transport.Call(ctx, "initialize", params); err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	// Best-effort initialized notification (some servers return 202/204).
	_ = c.transport.Notify(ctx, "notifications/initialized", map[string]interface{}{})
	return nil
}

// ListTools queries tools/list from the MCP server.
func (c *Client) ListTools(ctx context.Context) ([]RemoteTool, error) {
	raw, err := c.transport.Call(ctx, "tools/list", map[string]interface{}{})
	if err != nil {
		return nil, fmt.Errorf("mcp tools/list: %w", err)
	}
	var res listToolsResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode mcp tools/list: %w", err)
	}
	return res.Tools, nil
}

// CallTool executes tools/call on the MCP server and returns text output + isError.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]interface{}) (string, bool, error) {
	if args == nil {
		args = map[string]interface{}{}
	}
	raw, err := c.transport.Call(ctx, "tools/call", map[string]interface{}{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return "", true, err
	}
	var res callToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		// Fallback to raw JSON if server returned non-standard structure
		return string(raw), false, nil
	}
	var parts []string
	for _, b := range res.Content {
		if b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n"), res.IsError, nil
}

// Close closes the underlying transport.
func (c *Client) Close() error {
	if c.transport == nil {
		return nil
	}
	return c.transport.Close()
}

// --- Secret-Free Observability Snapshot ---

// ServerStatus is the secret-free status exposed by GET /v1/mcp.
type ServerStatus struct {
	Name        string    `json:"name"`
	Enabled     bool      `json:"enabled"`
	Transport   string    `json:"transport"`
	Connected   bool      `json:"connected"`
	ToolCount   int       `json:"tool_count"`
	Tools       []string  `json:"tools,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
	ConnectedAt time.Time `json:"connected_at,omitempty"`
}

// Snapshot summarizes all configured MCP servers for Mission Control & API callers.
type Snapshot struct {
	Enabled    bool           `json:"enabled"`
	TotalTools int            `json:"total_tools"`
	Servers    []ServerStatus `json:"servers"`
}

type managedServer struct {
	cfg         config.MCPServerConfig
	client      *Client
	connected   bool
	toolNames   []string
	lastError   string
	connectedAt time.Time
	secrets     []string
}

// Manager coordinates opt-in MCP server lifecycles, tool discovery, fault isolation, and clean shutdown.
type Manager struct {
	mu           sync.RWMutex
	servers      []*managedServer
	adaptedTools []tools.Tool
}

// NewManager creates an opt-in MCP Manager. When cfgs is empty, no goroutines or processes are started.
func NewManager(cfgs []config.MCPServerConfig) *Manager {
	m := &Manager{
		servers: make([]*managedServer, 0, len(cfgs)),
	}
	for _, c := range cfgs {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		c.Name = name
		if c.TimeoutSec <= 0 {
			c.TimeoutSec = 30
		}
		c.Transport = strings.ToLower(strings.TrimSpace(c.Transport))
		if c.Transport == "" {
			if c.URL != "" {
				c.Transport = "http"
			} else {
				c.Transport = "stdio"
			}
		}
		secrets := collectSecrets(c)
		m.servers = append(m.servers, &managedServer{
			cfg:     c,
			secrets: secrets,
		})
	}
	return m
}

// ConnectAll initializes all enabled MCP servers with fault isolation so a failing server never blocks others.
func (m *Manager) ConnectAll(ctx context.Context) {
	m.mu.Lock()
	servers := make([]*managedServer, len(m.servers))
	copy(servers, m.servers)
	m.mu.Unlock()

	var allTools []tools.Tool
	for _, ms := range servers {
		if !ms.cfg.Enabled {
			continue
		}
		discovered := m.connectOne(ctx, ms)
		allTools = append(allTools, discovered...)
	}

	m.mu.Lock()
	m.adaptedTools = allTools
	m.mu.Unlock()
}

func (m *Manager) connectOne(ctx context.Context, ms *managedServer) []tools.Tool {
	timeout := time.Duration(ms.cfg.TimeoutSec) * time.Second
	cCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		tr  Transport
		err error
	)
	switch ms.cfg.Transport {
	case "stdio":
		tr, err = NewStdioTransport(ms.cfg.Command, ms.cfg.Args, ms.cfg.Env)
	case "http", "sse":
		tr, err = NewHTTPTransport(ms.cfg.URL, ms.cfg.Headers, timeout)
	default:
		err = fmt.Errorf("unsupported mcp transport %q", ms.cfg.Transport)
	}
	if err != nil {
		m.setServerError(ms, err)
		return nil
	}

	client := NewClient(tr)
	if err := client.Initialize(cCtx); err != nil {
		_ = client.Close()
		m.setServerError(ms, err)
		return nil
	}

	remoteTools, err := client.ListTools(cCtx)
	if err != nil {
		_ = client.Close()
		m.setServerError(ms, err)
		return nil
	}

	adapted := make([]tools.Tool, 0, len(remoteTools))
	names := make([]string, 0, len(remoteTools))
	for _, rt := range remoteTools {
		if !isToolAllowed(rt.Name, ms.cfg.AllowTools, ms.cfg.DenyTools) {
			continue
		}
		fullName := formatNamespacedToolName(ms.cfg.Name, rt.Name)
		readOnly := rt.Annotations != nil && rt.Annotations.ReadOnlyHint != nil && *rt.Annotations.ReadOnlyHint
		adapted = append(adapted, &mcpToolAdapter{
			fullName:    fullName,
			remoteName:  rt.Name,
			serverName:  ms.cfg.Name,
			description: rt.Description,
			schema:      normalizeSchema(rt.InputSchema),
			readOnly:    readOnly,
			timeout:     timeout,
			client:      client,
			secrets:     ms.secrets,
			onError: func(callErr error) {
				m.setServerError(ms, callErr)
			},
		})
		names = append(names, fullName)
	}

	m.mu.Lock()
	ms.client = client
	ms.connected = true
	ms.toolNames = names
	ms.lastError = ""
	ms.connectedAt = time.Now().UTC()
	m.mu.Unlock()

	return adapted
}

func (m *Manager) setServerError(ms *managedServer, err error) {
	msg := scrubMCPText(err.Error(), ms.secrets)
	if len(msg) > 220 {
		msg = msg[:220] + "..."
	}
	m.mu.Lock()
	ms.lastError = msg
	if ms.client == nil {
		ms.connected = false
	}
	m.mu.Unlock()
}

// Tools returns all discovered, adapted tools ready for ToolRegistry registration.
func (m *Manager) Tools() []tools.Tool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]tools.Tool, len(m.adaptedTools))
	copy(out, m.adaptedTools)
	return out
}

// RegisterTools registers all discovered MCP tools into reg.
func (m *Manager) RegisterTools(reg *tools.ToolRegistry) int {
	if reg == nil {
		return 0
	}
	list := m.Tools()
	for _, t := range list {
		reg.Register(t)
	}
	return len(list)
}

// Snapshot returns secret-free status for GET /v1/mcp.
func (m *Manager) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	statuses := make([]ServerStatus, 0, len(m.servers))
	totalTools := 0
	for _, ms := range m.servers {
		names := make([]string, len(ms.toolNames))
		copy(names, ms.toolNames)
		totalTools += len(names)
		statuses = append(statuses, ServerStatus{
			Name:        ms.cfg.Name,
			Enabled:     ms.cfg.Enabled,
			Transport:   ms.cfg.Transport,
			Connected:   ms.connected,
			ToolCount:   len(names),
			Tools:       names,
			LastError:   ms.lastError,
			ConnectedAt: ms.connectedAt,
		})
	}
	return Snapshot{
		Enabled:    len(statuses) > 0,
		TotalTools: totalTools,
		Servers:    statuses,
	}
}

// Close cleanly shuts down all connected MCP transports and subprocesses.
func (m *Manager) Close() {
	m.mu.Lock()
	servers := make([]*managedServer, len(m.servers))
	copy(servers, m.servers)
	m.mu.Unlock()

	for _, ms := range servers {
		if ms.client != nil {
			_ = ms.client.Close()
		}
		m.mu.Lock()
		ms.connected = false
		ms.client = nil
		m.mu.Unlock()
	}
}

// --- ToolRegistry Adapter ---

type mcpToolAdapter struct {
	fullName    string
	remoteName  string
	serverName  string
	description string
	schema      map[string]interface{}
	readOnly    bool
	timeout     time.Duration
	client      *Client
	secrets     []string
	onError     func(error)
}

func (a *mcpToolAdapter) Name() string { return a.fullName }

func (a *mcpToolAdapter) Description() string {
	if strings.TrimSpace(a.description) != "" {
		return fmt.Sprintf("[MCP:%s] %s", a.serverName, a.description)
	}
	return fmt.Sprintf("[MCP:%s] Execute remote tool %s", a.serverName, a.remoteName)
}

func (a *mcpToolAdapter) Parameters() map[string]interface{} { return a.schema }

func (a *mcpToolAdapter) IsReadOnly() bool { return a.readOnly }

func (a *mcpToolAdapter) Execute(ctx context.Context, args map[string]interface{}) *tools.ToolResult {
	cCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	out, isErr, err := a.client.CallTool(cCtx, a.remoteName, args)
	if err != nil {
		if a.onError != nil {
			a.onError(err)
		}
		clean := scrubMCPText(err.Error(), a.secrets)
		return tools.ErrorResult(fmt.Sprintf("MCP tool %s failed: %s", a.fullName, clean))
	}
	cleanOut := scrubMCPText(out, a.secrets)
	if isErr {
		return tools.ErrorResult(cleanOut)
	}
	return &tools.ToolResult{
		ForLLM:  cleanOut,
		ForUser: cleanOut,
	}
}

// --- Helpers ---

func formatNamespacedToolName(serverName, toolName string) string {
	return "mcp_" + sanitizeSegment(serverName) + "_" + sanitizeSegment(toolName)
}

func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "tool"
	}
	return out
}

func normalizeSchema(schema map[string]interface{}) map[string]interface{} {
	if schema == nil {
		return map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		}
	}
	cp := make(map[string]interface{}, len(schema))
	for k, v := range schema {
		cp[k] = v
	}
	if _, ok := cp["type"]; !ok {
		cp["type"] = "object"
	}
	if _, ok := cp["properties"]; !ok {
		cp["properties"] = map[string]interface{}{}
	}
	return cp
}

func isToolAllowed(name string, allowList, denyList []string) bool {
	for _, d := range denyList {
		if strings.EqualFold(strings.TrimSpace(d), name) {
			return false
		}
	}
	if len(allowList) == 0 {
		return true
	}
	for _, a := range allowList {
		if strings.EqualFold(strings.TrimSpace(a), name) {
			return true
		}
	}
	return false
}

func collectSecrets(c config.MCPServerConfig) []string {
	var secrets []string
	for _, v := range c.Env {
		if s := strings.TrimSpace(v); len(s) >= 6 {
			secrets = append(secrets, s)
		}
	}
	for _, v := range c.Headers {
		if s := strings.TrimSpace(v); len(s) >= 6 {
			secrets = append(secrets, s)
			// Also scrub raw bearer token without "Bearer " prefix
			if strings.HasPrefix(strings.ToLower(s), "bearer ") {
				tok := strings.TrimSpace(s[7:])
				if len(tok) >= 6 {
					secrets = append(secrets, tok)
				}
			}
		}
	}
	return secrets
}

func scrubMCPText(text string, secrets []string) string {
	out := text
	for _, s := range secrets {
		if s != "" && strings.Contains(out, s) {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}
