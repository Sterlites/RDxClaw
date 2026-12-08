package api

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ichannels "github.com/Sterlites/RDxClaw/internal/channels"
	"github.com/Sterlites/RDxClaw/pkg/agent"
	"github.com/Sterlites/RDxClaw/pkg/bus"
	"github.com/Sterlites/RDxClaw/pkg/business"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/mcp"
	"github.com/Sterlites/RDxClaw/pkg/memory"
	"github.com/Sterlites/RDxClaw/pkg/skills"
	"github.com/Sterlites/RDxClaw/pkg/tools"
	"github.com/Sterlites/RDxClaw/pkg/triggers"
)

//go:embed web/*
var embeddedWebFS embed.FS

type Server struct {
	agentLoop       *agent.AgentLoop
	msgBus          *bus.MessageBus
	loader          *skills.SkillsLoader
	config          ServerConfig
	startedAt       time.Time
	version         string
	events          []ActivityEvent
	eventsMu        sync.RWMutex
	workspace       string
	clients         map[chan string]bool
	clientsMu       sync.Mutex
	httpRequests    atomic.Uint64
	pairingStore    *ichannels.PairingStore
	channelStatusFn func() []ichannels.ChannelStatus
	subsysOnce      sync.Once
	episodicStore   *memory.EpisodicStore
	skillFitness    *memory.SkillFitnessLedger
	verifier        *business.Verifier
	roiLedger       *business.ROILedger
	webhookTool     *tools.EnterpriseWebhookTool
	triggerMgr      *triggers.Manager
}

type sseEnvelope struct {
	Type string      `json:"type"`
	Data interface{} `json:"data"`
}

var sseBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 512))
	},
}

// ServerConfig holds configuration for the API server.
type ServerConfig struct {
	Host        string
	Port        int
	APIKey      string
	RateLimit   int // requests per minute (0 = unlimited)
	CORSOrigins []string
	Triggers    []config.TriggerConfig
}

// NewServer creates a new API server instance.
func NewServer(agentLoop *agent.AgentLoop, msgBus *bus.MessageBus, loader *skills.SkillsLoader, workspace string, cfg ServerConfig) *Server {
	s := &Server{
		agentLoop: agentLoop,
		msgBus:    msgBus,
		loader:    loader,
		workspace: workspace,
		config:    cfg,
		startedAt: time.Now(),
		version:   "1.0.0",
		events:    make([]ActivityEvent, 0),
		clients:   make(map[chan string]bool),
	}
	s.recordEvent("system", "success", "RDxClaw Mission Control initialized")
	s.triggerMgr = triggers.NewManager(cfg.Triggers, triggers.Options{
		ServerAPIKey: cfg.APIKey,
		Runner: func(ctx context.Context, sessionKey, channel, chatID, prompt string) (string, error) {
			if s.agentLoop == nil {
				return "", fmt.Errorf("agent loop unavailable")
			}
			return s.agentLoop.ProcessDirectWithChannel(ctx, prompt, sessionKey, channel, chatID)
		},
		SessionRegistrar: func(sessionKey, title string) error {
			if s.agentLoop == nil || s.agentLoop.GetSessionManager() == nil {
				return nil
			}
			_, err := s.agentLoop.GetSessionManager().CreateSession(sessionKey, title)
			return err
		},
		Observer: func(run triggers.TriggerRun) {
			statusType := "info"
			if run.Status == "completed" {
				statusType = "success"
			} else if run.Status == "failed" {
				statusType = "error"
			}
			s.recordEvent("trigger", statusType, fmt.Sprintf("Hook %s -> %s (session %s)", run.TriggerID, run.Status, run.SessionKey))
			s.broadcast("TRIGGER_EVENT", run)
		},
	})
	return s
}

func (s *Server) recordEvent(source, eventType, message string) {
	event := ActivityEvent{
		Timestamp: time.Now(),
		Source:    source,
		Type:      eventType,
		Message:   message,
	}

	s.eventsMu.Lock()
	// Keep only the last 50 events without leaking backing-array memory.
	if len(s.events) >= 50 {
		copy(s.events, s.events[1:])
		s.events[len(s.events)-1] = event
	} else {
		s.events = append(s.events, event)
	}
	s.eventsMu.Unlock()

	// SSE Broadcast (invoked outside eventsMu to prevent nested lock contention)
	s.broadcast("activity", event)
}

func (s *Server) broadcast(eventType string, data interface{}) {
	// Fast-path: skip JSON marshaling entirely when no SSE clients are connected.
	s.clientsMu.Lock()
	if len(s.clients) == 0 {
		s.clientsMu.Unlock()
		return
	}
	s.clientsMu.Unlock()

	buf := sseBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	buf.WriteString("event: ")
	buf.WriteString(eventType)
	buf.WriteString("\ndata: ")

	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(sseEnvelope{Type: eventType, Data: data}); err != nil {
		sseBufPool.Put(buf)
		slog.Error("failed to marshal broadcast payload", "error", err)
		return
	}
	// json.Encoder appends one trailing newline; SSE requires a blank line terminator.
	buf.WriteByte('\n')
	msg := buf.String()

	if buf.Cap() <= 32*1024 {
		sseBufPool.Put(buf)
	}

	s.clientsMu.Lock()
	for client := range s.clients {
		select {
		case client <- msg:
		default:
			// Client channel full, skip
		}
	}
	s.clientsMu.Unlock()
}

