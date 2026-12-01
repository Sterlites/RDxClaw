package agent

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestClassifyLLMError_AuthTokenNotMisclassifiedAsOverflow(t *testing.T) {
	// Auth token errors must classify as ErrAuth, not ErrContextOverflow
	assert.Equal(t, ErrAuth, classifyLLMError(errors.New("401 unauthorized: invalid auth token")))
	assert.Equal(t, ErrAuth, classifyLLMError(errors.New("authentication failed: expired bearer token")))

	// Genuine token-limit errors must still classify as ErrContextOverflow
	assert.Equal(t, ErrContextOverflow, classifyLLMError(errors.New("request exceeds maximum token limit of 128000")))
	assert.Equal(t, ErrContextOverflow, classifyLLMError(errors.New("context_length_exceeded: too many tokens")))
}

func TestTruncateUTF8Bytes_PreservesValidUTF8(t *testing.T) {
	// Each '🚀' is 4 bytes in UTF-8
	input := strings.Repeat("🚀", 30)
	truncated := truncateUTF8Bytes(input, 10)
	assert.True(t, utf8.ValidString(truncated), "truncated output must be valid UTF-8")
	assert.Equal(t, 8, len(truncated), "should cut cleanly at 2 runes (8 bytes)")

	// Test truncateToolResult with multi-byte payload exceeding MaxToolResultBytes
	large := strings.Repeat("世", MaxToolResultBytes/3+10) // 3 bytes per rune
	out, wasTrunc := truncateToolResult(large)
	assert.True(t, wasTrunc)
	assert.True(t, utf8.ValidString(out), "truncateToolResult output must remain valid UTF-8")
}
