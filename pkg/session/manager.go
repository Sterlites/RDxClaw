package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Sterlites/RDxClaw/pkg/providers"
)

type Session struct {
	Key      string              `json:"key"`
	Title    string              `json:"title,omitempty"`
	Messages []providers.Message `json:"messages"`
	Summary  string              `json:"summary,omitempty"`
	Created  time.Time           `json:"created"`
	Updated  time.Time           `json:"updated"`
}

type SessionManager struct {
	sessions map[string]*Session
	mu       sync.RWMutex
	storage  string
}

func NewSessionManager(storage string) *SessionManager {
	sm := &SessionManager{
		sessions: make(map[string]*Session),
		storage:  storage,
	}

	if storage != "" {
		if err := os.MkdirAll(storage, 0700); err != nil { // #nosec G301
			// log error or return it. For now, we'll just log since it's a constructor.
			println("Error creating session storage:", err.Error())
		}
		_ = sm.loadSessions() // #nosec G104
	}

	return sm
}

func (sm *SessionManager) GetOrCreate(key string) *Session {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[key]
	if ok {
		return session
	}

	session = &Session{
		Key:      key,
		Messages: []providers.Message{},
		Created:  time.Now(),
		Updated:  time.Now(),
	}
	sm.sessions[key] = session

	return session
}

func (sm *SessionManager) AddMessage(sessionKey, role, content string) {
	sm.AddFullMessage(sessionKey, providers.Message{
		Role:    role,
		Content: content,
	})
}

// AddFullMessage adds a complete message with tool calls and tool call ID to the session.
// This is used to save the full conversation flow including tool calls and tool results.
func (sm *SessionManager) AddFullMessage(sessionKey string, msg providers.Message) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[sessionKey]
	if !ok {
		session = &Session{
			Key:      sessionKey,
			Messages: []providers.Message{},
			Created:  time.Now(),
		}
		sm.sessions[sessionKey] = session
	}

	session.Messages = append(session.Messages, msg)
	session.Updated = time.Now()
}

func (sm *SessionManager) GetHistory(key string) []providers.Message {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	session, ok := sm.sessions[key]
	if !ok {
		return []providers.Message{}
	}

	history := make([]providers.Message, len(session.Messages))
	copy(history, session.Messages)
	return history
}

func (sm *SessionManager) GetSummary(key string) string {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	session, ok := sm.sessions[key]
	if !ok {
		return ""
	}
	return session.Summary
}

func (sm *SessionManager) SetSummary(key string, summary string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[key]
	if ok {
		session.Summary = summary
		session.Updated = time.Now()
	}
}

func (sm *SessionManager) TruncateHistory(key string, keepLast int) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[key]
	if !ok {
		return
	}

	if keepLast <= 0 {
		session.Messages = []providers.Message{}
		session.Updated = time.Now()
		return
	}

	if len(session.Messages) <= keepLast {
		return
	}

	session.Messages = session.Messages[len(session.Messages)-keepLast:]
	session.Updated = time.Now()
}

// sanitizeFilename converts a session key into a cross-platform safe filename.
// Session keys use "channel:chatID" (e.g. "telegram:123456") but ':' is the
// volume separator on Windows, so filepath.Base would misinterpret the key.
// We replace it with '_'. The original key is preserved inside the JSON file,
// so loadSessions still maps back to the right in-memory key.
func sanitizeFilename(key string) string {
	return strings.ReplaceAll(key, ":", "_")
}