// Start starts the API server (blocking).
func (s *Server) Start() error {
	mux := http.NewServeMux()

	// Embed Frontend Web UI
	webContent, err := fs.Sub(embeddedWebFS, "web")
	if err != nil {
		return fmt.Errorf("failed to prepare embedded web fs: %v", err)
	}

	// Serve static files from the embedded FS.
	// The pattern "GET /" acts as a catch-all for GET requests not matched by other routes.

	// Serve static files from the embedded FS.
	fileServer := http.FileServer(http.FS(webContent))

	// Specific handler for root to ensure index.html is served correctly without redirect loops
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		index, err := fs.ReadFile(webContent, "index.html")
		if err != nil {
			slog.Error("failed to read index.html", "error", err)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := w.Write(index); err != nil {
			slog.Error("failed to write response", "error", err)
		}
	})

	// Serve other static files (css, js, etc.)
	mux.Handle("GET /", fileServer)

	// Register routes
	mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletion)
	mux.HandleFunc("POST /v1/skills/{skill}/execute", s.handleSkillExecute)
	mux.HandleFunc("POST /v1/webhooks/", s.handleWebhook) // catch-all for webhook paths
	mux.HandleFunc("POST /v1/hooks/{trigger_id}", s.handleInboundHook)
	mux.HandleFunc("GET /v1/hooks", s.handleListHooks)
	mux.HandleFunc("GET /v1/mcp", s.handleMCPStatus)
	mux.HandleFunc("GET /v1/status", s.handleStatus)
	mux.HandleFunc("GET /v1/skills", s.handleListSkills)
	mux.HandleFunc("GET /v1/agents", s.handleListAgents)
	mux.HandleFunc("DELETE /v1/agents/{id}", s.handleKillAgent)
	mux.HandleFunc("GET /v1/files", s.handleListFiles)
	mux.HandleFunc("GET /v1/files/content", s.handleGetFileContent)
	mux.HandleFunc("POST /v1/files/save", s.handleUpdateFileContent)
	mux.HandleFunc("GET /v1/sessions", s.handleListSessions)
	mux.HandleFunc("POST /v1/sessions", s.handleCreateSession)
	mux.HandleFunc("GET /v1/sessions/{key}", s.handleGetSession)
	mux.HandleFunc("PATCH /v1/sessions/{key}", s.handleRenameSession)
	mux.HandleFunc("DELETE /v1/sessions/{key}", s.handleDeleteSession)
	mux.HandleFunc("POST /v1/sessions/resume", s.handleResumeSession)
	mux.HandleFunc("GET /v1/config/recovery", s.handleGetRecoveryConfig)
	mux.HandleFunc("POST /v1/config/recovery", s.handleUpdateRecoveryConfig)
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /ready", s.handleHealth)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /v1/events", s.handleEvents)
	mux.HandleFunc("GET /v1/channels", s.handleChannelsStatus)
	mux.HandleFunc("POST /v1/pairing/{code}/approve", s.handleApprovePairing)
	mux.HandleFunc("POST /v1/pairing/{code}/reject", s.handleRejectPairing)
	s.registerBusinessAndMemoryRoutes(mux)

	// Apply middleware stack
	var handler http.Handler = mux
	handler = s.metricsMiddleware(handler)
	handler = LoggingMiddleware(handler)

	if s.config.RateLimit > 0 {
		limiter := NewRateLimiter(s.config.RateLimit, time.Minute)
		handler = RateLimitMiddleware(limiter, handler)
	}

	if len(s.config.CORSOrigins) > 0 {
		handler = CORSMiddleware(s.config.CORSOrigins, handler)
	}

	handler = AuthMiddleware(s.config.APIKey, handler)

	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)
	slog.Info("API server starting", "addr", addr)

	// Start status broadcaster
	go s.statusBroadcaster()

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       24 * time.Hour,
		WriteTimeout:      24 * time.Hour,
		IdleTimeout:       120 * time.Second,
	}

	return srv.ListenAndServe()
}

// --- Handlers ---

