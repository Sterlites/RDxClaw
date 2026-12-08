// RDxClaw - High-performance Agentic AI Framework for the Edge
// Inspired by and based on nanobot: https://github.com/HKUDS/nanobot
// License: MIT
//
// Copyright (c) 2026 rdxclaw contributors

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/auth"
	"github.com/Sterlites/RDxClaw/pkg/config"
)

type HTTPProvider struct {
	apiKey     string
	apiBase    string
	httpClient *http.Client
}

func NewHTTPProvider(apiKey, apiBase, proxy string, timeoutSeconds int) *HTTPProvider {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 300 // Fallback to 5 minutes
	}
	client := &http.Client{
		Timeout: time.Duration(timeoutSeconds) * time.Second,
	}

	if proxy != "" {
		proxyURL, err := url.Parse(proxy)
		if err == nil {
			client.Transport = &http.Transport{
				Proxy: http.ProxyURL(proxyURL),
			}
		}
	}

	return &HTTPProvider{
		apiKey:     apiKey,
		apiBase:    strings.TrimRight(apiBase, "/"),
		httpClient: client,
	}
}

// APIBase returns the normalized base URL configured on this HTTPProvider.
func (p *HTTPProvider) APIBase() string {
	return p.apiBase
}

func resolvedAPIBase(p LLMProvider, fallback string) string {
	if hp, ok := p.(*HTTPProvider); ok && hp.apiBase != "" {
		return hp.apiBase
	}
	return strings.TrimRight(strings.TrimSpace(fallback), "/")
}

// ResolveEndpoints resolves all configured primary and fallback LLM endpoints
// using the exact same rules as CreateProvider.
func ResolveEndpoints(cfg *config.Config) ([]*RouteEndpoint, error) {
	return buildRoutingEndpoints(cfg)
}

func (p *HTTPProvider) Chat(ctx context.Context, messages []Message, tools []ToolDefinition, model string, options map[string]interface{}) (*LLMResponse, error) {
	if p.apiBase == "" {
		return nil, fmt.Errorf("API base not configured")
	}

	// Strip provider prefix from model name (e.g., groq/openai/gpt-4o -> openai/gpt-4o, ollama/llama3 -> llama3)
	if idx := strings.Index(model, "/"); idx != -1 {
		prefix := model[:idx]
		if prefix == "nvidia" || prefix == "groq" || prefix == "ollama" {
			model = model[idx+1:]
		}
	}

	requestBody := map[string]interface{}{
		"model":    model,
		"messages": messages,
	}

	if len(tools) > 0 {
		requestBody["tools"] = tools
		requestBody["tool_choice"] = "auto"
	}

	if maxTokens, ok := options["max_tokens"].(int); ok {
		lowerModel := strings.ToLower(model)
		if strings.Contains(lowerModel, "o1") {
			requestBody["max_completion_tokens"] = maxTokens
		} else {
			requestBody["max_tokens"] = maxTokens
		}
	}

	if temperature, ok := options["temperature"].(float64); ok {
		requestBody["temperature"] = temperature
	}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", p.apiBase+"/chat/completions", bytes.NewReader(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{
			StatusCode: resp.StatusCode,
			Body:       string(body),
			RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
		}
	}

	return p.parseResponse(body)
}

func (p *HTTPProvider) parseResponse(body []byte) (*LLMResponse, error) {
	var apiResponse struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function *struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *UsageInfo `json:"usage"`
	}

	if err := json.Unmarshal(body, &apiResponse); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if len(apiResponse.Choices) == 0 {
		return &LLMResponse{
			Content:      "",
			FinishReason: "stop",
		}, nil
	}

	choice := apiResponse.Choices[0]

	toolCalls := make([]ToolCall, 0, len(choice.Message.ToolCalls))
	for _, tc := range choice.Message.ToolCalls {
		arguments := make(map[string]interface{})
		name := ""

		// Handle OpenAI format with nested function object
		if tc.Type == "function" && tc.Function != nil {
			name = tc.Function.Name
			if tc.Function.Arguments != "" {
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &arguments); err != nil {
					arguments["raw"] = tc.Function.Arguments
				}
			}
		} else if tc.Function != nil {
			// Legacy format without type field
			name = tc.Function.Name
			if tc.Function.Arguments != "" {
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &arguments); err != nil {
					arguments["raw"] = tc.Function.Arguments
				}
			}
		}

		toolCalls = append(toolCalls, ToolCall{
			ID:        tc.ID,
			Name:      name,
			Arguments: arguments,
		})
	}

	content := choice.Message.Content
	// If no standard tool calls, try extracting from text (fallback for some models/providers)
	if len(toolCalls) == 0 {
		extracted := extractToolCallsFromText(content)
		if len(extracted) > 0 {
			toolCalls = extracted
			content = stripToolCallsFromText(content)
		}
	}

	return &LLMResponse{
		Content:      content,
		ToolCalls:    toolCalls,
		FinishReason: choice.FinishReason,
		Usage:        apiResponse.Usage,
	}, nil
}

