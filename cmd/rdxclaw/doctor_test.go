package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/stretchr/testify/assert"
)

func TestRunDoctorCLI_ExitCodesAndSecretRedaction(t *testing.T) {
	secretOK := "gsk_CLI_SECRET_OK_123456"
	secretFail := "nvapi-CLI_SECRET_FAIL_654321"

	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer srvOK.Close()

	srvFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key ` + secretFail + `"}`))
	}))
	defer srvFail.Close()

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Provider = "groq"
	cfg.Agents.Defaults.Model = "llama-3.3-70b-versatile"
	cfg.Providers.Groq.APIKey = secretOK
	cfg.Providers.Groq.APIBase = srvOK.URL
	cfg.Agents.Defaults.Fallbacks = []config.FallbackConfig{
		{
			Name:     "nvidia-bad",
			Provider: "nvidia",
			Model:    "kimi-k2.5",
			APIKey:   secretFail,
			APIBase:  srvFail.URL,
		},
	}

	// 1. Default --live (requires >=1): exit 0
	var out, errBuf bytes.Buffer
	code := runDoctorCLI([]string{"--live", "--timeout", "2s"}, cfg, &out, &errBuf)
	assert.Equal(t, 0, code)
	assert.NotContains(t, out.String(), secretOK)
	assert.NotContains(t, out.String(), secretFail)
	assert.Contains(t, out.String(), "1/2 endpoints passed")

	// 2. Strict --live --strict (requires all): exit 1
	out.Reset()
	errBuf.Reset()
	code = runDoctorCLI([]string{"--live", "--strict", "--timeout", "2s"}, cfg, &out, &errBuf)
	assert.Equal(t, 1, code)
	assert.NotContains(t, out.String(), secretOK)
	assert.NotContains(t, out.String(), secretFail)

	// 3. All failing -> exit 1 even without --strict
	cfgAllFail := config.DefaultConfig()
	cfgAllFail.Agents.Defaults.Provider = "nvidia"
	cfgAllFail.Agents.Defaults.Model = "kimi-k2.5"
	cfgAllFail.Providers.Nvidia.APIKey = secretFail
	cfgAllFail.Providers.Nvidia.APIBase = srvFail.URL
	out.Reset()
	errBuf.Reset()
	code = runDoctorCLI([]string{"--live", "--timeout", "2s"}, cfgAllFail, &out, &errBuf)
	assert.Equal(t, 1, code)
	assert.NotContains(t, out.String(), secretFail)
}

func TestRunDoctorCLI_RetriesFlag(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Provider = "nvidia"
	cfg.Agents.Defaults.Model = "kimi"
	cfg.Providers.Nvidia.APIKey = "nvapi-RETRY_TEST_123456"
	cfg.Providers.Nvidia.APIBase = srv.URL

	var out, errBuf bytes.Buffer
	code := runDoctorCLI([]string{"--live", "--timeout", "1s", "--retries", "1"}, cfg, &out, &errBuf)
	assert.Equal(t, 0, code)
	assert.Equal(t, int32(2), calls.Load())
	assert.Contains(t, out.String(), "attempts=2")
}