func (s *Server) handleChatCompletion(w http.ResponseWriter, r *http.Request) {
	var req ChatCompletionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	if len(req.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "messages array is required and must not be empty")
		return
	}

	// Extract the last user message
	var userContent string
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			userContent = req.Messages[i].Content
			break
		}
	}

	if userContent == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "at least one user message is required")
		return
	}

	// Generate session key
	sessionKey := req.SessionKey
	if sessionKey == "" {
		sessionKey = fmt.Sprintf("api-%d", time.Now().UnixNano())
	}

	channel := req.Channel
	if channel == "" {
		channel = "api"
	}

	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Hour)
	defer cancel()

	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming_unsupported", "streaming unsupported")
			return
		}

		sendChunk := func(content string) {
			chunk := ChatCompletionResponse{
				ID:      fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
				Object:  "chat.completion.chunk",
				Created: time.Now().Unix(),
				Model:   req.Model,
				Choices: []ChatCompletionChoice{
					{
						Index:   0,
						Message: ChatMessage{Role: "assistant", Content: content},
					},
				},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", string(data))
			flusher.Flush()
		}

		_, err := s.agentLoop.ProcessStreamWithChannel(ctx, userContent, sessionKey, channel, "api", sendChunk)
		if err != nil {
			s.recordEvent("agent", "error", fmt.Sprintf("Chat error: %v", err))
			chunk := ChatCompletionResponse{
				ID:      fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
				Object:  "chat.completion.chunk",
				Created: time.Now().Unix(),
				Model:   req.Model,
				Choices: []ChatCompletionChoice{
					{
						Index:        0,
						Message:      ChatMessage{Role: "assistant", Content: fmt.Sprintf("Error: %v", err)},
						FinishReason: "error",
					},
				},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", string(data))
		} else {
			// Final chunk for streaming: usually empty content with stop reason
			chunk := ChatCompletionResponse{
				ID:      fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
				Object:  "chat.completion.chunk",
				Created: time.Now().Unix(),
				Model:   req.Model,
				Choices: []ChatCompletionChoice{
					{
						Index:        0,
						Message:      ChatMessage{Role: "assistant", Content: ""},
						FinishReason: "stop",
					},
				},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", string(data))
			flusher.Flush()
		}

		fmt.Fprintf(w, "data: [DONE]\n\n")
		flusher.Flush()
		return
	}

	response, err := s.agentLoop.ProcessDirectWithChannel(ctx, userContent, sessionKey, channel, "api")
	if err != nil {
		s.recordEvent("agent", "error", fmt.Sprintf("Chat error: %v", err))
		writeError(w, http.StatusInternalServerError, "processing_error", err.Error())
		return
	}

	s.recordEvent("agent", "info", "Processed user request")

	writeJSON(w, http.StatusOK, ChatCompletionResponse{
		ID:      fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   req.Model,
		Choices: []ChatCompletionChoice{
			{
				Index:        0,
				Message:      ChatMessage{Role: "assistant", Content: response},
				FinishReason: "stop",
			},
		},
	})
}

func (s *Server) handleSkillExecute(w http.ResponseWriter, r *http.Request) {
	skillName := r.PathValue("skill")
	if skillName == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "skill name is required")
		return
	}

	var req SkillExecuteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	// Load the skill to verify it exists
	_, found := s.loader.LoadSkill(skillName)
	if !found {
		writeError(w, http.StatusNotFound, "skill_not_found", fmt.Sprintf("skill '%s' not found", skillName))
		return
	}

	// Build the prompt with skill context
	prompt := fmt.Sprintf("[Using skill: %s]\n\n%s", skillName, req.Input)

	sessionKey := req.SessionKey
	if sessionKey == "" {
		sessionKey = fmt.Sprintf("skill-%s-%d", skillName, time.Now().UnixNano())
	}

	startTime := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Hour)
	defer cancel()

	response, err := s.agentLoop.ProcessDirectWithChannel(ctx, prompt, sessionKey, "api", "api")
	duration := time.Since(startTime).Milliseconds()

	if err != nil {
		s.recordEvent("skill", "error", fmt.Sprintf("Skill %s failed: %v", skillName, err))
		writeJSON(w, http.StatusOK, SkillExecuteResponse{
			SkillName: skillName,
			Duration:  duration,
			Error:     err.Error(),
		})
		return
	}

	s.recordEvent("skill", "success", fmt.Sprintf("Executed skill: %s", skillName))
	writeJSON(w, http.StatusOK, SkillExecuteResponse{
		SkillName: skillName,
		Result:    response,
		Duration:  duration,
	})
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	// Extract the webhook path (everything after /v1/webhooks/)
	webhookPath := strings.TrimPrefix(r.URL.Path, "/v1/webhooks")

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "failed to read request body")
		return
	}
	defer r.Body.Close()

	// Parse body as JSON
	var bodyMap map[string]interface{}
	_ = json.Unmarshal(body, &bodyMap)

	// Extract headers
	headers := make(map[string]string)
	for key, values := range r.Header {
		if len(values) > 0 {
			headers[key] = values[0]
		}
	}

	event := WebhookEvent{
		Path:      webhookPath,
		Headers:   headers,
		Body:      bodyMap,
		RawBody:   string(body),
		Timestamp: time.Now().UnixMilli(),
	}

	// Publish to message bus as an inbound message so the agent processes it
	eventJSON, _ := json.Marshal(event)
	s.msgBus.PublishInbound(bus.InboundMessage{
		Channel:    "webhook",
		SenderID:   "webhook",
		ChatID:     webhookPath,
		Content:    fmt.Sprintf("[Webhook received on %s]\n\n%s", webhookPath, string(eventJSON)),
		SessionKey: fmt.Sprintf("webhook-%s", webhookPath),
	})

	s.recordEvent("api", "info", fmt.Sprintf("Webhook received: %s", webhookPath))

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"received": true,
		"path":     webhookPath,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	startupInfo := s.agentLoop.GetStartupInfo()
	toolsInfo := startupInfo["tools"].(map[string]interface{})
	skillsInfo := startupInfo["skills"].(map[string]interface{})

	allSkills := s.loader.ListSkills()
	skillNames := make([]string, len(allSkills))
	for i, skill := range allSkills {
		skillNames[i] = skill.Name
	}

	s.eventsMu.RLock()
	recentEvents := make([]ActivityEvent, len(s.events))
	copy(recentEvents, s.events)
	s.eventsMu.RUnlock()

	// Reverse events for display (newest first)
	for i, j := 0, len(recentEvents)-1; i < j; i, j = i+1, j-1 {
		recentEvents[i], recentEvents[j] = recentEvents[j], recentEvents[i]
	}

	activeCount := 0
	if manager := s.agentLoop.GetSwarmManager(); manager != nil {
		activeCount = manager.CountRunning()
	}

	// Add 1 for the Primary Agent if the loop is running
	if s.agentLoop.IsRunning() {
		activeCount++
	}

	modelName := "Default"
	if m, ok := startupInfo["model"].(string); ok {
		modelName = m
	}

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	memUsage := fmt.Sprintf("%.2f MB", float64(m.Alloc)/1024/1024)
	numThreads, _ := runtime.ThreadCreateProfile(nil)

	// Get Telemetry
	sessionKey := r.URL.Query().Get("session_key")
	last, sessAvg, overallAvg := s.agentLoop.GetTelemetry(sessionKey)

	writeJSON(w, http.StatusOK, StatusResponse{
		Status:    "ok",
		Version:   s.version,
		Uptime:    time.Since(s.startedAt).Round(time.Second).String(),
		StartedAt: s.startedAt,
		Agent: AgentStatus{
			Model:       modelName,
			ToolsLoaded: toolsInfo["count"].(int),
		},
		Skills: SkillsStatus{
			Total:     skillsInfo["total"].(int),
			Available: skillsInfo["available"].(int),
			Names:     skillNames,
		},
		ActiveAgents: activeCount,
		RecentEvents: recentEvents,
		System: SystemStats{
			MemoryUsage: memUsage,
			CPULoad:     0.5, // Mock value as real CPU load requires external libs/syscalls
			Goroutines:  runtime.NumGoroutine(),
			Threads:     numThreads,
			HeapObjects: m.HeapObjects,
		},
		Workspace: s.getWorkspaceStats(),
		Telemetry: &TelemetryInfo{
			LastResponse:    last,
			SessionAverages: sessAvg,
			OverallAverages: overallAvg,
		},
		Routing: s.agentLoop.GetProviderRoutingSnapshot(),
	})
}

