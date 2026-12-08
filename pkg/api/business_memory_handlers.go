package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/business"
	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/memory"
	"github.com/Sterlites/RDxClaw/pkg/providers"
	"github.com/Sterlites/RDxClaw/pkg/tools"
)

// BusinessRuntimeConfig is the combined live-configurable payload for Mission Control.
type BusinessRuntimeConfig struct {
	ReasoningMemoryEnabled bool    `json:"reasoning_memory_enabled"`
	ReasoningMaxTokens     int     `json:"reasoning_max_tokens"`
	SchemaVerifierEnabled  bool    `json:"schema_verifier_enabled"`
	AutoRepairEnabled      bool    `json:"auto_repair_enabled"`
	HITLMode               string  `json:"hitl_mode"`
	MaxCostUSDPerMission   float64 `json:"max_cost_usd_per_mission"`
	MaxTokensPerMission    int     `json:"max_tokens_per_mission"`
	MaxSubAgentBudgetUSD   float64 `json:"max_subagent_budget_usd"`
	SLATargetMs            int64   `json:"sla_target_ms"`
	HumanBaselineMinutes   float64 `json:"human_baseline_minutes"`
	HumanHourlyRateUSD     float64 `json:"human_hourly_rate_usd"`
}

func (s *Server) ensureSubsystems() {
	s.subsysOnce.Do(func() {
		if s.agentLoop != nil {
			s.episodicStore = s.agentLoop.GetEpisodicStore()
			s.skillFitness = s.agentLoop.GetSkillFitnessLedger()
			s.verifier = s.agentLoop.GetBusinessVerifier()
			s.roiLedger = s.agentLoop.GetROILedger()
			s.webhookTool = s.agentLoop.GetWebhookTool()
		}
		if s.episodicStore == nil {
			s.episodicStore = memory.NewEpisodicStore(s.workspace, memory.DefaultMaxEpisodes)
		}
		if s.skillFitness == nil {
			s.skillFitness = memory.NewSkillFitnessLedger(s.workspace)
		}
		if s.verifier == nil {
			s.verifier = business.NewVerifier(s.workspace, config.DefaultConfig().BusinessEngine)
		}
		if s.roiLedger == nil {
			s.roiLedger = business.NewROILedger(s.workspace)
		}
		if s.webhookTool == nil {
			s.webhookTool = tools.NewEnterpriseWebhookTool(s.workspace)
		}
		s.verifier.SetEventCallback(func(eventType string, data interface{}) {
			s.broadcast(eventType, data)
		})
		if s.agentLoop != nil {
			s.agentLoop.SetProviderFailoverHook(func(evt providers.FailoverEvent) {
				s.broadcast("PROVIDER_FAILOVER", evt)
				s.recordEvent("providers", "warning", fmt.Sprintf("Failover %s -> %s (%s)", evt.FromID, evt.ToID, evt.Reason))
			})
		}
	})
}

func (s *Server) registerBusinessAndMemoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/memory/episodes", s.handleListEpisodes)
	mux.HandleFunc("POST /v1/memory/episodes", s.handleCreateEpisode)
	mux.HandleFunc("POST /v1/memory/episodes/prune-failed", s.handlePruneFailedEpisodes)
	mux.HandleFunc("PATCH /v1/memory/episodes/{id}", s.handleUpdateEpisode)
	mux.HandleFunc("DELETE /v1/memory/episodes/{id}", s.handleDeleteEpisode)
	mux.HandleFunc("GET /v1/memory/skills-fitness", s.handleSkillsFitness)

	mux.HandleFunc("GET /v1/business/roi", s.handleGetROI)
	mux.HandleFunc("GET /v1/business/config", s.handleGetBusinessConfig)
	mux.HandleFunc("PUT /v1/business/config", s.handleUpdateBusinessConfig)
	mux.HandleFunc("GET /v1/business/approvals", s.handleListApprovals)
	mux.HandleFunc("POST /v1/business/approvals/{id}/resolve", s.handleResolveApproval)
	mux.HandleFunc("POST /v1/business/approvals/{id}", s.handleResolveApproval)
	mux.HandleFunc("GET /v1/business/dlq", s.handleListDLQ)
	mux.HandleFunc("POST /v1/business/dlq/{id}/replay", s.handleReplayDLQ)
	mux.HandleFunc("DELETE /v1/business/dlq/{id}", s.handleDeleteDLQ)
	mux.HandleFunc("POST /v1/business/webhook/test", s.handleTestWebhook)
	mux.HandleFunc("GET /v1/providers/routing", s.handleProviderRouting)
}