func (p *HTTPProvider) GetDefaultModel() string {
	return ""
}

func createClaudeAuthProvider() (LLMProvider, error) {
	cred, err := auth.GetCredential("anthropic")
	if err != nil {
		return nil, fmt.Errorf("loading auth credentials: %w", err)
	}
	if cred == nil {
		return nil, fmt.Errorf("no credentials for anthropic. Run: rdxclaw auth login --provider anthropic")
	}
	return NewClaudeProviderWithTokenSource(cred.AccessToken, createClaudeTokenSource()), nil
}

func createCodexAuthProvider() (LLMProvider, error) {
	cred, err := auth.GetCredential("openai")
	if err != nil {
		return nil, fmt.Errorf("loading auth credentials: %w", err)
	}
	if cred == nil {
		return nil, fmt.Errorf("no credentials for openai. Run: rdxclaw auth login --provider openai")
	}
	return NewCodexProviderWithTokenSource(cred.AccessToken, cred.AccountID, createCodexTokenSource()), nil
}

// CreateProvider creates either a single LLMProvider (when only one provider/key is configured,
// preserving exact concrete types for legacy callers) or a transparent *FailoverRouter when
// multiple API keys, fallbacks, or RDXCLAW_FALLBACKS are configured.
func CreateProvider(cfg *config.Config) (LLMProvider, error) {
	endpoints, err := buildRoutingEndpoints(cfg)
	if err == nil && len(endpoints) > 1 {
		return NewFailoverRouter(endpoints, defaultRouterOptions(cfg.Agents.Defaults.Routing))
	}
	return createSingleProvider(cfg)
}

