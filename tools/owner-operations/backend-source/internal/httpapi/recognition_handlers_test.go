package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
)

type httpVerifier struct {
	score float64
	err   error
}

func (h httpVerifier) Verify(context.Context, string, []byte) (float64, error) {
	return h.score, h.err
}

func recognitionHarness(t *testing.T, verifier auth.RecognitionVerifier, threshold float64) *harnessAuth {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	combined, err := enrollmentfixture.PrepareMigrations(filepath.Join(filepath.Dir(source), "..", "..", "migrations"), filepath.Join(t.TempDir(), "migrasi"))
	if err != nil {
		t.Fatalf("PrepareMigrations: %v", err)
	}
	return newHarnessAuthMigrations(t, combined, func(s *Server) {
		s.Accounts.SetRecognition(verifier, threshold)
	})
}

func (h *harnessAuth) kirimGambar(jalur, token string, gambar []byte, idempotency string) responsUji {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, jalur, bytes.NewReader(gambar))
	req.Header.Set("Content-Type", "image/jpeg")
	req.Header.Set("Authorization", "Bearer "+token)
	if idempotency != "" {
		req.Header.Set("Idempotency-Key", idempotency)
	}
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	hasil := responsUji{Status: rec.Code, Rec: rec}
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &hasil.Body)
	}
	return hasil
}

func (h *harnessAuth) seedRecognition(t *testing.T, personID, studentID, adminID string) {
	t.Helper()
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	expires := time.Now().UTC().Add(time.Hour).Format("2006-01-02T15:04:05.000Z")
	templateID, consentID, enrollmentID, submissionID := ids.New(), ids.New(), ids.New(), ids.New()
	ciphertext, nonce := make([]byte, 528), make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	h.execSQL(`INSERT INTO consent_records(id,person_id,purpose,status,granted_at,method,recorded_by,subject_user_id,created_at)
		VALUES(?,?,'face_enrollment','granted',?,'written',?,?,?)`, consentID, personID, now, adminID, studentID, now)
	h.execSQL(`INSERT INTO face_enrollments(id,person_id,status,sample_count,enrolled_at,created_by,created_at,updated_at)
		VALUES(?,?,'active',1,?,?,?,?)`, enrollmentID, personID, now, adminID, now, now)
	h.execSQL(`INSERT INTO face_enrollment_submissions(id,person_id,subject_user_id,subject_session_id,subject_session_epoch,consent_id,status,submitted_at,photo_expires_at,canonical_sha256,revision,captured_epoch,review_decision,reviewer_admin_id,reviewer_epoch,reviewed_at,identity_check_method,identity_attestation_version,campus_check_ref,updated_at)
		VALUES(?,?,?,'synthetic',0,?,'APPROVED_PROCESSING',?,?,?,1,0,'APPROVED',?,1,?,'CAMPUS_AUTHORIZED_CHECK','synthetic-v1','synthetic',?)`,
		submissionID, personID, studentID, consentID, now, expires, repeat(t, 'c'), adminID, now, now)
	h.execSQL(`INSERT INTO face_templates(id,person_id,activation_enrollment_id,consent_id,submission_id,ciphertext,nonce,aad,envelope_version,algorithm,key_version,embedding_dim,dtype,model_id,model_version,model_checksum,detector_id,detector_version,detector_checksum,pipeline_revision,synthetic_only,created_at)
		VALUES(?,?,?,?,?,?,?,'synthetic-aad',2,'AES-256-GCM',?,128,'float32-le','yunet','2023mar',?,'sface','2021dec',?,'revision-1',1,?)`,
		templateID, personID, enrollmentID, consentID, submissionID, ciphertext, nonce, "test-v1", repeat(t, 'a'), repeat(t, 'b'), now)
}

func repeat(t *testing.T, c byte) string {
	t.Helper()
	out := make([]byte, 64)
	for i := range out {
		out[i] = c
	}
	return string(out)
}

