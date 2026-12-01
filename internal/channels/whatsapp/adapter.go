package whatsapp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	ichannels "github.com/Sterlites/RDxClaw/internal/channels"
	"github.com/Sterlites/RDxClaw/pkg/bus"
)

const maxWhatsAppMsgSize = 3500

// Config holds configuration for the native whatsmeow WhatsApp adapter.
type Config struct {
	DBPath    string // SQLite session DB path (default ~/.rdxclaw/whatsapp.db)
	Workspace string // Sandboxed workspace root for inbound attachments
	OnQR      func(code string)
}

// Adapter implements internal/channels.Adapter using go.mau.fi/whatsmeow with pure-Go SQLite persistence.
type Adapter struct {
	cfg     Config
	bus     *bus.MessageBus
	pairing *ichannels.PairingStore

	mu        sync.RWMutex
	container *sqlstore.Container
	client    *whatsmeow.Client
	running   bool
	connected bool
	qrCode    string
	details   string
	updatedAt time.Time
}

// New initializes the SQLite-backed WhatsApp whatsmeow adapter without connecting yet.
func New(ctx context.Context, cfg Config, msgBus *bus.MessageBus, pairing *ichannels.PairingStore) (*Adapter, error) {
	if cfg.DBPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home dir: %w", err)
		}
		cfg.DBPath = filepath.Join(home, ".rdxclaw", "whatsapp.db")
	}

	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0700); err != nil {
		return nil, fmt.Errorf("create whatsapp db directory: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", cfg.DBPath)
	container, err := sqlstore.New(ctx, "sqlite", dsn, waLog.Noop)
	if err != nil {
		return nil, fmt.Errorf("init whatsapp sqlite store: %w", err)
	}

	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		_ = container.Close()
		return nil, fmt.Errorf("load whatsapp device store: %w", err)
	}

	client := whatsmeow.NewClient(deviceStore, waLog.Noop)
	a := &Adapter{
		cfg:       cfg,
		bus:       msgBus,
		pairing:   pairing,
		container: container,
		client:    client,
		details:   "initialized",
		updatedAt: time.Now(),
	}
	client.AddEventHandler(a.handleEvent)
	return a, nil
}

func (a *Adapter) Name() string { return "whatsapp" }

func (a *Adapter) Status() ichannels.ChannelStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return ichannels.ChannelStatus{
		Name:      "whatsapp",
		Enabled:   true,
		Running:   a.running,
		Connected: a.connected,
		QRCode:    a.qrCode,
		Details:   a.details,
		UpdatedAt: a.updatedAt,
	}
}

// Start connects to WhatsApp; if unlinked, starts QR code generation for terminal & Mission Control linking.
func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return nil
	}
	a.running = true
	a.updatedAt = time.Now()
	client := a.client
	a.mu.Unlock()

	if client.Store.ID == nil {
		qrChan, err := client.GetQRChannel(ctx)
		if err != nil {
			a.setState(false, "", fmt.Sprintf("qr init error: %v", err))
			return fmt.Errorf("get whatsapp qr channel: %w", err)
		}
		if err := client.Connect(); err != nil {
			a.setState(false, "", fmt.Sprintf("connect error: %v", err))
			return fmt.Errorf("connect whatsapp: %w", err)
		}
		go a.consumeQR(ctx, qrChan)
		return nil
	}

	if err := client.Connect(); err != nil {
		a.setState(false, "", fmt.Sprintf("connect error: %v", err))
		return fmt.Errorf("connect whatsapp: %w", err)
	}
	a.setState(true, "", "connected")
	return nil
}

func (a *Adapter) consumeQR(ctx context.Context, qrChan <-chan whatsmeow.QRChannelItem) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-qrChan:
			if !ok {
				return
			}
			switch evt.Event {
			case "code":
				a.setState(false, evt.Code, "awaiting QR scan")
				if a.cfg.OnQR != nil {
					a.cfg.OnQR(evt.Code)
				}
			case "success":
				a.setState(true, "", "linked and connected")
			case "timeout":
				a.setState(false, "", "QR code expired — restart to re-link")
			}
		}
	}
}

func (a *Adapter) Stop(ctx context.Context) error {
	a.mu.Lock()
	client := a.client
	container := a.container
	a.running = false
	a.connected = false
	a.qrCode = ""
	a.details = "stopped"
	a.updatedAt = time.Now()
	a.mu.Unlock()

	if client != nil {
		client.Disconnect()
	}
	if container != nil {
		_ = container.Close()
	}
	return nil
}

