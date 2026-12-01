package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ichannels "github.com/Sterlites/RDxClaw/internal/channels"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTelegramAdapter_PairingSlashCommandsAndAttachmentRouting(t *testing.T) {
	var mu sync.Mutex
	var sentMessages []string
	var typingCalled bool
	var resetCalled bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if txt, ok := body["text"].(string); ok {
				sentMessages = append(sentMessages, txt)
			}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
		case strings.HasSuffix(r.URL.Path, "/sendChatAction"):
			mu.Lock()
			typingCalled = true
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"docs/report.txt"}}`))
		case strings.Contains(r.URL.Path, "/file/bot"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Quarterly revenue report"))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	msgBus := bus.NewMessageBus()
	pairing := ichannels.NewPairingStore(filepath.Join(ws, "pairing.json"))

	hooks := ichannels.CommandHooks{
		GetStatus: func() string { return "Status: healthy" },
		GetSkills: func() []string { return []string{"web_fetch", "doc_reader"} },
		ResetChat: func(sessionKey string) {
			mu.Lock()
			resetCalled = true
			mu.Unlock()
		},
	}

	adapter, err := New(Config{
		Token:     "123456:TESTTOKEN",
		Workspace: ws,
		APIBase:   srv.URL,
		PollSec:   1,
	}, msgBus, pairing, hooks)
	require.NoError(t, err)

	ctx := context.Background()

	// 1. Unknown user sends a message -> receives 6-digit pairing code and is NOT published to bus
	adapter.handleUpdateMessage(ctx, &tgMessage{
		MessageID: 1,
		From:      &tgUser{ID: 777, FirstName: "Bob", Username: "bob"},
		Chat:      tgChat{ID: 777},
		Text:      "Hello bot",
	})
	pending := pairing.ListPending()
	require.Len(t, pending, 1)
	mu.Lock()
	require.Len(t, sentMessages, 1)
	assert.Contains(t, sentMessages[0], pending[0].Code)
	mu.Unlock()

	// 2. Owner approves pairing code
	_, err = pairing.Approve(pending[0].Code)
	require.NoError(t, err)

	// 3. Approved user runs /status, /skills, /reset
	adapter.handleUpdateMessage(ctx, &tgMessage{MessageID: 2, From: &tgUser{ID: 777, Username: "bob"}, Chat: tgChat{ID: 777}, Text: "/status"})
	adapter.handleUpdateMessage(ctx, &tgMessage{MessageID: 3, From: &tgUser{ID: 777, Username: "bob"}, Chat: tgChat{ID: 777}, Text: "/skills"})
	adapter.handleUpdateMessage(ctx, &tgMessage{MessageID: 4, From: &tgUser{ID: 777, Username: "bob"}, Chat: tgChat{ID: 777}, Text: "/reset"})

	mu.Lock()
	assert.True(t, resetCalled)
	assert.Contains(t, strings.Join(sentMessages, "\n"), "Status: healthy")
	assert.Contains(t, strings.Join(sentMessages, "\n"), "doc_reader")
	mu.Unlock()

	// 4. Approved user sends a document -> saved in sandboxed workspace and routed to MessageBus
	adapter.handleUpdateMessage(ctx, &tgMessage{
		MessageID: 5,
		From:      &tgUser{ID: 777, Username: "bob"},
		Chat:      tgChat{ID: 777},
		Caption:   "Summarize this",
		Document:  &tgDocument{FileID: "file_1", FileName: "../report.txt"},
	})

	consumeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	inbound, ok := msgBus.ConsumeInbound(consumeCtx)
	require.True(t, ok)
	assert.Equal(t, "telegram", inbound.Channel)
	assert.Equal(t, "777", inbound.ChatID)
	assert.Contains(t, inbound.Content, "Summarize this")
	require.Len(t, inbound.Media, 1)
	assert.True(t, strings.HasPrefix(inbound.Media[0], filepath.Join(ws, "inbox", "telegram")))

	raw, err := os.ReadFile(inbound.Media[0])
	require.NoError(t, err)
	assert.Equal(t, "Quarterly revenue report", string(raw))

	mu.Lock()
	assert.True(t, typingCalled)
	mu.Unlock()
}
