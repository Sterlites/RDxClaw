package whatsapp

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	ichannels "github.com/Sterlites/RDxClaw/internal/channels"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhatsAppAdapter_SQLiteInitAndRouting(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "whatsapp.db")
	msgBus := bus.NewMessageBus()
	pairing := ichannels.NewPairingStore(filepath.Join(dir, "pairing.json"))

	adapter, err := New(context.Background(), Config{
		DBPath:    dbPath,
		Workspace: dir,
	}, msgBus, pairing)
	require.NoError(t, err)
	defer func() { _ = adapter.Stop(context.Background()) }()

	assert.Equal(t, "whatsapp", adapter.Name())
	status := adapter.Status()
	assert.True(t, status.Enabled)
	assert.False(t, status.Connected)

	// Simulate QR state update
	adapter.setState(false, "mock-qr-payload-123", "awaiting QR scan")
	assert.Equal(t, "mock-qr-payload-123", adapter.Status().QRCode)

	// Pre-authorize sender and simulate inbound WhatsApp message
	pairing.SeedAllowed("whatsapp", []string{"15551234567"})
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:     types.NewJID("15551234567", types.DefaultUserServer),
				Sender:   types.NewJID("15551234567", types.DefaultUserServer),
				IsFromMe: false,
			},
			ID:       "MSG001",
			PushName: "Alice",
		},
		Message: &waE2E.Message{
			Conversation: proto.String("Check my reminders"),
		},
	}

	adapter.handleInboundMessage(evt)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	inbound, ok := msgBus.ConsumeInbound(ctx)
	require.True(t, ok)
	assert.Equal(t, "whatsapp", inbound.Channel)
	assert.Equal(t, "15551234567", inbound.SenderID)
	assert.Equal(t, "Check my reminders", inbound.Content)
}

func TestParseTargetJID(t *testing.T) {
	jid, err := parseTargetJID("+15551234567")
	require.NoError(t, err)
	assert.Equal(t, "15551234567@s.whatsapp.net", jid.String())

	jid2, err := parseTargetJID("15551234567@s.whatsapp.net")
	require.NoError(t, err)
	assert.Equal(t, "15551234567@s.whatsapp.net", jid2.String())

	_, err = parseTargetJID("")
	assert.Error(t, err)
}