func (s *Server) getWorkspaceStats() WorkspaceStats {
	var totalSize int64
	var count int

	_ = filepath.Walk(s.workspace, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		count++
		totalSize += info.Size()
		return nil
	})

	sizeStr := fmt.Sprintf("%.2f MB", float64(totalSize)/1024/1024)
	if totalSize < 1024*1024 {
		sizeStr = fmt.Sprintf("%.2f KB", float64(totalSize)/1024)
	}

	return WorkspaceStats{
		TotalFiles: count,
		Size:       sizeStr,
	}
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	allSkills := s.loader.ListSkills()
	items := make([]SkillListItem, len(allSkills))
	for i, skill := range allSkills {
		item := SkillListItem{
			Name:         skill.Name,
			Description:  skill.Description,
			Source:       skill.Source,
			Capabilities: skill.Capabilities,
		}
		if fit, ok := s.skillFitness.Get(skill.Name); ok {
			item.FitnessScore = fit.FitnessScore
			item.Invocations = fit.Invocations
			item.AvgLatencyMs = fit.AvgLatencyMs
		}
		items[i] = item
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"skills": items,
		"total":  len(items),
	})
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	manager := s.agentLoop.GetSwarmManager()
	if manager == nil {
		writeError(w, http.StatusServiceUnavailable, "swarm_unavailable", "swarm manager not initialized")
		return
	}

	agents := manager.ListAgents()

	// Prepend Primary Agent if loop is running
	if s.agentLoop.IsRunning() {
		primaryAgent := map[string]interface{}{
			"id":             "CORE_0000",
			"task":           "RDxClaw Kernel Process",
			"label":          "PrimaryAgent",
			"status":         "RUNNING",
			"created":        s.startedAt.UnixMilli(),
			"origin_channel": "system",
			"is_primary":     true,
		}

		// Convert existing agents to []interface{} to easily prepend
		var combined []interface{}
		combined = append(combined, primaryAgent)
		for _, a := range agents {
			combined = append(combined, a)
		}

		writeJSON(w, http.StatusOK, map[string]interface{}{
			"agents": combined,
			"count":  len(combined),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"agents": agents,
		"count":  len(agents),
	})
}

