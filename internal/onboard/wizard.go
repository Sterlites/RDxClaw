package onboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"gopkg.in/yaml.v3"
)

// ProviderSpec describes a supported LLM provider for onboarding.
type ProviderSpec struct {
	ID           string
	Label        string
	DefaultModel string
	KeyHint      string
	KeyURL       string
	NeedsKey     bool
	DefaultBase  string
}

// SupportedProviders lists the guided provider choices.
var SupportedProviders = []ProviderSpec{
	{
		ID:           "openai",
		Label:        "OpenAI (GPT-4o, o3-mini)",
		DefaultModel: "gpt-4o",
		KeyHint:      "sk-...",
		KeyURL:       "https://platform.openai.com/api-keys",
		NeedsKey:     true,
		DefaultBase:  "https://api.openai.com/v1",
	},
	{
		ID:           "anthropic",
		Label:        "Anthropic (Claude Sonnet / Opus)",
		DefaultModel: "claude-sonnet-4-20250514",
		KeyHint:      "sk-ant-...",
		KeyURL:       "https://console.anthropic.com/",
		NeedsKey:     true,
		DefaultBase:  "https://api.anthropic.com",
	},
	{
		ID:           "gemini",
		Label:        "Google Gemini (Gemini 2.5 Pro / Flash)",
		DefaultModel: "gemini-2.5-flash",
		KeyHint:      "AIza...",
		KeyURL:       "https://aistudio.google.com/apikey",
		NeedsKey:     true,
		DefaultBase:  "https://generativelanguage.googleapis.com",
	},
	{
		ID:           "openrouter",
		Label:        "OpenRouter (Access 100+ models with one key)",
		DefaultModel: "openrouter/anthropic/claude-3.5-sonnet",
		KeyHint:      "sk-or-v1-...",
		KeyURL:       "https://openrouter.ai/keys",
		NeedsKey:     true,
		DefaultBase:  "https://openrouter.ai/api/v1",
	},
	{
		ID:           "ollama",
		Label:        "Local Ollama (100% Free & Offline)",
		DefaultModel: "qwen2.5:7b",
		KeyHint:      "",
		KeyURL:       "https://ollama.com/",
		NeedsKey:     false,
		DefaultBase:  "http://localhost:11434/v1",
	},
}

// PingFunc validates connectivity/credentials for the chosen provider.
type PingFunc func(ctx context.Context, provider, apiKey, apiBase string) error

// Wizard runs the interactive RDxClaw onboarding flow.
type Wizard struct {
	In       io.Reader
	Out      io.Writer
	HomeDir  string
	PingFunc PingFunc
}

// Result holds the generated paths and config from a completed onboarding run.
type Result struct {
	ConfigPath    string
	WorkspacePath string
	Config        *config.Config
	PingOK        bool
}

// NewWizard creates a Wizard bound to the given I/O streams and base directory (typically ~/.rdxclaw).
func NewWizard(in io.Reader, out io.Writer, homeDir string) *Wizard {
	return &Wizard{
		In:       in,
		Out:      out,
		HomeDir:  homeDir,
		PingFunc: PingProvider,
	}
}

