package knowledge

import (
	"fmt"
	"strings"
	"testing"
)

func buildBenchIndex(b *testing.B, numDocs int) *Index {
	b.Helper()
	idx := NewIndex("bench")
	paragraphs := []string{
		"RDxClaw is a high-performance edge agentic AI framework written in Go with low memory footprint and fast startup time.",
		"The BM25 corporate memory engine indexes markdown documents, meeting notes, and architectural decisions for rapid retrieval.",
		"Swarm subagents execute concurrent research tasks with structured timeout and cancellation controls across channels.",
		"Mission Control streams real-time telemetry, goroutine counts, heap objects, and latency metrics over Server-Sent Events.",
		"Workspace sandboxing prevents path traversal and symlink escapes across read_file, write_file, edit_file, and grep_search.",
	}
	for i := 0; i < numDocs; i++ {
		content := strings.Repeat(paragraphs[i%len(paragraphs)]+" ", 4) + fmt.Sprintf("doc_token_%d", i)
		if err := idx.AddDocument(Document{
			ID:      fmt.Sprintf("doc-%d", i),
			Content: content,
			Metadata: map[string]interface{}{
				"category": "architecture",
			},
		}); err != nil {
			b.Fatal(err)
		}
	}
	return idx
}

func BenchmarkBM25Search(b *testing.B) {
	idx := buildBenchIndex(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := idx.Search("high performance edge agentic memory sandbox telemetry", 10)
		if err != nil || len(res) == 0 {
			b.Fatalf("unexpected search result: len=%d err=%v", len(res), err)
		}
	}
}

func BenchmarkTokenize(b *testing.B) {
	sample := strings.Repeat("RDxClaw Edge AI Framework: BM25_Search, SSE-Streaming, Path-Traversal/Sandboxing v2.0! ", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		toks := tokenize(sample)
		if len(toks) == 0 {
			b.Fatal("empty tokens")
		}
	}
}
