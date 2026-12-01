package tools

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	maxRegexCacheEntries = 64
	scannerInitialBuf    = 4 * 1024
	scannerMaxBuf        = 64 * 1024
)

var (
	regexCacheMu sync.RWMutex
	regexCache   = make(map[string]*regexp.Regexp, 16)

	scannerBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, scannerInitialBuf)
			return &b
		},
	}
)

// compileCachedRegexp compiles or returns a cached regular expression.
// Bounded to maxRegexCacheEntries to keep RAM footprint minimal.
func compileCachedRegexp(pattern string) (*regexp.Regexp, error) {
	regexCacheMu.RLock()
	re, ok := regexCache[pattern]
	regexCacheMu.RUnlock()
	if ok {
		return re, nil
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}

	regexCacheMu.Lock()
	if len(regexCache) >= maxRegexCacheEntries {
		clear(regexCache)
	}
	regexCache[pattern] = re
	regexCacheMu.Unlock()

	return re, nil
}

// GrepSearchTool searches for a regex pattern across files in the workspace.
type GrepSearchTool struct {
	workspace string
	restrict  bool
}

func NewGrepSearchTool(workspace string, restrict bool) *GrepSearchTool {
	return &GrepSearchTool{
		workspace: workspace,
		restrict:  restrict,
	}
}

func (t *GrepSearchTool) Name() string {
	return "grep_search"
}

func (t *GrepSearchTool) Description() string {
	return "Search for a regex pattern across files in a directory. Returns matching line numbers and content."
}

func (t *GrepSearchTool) IsReadOnly() bool {
	return true
}

func (t *GrepSearchTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type":        "string",
				"description": "Regular expression pattern to search for",
			},
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Subdirectory or file path to search within (defaults to workspace)",
			},
			"max_results": map[string]interface{}{
				"type":        "integer",
				"description": "Maximum number of matching lines to return (default: 50)",
			},
		},
		"required": []string{"pattern"},
	}
}

func (t *GrepSearchTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
	patternStr, ok := args["pattern"].(string)
	if !ok || patternStr == "" {
		return ErrorResult("pattern is required")
	}

	searchPath := t.workspace
	if p, ok := args["path"].(string); ok && p != "" {
		resolved, err := validatePath(p, t.workspace, t.restrict)
		if err != nil {
			return ErrorResult(err.Error())
		}
		searchPath = resolved
	}

	maxResults := 50
	if mr, ok := args["max_results"].(float64); ok && mr > 0 {
		maxResults = int(mr)
	}

	re, err := compileCachedRegexp(patternStr)
	if err != nil {
		return ErrorResult(fmt.Sprintf("invalid regular expression %q: %v", patternStr, err))
	}

	var workspaceReal string
	if t.restrict && t.workspace != "" {
		if absW, err := filepath.Abs(t.workspace); err == nil {
			workspaceReal = absW
			if resolved, err := filepath.EvalSymlinks(absW); err == nil {
				workspaceReal = resolved
			}
		}
	}

	bufPtr := scannerBufPool.Get().(*[]byte)
	defer scannerBufPool.Put(bufPtr)

	results := make([]string, 0, min(maxResults, 32))
	matchCount := 0

	err = filepath.Walk(searchPath, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info == nil {
			return nil
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		// Skip hidden dirs, git, vendor, node_modules
		name := info.Name()
		if info.IsDir() {
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "bin" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}

		// Prevent symlink escapes outside the workspace when restricted
		if t.restrict && workspaceReal != "" && info.Mode()&os.ModeSymlink != 0 {
			resolved, symErr := filepath.EvalSymlinks(path)
			if symErr != nil || !isWithinWorkspace(resolved, workspaceReal) {
				return nil
			}
		}

		// Skip binary files by extension
		if isBinaryExt(path) {
			return nil
		}

		if matchCount >= maxResults {
			return filepath.SkipAll
		}

		// Scan file line by line using pooled buffer and zero-alloc byte matching
		file, openErr := os.Open(path) // #nosec G304
		if openErr != nil {
			return nil
		}
		defer file.Close()

		var relPath string
		scanner := bufio.NewScanner(file)
		scanner.Buffer(*bufPtr, scannerMaxBuf)
		lineNum := 1
		for scanner.Scan() {
			lineBytes := scanner.Bytes()
			if re.Match(lineBytes) {
				if relPath == "" {
					if r, rErr := filepath.Rel(t.workspace, path); rErr == nil && r != "" {
						relPath = r
					} else {
						relPath = path
					}
				}
				results = append(results, fmt.Sprintf("%s:%d: %s", relPath, lineNum, string(bytes.TrimSpace(lineBytes))))
				matchCount++
				if matchCount >= maxResults {
					break
				}
			}
			lineNum++
		}

		return nil
	})

	if err != nil && err != filepath.SkipAll {
		return ErrorResult(fmt.Sprintf("search error: %v", err))
	}

	if len(results) == 0 {
		return SilentResult(fmt.Sprintf("No matches found for pattern %q", patternStr))
	}

	output := strings.Join(results, "\n")
	if matchCount >= maxResults {
		output += fmt.Sprintf("\n... (results capped at %d matches)", maxResults)
	}

	return &ToolResult{
		ForLLM:  output,
		ForUser: fmt.Sprintf("Found %d matches for pattern %q", len(results), patternStr),
		Silent:  false,
	}
}