// Run executes the step-by-step interactive onboarding flow.
func (w *Wizard) Run(ctx context.Context) (*Result, error) {
	reader := bufio.NewReader(w.In)
	cfg := config.DefaultConfig()
	if w.HomeDir != "" {
		cfg.Agents.Defaults.Workspace = filepath.Join(w.HomeDir, "workspace")
	}

	configPath := filepath.Join(w.HomeDir, "config.yaml")

	fmt.Fprintln(w.Out, "=======================================================")
	fmt.Fprintln(w.Out, "  RDxClaw Interactive Setup Wizard")
	fmt.Fprintln(w.Out, "  Lightweight Personal AI Assistant & Channel Gateway")
	fmt.Fprintln(w.Out, "=======================================================")
	fmt.Fprintln(w.Out)

	// Check existing config
	if _, err := os.Stat(configPath); err == nil {
		ans := promptLine(reader, w.Out, fmt.Sprintf("Config already exists at %s. Overwrite? (y/N): ", configPath))
		if !strings.EqualFold(ans, "y") && !strings.EqualFold(ans, "yes") {
			return nil, fmt.Errorf("onboarding aborted by user")
		}
	}

	// Step 1: LLM Provider Selection & Live Validation
	fmt.Fprintln(w.Out, "Step 1/3: Choose your AI Provider")
	for i, p := range SupportedProviders {
		fmt.Fprintf(w.Out, "  %d. %s\n", i+1, p.Label)
	}
	fmt.Fprintf(w.Out, "  %d. Skip for now\n", len(SupportedProviders)+1)

	choiceStr := promptLine(reader, w.Out, fmt.Sprintf("\nSelect provider [1-%d] (default 1): ", len(SupportedProviders)+1))
	if choiceStr == "" {
		choiceStr = "1"
	}

	pingOK := false
	choiceIdx := parseChoice(choiceStr, len(SupportedProviders)+1)
	if choiceIdx >= 1 && choiceIdx <= len(SupportedProviders) {
		spec := SupportedProviders[choiceIdx-1]
		cfg.Agents.Defaults.Provider = spec.ID
		cfg.Agents.Defaults.Model = spec.DefaultModel

		var apiKey, apiBase string
		if spec.NeedsKey {
			fmt.Fprintf(w.Out, "Get a key at: %s\n", spec.KeyURL)
			apiKey = promptLine(reader, w.Out, fmt.Sprintf("Enter your %s API key (%s): ", spec.ID, spec.KeyHint))
		} else {
			basePrompt := fmt.Sprintf("Ollama base URL (default %s): ", spec.DefaultBase)
			apiBase = promptLine(reader, w.Out, basePrompt)
			if apiBase == "" {
				apiBase = spec.DefaultBase
			}
		}

		modelInput := promptLine(reader, w.Out, fmt.Sprintf("Preferred model (default %s): ", spec.DefaultModel))
		if modelInput != "" {
			cfg.Agents.Defaults.Model = modelInput
		}

		applyProviderCredentials(cfg, spec.ID, apiKey, apiBase)

		// Live test ping
		if apiKey != "" || !spec.NeedsKey {
			fmt.Fprintf(w.Out, "Testing connection to %s... ", spec.ID)
			pingCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := w.PingFunc(pingCtx, spec.ID, apiKey, apiBase)
			cancel()
			if err != nil {
				fmt.Fprintf(w.Out, "WARN (%v)\n", err)
				fmt.Fprintln(w.Out, "Continuing setup — you can update your key later in config.yaml.")
			} else {
				pingOK = true
				fmt.Fprintln(w.Out, "OK!")
			}
		}
	} else {
		fmt.Fprintln(w.Out, "Skipping provider configuration. Edit config.yaml before chatting.")
	}

	// Step 2: Optional Messaging Channels (Telegram & WhatsApp)
	fmt.Fprintln(w.Out, "\nStep 2/3: Messaging Channels (Optional)")

	// Telegram
	tgAns := promptLine(reader, w.Out, "Enable Telegram Bot? (y/N): ")
	if strings.EqualFold(tgAns, "y") || strings.EqualFold(tgAns, "yes") {
		fmt.Fprintln(w.Out, "Create a bot via @BotFather on Telegram to obtain a bot token.")
		token := promptLine(reader, w.Out, "Telegram Bot Token: ")
		if token != "" {
			cfg.Channels.Telegram.Enabled = true
			cfg.Channels.Telegram.Token = token
			allowRaw := promptLine(reader, w.Out, "Allowed Telegram user IDs or @usernames (comma-separated, leave blank for pairing code security): ")
			if allowRaw != "" {
				cfg.Channels.Telegram.AllowFrom = splitCSV(allowRaw)
			}
		}
	}

	// WhatsApp
	waAns := promptLine(reader, w.Out, "Enable WhatsApp (native QR-code linking)? (y/N): ")
	if strings.EqualFold(waAns, "y") || strings.EqualFold(waAns, "yes") {
		cfg.Channels.WhatsApp.Enabled = true
		if cfg.Channels.WhatsApp.BridgeURL == "" {
			cfg.Channels.WhatsApp.BridgeURL = filepath.Join(w.HomeDir, "whatsapp.db")
		}
		allowRaw := promptLine(reader, w.Out, "Allowed WhatsApp phone numbers (e.g. 15551234567, leave blank for pairing code security): ")
		if allowRaw != "" {
			cfg.Channels.WhatsApp.AllowFrom = splitCSV(allowRaw)
		}
	}

	// Step 3: Write Documented YAML Config & Workspace Templates
	fmt.Fprintln(w.Out, "\nStep 3/3: Generating configuration & workspace templates...")

	if err := WriteDocumentedYAML(configPath, cfg); err != nil {
		return nil, fmt.Errorf("failed to write config.yaml: %w", err)
	}

	workspace := cfg.WorkspacePath()
	if err := EnsureWorkspaceTemplates(workspace); err != nil {
		return nil, fmt.Errorf("failed to create workspace templates: %w", err)
	}

	fmt.Fprintf(w.Out, "\nRDxClaw setup complete!\n")
	fmt.Fprintf(w.Out, "  Config:    %s\n", configPath)
	fmt.Fprintf(w.Out, "  Workspace: %s\n", workspace)
	fmt.Fprintln(w.Out, "\nNext steps:")
	fmt.Fprintln(w.Out, "  1. Start Mission Control UI:  rdxclaw server --port 8080")
	fmt.Fprintln(w.Out, "  2. Start Messaging Gateway:   rdxclaw gateway")
	fmt.Fprintln(w.Out, "  3. Chat directly in CLI:      rdxclaw agent -m \"Hello!\"")

	return &Result{
		ConfigPath:    configPath,
		WorkspacePath: workspace,
		Config:        cfg,
		PingOK:        pingOK,
	}, nil
}

