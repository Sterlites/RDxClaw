package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	ichannels "github.com/Sterlites/RDxClaw/internal/channels"
	"github.com/Sterlites/RDxClaw/pkg/bus"
)

const (
	defaultAPIBase     = "https://api.telegram.org"
	maxTelegramMsgSize = 4000
)

// Config holds configuration for the zero-dependency Telegram long-polling adapter.
type Config struct {
	Token     string
	Workspace string
	APIBase   string // Optional override for testing (defaults to https://api.telegram.org)
	PollSec   int    // Long-poll timeout in seconds (default 30)
}

// Adapter implements internal/channels.Adapter using zero-dependency Telegram Bot API long-polling.
type Adapter struct {
	cfg     Config
	client  *http.Client
	bus     *bus.MessageBus
	pairing *ichannels.PairingStore
	hooks   ichannels.CommandHooks

	mu        sync.RWMutex
	running   bool
	connected bool
	details   string
	updatedAt time.Time
	cancel    context.CancelFunc
	offset    int64
}

// New creates a new zero-dependency Telegram long-polling adapter.
func New(cfg Config, msgBus *bus.MessageBus, pairing *ichannels.PairingStore, hooks ichannels.CommandHooks) (*Adapter, error) {
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf("telegram bot token is required")
	}
	if cfg.APIBase == "" {
		cfg.APIBase = defaultAPIBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if cfg.PollSec <= 0 {
		cfg.PollSec = 30
	}

	return &Adapter{
		cfg: cfg,
		client: &http.Client{
			Timeout: time.Duration(cfg.PollSec+15) * time.Second,
		},
		bus:       msgBus,
		pairing:   pairing,
		hooks:     hooks,
		updatedAt: time.Now(),
	}, nil
}

func (a *Adapter) Name() string { return "telegram" }

func (a *Adapter) Status() ichannels.ChannelStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return ichannels.ChannelStatus{
		Name:      "telegram",
		Enabled:   true,
		Running:   a.running,
		Connected: a.connected,
		Details:   a.details,
		UpdatedAt: a.updatedAt,
	}
}

func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return nil
	}
	pollCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.running = true
	a.details = "connecting"
	a.updatedAt = time.Now()
	a.mu.Unlock()

	go a.pollLoop(pollCtx)
	return nil
}

func (a *Adapter) Stop(ctx context.Context) error {
	a.mu.Lock()
	cancel := a.cancel
	a.running = false
	a.connected = false
	a.details = "stopped"
	a.updatedAt = time.Now()
	a.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return nil
}

// Send delivers a Markdown-formatted message (with plain-text fallback and automatic chunking).
func (a *Adapter) Send(ctx context.Context, chatID, text string) error {
	chunks := ichannels.ChunkMessage(text, maxTelegramMsgSize)
	for _, chunk := range chunks {
		if err := a.sendMessage(ctx, chatID, chunk, "Markdown"); err != nil {
			// Fallback to plain text if Telegram rejects Markdown syntax
			if fbErr := a.sendMessage(ctx, chatID, chunk, ""); fbErr != nil {
				return fbErr
			}
		}
	}
	return nil
}

// SendTyping emits a "typing" chat action indicator to the user.
func (a *Adapter) SendTyping(ctx context.Context, chatID string) error {
	payload := map[string]interface{}{
		"chat_id": chatID,
		"action":  "typing",
	}
	_, err := a.apiPost(ctx, "sendChatAction", payload)
	return err
}

func (a *Adapter) pollLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			a.setConnState(false, "stopped")
			return
		default:
		}

		updates, err := a.getUpdates(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.setConnState(false, fmt.Sprintf("poll error: %v", err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}

		a.setConnState(true, "long-polling active")
		for _, upd := range updates {
			a.mu.Lock()
			if upd.UpdateID >= a.offset {
				a.offset = upd.UpdateID + 1
			}
			a.mu.Unlock()

			if upd.Message != nil {
				a.handleUpdateMessage(ctx, upd.Message)
			}
		}
	}
}

func (a *Adapter) setConnState(connected bool, details string) {
	a.mu.Lock()
	a.connected = connected
	a.details = details
	a.updatedAt = time.Now()
	a.mu.Unlock()
}

func (a *Adapter) handleUpdateMessage(ctx context.Context, msg *tgMessage) {
	if msg.From == nil {
		return
	}

	chatID := strconv.FormatInt(msg.Chat.ID, 10)
	senderID := strconv.FormatInt(msg.From.ID, 10)
	if msg.From.Username != "" {
		senderID = fmt.Sprintf("%d|%s", msg.From.ID, msg.From.Username)
	}
	senderName := strings.TrimSpace(msg.From.FirstName + " " + msg.From.LastName)
	if senderName == "" {
		senderName = msg.From.Username
	}

	// Security: enforce allowlist / 6-digit pairing flow
	if a.pairing != nil {
		allowed, code, err := a.pairing.CheckOrRequestPairing("telegram", senderID, senderName, chatID)
		if !allowed {
			reply := fmt.Sprintf("Access restricted. Your 6-digit pairing code is: *%s*\nAsk the RDxClaw owner to run `rdxclaw pair %s` or approve it in Mission Control.", code, code)
			if err != nil {
				reply = "Access restricted. Pairing service temporarily unavailable."
			}
			_ = a.Send(ctx, chatID, reply)
			return
		}
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		text = strings.TrimSpace(msg.Caption)
	}

	// Handle built-in slash commands
	if strings.HasPrefix(text, "/") {
		if a.handleSlashCommand(ctx, chatID, text) {
			return
		}
	}

	// Send typing indicator immediately
	_ = a.SendTyping(ctx, chatID)

	// Download any attached document or photo into the sandboxed workspace
	var mediaPaths []string
	if msg.Document != nil && a.cfg.Workspace != "" {
		if saved, err := a.downloadAndSaveFile(ctx, msg.Document.FileID, msg.Document.FileName); err == nil {
			mediaPaths = append(mediaPaths, saved)
			text = strings.TrimSpace(text + fmt.Sprintf("\n[Attached document saved to workspace: %s]", saved))
		}
	} else if len(msg.Photo) > 0 && a.cfg.Workspace != "" {
		largest := msg.Photo[len(msg.Photo)-1]
		if saved, err := a.downloadAndSaveFile(ctx, largest.FileID, fmt.Sprintf("photo_%d.jpg", msg.MessageID)); err == nil {
			mediaPaths = append(mediaPaths, saved)
			text = strings.TrimSpace(text + fmt.Sprintf("\n[Attached image saved to workspace: %s]", saved))
		}
	}

	if text == "" && len(mediaPaths) == 0 {
		return
	}

	if a.bus != nil {
		a.bus.PublishInbound(bus.InboundMessage{
			Channel:    "telegram",
			SenderID:   senderID,
			ChatID:     chatID,
			Content:    text,
			Media:      mediaPaths,
			SessionKey: "telegram:" + chatID,
			Metadata: map[string]string{
				"user_name":  senderName,
				"message_id": strconv.FormatInt(msg.MessageID, 10),
			},
		})
	}
}

