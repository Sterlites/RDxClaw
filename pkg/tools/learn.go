package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var skillNamePattern = regexp.MustCompile(`^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$`)

// LearnSkillTool allows the agent to self-improve by persisting procedural knowledge
// into reusable SKILL.md packages following the agentskills.io standard.
type LearnSkillTool struct {
	workspace string
	restrict  bool
}

func NewLearnSkillTool(workspace string, restrict bool) *LearnSkillTool {
	return &LearnSkillTool{
		workspace: workspace,
		restrict:  restrict,
	}
}

func (t *LearnSkillTool) Name() string {
	return "learn_skill"
}

func (t *LearnSkillTool) Description() string {
	return "Synthesize and save a reusable procedural skill from experience into skills/<name>/SKILL.md. Enables the agent to learn from execution loops and compound capabilities."
}

func (t *LearnSkillTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name": map[string]interface{}{
				"type":        "string",
				"description": "Alphanumeric skill name with hyphens (e.g. 'deploy-docker', 'audit-go-code', 'parse-invoices')",
			},
			"description": map[string]interface{}{
				"type":        "string",
				"description": "Brief description of when and why to activate this skill",
			},
			"instructions": map[string]interface{}{
				"type":        "string",
				"description": "Step-by-step procedural instructions, required inputs, tool command workflows, and verification steps in Markdown",
			},
			"overwrite": map[string]interface{}{
				"type":        "boolean",
				"description": "Whether to overwrite an existing skill with the same name (default: false)",
			},
		},
		"required": []string{"name", "description", "instructions"},
	}
}

func (t *LearnSkillTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
	name, ok := args["name"].(string)
	if !ok || strings.TrimSpace(name) == "" {
		return ErrorResult("name is required")
	}
	name = strings.TrimSpace(strings.ToLower(name))

	if !skillNamePattern.MatchString(name) {
		return ErrorResult("skill name must be alphanumeric with hyphens (e.g. 'deploy-app', 'test-runner')")
	}

	description, ok := args["description"].(string)
	if !ok || strings.TrimSpace(description) == "" {
		return ErrorResult("description is required")
	}
	description = strings.TrimSpace(description)

	instructions, ok := args["instructions"].(string)
	if !ok || strings.TrimSpace(instructions) == "" {
		return ErrorResult("instructions are required")
	}

	overwrite := false
	if ow, ok := args["overwrite"].(bool); ok {
		overwrite = ow
	}

	skillDir := filepath.Join(t.workspace, "skills", name)
	skillFile := filepath.Join(skillDir, "SKILL.md")

	if _, err := os.Stat(skillFile); err == nil && !overwrite {
		return ErrorResult(fmt.Sprintf("skill %q already exists. Set overwrite=true to update it", name))
	}

	if err := os.MkdirAll(skillDir, 0750); err != nil { // #nosec G301
		return ErrorResult(fmt.Sprintf("failed to create skill directory: %v", err))
	}

	// Format SKILL.md with standard YAML frontmatter
	content := fmt.Sprintf(`---
name: %s
description: %s
---

# %s

%s
`, name, description, strings.Title(strings.ReplaceAll(name, "-", " ")), strings.TrimSpace(instructions))

	if err := os.WriteFile(skillFile, []byte(content), 0600); err != nil { // #nosec G703 G304
		return ErrorResult(fmt.Sprintf("failed to write SKILL.md: %v", err))
	}

	msg := fmt.Sprintf("Successfully learned skill '%s' (%s/skills/%s/SKILL.md)", name, t.workspace, name)
	return &ToolResult{
		ForLLM:  msg + "\nThe skill is now indexed and available for all future sessions.",
		ForUser: fmt.Sprintf("🧠 Learned new skill: **%s** — %s", name, description),
		Silent:  false,
	}
}
