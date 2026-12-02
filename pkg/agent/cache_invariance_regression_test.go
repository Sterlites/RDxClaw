package agent

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/memory"
	"github.com/Sterlites/RDxClaw/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptCacheInvariance_Tier1AndTier2ByteIdenticalAcross25Turns(t *testing.T) {
	ws := t.TempDir()
	epStore := memory.NewEpisodicStore(ws, 2048)
	fitness := memory.NewSkillFitnessLedger(ws)

	reg := tools.NewToolRegistry()
	reg.Register(tools.NewReadFileTool(ws, true))
	reg.Register(tools.NewWriteFileTool(ws, true))
	reg.Register(tools.NewGrepSearchTool(ws, true))
	reg.Register(tools.NewEnterpriseWebhookTool(ws))

	cb := NewContextBuilder(ws)
	cb.SetToolsRegistry(reg)
	cb.SetEpisodicStore(epStore)

	baselinePrefix := cb.BuildTier1And2Prefix()
	baselineHash := sha256.Sum256([]byte(baselinePrefix))
	require.NotEmpty(t, baselinePrefix)

	maxTokens := 300
	epStore.SetTokenBudget(maxTokens)

	for turn := 1; turn <= 25; turn++ {
		// Mutate episodic memory, skill fitness, and runtime toggle across 25 turns
		_, err := epStore.Add(memory.Episode{
			SessionKey:     fmt.Sprintf("sess-%d", turn),
			TaskIntent:     fmt.Sprintf("Deploy billing webhook retry turn %d", turn),
			ToolSkillChain: []string{"grep_search", "enterprise_webhook"},
			Outcome:        memory.OutcomeRepaired,
			RootCause:      "missing idempotency header",
			VerifiedLesson: fmt.Sprintf("Always validate JSON payload before webhook dispatch (turn %d) %s", turn, strings.Repeat("x", 120)),
			Pinned:         turn%7 == 0,
		})
		require.NoError(t, err)
		fitness.Record("enterprise_webhook", turn%2 == 0, int64(10+turn))

		// Toggle enabled/disabled mid-run
		epStore.SetEnabled(turn%5 != 0)

		fullPrompt, _ := cb.BuildSystemPromptWithQuery("billing webhook retry payload")
		parts := strings.SplitN(fullPrompt, "\n\n---\n\n", 3)
		require.Len(t, parts, 3, "3-tier system prompt must have 3 tiers")

		// Tier 1 + Tier 2 prefix MUST remain 100% byte-for-byte identical
		currentPrefix := parts[0] + "\n\n---\n\n" + parts[1]
		currentHash := sha256.Sum256([]byte(currentPrefix))
		assert.Equal(t, baselineHash, currentHash, "Tier 1+2 KV-cache prefix drifted on turn %d", turn)
		assert.Equal(t, baselinePrefix, currentPrefix)

		// Tier 3 episodic block must never exceed configured maxTokens budget (4 chars/token)
		if idx := strings.Index(parts[2], "## Episodic Reasoning Memory"); idx >= 0 {
			epSection := parts[2][idx:]
			if end := strings.Index(epSection, "\n\n## "); end > 0 {
				epSection = epSection[:end]
			}
			assert.LessOrEqual(t, len(epSection), maxTokens*4+32, "Tier 3 episodic block exceeded token budget on turn %d", turn)
		}
	}
}