func createSingleProvider(cfg *config.Config) (LLMProvider, error) {
	model := cfg.Agents.Defaults.Model
	providerName := strings.ToLower(cfg.Agents.Defaults.Provider)

	var apiKey, apiBase, proxy string

	lowerModel := strings.ToLower(model)

	// First, try to use explicitly configured provider
	if providerName != "" {
		switch providerName {
		case "groq":
			if cfg.Providers.Groq.APIKey != "" {
				apiKey = cfg.Providers.Groq.APIKey
				apiBase = cfg.Providers.Groq.APIBase
				if apiBase == "" {
					apiBase = "https://api.groq.com/openai/v1"
				}
			}
		case "openai", "gpt":
			if cfg.Providers.OpenAI.APIKey != "" || cfg.Providers.OpenAI.AuthMethod != "" {
				if cfg.Providers.OpenAI.AuthMethod == "codex-cli" {
					return NewCodexProviderWithTokenSource("", "", CreateCodexCliTokenSource()), nil
				}
				if cfg.Providers.OpenAI.AuthMethod == "oauth" || cfg.Providers.OpenAI.AuthMethod == "token" {
					return createCodexAuthProvider()
				}
				apiKey = cfg.Providers.OpenAI.APIKey
				apiBase = cfg.Providers.OpenAI.APIBase
				if apiBase == "" {
					apiBase = "https://api.openai.com/v1"
				}
			}
		case "anthropic", "claude":
			if cfg.Providers.Anthropic.APIKey != "" || cfg.Providers.Anthropic.AuthMethod != "" {
				if cfg.Providers.Anthropic.AuthMethod == "oauth" || cfg.Providers.Anthropic.AuthMethod == "token" {
					return createClaudeAuthProvider()
				}
				apiKey = cfg.Providers.Anthropic.APIKey
				apiBase = cfg.Providers.Anthropic.APIBase
				if apiBase == "" {
					apiBase = "https://api.anthropic.com/v1"
				}
			}
		case "openrouter":
			if cfg.Providers.OpenRouter.APIKey != "" {
				apiKey = cfg.Providers.OpenRouter.APIKey
				if cfg.Providers.OpenRouter.APIBase != "" {
					apiBase = cfg.Providers.OpenRouter.APIBase
				} else {
					apiBase = "https://openrouter.ai/api/v1"
				}
			}
		case "gemini", "google":
			if cfg.Providers.Gemini.APIKey != "" {
				apiKey = cfg.Providers.Gemini.APIKey
				apiBase = cfg.Providers.Gemini.APIBase
				if apiBase == "" {
					apiBase = "https://generativelanguage.googleapis.com/v1beta/openai"
				}
			}
		case "vllm":
			if cfg.Providers.VLLM.APIBase != "" {
				apiKey = cfg.Providers.VLLM.APIKey
				apiBase = cfg.Providers.VLLM.APIBase
			}
		case "claude-cli", "claudecode", "claude-code":
			workspace := cfg.WorkspacePath()
			if workspace == "" {
				workspace = "."
			}
			return NewClaudeCliProvider(workspace), nil
		case "codex-cli", "codex-code":
			workspace := cfg.WorkspacePath()
			if workspace == "" {
				workspace = "."
			}
			return NewCodexCliProvider(workspace), nil
		case "deepseek":
			if cfg.Providers.DeepSeek.APIKey != "" {
				apiKey = cfg.Providers.DeepSeek.APIKey
				apiBase = cfg.Providers.DeepSeek.APIBase
				if apiBase == "" {
					apiBase = "https://api.deepseek.com/v1"
				}
				if model != "deepseek-chat" && model != "deepseek-reasoner" {
					model = "deepseek-chat"
				}
			}
		case "github_copilot", "copilot":
			if cfg.Providers.GitHubCopilot.APIBase != "" {
				apiBase = cfg.Providers.GitHubCopilot.APIBase
			} else {
				apiBase = "localhost:4321"
			}
			return NewGitHubCopilotProvider(apiBase, cfg.Providers.GitHubCopilot.ConnectMode, model)
		case "nvidia":
			if cfg.Providers.Nvidia.APIKey != "" {
				apiKey = cfg.Providers.Nvidia.APIKey
				apiBase = cfg.Providers.Nvidia.APIBase
				if apiBase == "" {
					apiBase = "https://integrate.api.nvidia.com/v1"
				}
			}
		}

	}

	// Fallback: detect provider from model name
	if apiKey == "" && apiBase == "" {
		switch {

		case strings.HasPrefix(model, "openrouter/") || strings.HasPrefix(model, "anthropic/") || strings.HasPrefix(model, "openai/") || strings.HasPrefix(model, "meta-llama/") || strings.HasPrefix(model, "deepseek/") || strings.HasPrefix(model, "google/"):
			apiKey = cfg.Providers.OpenRouter.APIKey
			proxy = cfg.Providers.OpenRouter.Proxy
			if cfg.Providers.OpenRouter.APIBase != "" {
				apiBase = cfg.Providers.OpenRouter.APIBase
			} else {
				apiBase = "https://openrouter.ai/api/v1"
			}

		case (strings.Contains(lowerModel, "claude") || strings.HasPrefix(model, "anthropic/")) && (cfg.Providers.Anthropic.APIKey != "" || cfg.Providers.Anthropic.AuthMethod != ""):
			if cfg.Providers.Anthropic.AuthMethod == "oauth" || cfg.Providers.Anthropic.AuthMethod == "token" {
				return createClaudeAuthProvider()
			}
			apiKey = cfg.Providers.Anthropic.APIKey
			apiBase = cfg.Providers.Anthropic.APIBase
			proxy = cfg.Providers.Anthropic.Proxy
			if apiBase == "" {
				apiBase = "https://api.anthropic.com/v1"
			}

		case (strings.Contains(lowerModel, "gpt") || strings.HasPrefix(model, "openai/")) && (cfg.Providers.OpenAI.APIKey != "" || cfg.Providers.OpenAI.AuthMethod != ""):
			if cfg.Providers.OpenAI.AuthMethod == "oauth" || cfg.Providers.OpenAI.AuthMethod == "token" {
				return createCodexAuthProvider()
			}
			apiKey = cfg.Providers.OpenAI.APIKey
			apiBase = cfg.Providers.OpenAI.APIBase
			proxy = cfg.Providers.OpenAI.Proxy
			if apiBase == "" {
				apiBase = "https://api.openai.com/v1"
			}

		case (strings.Contains(lowerModel, "gemini") || strings.HasPrefix(model, "google/")) && cfg.Providers.Gemini.APIKey != "":
			apiKey = cfg.Providers.Gemini.APIKey
			apiBase = cfg.Providers.Gemini.APIBase
			proxy = cfg.Providers.Gemini.Proxy
			if apiBase == "" {
				apiBase = "https://generativelanguage.googleapis.com/v1beta/openai"
			}

		case (strings.Contains(lowerModel, "groq") || strings.HasPrefix(model, "groq/")) && cfg.Providers.Groq.APIKey != "":
			apiKey = cfg.Providers.Groq.APIKey
			apiBase = cfg.Providers.Groq.APIBase
			proxy = cfg.Providers.Groq.Proxy
			if apiBase == "" {
				apiBase = "https://api.groq.com/openai/v1"
			}

		case (strings.Contains(lowerModel, "nvidia") || strings.HasPrefix(model, "nvidia/")) && cfg.Providers.Nvidia.APIKey != "":
			apiKey = cfg.Providers.Nvidia.APIKey
			apiBase = cfg.Providers.Nvidia.APIBase
			proxy = cfg.Providers.Nvidia.Proxy
			if apiBase == "" {
				apiBase = "https://integrate.api.nvidia.com/v1"
			}
		case (strings.Contains(lowerModel, "ollama") || strings.HasPrefix(model, "ollama/")) && cfg.Providers.Ollama.APIKey != "":
			fmt.Println("Ollama provider selected based on model name prefix")
			apiKey = cfg.Providers.Ollama.APIKey
			apiBase = cfg.Providers.Ollama.APIBase
			proxy = cfg.Providers.Ollama.Proxy
			if apiBase == "" {
				apiBase = "http://localhost:11434/v1"
			}
			fmt.Println("Ollama apiBase:", apiBase)
		case cfg.Providers.VLLM.APIBase != "":
			apiKey = cfg.Providers.VLLM.APIKey
			apiBase = cfg.Providers.VLLM.APIBase
			proxy = cfg.Providers.VLLM.Proxy

		default:
			if cfg.Providers.OpenRouter.APIKey != "" {
				apiKey = cfg.Providers.OpenRouter.APIKey
				proxy = cfg.Providers.OpenRouter.Proxy
				if cfg.Providers.OpenRouter.APIBase != "" {
					apiBase = cfg.Providers.OpenRouter.APIBase
				} else {
					apiBase = "https://openrouter.ai/api/v1"
				}
			} else {
				return nil, fmt.Errorf("no API key configured for model: %s", model)
			}
		}
	}

	if apiKey == "" && !strings.HasPrefix(model, "bedrock/") {
		return nil, fmt.Errorf("no API key configured for provider (model: %s)", model)
	}

	if apiBase == "" {
		return nil, fmt.Errorf("no API base configured for provider (model: %s)", model)
	}

	return NewHTTPProvider(apiKey, apiBase, proxy, cfg.Agents.Defaults.Timeout), nil
}

