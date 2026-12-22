package api

import (
	"errors"
	"net/http"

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