func applyProviderCredentials(cfg *config.Config, providerID, apiKey, apiBase string) {
	switch providerID {
	case "openai":
		cfg.Providers.OpenAI.APIKey = apiKey
		if apiBase != "" {
			cfg.Providers.OpenAI.APIBase = apiBase
		}
	case "anthropic":
		cfg.Providers.Anthropic.APIKey = apiKey
		if apiBase != "" {
			cfg.Providers.Anthropic.APIBase = apiBase
		}
	case "gemini":
		cfg.Providers.Gemini.APIKey = apiKey
		if apiBase != "" {
			cfg.Providers.Gemini.APIBase = apiBase
		}
	case "openrouter":
		cfg.Providers.OpenRouter.APIKey = apiKey
		if apiBase != "" {
			cfg.Providers.OpenRouter.APIBase = apiBase
		}
	case "ollama":
		cfg.Providers.Ollama.APIKey = apiKey
		if apiBase != "" {
			cfg.Providers.Ollama.APIBase = apiBase
		}
	}
}

// PingProvider performs a lightweight HTTP credential/connectivity check against the chosen LLM provider.
func PingProvider(ctx context.Context, provider, apiKey, apiBase string) error {
	client := &http.Client{Timeout: 8 * time.Second}
	var req *http.Request
	var err error

	switch provider {
	case "openai":
		base := strings.TrimRight(apiBase, "/")
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	case "anthropic":
		base := strings.TrimRight(apiBase, "/")
		if base == "" {
			base = "https://api.anthropic.com"
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models", nil)
		if err == nil {
			req.Header.Set("x-api-key", apiKey)
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	case "gemini":
		base := strings.TrimRight(apiBase, "/")
		if base == "" {
			base = "https://generativelanguage.googleapis.com"
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1beta/models?key="+apiKey, nil)
	case "openrouter":
		base := strings.TrimRight(apiBase, "/")
		if base == "" {
			base = "https://openrouter.ai/api/v1"
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	case "ollama":
		base := strings.TrimRight(apiBase, "/")
		base = strings.TrimSuffix(base, "/v1")
		if base == "" {
			base = "http://localhost:11434"
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/tags", nil)
	default:
		return fmt.Errorf("unsupported provider: %s", provider)
	}

	if err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
}

// WriteDocumentedYAML serializes cfg to a clean, commented YAML file with 0600 permissions.
func WriteDocumentedYAML(path string, cfg *config.Config) error {
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	var generic map[string]interface{}
	if err := json.Unmarshal(rawJSON, &generic); err != nil {
		return err
	}
	yamlBytes, err := yaml.Marshal(generic)
	if err != nil {
		return err
	}

	header := strings.Join([]string{
		"# =============================================================================",
		"# RDxClaw Configuration (generated by `rdxclaw onboard`)",
		"# Docs: https://github.com/Sterlites/RDxClaw",
		"#",
		"# Security: `restrict_to_workspace: true` sandboxes all file & shell tools.",
		"# Channels: Unknown Telegram/WhatsApp users receive a 6-digit pairing code;",
		"#           approve owners with `rdxclaw pair <code>` or Mission Control.",
		"# =============================================================================",
		"",
	}, "\n")

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(header), yamlBytes...), 0600)
}

// EnsureWorkspaceTemplates creates default SOUL.md, USER.md, HEARTBEAT.md, and
// required subdirectories inside workspace without overwriting existing user files.
func EnsureWorkspaceTemplates(workspace string) error {
	dirs := []string{
		workspace,
		filepath.Join(workspace, "memory"),
		filepath.Join(workspace, "skills"),
		filepath.Join(workspace, "inbox"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
	}

	templates := map[string]string{
		"SOUL.md": `# RDxClaw Agent Soul

You are RDxClaw, a helpful, concise, security-conscious personal AI assistant.

## Core Principles
- Be direct, practical, and honest about what you know and what you verified.
- Respect workspace sandboxing: never attempt to access files outside the workspace.
- When asked to schedule reminders or recurring checks, use the reminder/cron tools.
- When given documents or links, summarize key takeaways clearly and concisely.
`,
		"USER.md": `# User Profile & Preferences

- Name: (Add your name here)
- Timezone: UTC
- Preferred reply style: Concise and actionable
- Favorite channels: Telegram / WhatsApp / Mission Control
`,
		"HEARTBEAT.md": `# Proactive Heartbeat Checklist

RDxClaw checks this file periodically during heartbeat runs.
Add recurring tasks or daily briefings below:

- [ ] Review pending reminders and scheduled tasks
- [ ] Summarize any new documents dropped in workspace/inbox/
`,
	}

	for name, content := range templates {
		target := filepath.Join(workspace, name)
		if _, err := os.Stat(target); os.IsNotExist(err) {
			if err := os.WriteFile(target, []byte(content), 0600); err != nil {
				return err
			}
		}
	}

	return nil
}

func promptLine(r *bufio.Reader, out io.Writer, prompt string) string {
	fmt.Fprint(out, prompt)
	line, _ := r.ReadString('\n')
	return strings.TrimSpace(line)
}

func parseChoice(s string, maxVal int) int {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n >= 1 && n <= maxVal {
		return n
	}
	return maxVal
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
