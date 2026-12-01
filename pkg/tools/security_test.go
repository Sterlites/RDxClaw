package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecTool_BlocksWorkingDirOutsideWorkspace(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(workspace, 0700))
	require.NoError(t, os.MkdirAll(outside, 0700))

	execTool := NewExecTool(workspace, true)
	res := execTool.Execute(context.Background(), map[string]interface{}{
		"command":     "pwd",
		"working_dir": outside,
	})
	assert.True(t, res.IsError)
	assert.Contains(t, res.ForLLM, "working_dir outside workspace")
}

func TestGrepSearchTool_SkipsSymlinkOutsideWorkspace(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(workspace, 0700))
	require.NoError(t, os.MkdirAll(outside, 0700))

	secretPath := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secretPath, []byte("SUPER_SECRET_LEAK_TOKEN\n"), 0600))
	require.NoError(t, os.Symlink(secretPath, filepath.Join(workspace, "leak.txt")))

	require.NoError(t, os.WriteFile(filepath.Join(workspace, "safe.txt"), []byte("SAFE_TOKEN_HERE\n"), 0600))

	tool := NewGrepSearchTool(workspace, true)

	// Symlinked secret outside workspace must not be read or matched
	res := tool.Execute(context.Background(), map[string]interface{}{
		"pattern": "SUPER_SECRET_LEAK_TOKEN",
	})
	assert.False(t, res.IsError)
	assert.Contains(t, res.ForLLM, "No matches found")

	// Normal file inside workspace still matches
	resSafe := tool.Execute(context.Background(), map[string]interface{}{
		"pattern": "SAFE_TOKEN_HERE",
	})
	assert.False(t, resSafe.IsError)
	assert.Contains(t, resSafe.ForLLM, "safe.txt:1: SAFE_TOKEN_HERE")
}

func TestGrepSearchTool_RespectsCancelledContext(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0600))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	tool := NewGrepSearchTool(dir, true)
	res := tool.Execute(ctx, map[string]interface{}{
		"pattern": "hello",
	})
	assert.True(t, res.IsError)
	assert.Contains(t, res.ForLLM, "context canceled")
}
