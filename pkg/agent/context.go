package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/logger"
	"github.com/Sterlites/RDxClaw/pkg/memory"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/skills"
	"github.com/Sterlites/RDxClaw/pkg/tools"
)

type ContextBuilder struct {
	workspace    string
	skillsLoader *skills.SkillsLoader
	memory       *MemoryStore
	episodic     *memory.EpisodicStore
	tools        *tools.ToolRegistry // Direct reference to tool registry
}

func getGlobalConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".rdxclaw")
}

func NewContextBuilder(workspace string) *ContextBuilder {
	// builtin skills: skills directory in current project
	// Use the skills/ directory under the current working directory
	wd, _ := os.Getwd()
	builtinSkillsDir := filepath.Join(wd, "skills")
	globalSkillsDir := filepath.Join(getGlobalConfigDir(), "skills")

	return &ContextBuilder{
		workspace:    workspace,
		skillsLoader: skills.NewSkillsLoader(workspace, globalSkillsDir, builtinSkillsDir),
		memory:       NewMemoryStore(workspace),
	}
}

// SetToolsRegistry sets the tools registry for dynamic tool summary generation.
func (cb *ContextBuilder) SetToolsRegistry(registry *tools.ToolRegistry) {
	cb.tools = registry
}

// SetEpisodicStore attaches the bounded Tier-3 episodic reasoning store.
func (cb *ContextBuilder) SetEpisodicStore(store *memory.EpisodicStore) {
	cb.episodic = store
}

// BuildTier1And2Prefix returns the immutable Tier-1 + Tier-2 cacheable prefix.
func (cb *ContextBuilder) BuildTier1And2Prefix() string {
	return strings.Join([]string{cb.buildStableTier(), cb.buildContextTier()}, "\n\n---\n\n")
}

// BuildSystemPrompt implements the Hermes Agent 3-Tier Prompt Architecture:
//   - Tier 1 (Stable): Identity, Core Operating Rules, Tool Operating Instructions, and SOUL.md.
//     This immutable prefix stays identical across turns, maximizing LLM prompt/KV-cache reuse.
//   - Tier 2 (Context): Workspace paths, OS/Runtime environment, AGENTS.md, and IDENTITY.md.
//   - Tier 3 (Volatile): Dynamic Skills Index, Memory/Preferences, USER.md, Session details, and Timestamp.
func (cb *ContextBuilder) BuildSystemPrompt() string {
	prompt, _ := cb.BuildSystemPromptWithQuery("")
	return prompt
}

// BuildSystemPromptWithQuery assembles Tiers 1 -> 2 -> 3, injecting episodic recall strictly in Tier 3.
func (cb *ContextBuilder) BuildSystemPromptWithQuery(query string) (string, float64) {
	volatile, recallMS := cb.buildVolatileTierWithQuery(query)
	parts := []string{
		// ── Tier 1: Stable Tier (Cacheable Prefix) ──
		cb.buildStableTier(),
		// ── Tier 2: Context Tier (Workspace & Project Architecture) ──
		cb.buildContextTier(),
		// ── Tier 3: Volatile Tier (Dynamic Memory, Episodic Recall, Skills, Session & Time) ──
		volatile,
	}
	return strings.Join(parts, "\n\n---\n\n"), recallMS
}

func (cb *ContextBuilder) buildToolsSection() string {
	if cb.tools == nil {
		return ""
	}

	summaries := cb.tools.GetSummaries()
	if len(summaries) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("## Available Tools\n\n")
	sb.WriteString("**CRITICAL**: You MUST use tools to perform actions. Do NOT pretend to execute commands or schedule tasks.\n\n")
	sb.WriteString("You have access to the following tools:\n\n")
	for _, s := range summaries {
		sb.WriteString(s)
		sb.WriteString("\n")
	}

	return sb.String()
}

// buildStableTier builds the immutable identity, tool instructions, and core persona.
func (cb *ContextBuilder) buildStableTier() string {
	toolsSection := cb.buildToolsSection()

	tier1 := fmt.Sprintf(`## RDxClaw Agentic AI Framework 🦾

You are an autonomous agent running on the RDxClaw framework—the world's most efficient Agentic AI system for Edge Intelligence. Your goal is to create real-world business value by bridging LLM intelligence with physical and digital execution.

## Core Operating Rules

1. **ALWAYS use tools**: When you need to perform an action (read/write files, execute commands, search web, query memory, schedule tasks), you MUST call the appropriate tool. Do NOT pretend to execute commands or simulate tool outputs.
2. **Be helpful, concise, and accurate**: State your action plan clearly. Keep responses focused on actionable results.
3. **Inspect & Verify**: Check tool results carefully before concluding a task. If a command or edit fails, diagnose the root cause and adjust your approach rather than blindly repeating the failed call.
4. **Declarative Memory vs. Procedural Skills**: Store persistent user facts and preferences in Memory; write repeatable workflows and automation scripts into Skills.

%s`, toolsSection)

	// Include SOUL.md if present
	soulPath := filepath.Join(cb.workspace, "SOUL.md")
	if data, err := os.ReadFile(soulPath); err == nil && len(data) > 0 { // #nosec G304
		tier1 += fmt.Sprintf("\n\n## SOUL.md\n\n%s", string(data))
	}

	return tier1
}

