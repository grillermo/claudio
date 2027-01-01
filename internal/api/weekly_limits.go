package api

import (
	"errors"
	"net/http"

	"claudio/internal/model"
	"claudio/internal/store"
)

// getRunnerWeeklyLimits serves GET /api/runner/weekly-limits: the current weekly limit status,
// including each active account's last_read_at so a restarted runner knows where to resume.
func (s *Server) getRunnerWeeklyLimits(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.WeeklyLimitStatus()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

// putRunnerWeeklyLimits serves PUT /api/runner/weekly-limits: records the runner's cswap readings
// and their PC Claude weight, and returns the updated WeeklyLimitStatus.
func (s *Server) putRunnerWeeklyLimits(w http.ResponseWriter, r *http.Request) {
	var req model.PutWeeklyLimitsRequest
	if !readJSON(w, r, &req) {
		return
	}
	st, err := s.Store.RecordWeeklyLimitReadings(req.Readings)
	switch {
	case errors.Is(err, store.ErrInvalidWeeklyLimit):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, st)
	}
}
