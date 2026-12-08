package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/go-chi/chi/v5"
)

// registerRecognitionRoutes memasang absensi pengenalan hanya bila verifier
// eksplisit sudah dipasang. Binari cmd/server tidak pernah memasangnya.
func (s Server) registerRecognitionRoutes(r chi.Router) {
	if s.Accounts == nil || !s.Accounts.RecognitionAvailable() {
		return
	}
	r.With(requireRole(s, auth.RoleMahasiswa)).Post("/sessions/{session_id}/recognition-checkins", s.handleRecognitionCheckIn)
}

func (s Server) handleRecognitionCheckIn(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "image/jpeg" {
		writeErrorCode(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Badan permintaan harus image/jpeg.")
		return
	}
	key, ok := core02Key(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
	// This handler owns the probe bytes; release their contents on every exit,
	// including policy/model failures. This is not forensic memory erasure.
	defer clear(body)
	if err != nil || len(body) == 0 || len(body) > 1<<20 {
		writeErrorCode(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Ukuran gambar melebihi batas yang diizinkan.")
		return
	}
	result, status, err := s.Accounts.RecordRecognitionAttendance(r.Context(), principalID(r), chi.URLParam(r, "session_id"), body, key)
	if err != nil {
		s.recognitionError(w, r, err)
		return
	}
	writeData(w, r, status, result)
}

func (s Server) recognitionError(w http.ResponseWriter, r *http.Request, err error) {
	var failure *auth.RecognitionFailure
	if errors.As(err, &failure) {
		switch failure.Code {
		case "NO_FACE", "MULTIPLE_FACES", "LOW_QUALITY", "FACE_TOO_SMALL", "INVALID_IMAGE":
			writeErrorCode(w, r, http.StatusUnprocessableEntity, failure.Code, "Wajah tidak dapat diverifikasi dari gambar ini.")
		case "MODEL_REVISION_MISMATCH", "INVALID_EMBEDDING", "BIOMETRIC_INTEGRITY":
			writeErrorCode(w, r, http.StatusConflict, "BIOMETRIC_INTEGRITY", "Template biometrik tidak dapat diverifikasi.")
		case "TEMPLATE_UNAVAILABLE":
			writeErrorCode(w, r, http.StatusConflict, "ENROLLMENT_NOT_ACTIVE", "Enrollment biometrik belum aktif.")
		case "AI_ENGINE_TIMEOUT", "EXTRACTION_FAILED", "INFERENCE_FAILED", "MODEL_UNAVAILABLE", "BIOMETRIC_UNAVAILABLE":
			writeErrorCode(w, r, http.StatusServiceUnavailable, failure.Code, "Mesin verifikasi wajah tidak dapat memproses gambar.")
		default:
			writeErrorCode(w, r, http.StatusServiceUnavailable, "AI_ENGINE_UNAVAILABLE", "Mesin verifikasi wajah tidak tersedia.")
		}
		return
	}
	switch {
	case errors.Is(err, auth.ErrRecognitionUnavailable):
		writeErrorCode(w, r, http.StatusServiceUnavailable, "AI_ENGINE_UNAVAILABLE", "Verifikasi wajah tidak dikonfigurasi pada backend ini.")
	case errors.Is(err, auth.ErrRecognitionNoMatch):
		writeErrorCode(w, r, http.StatusConflict, "RECOGNITION_NO_MATCH", "Wajah tidak cocok dengan template mahasiswa ini.")
	case errors.Is(err, auth.ErrConsentNotGranted):
		writeErrorCode(w, r, http.StatusConflict, "CONSENT_NOT_GRANTED", "Persetujuan biometrik tidak aktif.")
	case errors.Is(err, auth.ErrEnrollmentNotActive):
		writeErrorCode(w, r, http.StatusConflict, "ENROLLMENT_NOT_ACTIVE", "Enrollment biometrik belum aktif.")
	case errors.Is(err, auth.ErrSessionNotOpen):
		writeErrorCode(w, r, http.StatusUnprocessableEntity, "SESSION_NOT_OPEN", "Sesi absensi belum dibuka.")
	case errors.Is(err, auth.ErrSessionClosed):
		writeErrorCode(w, r, http.StatusConflict, "SESSION_CLOSED", "Sesi absensi sudah ditutup atau kedaluwarsa.")
	case errors.Is(err, auth.ErrClassMismatch):
		writeErrorCode(w, r, http.StatusUnprocessableEntity, "CLASS_MISMATCH", "Mahasiswa bukan peserta kelas sesi ini.")
	case errors.Is(err, auth.ErrAlreadyCheckedIn):
		writeErrorCode(w, r, http.StatusConflict, "ALREADY_CHECKED_IN", "Kehadiran sudah tercatat untuk sesi ini.")
	case errors.Is(err, auth.ErrNotLinked):
		writeErrorCode(w, r, http.StatusConflict, codeAccountNotLinked, "Akun belum tertaut ke peserta.")
	case errors.Is(err, auth.ErrActorUnauthorized):
		writeErrorCode(w, r, http.StatusForbidden, codeForbiddenRole, "Peran tidak berwenang untuk operasi ini.")
	case errors.Is(err, auth.ErrIdempotencyKeyReused):
		writeErrorCode(w, r, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Kunci idempotensi telah dipakai untuk permintaan berbeda.")
	case errors.Is(err, auth.ErrInvalidInput):
		core02BadRequest(w, r)
	default:
		s.tulisGalatDomain(w, r, err)
	}
}
