package api

import (
	"errors"
	"log"
	"net/http"

	"claudio/internal/apppicker"
	"claudio/internal/model"
	"claudio/internal/store"
)

// appFolders lists the app folders on this machine (~/c/<app>), then the hard-coded New App
// entry, which is always there: the voice sheet sends them to the speech-to-text model as
// vocabulary, and offers them when no app was picked.
func (s *Server) appFolders(w http.ResponseWriter, r *http.Request) {
	folders := []string{apppicker.NewAppName}
	if s.Picker != nil {
		var err error
		if folders, err = s.Picker.Choices(); err != nil {
			log.Printf("app-folders: %v", err)
		}
	}
	writeJSON(w, 200, map[string][]string{"apps": folders})
}

// skills lists the user's skills from agents-configs/skills under the apps folder, plus the
// local skills and slash commands of ?app=<folder> when it names an app folder, sorted by
// name. An unknown app, missing folder or broken file gives a shorter list, never an error.
func (s *Server) skills(w http.ResponseWriter, r *http.Request) {
	list := []apppicker.Skill{}
	if s.Picker != nil {
		list = s.Picker.Skills(r.URL.Query().Get("app"))
	}
	writeJSON(w, 200, map[string][]apppicker.Skill{"skills": list})
}

// renameTaskApp serves POST /api/tasks/{id}/app: the runner moves a New App task (and its
// project) to the app folder it just created. Only the app changes, never the status.
func (s *Server) renameTaskApp(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req struct {
		App string `json:"app"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	moved, err := s.Store.RenameTaskApp(id, req.App)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case errors.Is(err, store.ErrTransitionRefused):
		writeErr(w, 409, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		for i := range moved {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &moved[i]})
		}
		writeJSON(w, 200, moved[0])
	}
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
