package tools

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const dlqFilename = "dlq.jsonl"

// WebhookDLQEntry stores a failed outbound enterprise webhook for inspection & replay.
type WebhookDLQEntry struct {
	ID             string            `json:"id"`
	Timestamp      time.Time         `json:"timestamp"`
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers,omitempty"`
	Payload        string            `json:"payload"`
	IdempotencyKey string            `json:"idempotency_key"`
	StatusCode     int               `json:"status_code"`
	ErrorBody      string            `json:"error_body"`
	Attempts       int               `json:"attempts"`
}

// WebhookDLQ persists failed webhooks in workspace/business/dlq.jsonl.
type WebhookDLQ struct {
	mu      sync.RWMutex
	path    string
	entries []WebhookDLQEntry
	seq     atomic.Uint64
}

func NewWebhookDLQ(workspace string) *WebhookDLQ {
	var p string
	if workspace != "" {
		p = filepath.Join(workspace, "business", dlqFilename)
	}
	d := &WebhookDLQ{path: p, entries: make([]WebhookDLQEntry, 0, 16)}
	if p != "" {
		_ = d.load()
	}
	return d
}

func (d *WebhookDLQ) Add(entry WebhookDLQEntry) (WebhookDLQEntry, error) {
	if entry.ID == "" {
		entry.ID = fmt.Sprintf("dlq-%d-%d", time.Now().UnixMilli(), d.seq.Add(1))
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	d.mu.Lock()
	d.entries = append(d.entries, entry)
	err := d.rewriteLocked()
	d.mu.Unlock()
	return entry, err
}

func (d *WebhookDLQ) List() []WebhookDLQEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]WebhookDLQEntry, len(d.entries))
	for i := range d.entries {
		out[i] = d.entries[len(d.entries)-1-i]
	}
	return out
}

func (d *WebhookDLQ) Get(id string) (WebhookDLQEntry, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, e := range d.entries {
		if e.ID == id {
			return e, true
		}
	}
	return WebhookDLQEntry{}, false
}

func (d *WebhookDLQ) Delete(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	idx := -1
	for i, e := range d.entries {
		if e.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("dlq entry %q not found", id)
	}
	d.entries = append(d.entries[:idx], d.entries[idx+1:]...)
	return d.rewriteLocked()
}

func (d *WebhookDLQ) load() error {
	f, err := os.Open(d.path) // #nosec G304
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e WebhookDLQEntry
		if err := json.Unmarshal([]byte(line), &e); err == nil && e.ID != "" {
			d.entries = append(d.entries, e)
		}
	}
	return sc.Err()
}

func (d *WebhookDLQ) rewriteLocked() error {
	if d.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0700); err != nil {
		return err
	}
	tmp := d.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600) // #nosec G304
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, e := range d.entries {
		b, err := json.Marshal(e)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			return err
		}
		_, _ = w.Write(b)
		_ = w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, d.path)
}

// ComputeIdempotencyKey computes a deterministic SHA-256 idempotency key for an outbound webhook.
func ComputeIdempotencyKey(method, url, payload string) string {
	sum := sha256.Sum256([]byte(strings.ToUpper(method) + "\n" + url + "\n" + payload))
	return hex.EncodeToString(sum[:])
}

// EnterpriseWebhookTool dispatches idempotent outbound webhooks with backoff, dry-run, and DLQ capture.
type EnterpriseWebhookTool struct {
	dlq         *WebhookDLQ
	client      *http.Client
	maxRetries  int
	baseBackoff time.Duration
}

func NewEnterpriseWebhookTool(workspace string) *EnterpriseWebhookTool {
	return &EnterpriseWebhookTool{
		dlq:         NewWebhookDLQ(workspace),
		client:      &http.Client{Timeout: 10 * time.Second},
		maxRetries:  2,
		baseBackoff: 50 * time.Millisecond,
	}
}

func (t *EnterpriseWebhookTool) DLQ() *WebhookDLQ { return t.dlq }

func (t *EnterpriseWebhookTool) Name() string { return "enterprise_webhook" }

func (t *EnterpriseWebhookTool) Description() string {
	return "Send an idempotent enterprise HTTP webhook with SHA-256 Idempotency-Key, bounded retry backoff, dry_run simulation, and automatic Dead-Letter Queue (DLQ) capture."
}

