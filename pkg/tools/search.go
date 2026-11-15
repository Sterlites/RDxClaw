package tools

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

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

	re, err := regexp.Compile(patternStr)
	if err != nil {
		return ErrorResult(fmt.Sprintf("invalid regular expression %q: %v", patternStr, err))
	}

	var results []string
	matchCount := 0

	err = filepath.Walk(searchPath, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info == nil {
			return nil
		}

		// Skip hidden dirs, git, vendor, node_modules
		name := info.Name()
		if info.IsDir() {
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "bin" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip binary files by extension
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".exe" || ext == ".dll" || ext == ".so" || ext == ".bin" || ext == ".png" || ext == ".jpg" || ext == ".gif" || ext == ".zip" || ext == ".tar" || ext == ".gz" {
			return nil
		}

		if matchCount >= maxResults {
			return filepath.SkipAll
		}

		// Scan file line by line
		file, err := os.Open(path) // #nosec G304
		if err != nil {
			return nil
		}
		defer file.Close()

		relPath, _ := filepath.Rel(t.workspace, path)
		if relPath == "" {
			relPath = path
		}

		scanner := bufio.NewScanner(file)
		lineNum := 1
		for scanner.Scan() {
			line := scanner.Text()
			if re.MatchString(line) {
				results = append(results, fmt.Sprintf("%s:%d: %s", relPath, lineNum, strings.TrimSpace(line)))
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

		matched, _ := filepath.Match(lowerPattern, strings.ToLower(name))
		if !matched && strings.Contains(strings.ToLower(name), lowerPattern) {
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
