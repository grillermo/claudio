package api

import "net/http"

func (s *Server) createReview(w http.ResponseWriter, r *http.Request)     { writeErr(w, 501, "todo") }
func (s *Server) addAnnotation(w http.ResponseWriter, r *http.Request)    { writeErr(w, 501, "todo") }
func (s *Server) patchAnnotation(w http.ResponseWriter, r *http.Request)  { writeErr(w, 501, "todo") }
func (s *Server) deleteAnnotation(w http.ResponseWriter, r *http.Request) { writeErr(w, 501, "todo") }
func (s *Server) decideReview(w http.ResponseWriter, r *http.Request)     { writeErr(w, 501, "todo") }
func (s *Server) deleteReview(w http.ResponseWriter, r *http.Request)     { writeErr(w, 501, "todo") }
