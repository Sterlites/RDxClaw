package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	protocolVersion    = "2024-11-05"
	maxHTTPResponseLen = 4 * 1024 * 1024 // 4 MB safety cap
)

// Transport is the pure-Go JSON-RPC 2.0 transport abstraction (stdio or Streamable HTTP/SSE).
type Transport interface {
	Call(ctx context.Context, method string, params interface{}) (json.RawMessage, error)
	Notify(ctx context.Context, method string, params interface{}) error
	Close() error
}

type rpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      *int64      `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("mcp rpc error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// --- Stdio Transport (Local Subprocess) ---

// StdioTransport communicates with a local MCP server over newline-delimited JSON-RPC 2.0 stdin/stdout.
type StdioTransport struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	nextID    atomic.Int64
	closed    atomic.Bool
	doneCh    chan struct{}
	closeErr  error
	closeOnce sync.Once
}

// NewStdioTransport spawns a local MCP server subprocess with scoped env overrides.
func NewStdioTransport(command string, args []string, extraEnv map[string]string) (*StdioTransport, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("stdio MCP server requires non-empty command")
	}

	cmd := exec.Command(command, args...) // #nosec G204 -- explicitly configured by operator in config.json
	if len(extraEnv) > 0 {
		env := os.Environ()
		for k, v := range extraEnv {
			env = append(env, fmt.Sprintf("%s=%s", k, v))
		}
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	// Discard stderr or keep bounded so subprocess never blocks on a full stderr pipe.
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start mcp command %q: %w", command, err)
	}

	t := &StdioTransport{
		cmd:     cmd,
		stdin:   stdin,
		pending: make(map[int64]chan rpcResponse),
		doneCh:  make(chan struct{}),
	}

	go t.readLoop(stdout)
	return t, nil
}

func (t *StdioTransport) readLoop(r io.Reader) {
	defer close(t.doneCh)
	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				var resp rpcResponse
				if jErr := json.Unmarshal(trimmed, &resp); jErr == nil && resp.ID != nil {
					t.pendingMu.Lock()
					ch, ok := t.pending[*resp.ID]
					if ok {
						delete(t.pending, *resp.ID)
					}
					t.pendingMu.Unlock()
					if ok {
						ch <- resp
					}
				}
			}
		}
		if err != nil {
			t.failAllPending(fmt.Errorf("mcp stdio stream closed: %w", err))
			return
		}
	}
}

func (t *StdioTransport) failAllPending(err error) {
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	for id, ch := range t.pending {
		ch <- rpcResponse{Error: &rpcError{Code: -32000, Message: err.Error()}}
		delete(t.pending, id)
	}
}

func (t *StdioTransport) writeJSONLine(v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.closed.Load() {
		return fmt.Errorf("mcp stdio transport closed")
	}
	_, err = t.stdin.Write(data)
	return err
}

func (t *StdioTransport) Call(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	if t.closed.Load() {
		return nil, fmt.Errorf("mcp stdio transport closed")
	}
	id := t.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	t.pendingMu.Lock()
	t.pending[id] = ch
	t.pendingMu.Unlock()

	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	if err := t.writeJSONLine(req); err != nil {
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
		return nil, err
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-ctx.Done():
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
		return nil, ctx.Err()
	case <-t.doneCh:
		return nil, fmt.Errorf("mcp subprocess exited before responding to %s", method)
	}
}

func (t *StdioTransport) Notify(ctx context.Context, method string, params interface{}) error {
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	return t.writeJSONLine(req)
}

func (t *StdioTransport) Close() error {
	t.closeOnce.Do(func() {
		t.closed.Store(true)
		_ = t.stdin.Close()
		waitCh := make(chan error, 1)
		go func() { waitCh <- t.cmd.Wait() }()
		select {
		case err := <-waitCh:
			t.closeErr = err
		case <-time.After(1500 * time.Millisecond):
			if t.cmd.Process != nil {
				_ = t.cmd.Process.Kill()
			}
			t.closeErr = <-waitCh
		}
		<-t.doneCh
	})
	return t.closeErr
}

// --- Streamable HTTP / SSE Transport (Remote MCP Server) ---

// HTTPTransport communicates with a remote MCP server over Streamable HTTP / SSE.
type HTTPTransport struct {
	url       string
	headers   map[string]string
	client    *http.Client
	nextID    atomic.Int64
	sessionMu sync.RWMutex
	sessionID string
}

// NewHTTPTransport creates a Streamable HTTP / SSE MCP transport.
func NewHTTPTransport(endpointURL string, headers map[string]string, timeout time.Duration) (*HTTPTransport, error) {
	endpointURL = strings.TrimSpace(endpointURL)
	if endpointURL == "" {
		return nil, fmt.Errorf("http MCP server requires non-empty url")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	hdrs := make(map[string]string, len(headers))
	for k, v := range headers {
		hdrs[k] = v
	}
	return &HTTPTransport{
		url:     endpointURL,
		headers: hdrs,
		client:  &http.Client{Timeout: timeout},
	}, nil
}

func (t *HTTPTransport) doPost(ctx context.Context, payload interface{}, expectID *int64) (json.RawMessage, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	t.sessionMu.RLock()
	if t.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", t.sessionID)
	}
	t.sessionMu.RUnlock()

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		t.sessionMu.Lock()
		t.sessionID = sid
		t.sessionMu.Unlock()
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponseLen))
	if err != nil {
		return nil, fmt.Errorf("read mcp http response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		return nil, fmt.Errorf("mcp http status %d: %s", resp.StatusCode, snippet)
	}

	// Notifications often return 202 Accepted or 204 No Content with an empty body.
	if expectID == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		return parseSSEResponse(raw, *expectID)
	}

	var rpcResp rpcResponse
	if err := json.Unmarshal(raw, &rpcResp); err != nil {
		return nil, fmt.Errorf("decode mcp json response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

func parseSSEResponse(raw []byte, expectedID int64) (json.RawMessage, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), maxHTTPResponseLen)
	var lastResult json.RawMessage
	var lastErr error
	found := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal([]byte(data), &resp); err != nil {
			continue
		}
		if resp.ID != nil && *resp.ID == expectedID {
			if resp.Error != nil {
				return nil, resp.Error
			}
			return resp.Result, nil
		}
		if resp.Error != nil {
			lastErr = resp.Error
			found = true
		} else if len(resp.Result) > 0 {
			lastResult = resp.Result
			found = true
		}
	}
	if found {
		return lastResult, lastErr
	}
	return nil, fmt.Errorf("no matching JSON-RPC response in SSE stream")
}

func (t *HTTPTransport) Call(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	id := t.nextID.Add(1)
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	return t.doPost(ctx, req, &id)
}

func (t *HTTPTransport) Notify(ctx context.Context, method string, params interface{}) error {
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	_, err := t.doPost(ctx, req, nil)
	return err
}

func (t *HTTPTransport) Close() error {
	t.client.CloseIdleConnections()
	return nil
}
