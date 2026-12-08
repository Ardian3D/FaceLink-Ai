package httpapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

func (s Server) handleUpdateClassTitle(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(w, r, &input); err != nil || strings.TrimSpace(input.Title) == "" {
		core02BadRequest(w, r)
		return
	}
	result, err := s.Accounts.UpdateClassTitle(r.Context(), principalID(r), chi.URLParam(r, "class_id"), input.Title)
	if err != nil {
		s.tulisGalatDomain(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, kelasKeRing(result))
}