func collectProviderKeys(pc config.ProviderConfig) []string {
	seen := make(map[string]struct{}, len(pc.APIKeys)+1)
	var out []string
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}
	add(pc.APIKey)
	for _, k := range pc.APIKeys {
		for _, part := range strings.Split(k, ",") {
			add(part)
		}
	}
	return out
}

func providerConfigForName(cfg *config.Config, name string) config.ProviderConfig {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "openai", "gpt":
		return cfg.Providers.OpenAI
	case "anthropic", "claude":
		return cfg.Providers.Anthropic
	case "gemini", "google":
		return cfg.Providers.Gemini
	case "groq", "grok":
		return cfg.Providers.Groq
	case "openrouter":
		return cfg.Providers.OpenRouter
	case "nvidia":
		return cfg.Providers.Nvidia
	case "deepseek":
		return cfg.Providers.DeepSeek
	case "vllm":
		return cfg.Providers.VLLM
	case "ollama":
		return cfg.Providers.Ollama
	case "shengsuanyun":
		return cfg.Providers.ShengSuanYun
	default:
		return config.ProviderConfig{}
	}
}

func buildConfigForEndpoint(base *config.Config, providerName, model, apiKey, apiBase string) *config.Config {
	raw, _ := json.Marshal(base)
	var clone config.Config
	_ = json.Unmarshal(raw, &clone)
	clone.Agents.Defaults.Provider = providerName
	if model != "" {
		clone.Agents.Defaults.Model = model
	}
	clone.Agents.Defaults.Fallbacks = nil

	var target *config.ProviderConfig
	switch strings.ToLower(strings.TrimSpace(providerName)) {
	case "openai", "gpt":
		target = &clone.Providers.OpenAI
	case "anthropic", "claude":
		target = &clone.Providers.Anthropic
	case "gemini", "google":
		target = &clone.Providers.Gemini
	case "groq", "grok":
		target = &clone.Providers.Groq
	case "openrouter":
		target = &clone.Providers.OpenRouter
	case "nvidia":
		target = &clone.Providers.Nvidia
	case "deepseek":
		target = &clone.Providers.DeepSeek
	case "vllm":
		target = &clone.Providers.VLLM
	case "ollama":
		target = &clone.Providers.Ollama
	case "shengsuanyun":
		target = &clone.Providers.ShengSuanYun
	}
	if target != nil {
		if apiKey != "" {
			target.APIKey = apiKey
		}
		if apiBase != "" {
			target.APIBase = apiBase
		}
	}
	return &clone
}