func isBinaryExt(path string) bool {
	ext := filepath.Ext(path)
	if len(ext) == 0 {
		return false
	}
	switch strings.ToLower(ext) {
	case ".exe", ".dll", ".so", ".bin", ".png", ".jpg", ".gif", ".zip", ".tar", ".gz":
		return true
	default:
		return false
	}
}

// FileSearchTool finds files matching a name or glob pattern.
type FileSearchTool struct {
	workspace string
	restrict  bool
}

func NewFileSearchTool(workspace string, restrict bool) *FileSearchTool {
	return &FileSearchTool{
		workspace: workspace,
		restrict:  restrict,
	}
}

func (t *FileSearchTool) Name() string {
	return "file_search"
}

func (t *FileSearchTool) Description() string {
	return "Find files by filename or glob pattern across the workspace."
}

func (t *FileSearchTool) IsReadOnly() bool {
	return true
}

func (t *FileSearchTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type":        "string",
				"description": "Filename or glob pattern to match (e.g. '*.go', 'config', '*test*')",
			},
		},
		"required": []string{"pattern"},
	}
}

func (t *FileSearchTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
	pattern, ok := args["pattern"].(string)
	if !ok || pattern == "" {
		return ErrorResult("pattern is required")
	}

	lowerPattern := strings.ToLower(pattern)
	var matches []string
	const maxMatches = 100

	err := filepath.Walk(t.workspace, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info == nil {
			return nil
		}
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		name := info.Name()
		if info.IsDir() {
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "bin" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}

		if len(matches) >= maxMatches {
			return filepath.SkipAll
		}

		lowerName := strings.ToLower(name)
		matched, _ := filepath.Match(lowerPattern, lowerName)
		if !matched && strings.Contains(lowerName, lowerPattern) {
			matched = true
		}

		if matched {
			relPath, _ := filepath.Rel(t.workspace, path)
			matches = append(matches, relPath)
		}

		return nil
	})

	if err != nil && err != filepath.SkipAll {
		return ErrorResult(fmt.Sprintf("file search error: %v", err))
	}

	if len(matches) == 0 {
		return SilentResult(fmt.Sprintf("No files found matching %q", pattern))
	}

	return &ToolResult{
		ForLLM:  strings.Join(matches, "\n"),
		ForUser: fmt.Sprintf("Found %d file(s) matching %q", len(matches), pattern),
		Silent:  false,
	}
}
