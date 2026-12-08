package httpapi

import (
	"net/http"
	"testing"
)

func TestDATA01SelfPersonIsBoundToAuthenticatedStudent(t *testing.T) {
	h := newHarnessAuth(t)
	_, admin := h.adminPertama("admin.data01@example.invalid")
	lecturerID, lecturer := h.undangDanMasuk(admin.Access, "lecturer.data01@example.invalid", "Dosen Sintetis", "dosen")
	studentID, student := h.undangDanMasuk(admin.Access, "student.data01@example.invalid", "Mahasiswa Sintetis", "mahasiswa")
	otherID, other := h.undangDanMasuk(admin.Access, "other.data01@example.invalid", "Mahasiswa Sintetis Lain", "mahasiswa")
	const route = "/api/v1/me/person"
	h.harapGalat(h.kirim(http.MethodGet, route, nil, ""), http.StatusUnauthorized, "UNAUTHENTICATED")
	for _, token := range []string{admin.Access, lecturer.Access} {
		h.harapGalat(h.kirim(http.MethodGet, route, nil, token), http.StatusForbidden, "FORBIDDEN_ROLE")
	}
	h.harapGalat(h.kirim(http.MethodGet, route, nil, student.Access), http.StatusConflict, "ACCOUNT_NOT_LINKED")
	person := corePerson(h, admin.Access, "DATA01-SELF")
	second := corePerson(h, admin.Access, "DATA01-OTHER")
	class := coreClass(h, admin.Access, "DATA01-OWN")
	otherClass := coreClass(h, admin.Access, "DATA01-PRIVATE")
	h.harapSukses(h.kirim(http.MethodPut, "/api/v1/classes/"+class+"/dosen/"+lecturerID, nil, admin.Access), http.StatusCreated)
	for _, pair := range [][3]string{{person, studentID, class}, {second, otherID, otherClass}} {
		h.harapSukses(h.kirim(http.MethodPut, "/api/v1/people/"+pair[0]+"/account-link", map[string]any{"user_id": pair[1]}, admin.Access), http.StatusOK)
		h.harapSukses(h.kirim(http.MethodPut, "/api/v1/classes/"+pair[2]+"/members/"+pair[0], nil, admin.Access), http.StatusCreated)
	}
	for _, test := range []struct{ token, id, code string }{{student.Access, person, "DATA01-SELF"}, {other.Access, second, "DATA01-OTHER"}} {
		response := h.kirim(http.MethodGet, route, nil, test.token)
		data := h.harapSukses(response, http.StatusOK)
		if len(data) != 3 || data["id"] != test.id || data["external_code"] != test.code || response.Rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected self projection: %v", data)
		}
	}
	for _, query := range []string{"?person_id=" + second, "?user_id=" + otherID, "?person_id="} {
		h.harapGalat(h.kirim(http.MethodGet, route+query, nil, student.Access), http.StatusBadRequest, "VALIDATION_FAILED")
	}
	people := h.harapSuksesLarik(h.kirim(http.MethodGet, "/api/v1/people?limit=1", nil, lecturer.Access), http.StatusOK)
	if len(people) != 1 || people[0].(map[string]any)["id"] != person {
		t.Fatalf("lecturer roster crossed class boundary: %v", people)
	}
	h.harapGalat(h.kirim(http.MethodGet, "/api/v1/classes/"+otherClass+"/members", nil, lecturer.Access), http.StatusNotFound, "NOT_FOUND")
	session := core02Session(h, lecturer.Access, class, nil)
	for _, state := range []string{"draft", "open", "closed"} {
		if state != "draft" {
			action := "open"
			if state == "closed" {
				action = "close"
			}
			h.harapSukses(h.kirim(http.MethodPost, "/api/v1/sessions/"+session+"/"+action, nil, lecturer.Access), http.StatusOK)
		}
		rows := h.harapSuksesLarik(h.kirim(http.MethodGet, "/api/v1/me/attendance", nil, student.Access), http.StatusOK)
		if len(rows) != 1 {
			t.Fatalf("own rows: %v", rows)
		}
		row := rows[0].(map[string]any)
		if row["session_status"] != state || row["session_closes_at"] == nil {
			t.Fatalf("own session metadata: %v", row)
		}
		if _, ok := row["person_id"]; ok {
			t.Fatal("own attendance leaked person selector")
		}
	}
	if response := h.kirim(http.MethodDelete, "/api/v1/people/"+person+"/account-link", nil, admin.Access); response.Status != http.StatusNoContent {
		t.Fatalf("unlink status: %d", response.Status)
	}
	h.harapGalat(h.kirim(http.MethodGet, route, nil, student.Access), http.StatusConflict, "ACCOUNT_NOT_LINKED")
}
