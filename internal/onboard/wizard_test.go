package onboard

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWizard_FullInteractiveFlow(t *testing.T) {
	home := t.TempDir()
	// Inputs:
	// 1 = OpenAI, apiKey = sk-test-123, model = (default gpt-4o),
	// telegram = y, token = 123:ABC, allow = 99999,
	// whatsapp = y, allow = 15551234567
	input := strings.Join([]string{
		"1",
		"sk-test-123",
		"",
		"y",
		"123:ABC",
		"99999, @alice",
		"y",
		"15551234567",
	}, "\n") + "\n"

	var out bytes.Buffer
	w := NewWizard(strings.NewReader(input), &out, home)
	w.PingFunc = func(ctx context.Context, provider, apiKey, apiBase string) error {
		assert.Equal(t, "openai", provider)
		assert.Equal(t, "sk-test-123", apiKey)
		return nil
	}

	res, err := w.Run(context.Background())
	require.NoError(t, err)
	assert.True(t, res.PingOK)
	assert.Equal(t, "openai", res.Config.Agents.Defaults.Provider)
	assert.Equal(t, "gpt-4o", res.Config.Agents.Defaults.Model)
	assert.Equal(t, "sk-test-123", res.Config.Providers.OpenAI.APIKey)
	assert.True(t, res.Config.Channels.Telegram.Enabled)
	assert.Equal(t, "123:ABC", res.Config.Channels.Telegram.Token)
	assert.Equal(t, []string{"99999", "@alice"}, []string(res.Config.Channels.Telegram.AllowFrom))
	assert.True(t, res.Config.Channels.WhatsApp.Enabled)
	assert.Equal(t, []string{"15551234567"}, []string(res.Config.Channels.WhatsApp.AllowFrom))

	// Verify YAML file exists and contains documented header
	yamlData, err := os.ReadFile(res.ConfigPath)
	require.NoError(t, err)
	assert.Contains(t, string(yamlData), "RDxClaw Configuration")
	assert.Contains(t, string(yamlData), "sk-test-123")

	// Verify workspace templates created
	for _, f := range []string{"SOUL.md", "USER.md", "HEARTBEAT.md"} {
		_, err := os.Stat(filepath.Join(res.WorkspacePath, f))
		assert.NoError(t, err, "expected template %s to exist", f)
	}
}

func TestWizard_HandlesPingFailureGracefully(t *testing.T) {
	home := t.TempDir()
	input := strings.Join([]string{
		"2", // Anthropic
		"sk-ant-bad",
		"claude-3-5-sonnet",
		"n", // Telegram
		"n", // WhatsApp
	}, "\n") + "\n"

	var out bytes.Buffer
	w := NewWizard(strings.NewReader(input), &out, home)
	w.PingFunc = func(ctx context.Context, provider, apiKey, apiBase string) error {
		return errors.New("provider returned HTTP 401")
	}

	res, err := w.Run(context.Background())
	require.NoError(t, err)
	assert.False(t, res.PingOK)
	assert.Contains(t, out.String(), "WARN")
	assert.Equal(t, "anthropic", res.Config.Agents.Defaults.Provider)
	assert.Equal(t, "claude-3-5-sonnet", res.Config.Agents.Defaults.Model)
}

func TestPingProvider_LiveMockServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("Authorization") == "Bearer valid-key" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/tags":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	assert.NoError(t, PingProvider(context.Background(), "openai", "valid-key", srv.URL+"/v1"))
	assert.Error(t, PingProvider(context.Background(), "openai", "wrong-key", srv.URL+"/v1"))
	assert.NoError(t, PingProvider(context.Background(), "ollama", "", srv.URL+"/v1"))
}
