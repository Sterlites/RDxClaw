package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateWorkspacePath_BlocksTraversalAndSymlinks(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	sibling := filepath.Join(base, "workspace-secret")
	require.NoError(t, os.MkdirAll(workspace, 0700))
	require.NoError(t, os.MkdirAll(sibling, 0700))

	validFile := filepath.Join(workspace, "notes.md")
	require.NoError(t, os.WriteFile(validFile, []byte("hello"), 0600))

	secretFile := filepath.Join(sibling, "keys.txt")
	require.NoError(t, os.WriteFile(secretFile, []byte("top-secret"), 0600))

	escapeLink := filepath.Join(workspace, "escape.md")
	require.NoError(t, os.Symlink(secretFile, escapeLink))

	// Valid path inside workspace should succeed
	got, err := validateWorkspacePath(workspace, validFile)
	require.NoError(t, err)
	assert.NotEmpty(t, got)

	// Sibling-prefix directory bypass must be rejected
	_, err = validateWorkspacePath(workspace, secretFile)
	assert.Error(t, err, "sibling-prefix path must be rejected")

	// Relative ../ traversal must be rejected
	_, err = validateWorkspacePath(workspace, filepath.Join(workspace, "..", "workspace-secret", "keys.txt"))
	assert.Error(t, err, "dot-dot traversal must be rejected")

	// Symlink escaping workspace must be rejected
	_, err = validateWorkspacePath(workspace, escapeLink)
	assert.Error(t, err, "symlink outside workspace must be rejected")

	// Non-existent file inside valid workspace subdir should succeed
	newFile := filepath.Join(workspace, "sub", "new.md")
	_, err = validateWorkspacePath(workspace, newFile)
	assert.NoError(t, err)
}

func TestFileEndpoints_RejectSiblingBypass(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	sibling := filepath.Join(base, "workspace-evil")
	require.NoError(t, os.MkdirAll(workspace, 0700))
	require.NoError(t, os.MkdirAll(sibling, 0700))

	secretFile := filepath.Join(sibling, "secret.md")
	require.NoError(t, os.WriteFile(secretFile, []byte("secret"), 0600))

	srv := NewServer(nil, nil, nil, workspace, ServerConfig{APIKey: "test-secret"})

	// GET /v1/files/content must return 403 for sibling-prefix path
	req := httptest.NewRequest(http.MethodGet, "/v1/files/content?path="+secretFile, nil)
	rr := httptest.NewRecorder()
	srv.handleGetFileContent(rr, req)
	assert.Equal(t, http.StatusForbidden, rr.Code)

	// POST /v1/files/save must return 403 for sibling-prefix path
	payload, _ := json.Marshal(UpdateFileRequest{Path: secretFile, Content: "overwritten"})
	reqW := httptest.NewRequest(http.MethodPost, "/v1/files/save", bytes.NewReader(payload))
	rrW := httptest.NewRecorder()
	srv.handleUpdateFileContent(rrW, reqW)
	assert.Equal(t, http.StatusForbidden, rrW.Code)

	// Verify sibling file was NOT modified
	raw, err := os.ReadFile(secretFile)
	require.NoError(t, err)
	assert.Equal(t, "secret", string(raw))
}

func TestHealthzAndMetricsEndpoints(t *testing.T) {
	workspace := t.TempDir()
	srv := NewServer(nil, nil, nil, workspace, ServerConfig{APIKey: "secret-key"})

	// /healthz returns structured diagnostic JSON
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()
	srv.handleHealthz(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)

	var healthBody map[string]interface{}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &healthBody))
	assert.Equal(t, "ok", healthBody["status"])
	checks, ok := healthBody["checks"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "ok", checks["workspace"])

	// /metrics returns Prometheus text exposition format
	reqM := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rrM := httptest.NewRecorder()
	srv.metricsMiddleware(http.HandlerFunc(srv.handleMetrics)).ServeHTTP(rrM, reqM)
	assert.Equal(t, http.StatusOK, rrM.Code)
	assert.Contains(t, rrM.Header().Get("Content-Type"), "text/plain; version=0.0.4")

	body := rrM.Body.String()
	assert.Contains(t, body, "rdxclaw_memory_alloc_bytes")
	assert.Contains(t, body, "rdxclaw_goroutines")
	assert.Contains(t, body, "rdxclaw_http_requests_total 1")
	assert.Contains(t, body, "rdxclaw_sse_clients_connected 0")
}

func TestAuthMiddleware_HealthzPublicMetricsProtected(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mw := AuthMiddleware("super-secret-token", okHandler)

	// /healthz must bypass auth
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()
	mw.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)

	// /metrics must require auth
	reqM := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rrM := httptest.NewRecorder()
	mw.ServeHTTP(rrM, reqM)
	assert.Equal(t, http.StatusUnauthorized, rrM.Code)

	// /metrics with valid Bearer token succeeds
	reqM2 := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqM2.Header.Set("Authorization", "Bearer super-secret-token")
	rrM2 := httptest.NewRecorder()
	mw.ServeHTTP(rrM2, reqM2)
	assert.Equal(t, http.StatusOK, rrM2.Code)
}

func TestRateLimiter_StopIdempotent(t *testing.T) {
	rl := NewRateLimiter(5, time.Second)
	assert.True(t, rl.Allow("10.0.0.1"))
	rl.Stop()
	rl.Stop() // must not panic on repeated Stop()
}

func TestServer_ConcurrentBroadcastAndRecordEvent(t *testing.T) {
	srv := NewServer(nil, nil, nil, t.TempDir(), ServerConfig{})

	ch := make(chan string, 64)
	srv.clientsMu.Lock()
	srv.clients[ch] = true
	srv.clientsMu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				srv.recordEvent("test", "info", "concurrent event")
			}
		}(i)
	}
	wg.Wait()

	srv.eventsMu.RLock()
	assert.LessOrEqual(t, len(srv.events), 50)
	srv.eventsMu.RUnlock()

	select {
	case msg := <-ch:
		assert.True(t, strings.HasPrefix(msg, "event: activity\ndata: "))
		assert.True(t, strings.HasSuffix(msg, "\n\n"))
	default:
		t.Fatal("expected SSE event in client channel")
	}
}

func BenchmarkSSEBroadcast_NoClients(b *testing.B) {
	srv := NewServer(nil, nil, nil, b.TempDir(), ServerConfig{})
	ev := ActivityEvent{
		Timestamp: time.Now(),
		Source:    "agent",
		Type:      "info",
		Message:   "Processed user request",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv.broadcast("activity", ev)
	}
}

func BenchmarkSSEBroadcast_WithClients(b *testing.B) {
	srv := NewServer(nil, nil, nil, b.TempDir(), ServerConfig{})
	clients := make([]chan string, 5)
	srv.clientsMu.Lock()
	for i := range clients {
		clients[i] = make(chan string, 1)
		srv.clients[clients[i]] = true
	}
	srv.clientsMu.Unlock()

	ev := ActivityEvent{
		Timestamp: time.Now(),
		Source:    "agent",
		Type:      "info",
		Message:   "Processed user request",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv.broadcast("activity", ev)
		for _, ch := range clients {
			select {
			case <-ch:
			default:
			}
		}
	}
}
