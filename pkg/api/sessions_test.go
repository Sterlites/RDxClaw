package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Sterlites/RDxClaw/pkg/agent"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/session"
	"github.com/Sterlites/RDxClaw/pkg/skills"
)

type recordingProvider struct {
	mu           sync.Mutex
	seenMessages [][]providers.Message
}

func (p *recordingProvider) Chat(ctx context.Context, messages []providers.Message, tools []providers.ToolDefinition, model string, options map[string]interface{}) (*providers.LLMResponse, error) {
	p.mu.Lock()
	cp := make([]providers.Message, len(messages))
	copy(cp, messages)
	p.seenMessages = append(p.seenMessages, cp)
	p.mu.Unlock()

	lastUser := ""
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			lastUser = messages[i].Content
			break
		}
	}
	return &providers.LLMResponse{
		Content:      "echo:" + lastUser,
		FinishReason: "stop",
	}, nil
}

func (p *recordingProvider) GetDefaultModel() string { return "mock-model" }

func TestMultiChatSessions_CRUDAndContextIsolation(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = dir

	prov := &recordingProvider{}
	msgBus := bus.NewMessageBus()
	loop := agent.NewAgentLoop(cfg, msgBus, prov)
	srv := NewServer(loop, msgBus, skills.NewSkillsLoader(dir, "", ""), dir, ServerConfig{APIKey: "secret"})

	// 1. Create two isolated sessions
	createSession := func(key, title string) session.SessionInfo {
		body, _ := json.Marshal(CreateSessionRequest{Key: key, Title: title})
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions", bytes.NewReader(body))
		rr := httptest.NewRecorder()
		srv.handleCreateSession(rr, req)
		if rr.Code != http.StatusCreated {
			t.Fatalf("expected 201 creating %s, got %d: %s", key, rr.Code, rr.Body.String())
		}
		var info session.SessionInfo
		if err := json.Unmarshal(rr.Body.Bytes(), &info); err != nil {
			t.Fatalf("decode SessionInfo: %v", err)
		}
		return info
	}

	s1 := createSession("mc-research", "Research Chat")
	s2 := createSession("mc-ops", "Ops Debugging")
	if s1.Title != "Research Chat" || s2.Title != "Ops Debugging" {
		t.Fatalf("unexpected titles: %+v %+v", s1, s2)
	}

	// 2. Reject path traversal session key
	badBody, _ := json.Marshal(CreateSessionRequest{Key: "../escape", Title: "Bad"})
	badReq := httptest.NewRequest(http.MethodPost, "/v1/sessions", bytes.NewReader(badBody))
	badRR := httptest.NewRecorder()
	srv.handleCreateSession(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for path traversal key, got %d", badRR.Code)
	}

	// 3. Send isolated chat messages to each session
	sendChat := func(sessionKey, prompt string) {
		payload, _ := json.Marshal(ChatCompletionRequest{
			SessionKey: sessionKey,
			Channel:    "mission-control",
			Messages:   []ChatMessage{{Role: "user", Content: prompt}},
			Stream:     false,
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload))
		rr := httptest.NewRecorder()
		srv.handleChatCompletion(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("chat failed for %s: %d %s", sessionKey, rr.Code, rr.Body.String())
		}
	}

	sendChat("mc-research", "ALPHA_RESEARCH_SECRET")
	sendChat("mc-ops", "BETA_OPS_INCIDENT")
	sendChat("mc-research", "Follow up on research")

	// Verify the LLM call for mc-ops NEVER saw ALPHA_RESEARCH_SECRET,
	// and the 2nd call for mc-research NEVER saw BETA_OPS_INCIDENT.
	prov.mu.Lock()
	if len(prov.seenMessages) != 3 {
		t.Fatalf("expected 3 LLM calls, got %d", len(prov.seenMessages))
	}
	opsCallJSON, _ := json.Marshal(prov.seenMessages[1])
	res2CallJSON, _ := json.Marshal(prov.seenMessages[2])
	prov.mu.Unlock()

	if strings.Contains(string(opsCallJSON), "ALPHA_RESEARCH_SECRET") {
		t.Fatalf("context leak: mc-ops saw mc-research history")
	}
	if strings.Contains(string(res2CallJSON), "BETA_OPS_INCIDENT") {
		t.Fatalf("context leak: mc-research saw mc-ops history")
	}
	if !strings.Contains(string(res2CallJSON), "ALPHA_RESEARCH_SECRET") {
		t.Fatalf("expected mc-research turn 2 to preserve its own turn 1 history")
	}

	// 4. GET /v1/sessions/{key} returns isolated history
	getReq := httptest.NewRequest(http.MethodGet, "/v1/sessions/mc-ops", nil)
	getReq.SetPathValue("key", "mc-ops")
	getRR := httptest.NewRecorder()
	srv.handleGetSession(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET session, got %d", getRR.Code)
	}
	var detail SessionDetailResponse
	if err := json.Unmarshal(getRR.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Title != "Ops Debugging" || len(detail.Messages) < 2 {
		t.Fatalf("unexpected detail: title=%q msgs=%d", detail.Title, len(detail.Messages))
	}

	// 5. PATCH /v1/sessions/{key} renames cleanly
	renBody, _ := json.Marshal(RenameSessionRequest{Title: "Ops Postmortem"})
	renReq := httptest.NewRequest(http.MethodPatch, "/v1/sessions/mc-ops", bytes.NewReader(renBody))
	renReq.SetPathValue("key", "mc-ops")
	renRR := httptest.NewRecorder()
	srv.handleRenameSession(renRR, renReq)
	if renRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH session, got %d: %s", renRR.Code, renRR.Body.String())
	}
	var renamed session.SessionInfo
	_ = json.Unmarshal(renRR.Body.Bytes(), &renamed)
	if renamed.Title != "Ops Postmortem" {
		t.Fatalf("expected renamed title Ops Postmortem, got %q", renamed.Title)
	}

	// 6. DELETE /v1/sessions/{key} removes session from memory and disk
	delReq := httptest.NewRequest(http.MethodDelete, "/v1/sessions/mc-ops", nil)
	delReq.SetPathValue("key", "mc-ops")
	delRR := httptest.NewRecorder()
	srv.handleDeleteSession(delRR, delReq)
	if delRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE session, got %d", delRR.Code)
	}
	getAfterDel := httptest.NewRequest(http.MethodGet, "/v1/sessions/mc-ops", nil)
	getAfterDel.SetPathValue("key", "mc-ops")
	getAfterDelRR := httptest.NewRecorder()
	srv.handleGetSession(getAfterDelRR, getAfterDel)
	if getAfterDelRR.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after deleting session, got %d", getAfterDelRR.Code)
	}
}