func buildRoutingEndpoints(cfg *config.Config) ([]*RouteEndpoint, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}

	var endpoints []*RouteEndpoint
	primaryProv := strings.ToLower(strings.TrimSpace(cfg.Agents.Defaults.Provider))
	primaryModel := cfg.Agents.Defaults.Model

	// 1. Primary provider (supports multiple keys in providers.<name>.api_keys)
	if primaryProv != "" {
		pc := providerConfigForName(cfg, primaryProv)
		keys := collectProviderKeys(pc)
		if len(keys) == 0 {
			keys = []string{""}
		}
		for idx, k := range keys {
			eCfg := buildConfigForEndpoint(cfg, primaryProv, primaryModel, k, pc.APIBase)
			p, err := createSingleProvider(eCfg)
			if err != nil {
				continue
			}
			id := fmt.Sprintf("primary:%s:%d", primaryProv, idx+1)
			endpoints = append(endpoints, &RouteEndpoint{
				ID:           id,
				ProviderName: primaryProv,
				Model:        primaryModel,
				APIBase:      resolvedAPIBase(p, pc.APIBase),
				KeyMasked:    MaskAPIKey(k),
				Priority:     0,
				Weight:       10,
				Provider:     p,
			})
		}
	} else {
		// Auto-detected primary provider
		if p, err := createSingleProvider(cfg); err == nil {
			endpoints = append(endpoints, &RouteEndpoint{
				ID:           "primary:auto:1",
				ProviderName: "auto",
				Model:        primaryModel,
				APIBase:      resolvedAPIBase(p, ""),
				KeyMasked:    MaskAPIKey(cfg.GetAPIKey()),
				Priority:     0,
				Weight:       10,
				Provider:     p,
			})
		}
	}

	// 2. Configured fallbacks from config.json + optional RDXCLAW_FALLBACKS env var
	allFallbacks := make([]config.FallbackConfig, 0, len(cfg.Agents.Defaults.Fallbacks))
	allFallbacks = append(allFallbacks, cfg.Agents.Defaults.Fallbacks...)
	if envFBs := ParseFallbacksEnv(cfg.Agents.Defaults.Routing.FallbacksEnv); len(envFBs) > 0 {
		allFallbacks = append(allFallbacks, envFBs...)
	}

	for i, fb := range allFallbacks {
		if fb.Enabled != nil && !*fb.Enabled {
			continue
		}
		fbProv := strings.ToLower(strings.TrimSpace(fb.Provider))
		if fbProv == "" {
			continue
		}
		pc := providerConfigForName(cfg, fbProv)
		mergedPC := config.ProviderConfig{
			APIKey:  fb.APIKey,
			APIKeys: fb.APIKeys,
			APIBase: fb.APIBase,
		}
		if mergedPC.APIKey == "" && len(mergedPC.APIKeys) == 0 {
			mergedPC.APIKey = pc.APIKey
			mergedPC.APIKeys = pc.APIKeys
		}
		if mergedPC.APIBase == "" {
			mergedPC.APIBase = pc.APIBase
		}

		keys := collectProviderKeys(mergedPC)
		if len(keys) == 0 {
			keys = []string{""}
		}
		prio := fb.Priority
		if prio <= 0 {
			prio = i + 1
		}
		weight := fb.Weight
		if weight <= 0 {
			weight = 1
		}

		for kIdx, k := range keys {
			eCfg := buildConfigForEndpoint(cfg, fbProv, fb.Model, k, mergedPC.APIBase)
			p, err := createSingleProvider(eCfg)
			if err != nil {
				continue
			}
			name := fb.Name
			if name == "" {
				name = fmt.Sprintf("fallback-%d:%s:%d", i+1, fbProv, kIdx+1)
			} else if len(keys) > 1 {
				name = fmt.Sprintf("%s:%d", name, kIdx+1)
			}
			endpoints = append(endpoints, &RouteEndpoint{
				ID:            name,
				ProviderName:  fbProv,
				Model:         fb.Model,
				APIBase:       resolvedAPIBase(p, mergedPC.APIBase),
				KeyMasked:     MaskAPIKey(k),
				Priority:      prio,
				Weight:        weight,
				ContextWindow: fb.ContextWindow,
				Provider:      p,
			})
		}
	}

	return endpoints, nil
}