func (t *EnterpriseWebhookTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"url": map[string]interface{}{
				"type":        "string",
				"description": "Target HTTPS/HTTP webhook URL",
			},
			"method": map[string]interface{}{
				"type":        "string",
				"description": "HTTP method (default POST)",
			},
			"payload": map[string]interface{}{
				"type":        "object",
				"description": "JSON payload object to transmit",
			},
			"headers": map[string]interface{}{
				"type":        "object",
				"description": "Optional extra HTTP headers",
			},
			"idempotency_key": map[string]interface{}{
				"type":        "string",
				"description": "Optional explicit idempotency key (auto-derived via SHA-256 if omitted)",
			},
			"dry_run": map[string]interface{}{
				"type":        "boolean",
				"description": "If true, simulate the request and return computed Idempotency-Key without sending",
			},
		},
		"required": []string{"url"},
	}
}

func (t *EnterpriseWebhookTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
	targetURL, _ := args["url"].(string)
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return ErrorResult("url is required")
	}

	method, _ := args["method"].(string)
	if method == "" {
		method = http.MethodPost
	}
	method = strings.ToUpper(method)

	payloadBytes := []byte("{}")
	if p, exists := args["payload"]; exists && p != nil {
		if s, ok := p.(string); ok {
			payloadBytes = []byte(s)
		} else if b, err := json.Marshal(p); err == nil {
			payloadBytes = b
		}
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	if hdrs, ok := args["headers"].(map[string]interface{}); ok {
		for k, v := range hdrs {
			if vs, ok := v.(string); ok {
				headers[k] = vs
			}
		}
	}

	idemKey, _ := args["idempotency_key"].(string)
	if strings.TrimSpace(idemKey) == "" {
		idemKey = ComputeIdempotencyKey(method, targetURL, string(payloadBytes))
	}
	headers["Idempotency-Key"] = idemKey

	if dryRun, ok := args["dry_run"].(bool); ok && dryRun {
		out, _ := json.Marshal(map[string]interface{}{
			"dry_run":         true,
			"method":          method,
			"url":             targetURL,
			"idempotency_key": idemKey,
			"payload_bytes":   len(payloadBytes),
		})
		return NewToolResult(string(out))
	}

	statusCode, respBody, attempts, err := t.dispatch(ctx, method, targetURL, headers, payloadBytes)
	if err != nil {
		entry, _ := t.dlq.Add(WebhookDLQEntry{
			URL:            targetURL,
			Method:         method,
			Headers:        headers,
			Payload:        string(payloadBytes),
			IdempotencyKey: idemKey,
			StatusCode:     statusCode,
			ErrorBody:      err.Error(),
			Attempts:       attempts,
		})
		return ErrorResult(fmt.Sprintf("webhook failed after %d attempt(s) and captured in DLQ (%s): %v", attempts, entry.ID, err))
	}

	out, _ := json.Marshal(map[string]interface{}{
		"status_code":     statusCode,
		"idempotency_key": idemKey,
		"attempts":        attempts,
		"response":        respBody,
	})
	return NewToolResult(string(out))
}

// ReplayDLQ retries a stored DLQ entry using its original Idempotency-Key and deletes it on success.
func (t *EnterpriseWebhookTool) ReplayDLQ(ctx context.Context, id string) (int, string, error) {
	entry, ok := t.dlq.Get(id)
	if !ok {
		return 0, "", fmt.Errorf("dlq entry %q not found", id)
	}
	hdrs := make(map[string]string, len(entry.Headers)+2)
	for k, v := range entry.Headers {
		hdrs[k] = v
	}
	hdrs["Content-Type"] = "application/json"
	hdrs["Idempotency-Key"] = entry.IdempotencyKey

	statusCode, respBody, _, err := t.dispatch(ctx, entry.Method, entry.URL, hdrs, []byte(entry.Payload))
	if err != nil {
		return statusCode, respBody, err
	}
	_ = t.dlq.Delete(id)
	return statusCode, respBody, nil
}

func (t *EnterpriseWebhookTool) dispatch(ctx context.Context, method, targetURL string, headers map[string]string, payload []byte) (int, string, int, error) {
	var lastStatus int
	var lastBody string
	var lastErr error
	attempts := 0

	for attempt := 0; attempt <= t.maxRetries; attempt++ {
		attempts++
		req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(payload))
		if err != nil {
			return 0, "", attempts, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := t.client.Do(req)
		if err != nil {
			lastErr = err
		} else {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
			_ = resp.Body.Close()
			lastStatus = resp.StatusCode
			lastBody = string(raw)
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return lastStatus, lastBody, attempts, nil
			}
			lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(lastBody))
			// Do not retry 4xx client errors other than 429
			if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				return lastStatus, lastBody, attempts, lastErr
			}
		}

		if attempt < t.maxRetries {
			backoff := t.baseBackoff << attempt
			select {
			case <-ctx.Done():
				return lastStatus, lastBody, attempts, ctx.Err()
			case <-time.After(backoff):
			}
		}
	}
	return lastStatus, lastBody, attempts, lastErr
}
