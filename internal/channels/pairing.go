package channels

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const pairingTTL = 15 * time.Minute

// PairingRequest represents an unknown sender awaiting owner approval via a 6-digit code.
type PairingRequest struct {
	Code       string    `json:"code"`
	Channel    string    `json:"channel"`
	SenderID   string    `json:"sender_id"`
	SenderName string    `json:"sender_name,omitempty"`
	ChatID     string    `json:"chat_id"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type pairingDiskState struct {
	AllowedUsers map[string][]string       `json:"allowed_users"`
	Pending      map[string]PairingRequest `json:"pending"`
}

// PairingStore manages channel allowlists and 6-digit interactive pairing codes.
// By default, unknown senders are NEVER allowed to reach the agent until approved.
type PairingStore struct {
	mu           sync.RWMutex
	filePath     string
	allowedUsers map[string][]string
	pending      map[string]PairingRequest
	nowFunc      func() time.Time
}

// NewPairingStore loads or initializes a PairingStore persisted at filePath.
func NewPairingStore(filePath string) *PairingStore {
	ps := &PairingStore{
		filePath:     filePath,
		allowedUsers: make(map[string][]string),
		pending:      make(map[string]PairingRequest),
		nowFunc:      time.Now,
	}
	if filePath != "" {
		_ = ps.load()
	}
	return ps
}

// SeedAllowed adds static configured allowlist entries for a channel without duplicates.
func (ps *PairingStore) SeedAllowed(channel string, users []string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, u := range users {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if !containsUser(ps.allowedUsers[channel], u) {
			ps.allowedUsers[channel] = append(ps.allowedUsers[channel], u)
		}
	}
}

// IsAllowed checks whether senderID (or compound "id|username") is authorized on channel.
func (ps *PairingStore) IsAllowed(channel, senderID string) bool {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	return ps.isAllowedLocked(channel, senderID)
}

func (ps *PairingStore) isAllowedLocked(channel, senderID string) bool {
	allowedList := ps.allowedUsers[channel]
	if len(allowedList) == 0 {
		return false
	}

	idPart := senderID
	userPart := ""
	if idx := strings.Index(senderID, "|"); idx > 0 {
		idPart = senderID[:idx]
		userPart = senderID[idx+1:]
	}

	for _, allowed := range allowedList {
		trimmed := strings.TrimPrefix(strings.TrimSpace(allowed), "@")
		if trimmed == "" {
			continue
		}
		allowedID := trimmed
		allowedUser := ""
		if idx := strings.Index(trimmed, "|"); idx > 0 {
			allowedID = trimmed[:idx]
			allowedUser = trimmed[idx+1:]
		}
		if senderID == allowed || senderID == trimmed ||
			idPart == allowed || idPart == trimmed || idPart == allowedID ||
			(allowedUser != "" && senderID == allowedUser) ||
			(userPart != "" && (userPart == allowed || userPart == trimmed || userPart == allowedUser)) {
			return true
		}
	}
	return false
}

// CheckOrRequestPairing returns (true, "") if senderID is authorized.
// Otherwise it returns (false, code) with a 6-digit pairing code for owner approval.
func (ps *PairingStore) CheckOrRequestPairing(channel, senderID, senderName, chatID string) (bool, string, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	if ps.isAllowedLocked(channel, senderID) {
		return true, "", nil
	}

	now := ps.nowFunc()
	ps.pruneExpiredLocked(now)

	// Reuse an existing non-expired code for this same channel+sender
	for _, req := range ps.pending {
		if req.Channel == channel && req.SenderID == senderID {
			return false, req.Code, nil
		}
	}

	code, err := generateSixDigitCode()
	if err != nil {
		return false, "", fmt.Errorf("generate pairing code: %w", err)
	}
	for _, exists := ps.pending[code]; exists; _, exists = ps.pending[code] {
		code, err = generateSixDigitCode()
		if err != nil {
			return false, "", fmt.Errorf("generate pairing code: %w", err)
		}
	}

	ps.pending[code] = PairingRequest{
		Code:       code,
		Channel:    channel,
		SenderID:   senderID,
		SenderName: senderName,
		ChatID:     chatID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(pairingTTL),
	}

	if err := ps.saveLocked(); err != nil {
		return false, code, err
	}
	return false, code, nil
}

// Approve validates a 6-digit pairing code and permanently adds the sender to the channel allowlist.
func (ps *PairingStore) Approve(code string) (*PairingRequest, error) {
	code = strings.TrimSpace(code)
	ps.mu.Lock()
	defer ps.mu.Unlock()

	now := ps.nowFunc()
	ps.pruneExpiredLocked(now)

	req, ok := ps.pending[code]
	if !ok {
		return nil, fmt.Errorf("pairing code %q not found or expired", code)
	}

	if !containsUser(ps.allowedUsers[req.Channel], req.SenderID) {
		ps.allowedUsers[req.Channel] = append(ps.allowedUsers[req.Channel], req.SenderID)
	}
	delete(ps.pending, code)

	if err := ps.saveLocked(); err != nil {
		return nil, err
	}
	return &req, nil
}

// Reject removes a pending pairing request by code.
func (ps *PairingStore) Reject(code string) error {
	code = strings.TrimSpace(code)
	ps.mu.Lock()
	defer ps.mu.Unlock()

	if _, ok := ps.pending[code]; !ok {
		return fmt.Errorf("pairing code %q not found", code)
	}
	delete(ps.pending, code)
	return ps.saveLocked()
}

// ListPending returns all non-expired pending pairing requests sorted newest first.
func (ps *PairingStore) ListPending() []PairingRequest {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	ps.pruneExpiredLocked(ps.nowFunc())
	out := make([]PairingRequest, 0, len(ps.pending))
	for _, req := range ps.pending {
		out = append(out, req)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// AllowedList returns a copy of allowed users for a channel.
func (ps *PairingStore) AllowedList(channel string) []string {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	src := ps.allowedUsers[channel]
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

func (ps *PairingStore) pruneExpiredLocked(now time.Time) {
	for code, req := range ps.pending {
		if now.After(req.ExpiresAt) {
			delete(ps.pending, code)
		}
	}
}

func (ps *PairingStore) load() error {
	data, err := os.ReadFile(ps.filePath) // #nosec G304
	if err != nil {
		return err
	}
	var disk pairingDiskState
	if err := json.Unmarshal(data, &disk); err != nil {
		return err
	}
	if disk.AllowedUsers != nil {
		ps.allowedUsers = disk.AllowedUsers
	}
	if disk.Pending != nil {
		ps.pending = disk.Pending
	}
	return nil
}

func (ps *PairingStore) saveLocked() error {
	if ps.filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(ps.filePath), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(pairingDiskState{
		AllowedUsers: ps.allowedUsers,
		Pending:      ps.pending,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := ps.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, ps.filePath)
}

func generateSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func containsUser(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