// --- Reasoning Memory Handlers ---

func (s *Server) handleListEpisodes(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	q := r.URL.Query().Get("q")
	outcome := r.URL.Query().Get("outcome")
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}

	episodes, total := s.episodicStore.List(outcome, q, offset, limit)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"episodes":     episodes,
		"total":        total,
		"enabled":      s.episodicStore.IsEnabled(),
		"token_budget": s.episodicStore.TokenBudget(),
	})
}

func (s *Server) handleCreateEpisode(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	var ep memory.Episode
	if err := decodeJSON(r, &ep); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(ep.VerifiedLesson) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "verified_lesson is required")
		return
	}
	if strings.TrimSpace(ep.TaskIntent) == "" {
		ep.TaskIntent = "Corporate Rule"
	}
	created, err := s.episodicStore.Add(ep)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	s.broadcast("EPISODE_UPDATED", created)
	s.recordEvent("memory", "info", fmt.Sprintf("Added reasoning episode: %s", created.TaskIntent))
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateEpisode(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	id := r.PathValue("id")
	var patch memory.EpisodePatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	updated, err := s.episodicStore.Update(id, patch)
	if err != nil {
		writeError(w, http.StatusNotFound, "episode_not_found", err.Error())
		return
	}
	s.broadcast("EPISODE_UPDATED", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteEpisode(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	id := r.PathValue("id")
	if err := s.episodicStore.Delete(id); err != nil {
		writeError(w, http.StatusNotFound, "episode_not_found", err.Error())
		return
	}
	s.broadcast("EPISODE_DELETED", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]interface{}{"deleted": true, "id": id})
}

func (s *Server) handlePruneFailedEpisodes(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	removed, err := s.episodicStore.PruneFailed()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "prune_failed", err.Error())
		return
	}
	s.recordEvent("memory", "info", fmt.Sprintf("Pruned %d failed reasoning episode(s)", removed))
	writeJSON(w, http.StatusOK, map[string]interface{}{"pruned": removed})
}

func (s *Server) handleSkillsFitness(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	list := s.skillFitness.List()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"skills": list,
		"total":  len(list),
	})
}

// --- Business Value, Governance, HITL & DLQ Handlers ---

