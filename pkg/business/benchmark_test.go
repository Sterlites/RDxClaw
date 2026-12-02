package business

import (
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/config"
)

func BenchmarkVerifier_ReadOnlyBypass(b *testing.B) {
	v := NewVerifier("", config.DefaultConfig().BusinessEngine)
	budget := NewBudgetTracker(false)
	args := map[string]interface{}{"path": "notes.md"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec := v.VerifyToolCall("sess-1", "read_file", nil, args, true, budget)
		if dec.Action != ActionAllow {
			b.Fatalf("unexpected decision: %v", dec.Action)
		}
	}
}

func BenchmarkVerifier_MutatingSchemaAndBudgetCheck(b *testing.B) {
	pol := config.DefaultConfig().BusinessEngine
	pol.HITLMode = HITLModeOff
	v := NewVerifier("", pol)
	budget := NewBudgetTracker(false)
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"url":     map[string]interface{}{"type": "string"},
			"dry_run": map[string]interface{}{"type": "boolean"},
		},
		"required": []string{"url"},
	}
	args := map[string]interface{}{
		"url":     "https://hooks.example.com/erp",
		"dry_run": true,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec := v.VerifyToolCall("sess-1", "enterprise_webhook", schema, args, false, budget)
		if dec.Action != ActionAllow {
			b.Fatalf("unexpected decision: %v", dec.Action)
		}
	}
}
