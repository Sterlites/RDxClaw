package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DoctorOptions configures live provider preflight probes.
type DoctorOptions struct {
	Timeout    time.Duration
	Strict     bool
	Prompt     string
	MaxTokens  int
	SecretList []string // optional raw secrets to scrub from any echoed upstream error text
}

// ProbeResult captures the outcome of a single live endpoint check.
type ProbeResult struct {
	ID              string        `json:"id"`
	Provider        string        `json:"provider"`
	Model           string        `json:"model"`
	EndpointURL     string        `json:"endpoint_url"`
	KeyMasked       string        `json:"key_masked"`
	Success         bool          `json:"success"`
	StatusCode      int           `json:"status_code,omitempty"`
	Latency         time.Duration `json:"latency_ns"`
	LatencyMs       int64         `json:"latency_ms"`
	ErrorSnippet    string        `json:"error_snippet,omitempty"`
	ResponsePreview string        `json:"response_preview,omitempty"`
}

// DoctorReport summarizes all probed endpoints for rdxclaw doctor --live.
type DoctorReport struct {
	Results []ProbeResult `json:"results"`
	Passed  int           `json:"passed"`
	Failed  int           `json:"failed"`
	Strict  bool          `json:"strict"`
}

// Healthy returns true if the preflight passed according to Strict vs default semantics.
// Default mode requires at least 1 endpoint to succeed; Strict mode requires all endpoints to succeed.
func (r *DoctorReport) Healthy() bool {
	if r == nil || len(r.Results) == 0 {
		return false
	}
	if r.Strict {
		return r.Failed == 0
	}
	return r.Passed > 0
}

// EndpointDisplayURL returns the resolved chat completions URL for display (never containing credentials).
func EndpointDisplayURL(ep *RouteEndpoint) string {
	if ep == nil {
		return "(unknown)"
	}
	base := strings.TrimRight(strings.TrimSpace(ep.APIBase), "/")
	if base == "" {
		if hp, ok := ep.Provider.(*HTTPProvider); ok && hp.APIBase() != "" {
			base = hp.APIBase()
		}
	}
	if base == "" {
		return fmt.Sprintf("(%s default)", ep.ProviderName)
	}
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// RunDoctor executes a lightweight live chat completion probe against every configured endpoint.
func RunDoctor(ctx context.Context, endpoints []*RouteEndpoint, opts DoctorOptions) *DoctorReport {
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Second
	}
	if strings.TrimSpace(opts.Prompt) == "" {
		opts.Prompt = "Reply with OK"
	}
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = 5
	}

	report := &DoctorReport{
		Results: make([]ProbeResult, len(endpoints)),
		Strict:  opts.Strict,
	}
	if len(endpoints) == 0 {
		return report
	}

	// Collect any raw API keys from HTTPProviders so we can scrub them if an upstream error echoes a key.
	secrets := make([]string, 0, len(opts.SecretList)+len(endpoints))
	for _, s := range opts.SecretList {
		if len(strings.TrimSpace(s)) >= 6 {
			secrets = append(secrets, strings.TrimSpace(s))
		}
	}
	for _, ep := range endpoints {
		if ep != nil {
			if hp, ok := ep.Provider.(*HTTPProvider); ok && len(strings.TrimSpace(hp.apiKey)) >= 6 {
				secrets = append(secrets, strings.TrimSpace(hp.apiKey))
			}
		}
	}

	var wg sync.WaitGroup
	for i, ep := range endpoints {
		wg.Add(1)
		go func(idx int, endpoint *RouteEndpoint) {
			defer wg.Done()
			report.Results[idx] = probeEndpoint(ctx, endpoint, opts, secrets)
		}(i, ep)
	}
	wg.Wait()

	for _, res := range report.Results {
		if res.Success {
			report.Passed++
		} else {
			report.Failed++
		}
	}
	return report
}

func probeEndpoint(ctx context.Context, ep *RouteEndpoint, opts DoctorOptions, secrets []string) ProbeResult {
	res := ProbeResult{
		ID:          ep.ID,
		Provider:    ep.ProviderName,
		Model:       ep.Model,
		EndpointURL: EndpointDisplayURL(ep),
		KeyMasked:   ep.KeyMasked,
	}
	if ep.Provider == nil {
		res.ErrorSnippet = "provider client not initialized"
		return res
	}

	pCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	start := time.Now()
	resp, err := ep.Provider.Chat(
		pCtx,
		[]Message{{Role: "user", Content: opts.Prompt}},
		nil,
		ep.Model,
		map[string]interface{}{
			"max_tokens":  opts.MaxTokens,
			"temperature": 0,
		},
	)
	res.Latency = time.Since(start)
	res.LatencyMs = res.Latency.Milliseconds()

	if err != nil {
		res.Success = false
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			res.StatusCode = apiErr.StatusCode
		} else {
			c := ClassifyFailure(err)
			res.StatusCode = c.StatusCode
		}
		res.ErrorSnippet = scrubSecrets(sanitizeErrorString(err.Error()), secrets)
		return res
	}

	res.Success = true
	res.StatusCode = http.StatusOK
	if resp != nil {
		preview := strings.TrimSpace(strings.ReplaceAll(resp.Content, "\n", " "))
		if len(preview) > 40 {
			preview = preview[:40] + "..."
		}
		res.ResponsePreview = preview
	}
	return res
}

func scrubSecrets(text string, secrets []string) string {
	out := text
	for _, s := range secrets {
		if s != "" && strings.Contains(out, s) {
			out = strings.ReplaceAll(out, s, MaskAPIKey(s))
		}
	}
	return out
}

// FormatDoctorReport writes a clean, secret-free diagnostic report to w.
func FormatDoctorReport(w io.Writer, report *DoctorReport) {
	if report == nil || len(report.Results) == 0 {
		fmt.Fprintln(w, "RDxClaw Live Provider Preflight: NO ENDPOINTS CONFIGURED")
		return
	}

	mode := "default (require >=1 healthy)"
	if report.Strict {
		mode = "strict (require all healthy)"
	}

	fmt.Fprintf(w, "RDxClaw Live Provider Preflight [%s]\n", mode)
	fmt.Fprintln(w, strings.Repeat("=", 76))
	for _, r := range report.Results {
		statusLabel := "PASS"
		if !r.Success {
			statusLabel = "FAIL"
		}
		httpStr := "-"
		if r.StatusCode > 0 {
			httpStr = fmt.Sprintf("HTTP %d", r.StatusCode)
		}
		keyStr := r.KeyMasked
		if keyStr == "" {
			keyStr = "(none)"
		}
		fmt.Fprintf(w, "[%s] %-22s provider=%-10s model=%s\n", statusLabel, r.ID, r.Provider, r.Model)
		fmt.Fprintf(w, "       url=%s  key=%s  status=%s  latency=%dms\n", r.EndpointURL, keyStr, httpStr, r.LatencyMs)
		if r.Success && r.ResponsePreview != "" {
			fmt.Fprintf(w, "       reply=%q\n", r.ResponsePreview)
		}
		if !r.Success && r.ErrorSnippet != "" {
			fmt.Fprintf(w, "       error=%s\n", r.ErrorSnippet)
		}
	}
	fmt.Fprintln(w, strings.Repeat("=", 76))
	overall := "FAIL"
	if report.Healthy() {
		overall = "PASS"
	}
	fmt.Fprintf(w, "Summary: %d/%d endpoints passed (%d failed) -> %s\n",
		report.Passed, len(report.Results), report.Failed, overall)
}
