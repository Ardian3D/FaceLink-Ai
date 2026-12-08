package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"time"
)

// RecognitionVerifier membandingkan probe sintetis dengan template ACTIVE milik
// person. Implementasi nyata berada di paket faceverify; paket ini hanya
// memutuskan apakah skor cukup untuk mencatat kehadiran.
type RecognitionVerifier interface {
	Verify(ctx context.Context, personID string, jpeg []byte) (float64, error)
}

// RecognitionFailure membawa kode kegagalan model/kualitas yang stabil.
type RecognitionFailure struct{ Code string }

func (e *RecognitionFailure) Error() string { return e.Code }

// FailureCode memenuhi kontrak yang sama dengan verifier nyata.
func (e *RecognitionFailure) FailureCode() string { return e.Code }

// codedFailure adalah kontrak lintas paket: verifier nyata dan fake test tidak
// perlu berbagi tipe beton, cukup berbagi kode kegagalan.
type codedFailure interface{ FailureCode() string }

// SetRecognition memasang verifier dan ambang test-only. Tanpa pemanggilan ini,
// endpoint pengenalan menjawab tidak tersedia dan absensi manual tetap bekerja.
func (s *Store) SetRecognition(verifier RecognitionVerifier, threshold float64) {
	s.recognition, s.recognitionThreshold = verifier, threshold
}

func (s *Store) recognitionReady() bool {
	return s != nil && s.recognition != nil && s.recognitionThreshold > 0 && s.recognitionThreshold <= 1
}

// RecognitionAvailable melaporkan apakah harness sudah memasang verifier.
func (s *Store) RecognitionAvailable() bool { return s.recognitionReady() }

// RecordRecognitionAttendance mencatat kehadiran satu mahasiswa berdasarkan
// verifikasi wajah 1:1 terhadap template miliknya sendiri.
func (s *Store) RecordRecognitionAttendance(ctx context.Context, actorID, sessionID string, jpeg []byte, key string) (AttendanceRecord, int, error) {
	actorID, sessionID = teks(actorID), teks(sessionID)
	if actorID == "" || sessionID == "" || len(jpeg) == 0 {
		return AttendanceRecord{}, 0, ErrInvalidInput
	}
	if !s.recognitionReady() {
		return AttendanceRecord{}, 0, ErrRecognitionUnavailable
	}
	digest := sha256.Sum256(jpeg)
	request, err := newAttendanceIdempotency(key, "/api/v1/sessions/"+sessionID+"/recognition-checkins", map[string]string{
		"session_id": sessionID, "image_sha256": hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return AttendanceRecord{}, 0, err
	}
	var result AttendanceRecord
	code := 201
	replayedResponse := false
	var personID, classID string
	err = s.immediateTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		actor, err := userByIDTx(ctx, conn, actorID)
		if errors.Is(err, ErrNotFound) {
			return ErrActorUnauthorized
		}
		if err != nil {
			return err
		}
		if actor.Role != RoleMahasiswa || actor.Status != StatusActive {
			return ErrActorUnauthorized
		}
		err = conn.QueryRowContext(ctx, `SELECT p.id FROM people p WHERE p.account_user_id=? AND p.status='active' AND p.deleted_at IS NULL
			AND p.identity_reference IS NOT NULL AND trim(p.identity_reference)<>'' AND p.identity_verified_at IS NOT NULL AND trim(p.identity_verified_at)<>''`, actorID).Scan(&personID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotLinked
		}
		if err != nil {
			return err
		}
		session, err := recognitionSessionTx(ctx, conn, sessionID)
		if err != nil {
			return err
		}
		classID = session.ClassID
		if err := recognitionWindow(session, s.waktuSekarang()); err != nil {
			return err
		}
		if err := recognitionEligible(ctx, conn, personID, classID); err != nil {
			return err
		}
		now := core02Time(s.waktuSekarang())
		if saved, replayed, err := request.replay(ctx, conn, actorID, now, &result); err != nil || replayed {
			if replayed {
				code, replayedResponse = saved, true
			}
			return err
		}
		return nil
	})
	if err != nil {
		return AttendanceRecord{}, 0, err
	}
	if replayedResponse {
		return result, code, nil
	}

	// Pemrosesan model terjadi di luar transaksi tulis. Status sesi, consent,
	// dan template diperiksa ulang sebelum baris kehadiran dibuat.
	similarity, verifyErr := s.recognition.Verify(ctx, personID, jpeg)
	if verifyErr != nil {
		return AttendanceRecord{}, 0, recognitionError(verifyErr)
	}
	if math.IsNaN(similarity) || math.IsInf(similarity, 0) || similarity < s.recognitionThreshold {
		return AttendanceRecord{}, 0, ErrRecognitionNoMatch
	}

	err = s.immediateTx(ctx, func(ctx context.Context, conn *sql.Conn) error {
		session, err := recognitionSessionTx(ctx, conn, sessionID)
		if err != nil {
			return err
		}
		if session.ClassID != classID {
			return ErrSessionClosed
		}
		now := core02Time(s.waktuSekarang())
		if err := recognitionWindow(session, now); err != nil {
			return err
		}
		if err := recognitionEligible(ctx, conn, personID, classID); err != nil {
			return err
		}
		result, _, err = s.recordRecognizedTx(ctx, conn, "user", actorID, session, personID, similarity, false)
		if err != nil {
			return err
		}
		return request.save(ctx, conn, actorID, now, 201, result)
	})
	if err != nil {
		return AttendanceRecord{}, 0, err
	}
	return result, 201, nil
}