// Send chunks long replies and sends them to the target WhatsApp JID or phone number.
func (a *Adapter) Send(ctx context.Context, chatID, text string) error {
	a.mu.RLock()
	client := a.client
	a.mu.RUnlock()
	if client == nil {
		return fmt.Errorf("whatsapp client not initialized")
	}

	jid, err := parseTargetJID(chatID)
	if err != nil {
		return err
	}

	chunks := ichannels.ChunkMessage(text, maxWhatsAppMsgSize)
	for _, chunk := range chunks {
		msg := &waE2E.Message{
			Conversation: proto.String(chunk),
		}
		if _, err := client.SendMessage(ctx, jid, msg); err != nil {
			return fmt.Errorf("whatsapp send failed: %w", err)
		}
	}
	return nil
}

func (a *Adapter) handleEvent(rawEvt interface{}) {
	switch evt := rawEvt.(type) {
	case *events.Connected:
		a.setState(true, "", "connected")
	case *events.Disconnected:
		a.setState(false, "", "disconnected")
	case *events.LoggedOut:
		a.setState(false, "", "logged out — re-link via QR")
	case *events.Message:
		a.handleInboundMessage(evt)
	}
}

func (a *Adapter) handleInboundMessage(evt *events.Message) {
	if evt == nil || evt.Info.IsFromMe || evt.Message == nil {
		return
	}

	senderID := evt.Info.Sender.User
	chatID := evt.Info.Chat.String()
	senderName := evt.Info.PushName

	// Enforce 6-digit pairing / allowlist security
	if a.pairing != nil {
		allowed, code, err := a.pairing.CheckOrRequestPairing("whatsapp", senderID, senderName, chatID)
		if !allowed {
			reply := fmt.Sprintf("Access restricted. Your 6-digit RDxClaw pairing code is: *%s*\nAsk the owner to run `rdxclaw pair %s` or approve it in Mission Control.", code, code)
			if err != nil {
				reply = "Access restricted. Pairing service temporarily unavailable."
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = a.Send(ctx, chatID, reply)
			return
		}
	}

	text := extractMessageText(evt.Message)
	var mediaPaths []string

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Download attached documents or images safely into sandboxed workspace
	if doc := evt.Message.GetDocumentMessage(); doc != nil && a.cfg.Workspace != "" {
		if data, err := a.client.Download(ctx, doc); err == nil {
			filename := doc.GetFileName()
			if filename == "" {
				filename = "document.bin"
			}
			if saved, sErr := ichannels.SaveAttachmentToWorkspace(a.cfg.Workspace, "whatsapp", filename, data); sErr == nil {
				mediaPaths = append(mediaPaths, saved)
				text = strings.TrimSpace(text + fmt.Sprintf("\n[Attached document saved to workspace: %s]", saved))
			}
		}
	} else if img := evt.Message.GetImageMessage(); img != nil && a.cfg.Workspace != "" {
		if data, err := a.client.Download(ctx, img); err == nil {
			if saved, sErr := ichannels.SaveAttachmentToWorkspace(a.cfg.Workspace, "whatsapp", "image.jpg", data); sErr == nil {
				mediaPaths = append(mediaPaths, saved)
				text = strings.TrimSpace(text + fmt.Sprintf("\n[Attached image saved to workspace: %s]", saved))
			}
		}
	}

	if text == "" && len(mediaPaths) == 0 {
		return
	}

	if a.bus != nil {
		a.bus.PublishInbound(bus.InboundMessage{
			Channel:    "whatsapp",
			SenderID:   senderID,
			ChatID:     chatID,
			Content:    text,
			Media:      mediaPaths,
			SessionKey: "whatsapp:" + chatID,
			Metadata: map[string]string{
				"user_name":  senderName,
				"message_id": evt.Info.ID,
			},
		})
	}
}

func (a *Adapter) setState(connected bool, qrCode, details string) {
	a.mu.Lock()
	a.connected = connected
	a.qrCode = qrCode
	a.details = details
	a.updatedAt = time.Now()
	a.mu.Unlock()
}

func extractMessageText(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}
	if t := msg.GetConversation(); t != "" {
		return strings.TrimSpace(t)
	}
	if ext := msg.GetExtendedTextMessage(); ext != nil {
		return strings.TrimSpace(ext.GetText())
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		return strings.TrimSpace(doc.GetCaption())
	}
	if img := msg.GetImageMessage(); img != nil {
		return strings.TrimSpace(img.GetCaption())
	}
	return ""
}

func parseTargetJID(chatID string) (types.JID, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return types.EmptyJID, fmt.Errorf("chatID is required")
	}
	if strings.Contains(chatID, "@") {
		return types.ParseJID(chatID)
	}
	digits := strings.TrimPrefix(chatID, "+")
	return types.NewJID(digits, types.DefaultUserServer), nil
}
