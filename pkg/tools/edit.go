package tools

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// EditFileTool edits a file by replacing old_text with new_text.
// The old_text must exist exactly in the file.
type EditFileTool struct {
	allowedDir string
	restrict   bool
}

// NewEditFileTool creates a new EditFileTool with optional directory restriction.
func NewEditFileTool(allowedDir string, restrict bool) *EditFileTool {
	return &EditFileTool{
		allowedDir: allowedDir,
		restrict:   restrict,
	}
}

func (t *EditFileTool) Name() string {
	return "edit_file"
}

func (t *EditFileTool) Description() string {
	return "Edit a file by replacing old_text with new_text. The old_text must exist exactly in the file."
}

func (t *EditFileTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "The file path to edit",
			},
			"old_text": map[string]interface{}{
				"type":        "string",
				"description": "The exact text to find and replace",
			},
			"new_text": map[string]interface{}{
				"type":        "string",
				"description": "The text to replace with",
			},
		},
		"required": []string{"path", "old_text", "new_text"},
	}
}

func (t *EditFileTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
	path, ok := args["path"].(string)
	if !ok {
		return ErrorResult("path is required")
	}

	oldText, ok := args["old_text"].(string)
	if !ok {
		return ErrorResult("old_text is required")
	}

	newText, ok := args["new_text"].(string)
	if !ok {
		return ErrorResult("new_text is required")
	}

	resolvedPath, err := validatePath(path, t.allowedDir, t.restrict)
	if err != nil {
		return ErrorResult(err.Error())
	}

	if _, err := os.Stat(resolvedPath); os.IsNotExist(err) {
		return ErrorResult(fmt.Sprintf("file not found: %s", path))
	}

	// Gosec ignored: resolvedPath is validated by validatePath above.
	content, err := os.ReadFile(resolvedPath) // #nosec G304
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to read file: %v", err))
	}

	contentStr := string(content)

	// Step 1: Exact match
	if strings.Contains(contentStr, oldText) {
		count := strings.Count(contentStr, oldText)
		if count > 1 {
			return ErrorResult(fmt.Sprintf("old_text appears %d times. Please provide more context to make it unique", count))
		}
		newContent := strings.Replace(contentStr, oldText, newText, 1)
		if err := os.WriteFile(resolvedPath, []byte(newContent), 0600); err != nil { // #nosec G703 G304
			return ErrorResult(fmt.Sprintf("failed to write file: %v", err))
		}
		return SilentResult(fmt.Sprintf("File edited: %s", path))
	}

	// Step 2: Line-ending normalized match (handle CRLF vs LF)
	hasCRLF := strings.Contains(contentStr, "\r\n")
	normalizedContent := strings.ReplaceAll(contentStr, "\r\n", "\n")
	normalizedOldText := strings.ReplaceAll(oldText, "\r\n", "\n")

	if strings.Contains(normalizedContent, normalizedOldText) {
		count := strings.Count(normalizedContent, normalizedOldText)
		if count > 1 {
			return ErrorResult(fmt.Sprintf("old_text appears %d times. Please provide more context to make it unique", count))
		}
		normalizedNewText := strings.ReplaceAll(newText, "\r\n", "\n")
		newContent := strings.Replace(normalizedContent, normalizedOldText, normalizedNewText, 1)
		if hasCRLF {
			newContent = strings.ReplaceAll(newContent, "\n", "\r\n")
		}
		if err := os.WriteFile(resolvedPath, []byte(newContent), 0600); err != nil { // #nosec G703 G304
			return ErrorResult(fmt.Sprintf("failed to write file: %v", err))
		}
		return SilentResult(fmt.Sprintf("File edited: %s", path))
	}

	// Step 3: Line-trimmed matching (whitespace-tolerant)
	fileLines := strings.Split(normalizedContent, "\n")
	oldLines := strings.Split(normalizedOldText, "\n")

	matchStart := -1
	matchCount := 0
	if len(oldLines) > 0 {
		for i := 0; i <= len(fileLines)-len(oldLines); i++ {
			matched := true
			for j := 0; j < len(oldLines); j++ {
				if strings.TrimRight(fileLines[i+j], " \t\r") != strings.TrimRight(oldLines[j], " \t\r") {
					matched = false
					break
				}
			}
			if matched {
				matchCount++
				matchStart = i
			}
		}
	}

	if matchCount == 1 && matchStart >= 0 {
		var newLines []string
		newLines = append(newLines, fileLines[:matchStart]...)
		newLines = append(newLines, strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")...)
		newLines = append(newLines, fileLines[matchStart+len(oldLines):]...)
		newContent := strings.Join(newLines, "\n")
		if hasCRLF {
			newContent = strings.ReplaceAll(newContent, "\n", "\r\n")
		}
		if err := os.WriteFile(resolvedPath, []byte(newContent), 0600); err != nil { // #nosec G703 G304
			return ErrorResult(fmt.Sprintf("failed to write file: %v", err))
		}
		return SilentResult(fmt.Sprintf("File edited: %s", path))
	} else if matchCount > 1 {
		return ErrorResult(fmt.Sprintf("old_text appears %d times in trimmed matching. Please provide more context to make it unique", matchCount))
	}

	return ErrorResult("old_text not found in file. Make sure it matches exactly")
}

type AppendFileTool struct {
	workspace string
	restrict  bool
}

func NewAppendFileTool(workspace string, restrict bool) *AppendFileTool {
	return &AppendFileTool{workspace: workspace, restrict: restrict}
}

func (t *AppendFileTool) Name() string {
	return "append_file"
}

func (t *AppendFileTool) Description() string {
	return "Append content to the end of a file"
}

func (t *AppendFileTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "The file path to append to",
			},
			"content": map[string]interface{}{
				"type":        "string",
				"description": "The content to append",
			},
		},
		"required": []string{"path", "content"},
	}
}

func (t *AppendFileTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
	path, ok := args["path"].(string)
	if !ok {
		return ErrorResult("path is required")
	}

	content, ok := args["content"].(string)
	if !ok {
		return ErrorResult("content is required")
	}

	resolvedPath, err := validatePath(path, t.workspace, t.restrict)
	if err != nil {
		return ErrorResult(err.Error())
	}

	// Gosec ignored: resolvedPath is validated by validatePath above.
	f, err := os.OpenFile(resolvedPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600) // #nosec G304
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to open file: %v", err))
	}
	defer f.Close()

	if _, err := f.WriteString(content); err != nil {
		return ErrorResult(fmt.Sprintf("failed to append to file: %v", err))
	}

	if err := f.Close(); err != nil {
		return ErrorResult(fmt.Sprintf("failed to close file: %v", err))
	}

	return SilentResult(fmt.Sprintf("Appended to %s", path))
}
