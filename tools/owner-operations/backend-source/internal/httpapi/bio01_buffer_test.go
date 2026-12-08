package httpapi

import (
	"context"
	"net/http"
	"testing"
)

type retainedProbe struct {
	score float64
	bytes []byte
}

func (v *retainedProbe) Verify(_ context.Context, _ string, probe []byte) (float64, error) {
	v.bytes = probe
	return v.score, nil
}

func TestBIO01RecognitionHandlerClearsOwnedProbe(t *testing.T) {
	for _, score := range []float64{0.97, 0.1} {
		t.Run(map[bool]string{true: "accepted", false: "rejected"}[score > 0.60], func(t *testing.T) {
			verifier := &retainedProbe{score: score}
			h := recognitionHarness(t, verifier, 0.60)
			adminID, admin := h.adminPertama("bio01-admin@campus.example")
			studentID, student := h.undangDanMasuk(admin.Access, "bio01-student@campus.example", "Synthetic", "mahasiswa")
			person := corePerson(h, admin.Access, "BIO01")
			class := coreClass(h, admin.Access, "BIO01")
			h.harapSukses(h.kirim(http.MethodPut, "/api/v1/people/"+person+"/account-link", map[string]any{"user_id": studentID}, admin.Access), 200)
			h.harapSukses(h.kirim(http.MethodPut, "/api/v1/classes/"+class+"/members/"+person, nil, admin.Access), 201)
			h.seedRecognition(t, person, studentID, adminID.ID)
			session := core02Session(h, admin.Access, class, nil)
			h.harapSukses(h.kirim(http.MethodPost, "/api/v1/sessions/"+session+"/open", nil, admin.Access), 200)
			response := h.kirimGambar("/api/v1/sessions/"+session+"/recognition-checkins", student.Access, []byte("synthetic-only-probe"), "bio01-probe-key")
			expected := 201
			if score < 0.60 {
				expected = 409
			}
			if response.Status != expected || len(verifier.bytes) == 0 {
				t.Fatalf("unexpected response status=%d", response.Status)
			}
			for _, b := range verifier.bytes {
				if b != 0 {
					t.Fatal("handler probe remains after request")
				}
			}
		})
	}
}