func (s *Server) handleGetROI(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	summary := s.roiLedger.Summary(limit)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleGetBusinessConfig(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	pol := s.verifier.GetPolicy()
	writeJSON(w, http.StatusOK, BusinessRuntimeConfig{
		ReasoningMemoryEnabled: s.episodicStore.IsEnabled(),
		ReasoningMaxTokens:     s.episodicStore.TokenBudget(),
		SchemaVerifierEnabled:  pol.SchemaVerifierEnabled,
		AutoRepairEnabled:      pol.AutoRepairEnabled,
		HITLMode:               pol.HITLMode,
		MaxCostUSDPerMission:   pol.MaxCostUSDPerMission,
		MaxTokensPerMission:    pol.MaxTokensPerMission,
		MaxSubAgentBudgetUSD:   pol.MaxSubAgentBudgetUSD,
		SLATargetMs:            pol.SLATargetMs,
		HumanBaselineMinutes:   pol.HumanBaselineMinutes,
		HumanHourlyRateUSD:     pol.HumanHourlyRateUSD,
	})
}

func (s *Server) handleUpdateBusinessConfig(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	var req BusinessRuntimeConfig
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if req.HITLMode != "" && req.HITLMode != business.HITLModeOff &&
		req.HITLMode != business.HITLModeExternalWrites && req.HITLMode != business.HITLModeStrict {
		writeError(w, http.StatusBadRequest, "invalid_hitl_mode", "hitl_mode must be off, external_writes, or strict")
		return
	}

	s.episodicStore.SetEnabled(req.ReasoningMemoryEnabled)
	if req.ReasoningMaxTokens > 0 {
		s.episodicStore.SetTokenBudget(req.ReasoningMaxTokens)
	}

	pol := config.BusinessEngineConfig{
		SchemaVerifierEnabled: req.SchemaVerifierEnabled,
		AutoRepairEnabled:     req.AutoRepairEnabled,
		HITLMode:              req.HITLMode,
		MaxCostUSDPerMission:  req.MaxCostUSDPerMission,
		MaxTokensPerMission:   req.MaxTokensPerMission,
		MaxSubAgentBudgetUSD:  req.MaxSubAgentBudgetUSD,
		SLATargetMs:           req.SLATargetMs,
		HumanBaselineMinutes:  req.HumanBaselineMinutes,
		HumanHourlyRateUSD:    req.HumanHourlyRateUSD,
	}
	s.verifier.UpdatePolicy(pol)
	s.recordEvent("business", "success", fmt.Sprintf("Updated governance config (HITL=%s, Memory=%v)", pol.HITLMode, req.ReasoningMemoryEnabled))
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	status := r.URL.Query().Get("status")
	list := s.verifier.ListApprovals(status)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"approvals": list,
		"total":     len(list),
	})
}

func (s *Server) handleResolveApproval(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	id := r.PathValue("id")
	var req struct {
		Decision     string                 `json:"decision"` // approve | reject
		Note         string                 `json:"note,omitempty"`
		ModifiedArgs map[string]interface{} `json:"modified_args,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	resolved, err := s.verifier.ResolveApproval(id, req.Decision, req.Note, req.ModifiedArgs)
	if err != nil {
		writeError(w, http.StatusBadRequest, "approval_error", err.Error())
		return
	}
	s.recordEvent("business", "info", fmt.Sprintf("HITL approval %s -> %s", id, resolved.Status))
	writeJSON(w, http.StatusOK, resolved)
}

func (s *Server) handleListDLQ(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	entries := s.webhookTool.DLQ().List()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"entries": entries,
		"total":   len(entries),
	})
}

func (s *Server) handleReplayDLQ(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	status, body, err := s.webhookTool.ReplayDLQ(ctx, id)
	if err != nil {
		writeError(w, http.StatusBadGateway, "replay_failed", err.Error())
		return
	}
	s.recordEvent("business", "success", fmt.Sprintf("Replayed DLQ webhook %s (HTTP %d)", id, status))
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"replayed":    true,
		"id":          id,
		"status_code": status,
		"response":    body,
	})
}

func (s *Server) handleDeleteDLQ(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	id := r.PathValue("id")
	if err := s.webhookTool.DLQ().Delete(id); err != nil {
		writeError(w, http.StatusNotFound, "dlq_not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"deleted": true, "id": id})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	var req map[string]interface{}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res := s.webhookTool.Execute(ctx, req)
	if res.IsError {
		writeError(w, http.StatusBadGateway, "webhook_error", res.ForLLM)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"result":  res.ForLLM,
	})
}

func (s *Server) handleProviderRouting(w http.ResponseWriter, r *http.Request) {
	s.ensureSubsystems()
	if s.agentLoop == nil {
		writeJSON(w, http.StatusOK, providers.RouterSnapshot{
			Strategy:  "uninitialized",
			Endpoints: []providers.EndpointStatus{},
		})
		return
	}
	writeJSON(w, http.StatusOK, s.agentLoop.GetProviderRoutingSnapshot())
}
