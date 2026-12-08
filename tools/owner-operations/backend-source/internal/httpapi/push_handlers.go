package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pushnotify"
	"github.com/go-chi/chi/v5"
	"io"
	"net/http"
)

func (s Server) registerPushRoutes(r chi.Router) {
	r.Post("/push-installations/{installation_id}/display", s.handlePushDisplay)
	r.Put("/me/push-installations/{installation_id}", s.handlePush)
	r.Delete("/me/push-installations/{installation_id}", s.handlePush)
	r.Get("/me/notifications/{event_id}", s.handlePush)
}
func (s Server) handlePush(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.Push == nil || !s.authSiap() {
		writeErrorCode(w, r, 503, "PUSH_DISABLED", "Notifikasi belum tersedia.")
		return
	}
	p, sess, e := s.authenticate(r.Context(), r)
	if e != nil {
		writeAuthFailure(w, r, e)
		return
	}
	var data any
	if r.Method == "GET" {
		data, e = s.Push.Detail(r.Context(), p.UserID, chi.URLParam(r, "event_id"), r.Header.Get("X-Push-Binding"))
	} else {
		var body pushnotify.Registration
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil {
			writeErrorCode(w, r, 422, "PUSH_INVALID", "Permintaan notifikasi tidak valid.")
			return
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			writeErrorCode(w, r, 422, "PUSH_INVALID", "Permintaan notifikasi tidak valid.")
			return
		}
		if r.Method == "DELETE" {
			e = s.Push.Unregister(r.Context(), p.UserID, chi.URLParam(r, "installation_id"), body.Proof, body.BindingID, body.Sequence)
			data = map[string]bool{"unregistered": e == nil}
		} else {
			data, e = s.Push.Register(r.Context(), p.UserID, sess.ID, chi.URLParam(r, "installation_id"), body)
		}
	}
	if e != nil {
		status, code := 503, "PUSH_UNAVAILABLE"
		if errors.Is(e, pushnotify.ErrDenied) {
			status, code = 403, "PUSH_FORBIDDEN"
		}
		if errors.Is(e, pushnotify.ErrInvalid) {
			status, code = 422, "PUSH_INVALID"
		}
		writeErrorCode(w, r, status, code, "Permintaan notifikasi tidak dapat dipenuhi.")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data})
}

func (s Server) handlePushDisplay(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.Push == nil {
		writeErrorCode(w, r, 503, "PUSH_DISABLED", "Notifikasi belum tersedia.")
		return
	}
	var body struct {
		Proof   string `json:"proof"`
		Event   string `json:"event_id"`
		Binding string `json:"binding_id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		writeErrorCode(w, r, 422, "PUSH_INVALID", "Permintaan tidak valid.")
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeErrorCode(w, r, 422, "PUSH_INVALID", "Permintaan tidak valid.")
		return
	}
	data, e := s.Push.Display(r.Context(), chi.URLParam(r, "installation_id"), body.Proof, body.Event, body.Binding)
	if e != nil {
		writeErrorCode(w, r, 403, "PUSH_FORBIDDEN", "Notifikasi tidak tersedia.")
		return
	}
	var role string
	switch data["kind"] {
	case "student":
		role = "mahasiswa"
	case "lecturer":
		role = "dosen"
	}
	s.observe(livetelemetry.Observation{Stage: "push_display_requested", Scope: "push", Reference: body.Event, Role: role})
	writeJSON(w, 200, map[string]any{"data": data})
}
