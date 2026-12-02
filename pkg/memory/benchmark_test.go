package memory

import (
	"fmt"
	"testing"
	"time"
)

func BenchmarkEpisodicRecall_10000Episodes(b *testing.B) {
	store := NewEpisodicStore("", 10000)
	intents := []string{
		"Deploy enterprise webhook payment sync",
		"Optimize BM25 corporate memory search latency",
		"Resolve Telegram attachment workspace sandbox error",
		"Audit Swarm subagent timeout cancellation flow",
		"Configure multi-provider quota failover rotation",
	}
	now := time.Now().UTC()
	for i := 0; i < 10000; i++ {
		outcome := OutcomeSuccess
		if i%10 == 0 {
			outcome = OutcomeRepaired
		} else if i%25 == 0 {
			outcome = OutcomeFailed
		}
		_, _ = store.Add(Episode{
			ID:             fmt.Sprintf("ep-%d", i),
			Timestamp:      now.Add(-time.Duration(i%720) * time.Hour),
			SessionKey:     "bench",
			TaskIntent:     fmt.Sprintf("%s #%d", intents[i%len(intents)], i),
			ToolSkillChain: []string{"grep_search", "enterprise_webhook"},
			Outcome:        outcome,
			VerifiedLesson: fmt.Sprintf("Always verify schema and idempotency key for batch_%d", i),
			Pinned:         i == 42,
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := store.Recall("webhook payment idempotency key batch_42", 5)
		if len(res) == 0 {
			b.Fatal("expected recall results")
		}
	}
}