func (s *Server) handleKillAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "agent id is required")
		return
	}

	manager := s.agentLoop.GetSwarmManager()
	if manager == nil {
		writeError(w, http.StatusServiceUnavailable, "swarm_unavailable", "swarm manager not initialized")
		return
	}

	err := manager.KillAgent(id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeError(w, http.StatusNotFound, "agent_not_found", err.Error())
		} else {
			writeError(w, http.StatusBadRequest, "kill_failed", err.Error())
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Agent %s killed", id),
	})
}

func (s *Server) handleGetFileContent(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "path is required")
		return
	}

	// Security: Strictly validate path stays inside workspace (blocks sibling-prefix and symlink escapes)
	cleanPath, err := validateWorkspacePath(s.workspace, path)
	if err != nil {
		writeError(w, http.StatusForbidden, "access_denied", "path is outside allowed documentation directories")
		return
	}

	content, err := os.ReadFile(cleanPath) // #nosec G304
	if err != nil {
		writeError(w, http.StatusNotFound, "file_not_found", fmt.Sprintf("failed to read file: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, FileContentResponse{
		Name:    filepath.Base(cleanPath),
		Path:    cleanPath,
		Content: string(content),
	})
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	var files []FileListItem

	err := filepath.Walk(s.workspace, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}

		// Include markdown files for the documentation explorer
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".md") {
			return nil
		}

		relPath, err := filepath.Rel(s.workspace, path)
		if err != nil {
			return nil
		}

		files = append(files, FileListItem{
			Name:    info.Name(),
			Path:    path,
			RelPath: relPath,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
		return nil
	})

	if err != nil {
		writeError(w, http.StatusInternalServerError, "walk_error", fmt.Sprintf("Failed to list files: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"files": files,
		"count": len(files),
	})
}

func (s *Server) handleUpdateFileContent(w http.ResponseWriter, r *http.Request) {
	var req UpdateFileRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_payload", "Failed to decode request body")
		return
	}

	if req.Path == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "path is required")
		return
	}

	// Security: Strictly validate path stays inside workspace (blocks sibling-prefix and symlink escapes)
	cleanPath, err := validateWorkspacePath(s.workspace, req.Path)
	if err != nil {
		writeError(w, http.StatusForbidden, "access_denied", "Access to this path is restricted")
		return
	}

	// Write content to file
	err = os.WriteFile(cleanPath, []byte(req.Content), 0600) // #nosec G304
	if err != nil {
		writeError(w, http.StatusInternalServerError, "write_error", fmt.Sprintf("Failed to save file: %v", err))
		return
	}

	s.recordEvent("docs", "info", fmt.Sprintf("Updated file: %s", filepath.Base(cleanPath)))
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
}

func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.httpRequests.Add(1)
		next.ServeHTTP(w, r)
	})
}

// handleHealthz returns structured diagnostic liveness/readiness health checks.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	checks := make(map[string]string, 4)
	status := "ok"
	code := http.StatusOK

	if s.workspace != "" {
		if info, err := os.Stat(s.workspace); err == nil && info.IsDir() {
			checks["workspace"] = "ok"
		} else {
			checks["workspace"] = "degraded"
			status = "degraded"
			code = http.StatusServiceUnavailable
		}
	} else {
		checks["workspace"] = "unconfigured"
	}

	if s.agentLoop != nil {
		if s.agentLoop.IsRunning() {
			checks["agent_loop"] = "running"
		} else {
			checks["agent_loop"] = "idle"
		}
		if s.agentLoop.GetSwarmManager() != nil {
			checks["swarm_manager"] = "ok"
		}
		if s.agentLoop.GetSessionManager() != nil {
			checks["session_manager"] = "ok"
		}
	} else {
		checks["agent_loop"] = "uninitialized"
	}

	writeJSON(w, code, map[string]interface{}{
		"status":  status,
		"version": s.version,
		"uptime":  time.Since(s.startedAt).Round(time.Second).String(),
		"checks":  checks,
	})
}