func recognitionSessionTx(ctx context.Context, conn *sql.Conn, sessionID string) (ClassSession, error) {
	session, err := scanClassSession(conn.QueryRowContext(ctx, `SELECT `+classSessionColumns+classSessionCountsColumns+` FROM attendance_sessions s WHERE s.id=?`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return ClassSession{}, ErrNotFound
	}
	return session, err
}

func recognitionWindow(session ClassSession, now time.Time) error {
	switch session.Status {
	case "draft":
		return ErrSessionNotOpen
	case "cancelled", "closed":
		return ErrSessionClosed
	}
	if session.StartedAt == nil {
		return ErrSessionNotOpen
	}
	if now.Before(*session.StartedAt) || !now.Before(session.ClosesAt) {
		return ErrSessionClosed
	}
	return nil
}

func recognitionEligible(ctx context.Context, conn *sql.Conn, personID, classID string) error {
	var member int
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM class_memberships WHERE class_id=? AND person_id=? AND left_at IS NULL)`, classID, personID).Scan(&member); err != nil {
		return err
	}
	if member == 0 {
		return ErrClassMismatch
	}
	var consent int
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM consent_records WHERE person_id=? AND purpose='face_enrollment' AND status='granted')`, personID).Scan(&consent); err != nil {
		return err
	}
	if consent == 0 {
		return ErrConsentNotGranted
	}
	var template int
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM face_templates WHERE person_id=?)`, personID).Scan(&template); err != nil {
		return err
	}
	if template == 0 {
		return ErrEnrollmentNotActive
	}
	return nil
}

func recognitionError(err error) error {
	var coded codedFailure
	if errors.As(err, &coded) {
		code := coded.FailureCode()
		switch code {
		case "NO_FACE", "MULTIPLE_FACES", "LOW_QUALITY", "FACE_TOO_SMALL", "INVALID_IMAGE":
			return &RecognitionFailure{Code: code}
		case "MODEL_REVISION_MISMATCH", "INVALID_EMBEDDING", "BIOMETRIC_INTEGRITY", "TEMPLATE_UNAVAILABLE",
			"AI_ENGINE_TIMEOUT", "EXTRACTION_FAILED", "INFERENCE_FAILED", "MODEL_UNAVAILABLE", "BIOMETRIC_UNAVAILABLE":
			return &RecognitionFailure{Code: code}
		}
	}
	return &RecognitionFailure{Code: "AI_ENGINE_UNAVAILABLE"}
}
