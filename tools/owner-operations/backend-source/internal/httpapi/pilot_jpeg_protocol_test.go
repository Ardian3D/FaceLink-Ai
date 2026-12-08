package httpapi

import (
	"bytes"
	"context"
	"github.com/google/uuid"
	"image/jpeg"
	"testing"
)

// Transport-only harness: real Go router, auth, consent, JPEG normalization,
// encryption and idempotency; generated geometric pixels, no camera/face model.
func TestPilotJPEGProtocolHarness(t *testing.T) {
	h, svc, admin, student, _, _ := enrHTTPSetup(t)
	jpg := enrJPEG(t)
	defer clear(jpg)
	cfg, e := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if e != nil || cfg.Width != 128 || cfg.Height != 128 {
		t.Fatal("fixture dimensions invalid")
	}
	path := "/api/v1/me/face-enrollment-submissions"
	reject := func(name string, headers map[string]string, body []byte) {
		t.Helper()
		res := enrSend(h, "POST", path, student, body, headers)
		if res.Status < 400 {
			t.Fatalf("%s unexpectedly accepted", name)
		}
	}
	reject("no consent", map[string]string{"Content-Type": "image/jpeg", "Idempotency-Key": uuid.NewString()}, jpg)
	consent := enrGrant(h, student)
	reject("wrong content type", map[string]string{"Content-Type": "application/octet-stream", "X-Consent-Id": consent, "Idempotency-Key": uuid.NewString()}, jpg)
	reject("corrupt JPEG", map[string]string{"Content-Type": "image/jpeg", "X-Consent-Id": consent, "Idempotency-Key": uuid.NewString()}, []byte("NOT_AN_IMAGE"))
	key := uuid.NewString()
	first := h.harapSukses(enrSubmit(h, student, consent, key, jpg), 201)
	id := first["resource_id"].(string)
	again := h.harapSukses(enrSubmit(h, student, consent, key, jpg), 200)
	if again["resource_id"] != id || h.hitung(`SELECT count(*) FROM face_enrollment_submissions`) != 1 {
		t.Fatal("duplicate persisted")
	}
	review := enrSend(h, "GET", "/api/v1/face-enrollment-submissions/"+id+"/photo", admin, nil, nil)
	defer clear(review.Rec.Body.Bytes())
	decoded, e := jpeg.DecodeConfig(bytes.NewReader(review.Rec.Body.Bytes()))
	if e != nil || decoded.Width != 128 || decoded.Height != 128 {
		t.Fatal("server canonical JPEG invalid")
	}
	if review.Rec.Header().Get("Content-Type") != "image/jpeg" || review.Rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("preview transport contract")
	}
	h.harapSukses(enrJSON(h, "/api/v1/me/consent/withdraw", student, map[string]any{"scope": "ALL_FACE_ENROLLMENT", "confirmed": true}, "", uuid.NewString()), 200)
	reject("withdrawn grant", map[string]string{"Content-Type": "image/jpeg", "X-Consent-Id": consent, "Idempotency-Key": uuid.NewString()}, jpg)
	if e = svc.Reconcile(context.Background()); e != nil {
		t.Fatal(e)
	}
	if h.hitung(`SELECT count(*) FROM face_enrollment_photos`) != 0 || h.hitung(`SELECT count(*) FROM face_templates`) != 0 {
		t.Fatal("temporary encrypted payload remained")
	}
	clear(jpg)
	for _, b := range jpg {
		if b != 0 {
			t.Fatal("harness-owned JPEG buffer not cleared")
		}
	}
	// Clearing a managed buffer does not claim physical/OS/caller-copy erasure.
}