// handleMetrics exposes zero-dependency Prometheus text-format runtime and operational metrics.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	s.clientsMu.Lock()
	sseClients := len(s.clients)
	s.clientsMu.Unlock()

	runningAgents := 0
	totalAgents := 0
	totalSessions := 0
	if s.agentLoop != nil {
		if sm := s.agentLoop.GetSwarmManager(); sm != nil {
			runningAgents = sm.CountRunning()
			totalAgents = len(sm.ListAgents())
		}
		if sess := s.agentLoop.GetSessionManager(); sess != nil {
			totalSessions = len(sess.ListSessions())
		}
	}

	uptimeSec := time.Since(s.startedAt).Seconds()
	httpReqs := s.httpRequests.Load()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w,
		"# HELP rdxclaw_uptime_seconds Server uptime in seconds.\n"+
			"# TYPE rdxclaw_uptime_seconds gauge\n"+
			"rdxclaw_uptime_seconds %.3f\n"+
			"# HELP rdxclaw_memory_alloc_bytes Current heap memory allocated in bytes.\n"+
			"# TYPE rdxclaw_memory_alloc_bytes gauge\n"+
			"rdxclaw_memory_alloc_bytes %d\n"+
			"# HELP rdxclaw_memory_sys_bytes Total memory obtained from OS in bytes.\n"+
			"# TYPE rdxclaw_memory_sys_bytes gauge\n"+
			"rdxclaw_memory_sys_bytes %d\n"+
			"# HELP rdxclaw_heap_objects Number of allocated heap objects.\n"+
			"# TYPE rdxclaw_heap_objects gauge\n"+
			"rdxclaw_heap_objects %d\n"+
			"# HELP rdxclaw_goroutines Current number of goroutines.\n"+
			"# TYPE rdxclaw_goroutines gauge\n"+
			"rdxclaw_goroutines %d\n"+
			"# HELP rdxclaw_gc_runs_total Total completed GC cycles.\n"+
			"# TYPE rdxclaw_gc_runs_total counter\n"+
			"rdxclaw_gc_runs_total %d\n"+
			"# HELP rdxclaw_http_requests_total Total HTTP requests served.\n"+
			"# TYPE rdxclaw_http_requests_total counter\n"+
			"rdxclaw_http_requests_total %d\n"+
			"# HELP rdxclaw_sse_clients_connected Currently connected SSE clients.\n"+
			"# TYPE rdxclaw_sse_clients_connected gauge\n"+
			"rdxclaw_sse_clients_connected %d\n"+
			"# HELP rdxclaw_swarm_agents_running Currently running swarm agents.\n"+
			"# TYPE rdxclaw_swarm_agents_running gauge\n"+
			"rdxclaw_swarm_agents_running %d\n"+
			"# HELP rdxclaw_swarm_agents_total Total tracked swarm agents.\n"+
			"# TYPE rdxclaw_swarm_agents_total gauge\n"+
			"rdxclaw_swarm_agents_total %d\n"+
			"# HELP rdxclaw_sessions_total Total active/stored sessions.\n"+
			"# TYPE rdxclaw_sessions_total gauge\n"+
			"rdxclaw_sessions_total %d\n",
		uptimeSec, m.Alloc, m.Sys, m.HeapObjects, runtime.NumGoroutine(),
		m.NumGC, httpReqs, sseClients, runningAgents, totalAgents, totalSessions,
	)
}

// validateWorkspacePath strictly verifies that reqPath resolves inside workspace,
// preventing sibling-directory prefix bypasses (e.g. /workspace-evil) and symlink escapes.
func validateWorkspacePath(workspace, reqPath string) (string, error) {
	if workspace == "" || reqPath == "" {
		return "", fmt.Errorf("workspace and path are required")
	}

	absWorkspace, err := filepath.Abs(workspace)
	if err != nil {
		return "", fmt.Errorf("failed to resolve workspace: %w", err)
	}

	var absPath string
	if filepath.IsAbs(reqPath) {
		absPath = filepath.Clean(reqPath)
	} else {
		absPath, err = filepath.Abs(filepath.Join(absWorkspace, reqPath))
		if err != nil {
			return "", fmt.Errorf("failed to resolve path: %w", err)
		}
	}

	isWithin := func(candidate, root string) bool {
		rel, rErr := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
		return rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}

	if !isWithin(absPath, absWorkspace) {
		return "", fmt.Errorf("path is outside workspace")
	}

	workspaceReal := absWorkspace
	if resolved, err := filepath.EvalSymlinks(absWorkspace); err == nil {
		workspaceReal = resolved
	}

	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		if !isWithin(resolved, workspaceReal) {
			return "", fmt.Errorf("symlink resolves outside workspace")
		}
		return resolved, nil
	} else if os.IsNotExist(err) {
		// Walk up to the nearest existing ancestor and verify it stays inside workspaceReal.
		for cur := filepath.Dir(absPath); ; cur = filepath.Dir(cur) {
			if ancestor, aErr := filepath.EvalSymlinks(cur); aErr == nil {
				if !isWithin(ancestor, workspaceReal) {
					return "", fmt.Errorf("parent symlink resolves outside workspace")
				}
				break
			} else if !os.IsNotExist(aErr) {
				return "", aErr
			}
			if filepath.Dir(cur) == cur {
				return "", fmt.Errorf("path ancestor not found")
			}
		}
		return absPath, nil
	} else {
		return "", err
	}
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sm := s.agentLoop.GetSessionManager()
	if sm == nil {
		writeError(w, http.StatusServiceUnavailable, "session_manager_unavailable", "session manager not initialized")
		return
	}

	sessions := sm.ListSessions()
	writeJSON(w, http.StatusOK, SessionListResponse{
		Sessions: sessions,
		Count:    len(sessions),
	})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	sm := s.agentLoop.GetSessionManager()
	if sm == nil {
		writeError(w, http.StatusServiceUnavailable, "session_manager_unavailable", "session manager not initialized")
		return
	}
	var req CreateSessionRequest
	if r.Body != nil {
		_ = decodeJSON(r, &req)
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		key = fmt.Sprintf("mc-%d", time.Now().UnixMilli())
	}
	info, err := sm.CreateSession(key, req.Title)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_session_key", err.Error())
		return
	}
	s.recordEvent("session", "info", fmt.Sprintf("Created chat session: %s", info.Key))
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	sm := s.agentLoop.GetSessionManager()
	if sm == nil {
		writeError(w, http.StatusServiceUnavailable, "session_manager_unavailable", "session manager not initialized")
		return
	}
	key := strings.TrimSpace(r.PathValue("key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "session key is required")
		return
	}
	sess, ok := sm.GetSession(key)
	if !ok {
		writeError(w, http.StatusNotFound, "session_not_found", "session not found")
		return
	}
	writeJSON(w, http.StatusOK, SessionDetailResponse{
		Key:      sess.Key,
		Title:    sess.Title,
		Summary:  sess.Summary,
		Created:  sess.Created,
		Updated:  sess.Updated,
		Messages: sess.Messages,
	})
}

