package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

// FlexibleStringSlice is a []string that also accepts JSON numbers,
// so allow_from can contain both "123" and 123.
type FlexibleStringSlice []string

func (f *FlexibleStringSlice) UnmarshalJSON(data []byte) error {
	// Try []string first
	var ss []string
	if err := json.Unmarshal(data, &ss); err == nil {
		*f = ss
		return nil
	}

	// Try []interface{} to handle mixed types
	var raw []interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	result := make([]string, 0, len(raw))
	for _, v := range raw {
		switch val := v.(type) {
		case string:
			result = append(result, val)
		case float64:
			result = append(result, fmt.Sprintf("%.0f", val))
		default:
			result = append(result, fmt.Sprintf("%v", val))
		}
	}
	*f = result
	return nil
}

type Config struct {
	Agents          AgentsConfig          `json:"agents"`
	Channels        ChannelsConfig        `json:"channels"`
	Providers       ProvidersConfig       `json:"providers"`
	Gateway         GatewayConfig         `json:"gateway"`
	API             APIConfig             `json:"api"`
	Tools           ToolsConfig           `json:"tools"`
	Heartbeat       HeartbeatConfig       `json:"heartbeat"`
	Devices         DevicesConfig         `json:"devices"`
	ReasoningMemory ReasoningMemoryConfig `json:"reasoning_memory"`
	BusinessEngine  BusinessEngineConfig  `json:"business_engine"`
	Triggers        []TriggerConfig       `json:"triggers,omitempty"`
	MCPServers      []MCPServerConfig     `json:"mcp_servers,omitempty"`
	mu              sync.RWMutex
}

type ReasoningMemoryConfig struct {
	Enabled        bool `json:"enabled" env:"RDXCLAW_REASONING_MEMORY_ENABLED"`
	MaxEntries     int  `json:"max_entries" env:"RDXCLAW_REASONING_MEMORY_MAX_ENTRIES"`
	MaxTokensTier3 int  `json:"max_tokens_tier3" env:"RDXCLAW_REASONING_MEMORY_MAX_TOKENS"`
	AsyncDistill   bool `json:"async_distill" env:"RDXCLAW_REASONING_MEMORY_ASYNC_DISTILL"`
}

type BusinessEngineConfig struct {
	SchemaVerifierEnabled bool    `json:"schema_verifier_enabled" env:"RDXCLAW_BUSINESS_VERIFIER_ENABLED"`
	AutoRepairEnabled     bool    `json:"auto_repair_enabled" env:"RDXCLAW_BUSINESS_AUTO_REPAIR_ENABLED"`
	HITLMode              string  `json:"hitl_mode" env:"RDXCLAW_BUSINESS_HITL_MODE"` // off | external_writes | strict
	MaxCostUSDPerMission  float64 `json:"max_cost_usd_per_mission" env:"RDXCLAW_BUSINESS_MAX_COST_USD"`
	MaxTokensPerMission   int     `json:"max_tokens_per_mission" env:"RDXCLAW_BUSINESS_MAX_TOKENS"`
	MaxSubAgentBudgetUSD  float64 `json:"max_subagent_budget_usd" env:"RDXCLAW_BUSINESS_MAX_SUBAGENT_USD"`
	SLATargetMs           int64   `json:"sla_target_ms" env:"RDXCLAW_BUSINESS_SLA_TARGET_MS"`
	HumanBaselineMinutes  float64 `json:"human_baseline_minutes" env:"RDXCLAW_BUSINESS_HUMAN_BASELINE_MIN"`
	HumanHourlyRateUSD    float64 `json:"human_hourly_rate_usd" env:"RDXCLAW_BUSINESS_HUMAN_HOURLY_USD"`
}

