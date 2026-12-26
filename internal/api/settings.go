package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

// getModelSettings: GET /api/settings/models returns all configurable model/effort keys.
func (s *Server) getModelSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.Store.GetSettings()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, settings)
}

// updateModelSettings: PUT /api/settings/models updates the provided keys and publishes settings.updated.
func (s *Server) updateModelSettings(w http.ResponseWriter, r *http.Request) {
	var req model.UpdateModelSettingsRequest
	if !readJSON(w, r, &req) {
		return
	}
	settings, err := s.Store.SetSettings(req)
	switch {
	case errors.Is(err, store.ErrInvalidSetting):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "settings.updated", Settings: &settings})
		writeJSON(w, 200, settings)
	}
}

// getAvailableModels: GET /api/settings/models/available returns the model lists the runner
// last posted (empty lists when it never has) and the last model warning, or null.
func (s *Server) getAvailableModels(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.GetAvailableModels()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// postAvailableModels: POST /api/settings/models/available stores the runner's model lists and
// publishes settings.updated when they changed.
func (s *Server) postAvailableModels(w http.ResponseWriter, r *http.Request) {
	var req model.AvailableModels
	if !readJSON(w, r, &req) {
		return
	}
	if req.FetchedAt == nil {
		now := s.Store.Now()
		req.FetchedAt = &now
	}
	out, changed, err := s.Store.SetAvailableModels(req)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if changed {
		s.Hub.Publish(model.Event{Type: "settings.updated", AvailableModels: &out})
	}
	writeJSON(w, 200, out)
}

// postModelWarning: POST /api/settings/models/warning records a configured model an agent
// rejected, shown as model_warning on GET /api/settings/models/available, and publishes
// settings.updated.
func (s *Server) postModelWarning(w http.ResponseWriter, r *http.Request) {
	var req model.ModelWarning
	if !readJSON(w, r, &req) {
		return
	}
	if req.Agent != model.AgentClaude && req.Agent != model.AgentAgy {
		writeErr(w, 422, `agent must be "claude" or "agy"`)
		return
	}
	if req.Model == "" || req.Message == "" {
		writeErr(w, 422, "model and message are required")
		return
	}
	out, err := s.Store.SetModelWarning(req)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "settings.updated", AvailableModels: &out})
	writeJSON(w, 200, out)
}

// getAgentSettings: GET /api/settings/agents returns the max_agents setting (0 when unset),
// the effective cap and where it comes from.
func (s *Server) getAgentSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.agentSettings()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// updateAgentSettings: PUT /api/settings/agents sets max_agents (0 clears it back to
// CLAUDIO_MAX_AGENTS or the default), publishes settings.updated and returns the new state.
// The next /api/runner/next uses the new cap.
func (s *Server) updateAgentSettings(w http.ResponseWriter, r *http.Request) {
	var req model.UpdateAgentSettingsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.MaxAgents == nil {
		writeErr(w, 422, "max_agents is required (0 clears it)")
		return
	}
	v := ""
	if *req.MaxAgents != 0 {
		v = strconv.Itoa(*req.MaxAgents)
	}
	if _, err := s.Store.SetMaxAgents(v); errors.Is(err, store.ErrInvalidSetting) {
		writeErr(w, 422, err.Error())
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out, err := s.agentSettings()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "settings.updated", AgentSettings: &out})
	// A higher cap may free a slot for a waiting runner; Publish wakes its long poll.
	writeJSON(w, 200, out)
}

// getExplainerSettings: GET /api/settings/explainer returns the profile explainer tasks are
// tailored to, "" when unset.
func (s *Server) getExplainerSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.GetExplainerSettings()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// updateExplainerSettings: PUT /api/settings/explainer replaces the profile ("" clears it). It
// publishes no event: the profile is personal, and only the next explainer launch reads it.
func (s *Server) updateExplainerSettings(w http.ResponseWriter, r *http.Request) {
	var req model.UpdateExplainerSettingsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Profile == nil {
		writeErr(w, 422, `profile is required ("" clears it)`)
		return
	}
	out, err := s.Store.SetExplainerProfile(*req.Profile)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}