func (s *Server) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	sm := s.agentLoop.GetSessionManager()
	if sm == nil {
		writeError(w, http.StatusServiceUnavailable, "session_manager_unavailable", "session manager not initialized")
		return
	}
	key := strings.TrimSpace(r.PathValue("key"))
	var req RenameSessionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	info, err := sm.RenameSession(key, req.Title)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "session_not_found", "session not found")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_session_key", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	sm := s.agentLoop.GetSessionManager()
	if sm == nil {
		writeError(w, http.StatusServiceUnavailable, "session_manager_unavailable", "session manager not initialized")
		return
	}
	key := strings.TrimSpace(r.PathValue("key"))
	if err := sm.DeleteSession(key); err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "session_not_found", "session not found")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_session_key", err.Error())
		return
	}
	s.recordEvent("session", "info", fmt.Sprintf("Deleted chat session: %s", key))
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"deleted": true,
		"key":     key,
	})
}

func (s *Server) handleResumeSession(w http.ResponseWriter, r *http.Request) {
	var req ResumeSessionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	if req.SessionKey == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "session_key is required")
		return
	}

	// Use a non-request context for the background execution
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	// Don't defer cancel() here as we want the goroutine to finish

	// Parse origin channel from session key if possible
	channel := "api"
	chatID := "api"
	if idx := strings.Index(req.SessionKey, ":"); idx > 0 {
		channel = req.SessionKey[:idx]
		chatID = req.SessionKey[idx+1:]
	}

	s.recordEvent("agent", "info", fmt.Sprintf("Resuming session: %s", req.SessionKey))

	// Resuming is just calling ProcessDirect with an empty user message.
	go func() {
		defer cancel() // Cancel when the goroutine finishes
		_, err := s.agentLoop.ProcessDirectWithChannel(ctx, "", req.SessionKey, channel, chatID)
		if err != nil {
			s.recordEvent("agent", "error", fmt.Sprintf("Resume error: %v", err))
		} else {
			s.recordEvent("agent", "success", fmt.Sprintf("Session %s completed after resume", req.SessionKey))
		}
	}()

	writeJSON(w, http.StatusAccepted, map[string]interface{}{
		"success": true,
		"message": "Resume triggered in background",
	})
}

func (s *Server) handleGetRecoveryConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, RecoveryConfig{
		AutoResume: true,
	})
}

func (s *Server) handleUpdateRecoveryConfig(w http.ResponseWriter, r *http.Request) {
	var req RecoveryConfig
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	s.recordEvent("system", "info", fmt.Sprintf("Updated recovery config: AutoResume=%v", req.AutoResume))
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	clientChan := make(chan string, 20)
	s.clientsMu.Lock()
	s.clients[clientChan] = true
	s.clientsMu.Unlock()

	defer func() {
		s.clientsMu.Lock()
		delete(s.clients, clientChan)
		s.clientsMu.Unlock()
	}()

	// Keep alive ticker
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	// Send initial message to establish connection
	fmt.Fprintf(w, "event: connected\ndata: {\"timestamp\":%d}\n\n", time.Now().UnixMilli())
	flusher.Flush()

	ctx := r.Context()
	for {
		select {
		case msg := <-clientChan:
			fmt.Fprint(w, msg)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, ": keep-alive\n\n")
			flusher.Flush()
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) statusBroadcaster() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		// Only broadcast if there are active clients
		s.clientsMu.Lock()
		hasClients := len(s.clients) > 0
		s.clientsMu.Unlock()

		if !hasClients {
			continue
		}

		// Re-use logic from handleStatus but simplified for broadcast
		startupInfo := s.agentLoop.GetStartupInfo()

		allSkills := s.loader.ListSkills()
		skillNames := make([]string, len(allSkills))
		for i, skill := range allSkills {
			skillNames[i] = skill.Name
		}

		activeCount := 0
		if manager := s.agentLoop.GetSwarmManager(); manager != nil {
			activeCount = manager.CountRunning()
		}
		if s.agentLoop.IsRunning() {
			activeCount++
		}

		modelName := "Default"
		if m, ok := startupInfo["model"].(string); ok {
			modelName = m
		}

		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		memUsage := fmt.Sprintf("%.2f MB", float64(m.Alloc)/1024/1024)
		numThreads, _ := runtime.ThreadCreateProfile(nil)

		status := StatusResponse{
			Status:    "ok",
			Version:   s.version,
			Uptime:    time.Since(s.startedAt).Round(time.Second).String(),
			StartedAt: s.startedAt,
			Agent: AgentStatus{
				Model:       modelName,
				ToolsLoaded: startupInfo["tools"].(map[string]interface{})["count"].(int),
			},
			Skills: SkillsStatus{
				Total:     len(allSkills),
				Available: len(allSkills),
				Names:     skillNames,
			},
			ActiveAgents: activeCount,
			RecentEvents: []ActivityEvent{}, // Avoid sending huge history in broadcast
			System: SystemStats{
				MemoryUsage: memUsage,
				CPULoad:     0.5,
				Goroutines:  runtime.NumGoroutine(),
				Threads:     numThreads,
				HeapObjects: m.HeapObjects,
			},
			Workspace: s.getWorkspaceStats(),
		}

		// Include telemetry so the dashboard latency panel updates in real-time via SSE
		last, sessAvg, overallAvg := s.agentLoop.GetTelemetry("")
		status.Telemetry = &TelemetryInfo{
			LastResponse:    last,
			SessionAverages: sessAvg,
			OverallAverages: overallAvg,
		}

		s.broadcast("status", status)
	}
}

