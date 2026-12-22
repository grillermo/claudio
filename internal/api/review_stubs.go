package api

import "net/http"

func (s *Server) decideReview(w http.ResponseWriter, r *http.Request) { writeErr(w, 501, "todo") }
