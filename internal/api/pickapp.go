package api

import (
	"errors"
	"log"
	"net/http"

	"claudio/internal/apppicker"
)

// appFolders lists the app folders on this machine (~/c/<app>): the voice sheet sends them to
// the speech-to-text model as vocabulary, and offers them when no app was picked.
func (s *Server) appFolders(w http.ResponseWriter, r *http.Request) {
	folders := []string{}
	if s.Picker != nil {
		var err error
		if folders, err = s.Picker.Folders(); err != nil {
			log.Printf("app-folders: %v", err)
			folders = []string{}
		}
	}
	writeJSON(w, 200, map[string][]string{"apps": folders})
}

// pickApp names the app a spoken request is about. No pick is a 200 with a reason, never an
// error, so the phone falls back to asking which app.
func (s *Server) pickApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if s.Picker == nil {
		writeJSON(w, 200, apppicker.Result{Reason: apppicker.ReasonNotSetUp})
		return
	}
	res, err := s.Picker.Pick(r.Context(), req.Text)
	if errors.Is(err, apppicker.ErrBadText) {
		writeErr(w, 422, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, res)
}