func TestRecognitionAttendanceHTTPEndToEnd(t *testing.T) {
	h := recognitionHarness(t, httpVerifier{score: 0.97}, 0.80)
	admin, adminSesi := h.adminPertama("admin-fast02@example.test")
	_, dosenSesi := h.undangDanMasuk(adminSesi.Access, "dosen-fast02@example.test", "Dosen Sintetis", "dosen")
	_, mhsSesi := h.undangDanMasuk(adminSesi.Access, "mhs-fast02@example.test", "Mahasiswa Sintetis", "mahasiswa")

	classID := h.buatKelas("FAST02-SYN", "Kelas Sintetis")
	personID := h.buatPeserta("FAST02-NIM", "Mahasiswa Sintetis")
	h.execSQL(`UPDATE people SET account_user_id=? WHERE id=?`, mhsSesi.UserID, personID)
	h.execSQL(`INSERT INTO class_memberships(class_id,person_id,created_by) VALUES(?,?,?)`, classID, personID, admin.ID)
	h.execSQL(`INSERT INTO class_lecturers(class_id,user_id,assigned_by) VALUES(?,?,?)`, classID, dosenSesi.UserID, admin.ID)
	h.seedRecognition(t, personID, mhsSesi.UserID, admin.ID)

	tutup := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
	sessionData := h.harapSukses(h.kirim(http.MethodPost, "/api/v1/sessions", map[string]any{"class_id": classID, "title": "Pertemuan", "closes_at": tutup}, dosenSesi.Access), http.StatusCreated)
	sessionID, _ := sessionData["id"].(string)
	if sessionID == "" {
		t.Fatalf("sesi tanpa id: %v", sessionData)
	}
	h.harapSukses(h.kirim(http.MethodPost, "/api/v1/sessions/"+sessionID+"/open", map[string]any{}, dosenSesi.Access), http.StatusOK)

	first := h.kirimGambar("/api/v1/sessions/"+sessionID+"/recognition-checkins", mhsSesi.Access, []byte("jpeg-sintetis"), "recognition-http-0001")
	if first.Status != http.StatusCreated {
		t.Fatalf("status=%d badan=%s", first.Status, first.Rec.Body.String())
	}
	record := h.harapSukses(first, http.StatusCreated)
	if record["status"] != "present" || record["source"] != "recognition" {
		t.Fatalf("record=%v", record)
	}
	if got, _ := record["confidence"].(float64); got != 0.97 {
		t.Fatalf("confidence=%v", record["confidence"])
	}

	replay := h.kirimGambar("/api/v1/sessions/"+sessionID+"/recognition-checkins", mhsSesi.Access, []byte("jpeg-sintetis"), "recognition-http-0001")
	if replay.Status != http.StatusCreated || h.harapSukses(replay, http.StatusCreated)["id"] != record["id"] {
		t.Fatalf("replay status=%d badan=%s", replay.Status, replay.Rec.Body.String())
	}

	recap := h.harapSuksesLarik(h.kirim(http.MethodGet, "/api/v1/sessions/"+sessionID+"/attendance", nil, dosenSesi.Access), http.StatusOK)
	if len(recap) != 1 {
		t.Fatalf("rekap=%v", recap)
	}
	row := recap[0].(map[string]any)
	if row["status"] != "present" || row["source"] != "recognition" {
		t.Fatalf("rekap=%v", row)
	}
	own := h.harapSuksesLarik(h.kirim(http.MethodGet, "/api/v1/me/attendance", nil, mhsSesi.Access), http.StatusOK)
	if len(own) != 1 || own[0].(map[string]any)["status"] != "present" {
		t.Fatalf("riwayat sendiri=%v", own)
	}

	duplicate := h.kirimGambar("/api/v1/sessions/"+sessionID+"/recognition-checkins", mhsSesi.Access, []byte("jpeg-lain"), "recognition-http-0002")
	h.harapGalat(duplicate, http.StatusConflict, "ALREADY_CHECKED_IN")

	wrongRole := h.kirimGambar("/api/v1/sessions/"+sessionID+"/recognition-checkins", dosenSesi.Access, []byte("jpeg"), "")
	h.harapGalat(wrongRole, http.StatusForbidden, codeForbiddenRole)

	wrongType := h.kirim(http.MethodPost, "/api/v1/sessions/"+sessionID+"/recognition-checkins", map[string]any{"x": 1}, mhsSesi.Access)
	if wrongType.Status != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong type status=%d", wrongType.Status)
	}
}

func TestRecognitionRouteAbsentWithoutInjection(t *testing.T) {
	h := newHarnessAuth(t)
	_, adminSesi := h.adminPertama("admin-fast02b@example.test")
	missing := h.kirim(http.MethodPost, "/api/v1/sessions/tidak-ada/recognition-checkins", map[string]any{}, adminSesi.Access)
	if missing.Status != http.StatusNotFound {
		t.Fatalf("status=%d, ingin 404 karena route tidak dipasang", missing.Status)
	}
}