// TriggerConfig defines an opt-in inbound HTTP webhook trigger (POST /v1/hooks/{id}).
type TriggerConfig struct {
	ID              string `json:"id"`
	Name            string `json:"name,omitempty"`
	Enabled         bool   `json:"enabled"`
	Secret          string `json:"secret,omitempty"`
	BearerToken     string `json:"bearer_token,omitempty"`
	SignatureHeader string `json:"signature_header,omitempty"`
	PromptTemplate  string `json:"prompt_template,omitempty"`
	Skill           string `json:"skill,omitempty"`
	Channel         string `json:"channel,omitempty"`
	SessionPrefix   string `json:"session_prefix,omitempty"`
	MaxPayloadBytes int64  `json:"max_payload_bytes,omitempty"`
	RateLimitPerMin int    `json:"rate_limit_per_min,omitempty"`
}

// MCPServerConfig defines an opt-in Model Context Protocol (MCP) server connection.
type MCPServerConfig struct {
	Name       string            `json:"name"`
	Enabled    bool              `json:"enabled"`
	Transport  string            `json:"transport"` // "stdio" | "http"
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	URL        string            `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
	AllowTools []string          `json:"allow_tools,omitempty"`
	DenyTools  []string          `json:"deny_tools,omitempty"`
}

type AgentsConfig struct {
	Defaults AgentDefaults `json:"defaults"`
}

type FallbackConfig struct {
	Name          string   `json:"name,omitempty"`
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	APIKey        string   `json:"api_key,omitempty"`
	APIKeys       []string `json:"api_keys,omitempty"`
	APIBase       string   `json:"api_base,omitempty"`
	Priority      int      `json:"priority,omitempty"`
	Weight        int      `json:"weight,omitempty"`
	ContextWindow int      `json:"context_window,omitempty"`
	Enabled       *bool    `json:"enabled,omitempty"`
}

type RoutingConfig struct {
	Strategy                string `json:"strategy,omitempty" env:"RDXCLAW_ROUTING_STRATEGY"` // priority | round_robin | weighted
	CooldownBaseSec         int    `json:"cooldown_base_sec,omitempty" env:"RDXCLAW_ROUTING_COOLDOWN_BASE_SEC"`
	CooldownMaxSec          int    `json:"cooldown_max_sec,omitempty" env:"RDXCLAW_ROUTING_COOLDOWN_MAX_SEC"`
	AuthCooldownSec         int    `json:"auth_cooldown_sec,omitempty" env:"RDXCLAW_ROUTING_AUTH_COOLDOWN_SEC"`
	CircuitBreakerThreshold int    `json:"circuit_breaker_threshold,omitempty" env:"RDXCLAW_ROUTING_CB_THRESHOLD"`
	FallbacksEnv            string `json:"-" env:"RDXCLAW_FALLBACKS"`
}

type AgentDefaults struct {
	Workspace           string           `json:"workspace" env:"RDXCLAW_WORKSPACE"`
	RestrictToWorkspace bool             `json:"restrict_to_workspace" env:"RDXCLAW_RESTRICT_TO_WORKSPACE"`
	Provider            string           `json:"provider" env:"RDXCLAW_PROVIDER"`
	Model               string           `json:"model" env:"RDXCLAW_MODEL"`
	Fallbacks           []FallbackConfig `json:"fallbacks,omitempty"`
	Routing             RoutingConfig    `json:"routing,omitempty"`
	MaxTokens           int              `json:"max_tokens" env:"RDXCLAW_MAX_TOKENS"`
	Temperature         float64          `json:"temperature" env:"RDXCLAW_TEMPERATURE"`
	MaxToolIterations   int              `json:"max_tool_iterations" env:"RDXCLAW_MAX_TOOL_ITERATIONS"`
	Timeout             int              `json:"timeout" env:"RDXCLAW_TIMEOUT"` // In seconds
}

type ChannelsConfig struct {
	WhatsApp WhatsAppConfig `json:"whatsapp"`
	Telegram TelegramConfig `json:"telegram"`
	Discord  DiscordConfig  `json:"discord"`
	Slack    SlackConfig    `json:"slack"`
	LINE     LINEConfig     `json:"line"`
}

type WhatsAppConfig struct {
	Enabled   bool                `json:"enabled" env:"RDXCLAW_CHANNELS_WHATSAPP_ENABLED"`
	BridgeURL string              `json:"bridge_url" env:"RDXCLAW_CHANNELS_WHATSAPP_BRIDGE_URL"`
	AllowFrom FlexibleStringSlice `json:"allow_from" env:"RDXCLAW_CHANNELS_WHATSAPP_ALLOW_FROM"`
}

type TelegramConfig struct {
	Enabled   bool                `json:"enabled" env:"RDXCLAW_CHANNELS_TELEGRAM_ENABLED"`
	Token     string              `json:"token" env:"RDXCLAW_CHANNELS_TELEGRAM_TOKEN"`
	Proxy     string              `json:"proxy" env:"RDXCLAW_CHANNELS_TELEGRAM_PROXY"`
	AllowFrom FlexibleStringSlice `json:"allow_from" env:"RDXCLAW_CHANNELS_TELEGRAM_ALLOW_FROM"`
}

type DiscordConfig struct {
	Enabled   bool                `json:"enabled" env:"RDXCLAW_CHANNELS_DISCORD_ENABLED"`
	Token     string              `json:"token" env:"RDXCLAW_CHANNELS_DISCORD_TOKEN"`
	AllowFrom FlexibleStringSlice `json:"allow_from" env:"RDXCLAW_CHANNELS_DISCORD_ALLOW_FROM"`
}

type SlackConfig struct {
	Enabled   bool                `json:"enabled" env:"RDXCLAW_CHANNELS_SLACK_ENABLED"`
	BotToken  string              `json:"bot_token" env:"RDXCLAW_CHANNELS_SLACK_BOT_TOKEN"`
	AppToken  string              `json:"app_token" env:"RDXCLAW_CHANNELS_SLACK_APP_TOKEN"`
	AllowFrom FlexibleStringSlice `json:"allow_from" env:"RDXCLAW_CHANNELS_SLACK_ALLOW_FROM"`
}

type LINEConfig struct {
	Enabled            bool                `json:"enabled" env:"RDXCLAW_CHANNELS_LINE_ENABLED"`
	ChannelSecret      string              `json:"channel_secret" env:"RDXCLAW_CHANNELS_LINE_CHANNEL_SECRET"`
	ChannelAccessToken string              `json:"channel_access_token" env:"RDXCLAW_CHANNELS_LINE_CHANNEL_ACCESS_TOKEN"`
	WebhookHost        string              `json:"webhook_host" env:"RDXCLAW_CHANNELS_LINE_WEBHOOK_HOST"`
	WebhookPort        int                 `json:"webhook_port" env:"RDXCLAW_CHANNELS_LINE_WEBHOOK_PORT"`
	WebhookPath        string              `json:"webhook_path" env:"RDXCLAW_CHANNELS_LINE_WEBHOOK_PATH"`
	AllowFrom          FlexibleStringSlice `json:"allow_from" env:"RDXCLAW_CHANNELS_LINE_ALLOW_FROM"`
}

type HeartbeatConfig struct {
	Enabled  bool `json:"enabled" env:"RDXCLAW_HEARTBEAT_ENABLED"`
	Interval int  `json:"interval" env:"RDXCLAW_HEARTBEAT_INTERVAL"` // minutes, min 5
}

type DevicesConfig struct {
	Enabled    bool `json:"enabled" env:"RDXCLAW_DEVICES_ENABLED"`
	MonitorUSB bool `json:"monitor_usb" env:"RDXCLAW_DEVICES_MONITOR_USB"`
}

type ProvidersConfig struct {
	Anthropic     ProviderConfig `json:"anthropic" envPrefix:"RDXCLAW_ANTHROPIC_"`
	OpenAI        ProviderConfig `json:"openai" envPrefix:"RDXCLAW_OPENAI_"`
	OpenRouter    ProviderConfig `json:"openrouter" envPrefix:"RDXCLAW_OPENROUTER_"`
	Groq          ProviderConfig `json:"groq" envPrefix:"RDXCLAW_GROQ_"`
	VLLM          ProviderConfig `json:"vllm" envPrefix:"RDXCLAW_VLLM_"`
	Gemini        ProviderConfig `json:"gemini" envPrefix:"RDXCLAW_GEMINI_"`
	Nvidia        ProviderConfig `json:"nvidia" envPrefix:"RDXCLAW_NVIDIA_"`
	Ollama        ProviderConfig `json:"ollama" envPrefix:"RDXCLAW_OLLAMA_"`
	DeepSeek      ProviderConfig `json:"deepseek" envPrefix:"RDXCLAW_DEEPSEEK_"`
	GitHubCopilot ProviderConfig `json:"github_copilot" envPrefix:"RDXCLAW_GITHUB_COPILOT_"`
	ShengSuanYun  ProviderConfig `json:"shengsuanyun" envPrefix:"RDXCLAW_SHENGSUANYUN_"`
}

type ProviderConfig struct {
	APIKey      string   `json:"api_key" env:"API_KEY"`
	APIKeys     []string `json:"api_keys,omitempty" env:"API_KEYS"`
	APIBase     string   `json:"api_base" env:"API_BASE"`
	Proxy       string   `json:"proxy,omitempty" env:"PROXY"`
	AuthMethod  string   `json:"auth_method,omitempty" env:"AUTH_METHOD"`
	ConnectMode string   `json:"connect_mode,omitempty" env:"CONNECT_MODE"` //only for Github Copilot, `stdio` or `grpc`
}

type GatewayConfig struct {
	Host string `json:"host" env:"RDXCLAW_GATEWAY_HOST"`
	Port int    `json:"port" env:"RDXCLAW_GATEWAY_PORT"`
}

type APIConfig struct {
	Enabled     bool                `json:"enabled" env:"RDXCLAW_API_ENABLED"`
	Host        string              `json:"host" env:"RDXCLAW_API_HOST"`
	Port        int                 `json:"port" env:"RDXCLAW_API_PORT"`
	APIKey      string              `json:"api_key" env:"RDXCLAW_SERVER_API_KEY"`
	RateLimit   int                 `json:"rate_limit" env:"RDXCLAW_API_RATE_LIMIT"` // requests per minute
	CORSOrigins FlexibleStringSlice `json:"cors_origins" env:"RDXCLAW_API_CORS_ORIGINS"`
}

type BraveConfig struct {
	Enabled    bool   `json:"enabled" env:"RDXCLAW_TOOLS_WEB_BRAVE_ENABLED"`
	APIKey     string `json:"api_key" env:"RDXCLAW_TOOLS_WEB_BRAVE_API_KEY"`
	MaxResults int    `json:"max_results" env:"RDXCLAW_TOOLS_WEB_BRAVE_MAX_RESULTS"`
}

type DuckDuckGoConfig struct {
	Enabled    bool `json:"enabled" env:"RDXCLAW_TOOLS_WEB_DUCKDUCKGO_ENABLED"`
	MaxResults int  `json:"max_results" env:"RDXCLAW_TOOLS_WEB_DUCKDUCKGO_MAX_RESULTS"`
}

type WebToolsConfig struct {
	Brave      BraveConfig      `json:"brave"`
	DuckDuckGo DuckDuckGoConfig `json:"duckduckgo"`
}

type ToolsConfig struct {
	Web WebToolsConfig `json:"web"`
}

func DefaultConfig() *Config {
	return &Config{
		Agents: AgentsConfig{
			Defaults: AgentDefaults{
				Workspace:           "~/.rdxclaw/workspace",
				RestrictToWorkspace: true,
				Provider:            "",
				Model:               "gpt-4o",
				Fallbacks:           []FallbackConfig{},
				MaxTokens:           8192,
				Temperature:         0.7,
				MaxToolIterations:   20,
				Timeout:             600,
			},
		},
		Channels: ChannelsConfig{
			WhatsApp: WhatsAppConfig{
				Enabled:   false,
				BridgeURL: "ws://localhost:3001",
				AllowFrom: FlexibleStringSlice{},
			},
			Telegram: TelegramConfig{
				Enabled:   false,
				Token:     "",
				AllowFrom: FlexibleStringSlice{},
			},
			Discord: DiscordConfig{
				Enabled:   false,
				Token:     "",
				AllowFrom: FlexibleStringSlice{},
			},
			Slack: SlackConfig{
				Enabled:   false,
				BotToken:  "",
				AppToken:  "",
				AllowFrom: FlexibleStringSlice{},
			},
			LINE: LINEConfig{
				Enabled:            false,
				ChannelSecret:      "",
				ChannelAccessToken: "",
				WebhookHost:        "0.0.0.0",
				WebhookPort:        18791,
				WebhookPath:        "/webhook/line",
				AllowFrom:          FlexibleStringSlice{},
			},
		},
		Providers: ProvidersConfig{
			Anthropic:  ProviderConfig{},
			OpenAI:     ProviderConfig{},
			OpenRouter: ProviderConfig{},
			Groq:       ProviderConfig{},
			VLLM:       ProviderConfig{},
			Gemini:     ProviderConfig{},
			Nvidia:     ProviderConfig{},
		},
		Gateway: GatewayConfig{
			Host: "0.0.0.0",
			Port: 18790,
		},
		API: APIConfig{
			Enabled:     true,
			Host:        "0.0.0.0",
			Port:        8080,
			APIKey:      "", // generated or set by user
			RateLimit:   60,
			CORSOrigins: FlexibleStringSlice{"*"},
		},
		Tools: ToolsConfig{
			Web: WebToolsConfig{
				Brave: BraveConfig{
					Enabled:    false,
					APIKey:     "",
					MaxResults: 5,
				},
				DuckDuckGo: DuckDuckGoConfig{
					Enabled:    true,
					MaxResults: 5,
				},
			},
		},
		Heartbeat: HeartbeatConfig{
			Enabled:  true,
			Interval: 30, // default 30 minutes
		},
		Devices: DevicesConfig{
			Enabled:    false,
			MonitorUSB: true,
		},
		ReasoningMemory: ReasoningMemoryConfig{
			Enabled:        true,
			MaxEntries:     2048,
			MaxTokensTier3: 1000,
			AsyncDistill:   true,
		},
		BusinessEngine: BusinessEngineConfig{
			SchemaVerifierEnabled: true,
			AutoRepairEnabled:     true,
			HITLMode:              "external_writes",
			MaxCostUSDPerMission:  2.50,
			MaxTokensPerMission:   200000,
			MaxSubAgentBudgetUSD:  0.75,
			SLATargetMs:           15000,
			HumanBaselineMinutes:  12.0,
			HumanHourlyRateUSD:    75.0,
		},
	}
}

func LoadConfig(path string) (*Config, error) {
	// Attempt to load environment variables from file first for seamless experience
	// Load from current dir .env or home dir config env
	_ = godotenv.Load() // Loads .env from current dir if exists
	home, err := os.UserHomeDir()
	if err == nil {
		envPath := filepath.Join(home, ".rdxclaw", "env")
		_ = godotenv.Load(envPath)
	}

	cfg := DefaultConfig()

	// Support both config.yaml and config.json seamlessly
	resolvedPath := path
	if _, statErr := os.Stat(resolvedPath); os.IsNotExist(statErr) {
		ext := strings.ToLower(filepath.Ext(resolvedPath))
		if ext == ".json" {
			yamlAlt := strings.TrimSuffix(resolvedPath, filepath.Ext(resolvedPath)) + ".yaml"
			if _, err := os.Stat(yamlAlt); err == nil {
				resolvedPath = yamlAlt
			}
		} else if ext == ".yaml" || ext == ".yml" {
			jsonAlt := strings.TrimSuffix(resolvedPath, filepath.Ext(resolvedPath)) + ".json"
			if _, err := os.Stat(jsonAlt); err == nil {
				resolvedPath = jsonAlt
			}
		}
	}

	// Gosec ignored: path is the application config path.
	data, err := os.ReadFile(resolvedPath) // #nosec G304
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
	} else if err := unmarshalConfigData(resolvedPath, data, cfg); err != nil {
		return nil, err
	}

	if err := env.Parse(cfg); err != nil {
		return nil, err
	}

	// Handle global RDXCLAW_API_KEY / RDXCLAW_APIBASE overrides for the active provider
	globalKey := os.Getenv("RDXCLAW_API_KEY")
	globalBase := os.Getenv("RDXCLAW_APIBASE")

	// Fallback for server API key: if RDXCLAW_SERVER_API_KEY is not set,
	// use RDXCLAW_API_KEY (seamless experience for single-key setups)
	if cfg.API.APIKey == "" && globalKey != "" {
		cfg.API.APIKey = globalKey
		log.Printf("[INFO] Server Auth: Fallback to RDXCLAW_API_KEY (masked: %s...)", globalKey[:min(4, len(globalKey))])
	}

	if globalKey != "" || globalBase != "" {
		provider := cfg.Agents.Defaults.Provider
		if provider == "" {
			provider = "openai" // default fallback
		}

		// Apply overrides to the active provider configuration
		updateProviderConfig(cfg, provider, globalKey, globalBase)
	}

	return cfg, nil
}

func updateProviderConfig(cfg *Config, providerName string, key string, base string) {
	var target *ProviderConfig

	switch providerName {
	case "anthropic":
		target = &cfg.Providers.Anthropic
	case "openai":
		target = &cfg.Providers.OpenAI
	case "openrouter":
		target = &cfg.Providers.OpenRouter
	case "groq":
		target = &cfg.Providers.Groq
	case "vllm":
		target = &cfg.Providers.VLLM
	case "gemini":
		target = &cfg.Providers.Gemini
	case "nvidia":
		target = &cfg.Providers.Nvidia
	case "ollama":
		target = &cfg.Providers.Ollama
	case "deepseek":
		target = &cfg.Providers.DeepSeek
	case "github_copilot":
		target = &cfg.Providers.GitHubCopilot
	case "shengsuanyun":
		target = &cfg.Providers.ShengSuanYun
	}

	if target != nil {
		if key != "" {
			target.APIKey = key
		}
		if base != "" {
			target.APIBase = base
		}
	}
}

func unmarshalConfigData(path string, data []byte, cfg *Config) error {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".yaml" || ext == ".yml" {
		var generic map[string]interface{}
		if err := yaml.Unmarshal(data, &generic); err != nil {
			return err
		}
		jsonBytes, err := json.Marshal(generic)
		if err != nil {
			return err
		}
		return json.Unmarshal(jsonBytes, cfg)
	}
	return json.Unmarshal(data, cfg)
}

func SaveConfig(path string, cfg *Config) error {
	cfg.mu.RLock()
	defer cfg.mu.RUnlock()

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil { // #nosec G301
		return err
	}

	return os.WriteFile(path, data, 0600)
}

func (c *Config) WorkspacePath() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return expandHome(c.Agents.Defaults.Workspace)
}

func (c *Config) GetAPIKey() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Providers.OpenRouter.APIKey != "" {
		return c.Providers.OpenRouter.APIKey
	}
	if c.Providers.Anthropic.APIKey != "" {
		return c.Providers.Anthropic.APIKey
	}
	if c.Providers.OpenAI.APIKey != "" {
		return c.Providers.OpenAI.APIKey
	}
	if c.Providers.Gemini.APIKey != "" {
		return c.Providers.Gemini.APIKey
	}
	if c.Providers.Groq.APIKey != "" {
		return c.Providers.Groq.APIKey
	}
	if c.Providers.VLLM.APIKey != "" {
		return c.Providers.VLLM.APIKey
	}
	if c.Providers.ShengSuanYun.APIKey != "" {
		return c.Providers.ShengSuanYun.APIKey
	}
	return ""
}

func (c *Config) GetAPIBase() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Providers.OpenRouter.APIKey != "" {
		if c.Providers.OpenRouter.APIBase != "" {
			return c.Providers.OpenRouter.APIBase
		}
		return "https://openrouter.ai/api/v1"
	}
	if c.Providers.VLLM.APIKey != "" && c.Providers.VLLM.APIBase != "" {
		return c.Providers.VLLM.APIBase
	}
	return ""
}

func expandHome(path string) string {
	if path == "" {
		return path
	}
	if path[0] == '~' {
		home, _ := os.UserHomeDir()
		if len(path) > 1 && path[1] == '/' {
			return home + path[1:]
		}
		return home
	}
	return path
}