func (sm *SessionManager) Save(key string) error {
	if sm.storage == "" {
		return nil
	}

	filename := sanitizeFilename(key)

	// filepath.IsLocal rejects empty names, "..", absolute paths, and
	// OS-reserved device names (NUL, COM1 … on Windows).
	// The extra checks reject "." and any directory separators so that
	// the session file is always written directly inside sm.storage.
	if filename == "." || !filepath.IsLocal(filename) || strings.ContainsAny(filename, `/\`) {
		return os.ErrInvalid
	}

	// Snapshot under read lock, then perform slow file I/O after unlock.
	sm.mu.RLock()
	stored, ok := sm.sessions[key]
	if !ok {
		sm.mu.RUnlock()
		return nil
	}

	snapshot := Session{
		Key:     stored.Key,
		Title:   stored.Title,
		Summary: stored.Summary,
		Created: stored.Created,
		Updated: stored.Updated,
	}
	if len(stored.Messages) > 0 {
		snapshot.Messages = make([]providers.Message, len(stored.Messages))
		copy(snapshot.Messages, stored.Messages)
	} else {
		snapshot.Messages = []providers.Message{}
	}
	sm.mu.RUnlock()

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}

	sessionPath := filepath.Join(sm.storage, filename+".json")
	tmpFile, err := os.CreateTemp(sm.storage, "session-*.tmp")
	if err != nil {
		return err
	}

	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(0600); err != nil { // #nosec G302
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpPath, sessionPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (sm *SessionManager) loadSessions() error {
	files, err := os.ReadDir(sm.storage)
	if err != nil {
		return err
	}

	for _, file := range files {
		if file.IsDir() {
			continue
		}

		if filepath.Ext(file.Name()) != ".json" {
			continue
		}

		sessionPath := filepath.Join(sm.storage, file.Name())
		// Gosec ignored: sessionPath is within sm.storage.
		data, err := os.ReadFile(sessionPath) // #nosec G304
		if err != nil {
			continue
		}

		var session Session
		if err := json.Unmarshal(data, &session); err != nil {
			continue
		}

		sm.sessions[session.Key] = &session
	}

	return nil
}

// SetHistory updates the messages of a session.
func (sm *SessionManager) SetHistory(key string, history []providers.Message) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[key]
	if ok {
		// Create a deep copy to strictly isolate internal state
		// from the caller's slice.
		msgs := make([]providers.Message, len(history))
		copy(msgs, history)
		session.Messages = msgs
		session.Updated = time.Now()
	}
}

// DialogueTurn represents an atomic conversational unit that cannot be severed during compaction.
// A turn can be:
// 1. UserTurn: A user prompt.
// 2. ToolTurn: An assistant message with ToolCalls followed by its matching tool result messages.
// 3. AssistantTurn: A standalone assistant final response.
// 4. SystemTurn: A system message.
type DialogueTurn struct {
	Messages []providers.Message
}

// GroupIntoTurns groups a flat slice of messages into atomic DialogueTurns.
// It guarantees that assistant tool calls and their corresponding tool results are never separated.
func GroupIntoTurns(messages []providers.Message) []DialogueTurn {
	var turns []DialogueTurn
	n := len(messages)
	i := 0

	for i < n {
		msg := messages[i]

		// If assistant message with tool calls, group it with all subsequent tool messages
		if msg.Role == "assistant" && len(msg.ToolCalls) > 0 {
			turnMsgs := []providers.Message{msg}
			i++
			for i < n && messages[i].Role == "tool" {
				turnMsgs = append(turnMsgs, messages[i])
				i++
			}
			turns = append(turns, DialogueTurn{Messages: turnMsgs})
			continue
		}

		// Standalone message (user, system, or plain assistant text)
		turns = append(turns, DialogueTurn{Messages: []providers.Message{msg}})
		i++
	}

	return turns
}

// FlattenTurns unpacks DialogueTurns back into a flat message slice.
func FlattenTurns(turns []DialogueTurn) []providers.Message {
	var msgs []providers.Message
	for _, t := range turns {
		msgs = append(msgs, t.Messages...)
	}
	return msgs
}

// CompactSession performs Hermes-style turn-atomic compaction:
//  1. Pass 1: Semantic Tool Result Compaction — truncates oversized tool outputs (>300 chars)
//     in older turns to concise summaries while preserving exact tool call IDs.
//  2. Pass 2: Turn-Atomic Dropping — if still oversized, drops the oldest complete turns.
//
// It returns the number of tool results truncated and turns dropped.
func (sm *SessionManager) CompactSession(sessionKey string, targetTokens int, estimateTokenFn func([]providers.Message) int) (int, int) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	session, ok := sm.sessions[sessionKey]
	if !ok || len(session.Messages) <= 2 {
		return 0, 0
	}

	turns := GroupIntoTurns(session.Messages)
	if len(turns) <= 2 {
		return 0, 0
	}

	truncatedToolResults := 0

	// Pass 1: Semantic Tool Result Compaction on older turns (all except the last turn)
	for tIdx := 0; tIdx < len(turns)-1; tIdx++ {
		for mIdx := range turns[tIdx].Messages {
			m := &turns[tIdx].Messages[mIdx]
			if m.Role == "tool" && len(m.Content) > 300 {
				origLen := len(m.Content)
				preview := m.Content
				if len(preview) > 120 {
					cut := 120
					for cut > 0 && !utf8.RuneStart(preview[cut]) {
						cut--
					}
					preview = preview[:cut] + "..."
				}
				m.Content = fmt.Sprintf("[Output truncated (%d chars) — summary: %s]", origLen, preview)
				truncatedToolResults++
			}
		}
	}

	currentMsgs := FlattenTurns(turns)
	if estimateTokenFn == nil || estimateTokenFn(currentMsgs) <= targetTokens {
		session.Messages = currentMsgs
		session.Updated = time.Now()
		return truncatedToolResults, 0
	}

	// Pass 2: Turn-Atomic Dropping if still oversized
	// Keep the most recent turns (at least 2 turns)
	droppedTurns := 0
	for len(turns) > 2 {
		// Drop oldest turn (turns[0])
		turns = turns[1:]
		droppedTurns++
		if estimateTokenFn(FlattenTurns(turns)) <= targetTokens {
			break
		}
	}

	session.Messages = FlattenTurns(turns)
	session.Updated = time.Now()
	return truncatedToolResults, droppedTurns
}

// SessionInfo handles the summary of a session for listing.
type SessionInfo struct {
	Key        string    `json:"key"`
	Title      string    `json:"title,omitempty"`
	Preview    string    `json:"preview,omitempty"`
	TurnCount  int       `json:"turn_count"`
	LastUpdate time.Time `json:"last_update"`
	Summary    string    `json:"summary,omitempty"`
	Status     string    `json:"status"` // completed, interrupted, active
}

// FlushAll persists every in-memory session to disk atomically.
// Called during graceful drain to ensure no session state is lost.
func (sm *SessionManager) FlushAll() error {
	sm.mu.RLock()
	keys := make([]string, 0, len(sm.sessions))
	for k := range sm.sessions {
		keys = append(keys, k)
	}
	sm.mu.RUnlock()

	var errList []string
	for _, key := range keys {
		if err := sm.Save(key); err != nil {
			errList = append(errList, fmt.Sprintf("%s: %v", key, err))
		}
	}

	if len(errList) > 0 {
		return fmt.Errorf("failed to flush %d session(s): %s",
			len(errList), strings.Join(errList, "; "))
	}
	return nil
}

// MarkAllInterrupted marks any session whose last message is an in-flight
// assistant message (with pending tool calls) as "interrupted". This allows
// the new process to detect these sessions and notify users.
func (sm *SessionManager) MarkAllInterrupted() []string {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	var interrupted []string
	for key, s := range sm.sessions {
		if len(s.Messages) == 0 {
			continue
		}
		lastMsg := s.Messages[len(s.Messages)-1]
		if lastMsg.Role == "assistant" && len(lastMsg.ToolCalls) > 0 {
			interrupted = append(interrupted, key)
		}
	}
	return interrupted
}

func validateSessionKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return os.ErrInvalid
	}
	filename := sanitizeFilename(key)
	if filename == "." || !filepath.IsLocal(filename) || strings.ContainsAny(filename, `/\`) {
		return os.ErrInvalid
	}
	return nil
}

func sessionPreview(msgs []providers.Message) string {
	for _, m := range msgs {
		if m.Role == "user" {
			txt := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(m.Content, "\n", " "), "\r", ""))
			if txt != "" {
				runes := []rune(txt)
				if len(runes) > 48 {
					return string(runes[:48]) + "..."
				}
				return txt
			}
		}
	}
	return ""
}

func buildSessionInfo(s *Session) SessionInfo {
	status := "completed"
	if len(s.Messages) > 0 {
		lastMsg := s.Messages[len(s.Messages)-1]
		if lastMsg.Role == "assistant" && len(lastMsg.ToolCalls) > 0 {
			status = "interrupted"
		}
	}
	return SessionInfo{
		Key:        s.Key,
		Title:      s.Title,
		Preview:    sessionPreview(s.Messages),
		TurnCount:  len(s.Messages),
		LastUpdate: s.Updated,
		Summary:    s.Summary,
		Status:     status,
	}
}

// GetSession returns a deep copy of the requested session if it exists.
func (sm *SessionManager) GetSession(key string) (*Session, bool) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	s, ok := sm.sessions[key]
	if !ok {
		return nil, false
	}
	clone := &Session{
		Key:      s.Key,
		Title:    s.Title,
		Summary:  s.Summary,
		Created:  s.Created,
		Updated:  s.Updated,
		Messages: make([]providers.Message, len(s.Messages)),
	}
	copy(clone.Messages, s.Messages)
	return clone, true
}

// CreateSession creates a new persisted session with an optional title.
func (sm *SessionManager) CreateSession(key, title string) (*SessionInfo, error) {
	if err := validateSessionKey(key); err != nil {
		return nil, err
	}
	title = strings.TrimSpace(title)
	sm.mu.Lock()
	s, ok := sm.sessions[key]
	if !ok {
		now := time.Now()
		s = &Session{
			Key:      key,
			Title:    title,
			Messages: []providers.Message{},
			Created:  now,
			Updated:  now,
		}
		sm.sessions[key] = s
	} else if title != "" {
		s.Title = title
		s.Updated = time.Now()
	}
	info := buildSessionInfo(s)
	sm.mu.Unlock()

	if err := sm.Save(key); err != nil {
		return nil, err
	}
	return &info, nil
}

// RenameSession updates a session's display title and persists it atomically.
func (sm *SessionManager) RenameSession(key, title string) (*SessionInfo, error) {
	if err := validateSessionKey(key); err != nil {
		return nil, err
	}
	title = strings.TrimSpace(title)
	sm.mu.Lock()
	s, ok := sm.sessions[key]
	if !ok {
		sm.mu.Unlock()
		return nil, os.ErrNotExist
	}
	s.Title = title
	s.Updated = time.Now()
	info := buildSessionInfo(s)
	sm.mu.Unlock()

	if err := sm.Save(key); err != nil {
		return nil, err
	}
	return &info, nil
}

// DeleteSession removes a session from memory and deletes its persisted file on disk.
func (sm *SessionManager) DeleteSession(key string) error {
	if err := validateSessionKey(key); err != nil {
		return err
	}
	sm.mu.Lock()
	_, ok := sm.sessions[key]
	if !ok {
		sm.mu.Unlock()
		return os.ErrNotExist
	}
	delete(sm.sessions, key)
	storage := sm.storage
	sm.mu.Unlock()

	if storage != "" {
		sessionPath := filepath.Join(storage, sanitizeFilename(key)+".json")
		if err := os.Remove(sessionPath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (sm *SessionManager) ListSessions() []SessionInfo {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	list := make([]SessionInfo, 0, len(sm.sessions))
	for _, s := range sm.sessions {
		list = append(list, buildSessionInfo(s))
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].LastUpdate.After(list[j].LastUpdate)
	})
	return list
}