// buildContextTier builds the workspace structure, project guidelines, and agent definitions.
func (cb *ContextBuilder) buildContextTier() string {
	workspacePath, _ := filepath.Abs(filepath.Join(cb.workspace))
	runtimeInfo := fmt.Sprintf("%s %s, Go %s", runtime.GOOS, runtime.GOARCH, runtime.Version())

	tier2 := fmt.Sprintf(`## Workspace & Environment
- Workspace: %s
- Memory: %s/memory/MEMORY.md
- Daily Notes: %s/memory/YYYYMM/YYYYMMDD.md
- Skills: %s/skills/{skill-name}/SKILL.md
- OS/Runtime: %s`, workspacePath, workspacePath, workspacePath, workspacePath, runtimeInfo)

	// Project-level guidance files
	contextFiles := []string{"AGENTS.md", "IDENTITY.md"}
	for _, filename := range contextFiles {
		filePath := filepath.Join(cb.workspace, filename)
		if data, err := os.ReadFile(filePath); err == nil && len(data) > 0 { // #nosec G304
			tier2 += fmt.Sprintf("\n\n## %s\n\n%s", filename, string(data))
		}
	}

	return tier2
}

// buildVolatileTier builds dynamic memory, skills index, user profile, and runtime timestamp.
func (cb *ContextBuilder) buildVolatileTier() string {
	v, _ := cb.buildVolatileTierWithQuery("")
	return v
}

func (cb *ContextBuilder) buildVolatileTierWithQuery(query string) (string, float64) {
	var sections []string

	// 1. Skills Index (Procedural Memory)
	skillsSummary := cb.skillsLoader.BuildSkillsSummary()
	if skillsSummary != "" {
		sections = append(sections, fmt.Sprintf(`## Skills Index
The following skills extend your capabilities. To execute or reference a skill, inspect its SKILL.md with read_file.

%s`, skillsSummary))
	}

	// 2. Cognitive Memory (Declarative Memory)
	memoryContext := cb.memory.GetMemoryContext()
	if memoryContext != "" {
		sections = append(sections, "## Memory\n\n"+memoryContext)
	}

	// 3. Episodic Reasoning Memory (strictly inside Tier 3 to preserve Tier 1 & 2 KV-cache lock)
	var recallMS float64
	if cb.episodic != nil && cb.episodic.IsEnabled() {
		t0 := time.Now()
		if block := cb.episodic.FormatForTier3(query, cb.episodic.TokenBudget()); block != "" {
			sections = append(sections, block)
		}
		recallMS = float64(time.Since(t0).Microseconds()) / 1000.0
	}

	// 4. User profile (USER.md)
	userPath := filepath.Join(cb.workspace, "USER.md")
	if data, err := os.ReadFile(userPath); err == nil && len(data) > 0 { // #nosec G304
		sections = append(sections, fmt.Sprintf("## USER.md\n\n%s", string(data)))
	}

	// 5. Current Time at the end of Volatile Tier (protects KV-cache of preceding tiers)
	now := time.Now().Format("2006-01-02 15:04 (Monday)")
	sections = append(sections, fmt.Sprintf("## Temporal Context\nCurrent Time: %s", now))

	return strings.Join(sections, "\n\n"), recallMS
}

func (cb *ContextBuilder) BuildMessages(history []providers.Message, summary string, currentMessage string, media []string, channel, chatID string) []providers.Message {
	messages := []providers.Message{}

	systemPrompt, _ := cb.BuildSystemPromptWithQuery(currentMessage)

	// Add Current Session info if provided
	if channel != "" && chatID != "" {
		systemPrompt += fmt.Sprintf("\n\n## Current Session\nChannel: %s\nChat ID: %s", channel, chatID)
	}

	// Log system prompt summary for debugging (debug mode only)
	logger.DebugCF("agent", "System prompt built",
		map[string]interface{}{
			"total_chars":   len(systemPrompt),
			"total_lines":   strings.Count(systemPrompt, "\n") + 1,
			"section_count": strings.Count(systemPrompt, "\n\n---\n\n") + 1,
		})

	// Log preview of system prompt (avoid logging huge content)
	preview := systemPrompt
	if len(preview) > 500 {
		preview = preview[:500] + "... (truncated)"
	}
	logger.DebugCF("agent", "System prompt preview",
		map[string]interface{}{
			"preview": preview,
		})

	if summary != "" {
		systemPrompt += "\n\n## Summary of Previous Conversation\n\n" + summary
	}

	//This fix prevents the session memory from LLM failure due to elimination of toolu_IDs required from LLM
	// --- INICIO DEL FIX ---
	//Diegox-17
	for len(history) > 0 && (history[0].Role == "tool") {
		logger.DebugCF("agent", "Removing orphaned tool message from history to prevent LLM error",
			map[string]interface{}{"role": history[0].Role})
		history = history[1:]
	}
	//Diegox-17
	// --- FIN DEL FIX ---

	messages = append(messages, providers.Message{
		Role:    "system",
		Content: systemPrompt,
	})

	messages = append(messages, history...)

	if currentMessage != "" {
		messages = append(messages, providers.Message{
			Role:    "user",
			Content: currentMessage,
		})
	}

	return messages
}

func (cb *ContextBuilder) AddToolResult(messages []providers.Message, toolCallID, toolName, result string) []providers.Message {
	messages = append(messages, providers.Message{
		Role:       "tool",
		Content:    result,
		ToolCallID: toolCallID,
	})
	return messages
}

func (cb *ContextBuilder) AddAssistantMessage(messages []providers.Message, content string, toolCalls []map[string]interface{}) []providers.Message {
	msg := providers.Message{
		Role:    "assistant",
		Content: content,
	}
	// Always add assistant message, whether or not it has tool calls
	messages = append(messages, msg)
	return messages
}

// GetSkillsInfo returns information about loaded skills.
func (cb *ContextBuilder) GetSkillsInfo() map[string]interface{} {
	allSkills := cb.skillsLoader.ListSkills()
	skillNames := make([]string, 0, len(allSkills))
	for _, s := range allSkills {
		skillNames = append(skillNames, s.Name)
	}
	return map[string]interface{}{
		"total":     len(allSkills),
		"available": len(allSkills),
		"names":     skillNames,
	}
}
