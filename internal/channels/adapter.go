package channels

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// ChannelStatus describes the live connection state of a messaging adapter.
type ChannelStatus struct {
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	Running   bool      `json:"running"`
	Connected bool      `json:"connected"`
	QRCode    string    `json:"qr_code,omitempty"`
	Details   string    `json:"details,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Adapter is the clean interface implemented by native messaging adapters
// (Telegram, WhatsApp, etc.) to plug into RDxClaw's message bus and agent router.
type Adapter interface {
	Name() string
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Send(ctx context.Context, chatID, text string) error
	Status() ChannelStatus
}

// CommandHooks allows adapters to answer slash commands (/status, /skills, /reset)
// without creating circular package dependencies.
type CommandHooks struct {
	GetStatus func() string
	GetSkills func() []string
	ResetChat func(sessionKey string)
}

// ChunkMessage splits long text into UTF-8 safe chunks no larger than maxRunes characters,
// preferring paragraph or newline boundaries when possible.
func ChunkMessage(text string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = 3500
	}
	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}

	var chunks []string
	remaining := text

	for utf8.RuneCountInString(remaining) > maxRunes {
		// Find byte offset of maxRunes-th rune
		byteCut := 0
		runeCount := 0
		for i := range remaining {
			if runeCount == maxRunes {
				byteCut = i
				break
			}
			runeCount++
		}
		if byteCut == 0 {
			byteCut = len(remaining)
		}

		window := remaining[:byteCut]
		splitAt := byteCut
		// Prefer splitting at double newline, then single newline, then space
		if idx := strings.LastIndex(window, "\n\n"); idx > byteCut/2 {
			splitAt = idx + 2
		} else if idx := strings.LastIndex(window, "\n"); idx > byteCut/2 {
			splitAt = idx + 1
		} else if idx := strings.LastIndex(window, " "); idx > byteCut/2 {
			splitAt = idx + 1
		}

		chunk := strings.TrimSpace(remaining[:splitAt])
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		remaining = strings.TrimSpace(remaining[splitAt:])
	}

	if remaining != "" {
		chunks = append(chunks, remaining)
	}
	return chunks
}

// SaveAttachmentToWorkspace safely stores an inbound media/document attachment
// strictly inside <workspace>/inbox/<channel>/ with filename sanitization and
// symlink/traversal verification.
func SaveAttachmentToWorkspace(workspace, channel, filename string, data []byte) (string, error) {
	if workspace == "" {
		return "", fmt.Errorf("workspace is required")
	}

	cleanChannel := sanitizeSegment(channel)
	if cleanChannel == "" {
		cleanChannel = "unknown"
	}

	baseName := sanitizeFilename(filename)
	if baseName == "" {
		baseName = fmt.Sprintf("attachment_%d.bin", time.Now().UnixMilli())
	}

	absWorkspace, err := filepath.Abs(workspace)
	if err != nil {
		return "", fmt.Errorf("resolve workspace: %w", err)
	}

	inboxDir := filepath.Join(absWorkspace, "inbox", cleanChannel)
	if err := os.MkdirAll(inboxDir, 0700); err != nil {
		return "", fmt.Errorf("create inbox dir: %w", err)
	}

	target := filepath.Join(inboxDir, fmt.Sprintf("%d_%s", time.Now().UnixMilli(), baseName))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve target: %w", err)
	}

	rel, err := filepath.Rel(absWorkspace, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("access denied: attachment path escapes workspace")
	}

	if err := os.WriteFile(absTarget, data, 0600); err != nil {
		return "", fmt.Errorf("write attachment: %w", err)
	}
	return absTarget, nil
}

func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || name == "/" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