func (a *Adapter) handleSlashCommand(ctx context.Context, chatID, text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	cmd := strings.ToLower(strings.Split(fields[0], "@")[0])

	switch cmd {
	case "/start":
		_ = a.Send(ctx, chatID, "*RDxClaw Personal Assistant* is connected!\nSend any message or document, or use `/status`, `/skills`, or `/reset`.")
		return true
	case "/status":
		statusText := "RDxClaw is online and ready."
		if a.hooks.GetStatus != nil {
			statusText = a.hooks.GetStatus()
		}
		_ = a.Send(ctx, chatID, statusText)
		return true
	case "/skills":
		if a.hooks.GetSkills != nil {
			list := a.hooks.GetSkills()
			if len(list) == 0 {
				_ = a.Send(ctx, chatID, "No skills installed yet.")
			} else {
				_ = a.Send(ctx, chatID, "*Installed Skills:*\n- "+strings.Join(list, "\n- "))
			}
			return true
		}
		_ = a.Send(ctx, chatID, "Skills registry unavailable.")
		return true
	case "/reset":
		if a.hooks.ResetChat != nil {
			a.hooks.ResetChat("telegram:" + chatID)
		}
		_ = a.Send(ctx, chatID, "Conversation history reset. Starting a fresh session.")
		return true
	default:
		return false
	}
}

func (a *Adapter) downloadAndSaveFile(ctx context.Context, fileID, filename string) (string, error) {
	body, err := a.apiPost(ctx, "getFile", map[string]interface{}{"file_id": fileID})
	if err != nil {
		return "", err
	}
	var resp struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || !resp.OK || resp.Result.FilePath == "" {
		return "", fmt.Errorf("failed to resolve telegram file path")
	}

	dlURL := fmt.Sprintf("%s/file/bot%s/%s", a.cfg.APIBase, a.cfg.Token, resp.Result.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	httpResp, err := a.client.Do(req)
	if err != nil {
		return "", err
	}
	defer httpResp.Body.Close()

	// Cap attachment size at 20MB to protect edge memory footprint
	data, err := io.ReadAll(io.LimitReader(httpResp.Body, 20*1024*1024))
	if err != nil {
		return "", err
	}
	return ichannels.SaveAttachmentToWorkspace(a.cfg.Workspace, "telegram", filename, data)
}

func (a *Adapter) sendMessage(ctx context.Context, chatID, text, parseMode string) error {
	payload := map[string]interface{}{
		"chat_id": chatID,
		"text":    text,
	}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
	}
	_, err := a.apiPost(ctx, "sendMessage", payload)
	return err
}

func (a *Adapter) getUpdates(ctx context.Context) ([]tgUpdate, error) {
	a.mu.RLock()
	offset := a.offset
	a.mu.RUnlock()

	endpoint := fmt.Sprintf("%s/bot%s/getUpdates?timeout=%d&offset=%d",
		a.cfg.APIBase, url.PathEscape(a.cfg.Token), a.cfg.PollSec, offset)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("telegram HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		OK     bool       `json:"ok"`
		Result []tgUpdate `json:"result"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if !parsed.OK {
		return nil, fmt.Errorf("telegram getUpdates returned ok=false")
	}
	return parsed.Result, nil
}

func (a *Adapter) apiPost(ctx context.Context, method string, payload interface{}) ([]byte, error) {
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", a.cfg.APIBase, url.PathEscape(a.cfg.Token), method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rawResp, fmt.Errorf("telegram %s HTTP %d: %s", method, resp.StatusCode, string(rawResp))
	}
	return rawResp, nil
}

// --- Minimal Telegram Bot API JSON structs ---

type tgUpdate struct {
	UpdateID int64      `json:"update_id"`
	Message  *tgMessage `json:"message"`
}

type tgMessage struct {
	MessageID int64         `json:"message_id"`
	From      *tgUser       `json:"from"`
	Chat      tgChat        `json:"chat"`
	Text      string        `json:"text"`
	Caption   string        `json:"caption"`
	Document  *tgDocument   `json:"document"`
	Photo     []tgPhotoSize `json:"photo"`
}

type tgUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgDocument struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
}

type tgPhotoSize struct {
	FileID string `json:"file_id"`
}
