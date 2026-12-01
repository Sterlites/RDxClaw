package channels

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPairingStore_AllowlistAndApprovalFlow(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "pairing.json")
	ps := NewPairingStore(storePath)

	// Unknown user must NOT be allowed by default
	allowed, code, err := ps.CheckOrRequestPairing("telegram", "12345|alice", "Alice", "12345")
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Len(t, code, 6)

	// Repeated messages reuse the same pending code instead of spamming entries
	allowed2, code2, err := ps.CheckOrRequestPairing("telegram", "12345|alice", "Alice", "12345")
	require.NoError(t, err)
	assert.False(t, allowed2)
	assert.Equal(t, code, code2)
	assert.Len(t, ps.ListPending(), 1)

	// Owner approves the 6-digit code
	req, err := ps.Approve(code)
	require.NoError(t, err)
	assert.Equal(t, "telegram", req.Channel)
	assert.Equal(t, "12345|alice", req.SenderID)
	assert.Empty(t, ps.ListPending())

	// Sender is now allowed (both full compound ID and numeric ID)
	assert.True(t, ps.IsAllowed("telegram", "12345|alice"))
	assert.True(t, ps.IsAllowed("telegram", "12345"))
	assert.False(t, ps.IsAllowed("whatsapp", "12345"))

	// Persistence across reload
	reloaded := NewPairingStore(storePath)
	assert.True(t, reloaded.IsAllowed("telegram", "12345|alice"))
}

func TestPairingStore_ExpiryAndReject(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ps := NewPairingStore(filepath.Join(t.TempDir(), "pairing.json"))
	ps.nowFunc = func() time.Time { return now }

	_, code, err := ps.CheckOrRequestPairing("whatsapp", "15551234567", "Bob", "15551234567@s.whatsapp.net")
	require.NoError(t, err)

	// Advance past 15-minute TTL
	now = now.Add(16 * time.Minute)
	_, err = ps.Approve(code)
	assert.Error(t, err, "expired code must be rejected")
	assert.Empty(t, ps.ListPending())

	// Test explicit reject
	_, code2, err := ps.CheckOrRequestPairing("whatsapp", "15559999999", "Eve", "15559999999@s.whatsapp.net")
	require.NoError(t, err)
	require.NoError(t, ps.Reject(code2))
	assert.Empty(t, ps.ListPending())
}

func TestPairingStore_ConcurrentSafe(t *testing.T) {
	ps := NewPairingStore(filepath.Join(t.TempDir(), "pairing.json"))
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_, _, _ = ps.CheckOrRequestPairing("telegram", "user", "User", "1")
			_ = ps.ListPending()
			_ = ps.IsAllowed("telegram", "user")
		}(i)
	}
	wg.Wait()
}

func TestChunkMessage_UTF8Safe(t *testing.T) {
	msg := strings.Repeat("Hello world 🚀 ", 40)
	chunks := ChunkMessage(msg, 50)
	assert.Greater(t, len(chunks), 3)
	for _, c := range chunks {
		assert.True(t, utf8.ValidString(c))
		assert.LessOrEqual(t, utf8.RuneCountInString(c), 50)
	}
}

func TestSaveAttachmentToWorkspace_SanitizesTraversal(t *testing.T) {
	ws := t.TempDir()
	saved, err := SaveAttachmentToWorkspace(ws, "telegram", "../../etc/passwd", []byte("safe-content"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(saved, filepath.Join(ws, "inbox", "telegram")))

	data, err := os.ReadFile(saved)
	require.NoError(t, err)
	assert.Equal(t, "safe-content", string(data))
}
