package httpapi

import "net/http"

// handleSelfPerson exposes only the current student's nonbiometric roster
// identity. Neither URL nor query parameters may select another person.
func (s Server) handleSelfPerson(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !core02Query(w, r) {
		return
	}
	p, _ := PrincipalFrom(r.Context())
	if p.PersonID == "" {
		writeErrorCode(w, r, http.StatusConflict, codeAccountNotLinked, "Akun belum ditautkan ke data mahasiswa.")
		return
	}
	person, err := s.Accounts.PersonByID(r.Context(), p.PersonID)
	if err != nil {
		s.tulisGalatDomain(w, r, err)
		return
	}
	// Recheck the live row as account links may change after authentication.
	if person.AccountUserID != p.UserID || person.Status != "active" || person.IdentityReference == "" || person.IdentityVerifiedAt == nil {
		writeErrorCode(w, r, http.StatusConflict, codeAccountNotLinked, "Akun belum ditautkan ke data mahasiswa.")
		return
	}
	writeData(w, r, http.StatusOK, struct {
		ID           string `json:"id"`
		ExternalCode string `json:"external_code"`
		DisplayName  string `json:"display_name"`
	}{person.ID, person.ExternalCode, person.DisplayName})
}
