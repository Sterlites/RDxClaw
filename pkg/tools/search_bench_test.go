package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkGrepSearch(b *testing.B) {
	dir := b.TempDir()
	// Create 60 source-like files with 100 lines each
	baseLine := "func processRequest(ctx context.Context, payload []byte) error { return nil }\n"
	body := strings.Repeat(baseLine, 99)
	for i := 0; i < 60; i++ {
		p := filepath.Join(dir, fmt.Sprintf("file_%02d.go", i))
		content := body
		if i%15 == 0 {
			content += fmt.Sprintf("// MATCH_TARGET_TOKEN_%d: critical handler\n", i)
		} else {
			content += baseLine
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			b.Fatal(err)
		}
	}

	tool := NewGrepSearchTool(dir, true)
	ctx := context.Background()
	args := map[string]interface{}{
		"pattern":     "MATCH_TARGET_TOKEN_[0-9]+",
		"max_results": float64(50),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := tool.Execute(ctx, args)
		if res.IsError {
			b.Fatalf("grep_search failed: %s", res.ForLLM)
		}
	}
}