// --- Helpers ---

func decodeJSON(r *http.Request, v interface{}) error {
	if r.Body == nil {
		return fmt.Errorf("request body is empty")
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	return decoder.Decode(v)
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("failed to encode json response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorResponse{
		Error: ErrorDetail{
			Message: message,
			Type:    "api_error",
			Code:    code,
		},
	})
}

// SetPairingStore attaches a PairingStore for Mission Control pairing management.
func (s *Server) SetPairingStore(store *ichannels.PairingStore) {
	s.pairingStore = store
}

// SetChannelStatusProvider attaches a callback returning live Telegram/WhatsApp channel statuses.
func (s *Server) SetChannelStatusProvider(fn func() []ichannels.ChannelStatus) {
	s.channelStatusFn = fn
}

func (s *Server) getPairingStore() *ichannels.PairingStore {
	if s.pairingStore != nil {
		return s.pairingStore
	}
	if s.workspace != "" {
		return ichannels.NewPairingStore(filepath.Join(filepath.Dir(s.workspace), "pairing.json"))
	}
	return ichannels.NewPairingStore("")
}

func (s *Server) handleChannelsStatus(w http.ResponseWriter, r *http.Request) {
	var statuses []ichannels.ChannelStatus
	if s.channelStatusFn != nil {
		statuses = s.channelStatusFn()
	} else {
		now := time.Now()
		statuses = []ichannels.ChannelStatus{
			{Name: "telegram", Enabled: false, Connected: false, Details: "configure via rdxclaw onboard", UpdatedAt: now},
			{Name: "whatsapp", Enabled: false, Connected: false, Details: "configure via rdxclaw onboard", UpdatedAt: now},
		}
	}

	pending := s.getPairingStore().ListPending()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"channels":         statuses,
		"pending_pairings": pending,
	})
}

func (s *Server) handleApprovePairing(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if code == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "pairing code is required")
		return
	}

	req, err := s.getPairingStore().Approve(code)
	if err != nil {
		writeError(w, http.StatusNotFound, "pairing_not_found", err.Error())
		return
	}

	s.recordEvent("security", "success", fmt.Sprintf("Approved %s pairing for %s", req.Channel, req.SenderID))
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"approved": true,
		"request":  req,
	})
}

func (s *Server) handleRejectPairing(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if code == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "pairing code is required")
		return
	}

	if err := s.getPairingStore().Reject(code); err != nil {
		writeError(w, http.StatusNotFound, "pairing_not_found", err.Error())
		return
	}

	s.recordEvent("security", "info", fmt.Sprintf("Rejected pairing request %s", code))
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"rejected": true,
		"code":     code,
	})
}

func (s *Server) handleInboundHook(w http.ResponseWriter, r *http.Request) {
	if s.triggerMgr == nil {
		writeError(w, http.StatusNotFound, "trigger_not_found", "inbound triggers not configured")
		return
	}
	s.triggerMgr.HandleHTTP(w, r, r.PathValue("trigger_id"))
}

func (s *Server) handleListHooks(w http.ResponseWriter, r *http.Request) {
	if s.triggerMgr == nil {
		writeJSON(w, http.StatusOK, triggers.Snapshot{
			Enabled:    false,
			Triggers:   []triggers.TriggerSummary{},
			RecentRuns: []triggers.TriggerRun{},
		})
		return
	}
	writeJSON(w, http.StatusOK, s.triggerMgr.Snapshot())
}

func (s *Server) handleMCPStatus(w http.ResponseWriter, r *http.Request) {
	if s.agentLoop == nil {
		writeJSON(w, http.StatusOK, mcp.Snapshot{
			Enabled: false,
			Servers: []mcp.ServerStatus{},
		})
		return
	}
	writeJSON(w, http.StatusOK, s.agentLoop.GetMCPSnapshot())
}
