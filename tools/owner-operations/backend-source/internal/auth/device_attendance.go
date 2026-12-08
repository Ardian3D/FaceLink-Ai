package auth

import (
	"context"
	"database/sql"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/scanapproval"
	"log"
	"math"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/audit"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
)

// Existing synthetic threshold, never a calibrated human recognition claim.
const SyntheticRosterThreshold = 0.60
const syntheticAmbiguityMargin = 0.05

type DevicePilotScope interface {
	Tables(string) string
	AdmitTx(context.Context, *sql.Conn, string, string, string, string) error
}

func (s *Store) SetPilotDeviceRecognition(m DeviceRosterMatcher, scope DevicePilotScope) {
	s.deviceMatcher = m
	s.pilotDeviceScope = scope
}

type DeviceRosterMatcher interface {
	ScoreRoster(context.Context, *sql.Conn, []string, enrollment.ProcessingResult) ([]float64, error)
}

// Startup injection only; normal production Store never enables this path.
func (s *Store) SetDeviceRecognition(m DeviceRosterMatcher) {
	s.deviceMatcher = m
	s.pilotDeviceScope = nil
}
func (s *Store) DeviceRecognitionAvailable() bool { return s != nil && s.deviceMatcher != nil }

// RecordDeviceAttendanceTx shares the ingress BEGIN IMMEDIATE transaction after
// token-epoch/scope revalidation. It writes the SAME attendance_records consumed
// by existing Dosen recap/manual correction. Never accepts a device person ID.
func (s *Store) RecordDeviceAttendanceTx(ctx context.Context, conn *sql.Conn, device, sessionID, classID string, probe enrollment.ProcessingResult) (string, error) {
	if !s.DeviceRecognitionAvailable() || (!probe.Manifest.SyntheticOnly && s.pilotDeviceScope == nil) {
		return "", ErrRecognitionUnavailable
	}
	if s.pilotDeviceScope != nil {
		if e := s.pilotDeviceScope.AdmitTx(ctx, conn, device, sessionID, classID, ""); e != nil {
			return "", ErrRecognitionUnavailable
		}
	}
	session, err := recognitionSessionTx(ctx, conn, sessionID)
	if err != nil {
		return "", err
	}
	if session.DeviceID == nil || *session.DeviceID != device || session.ClassID != classID {
		return "", ErrClassMismatch
	}
	if err := recognitionWindow(session, s.waktuSekarang()); err != nil {
		return "", err
	}
	// Resolve only current, explicitly consenting, verified ACTIVE roster subjects.
	// Session authentication is deliberately not required to stay logged in after
	// approved enrollment: normal logout is not a consent withdrawal (P0).
	query := `SELECT p.id FROM class_memberships m
	 JOIN people p ON p.id=m.person_id
	 JOIN users u ON u.id=p.account_user_id AND u.role='mahasiswa' AND u.status='active'
	 JOIN classes k ON k.id=m.class_id AND k.status='active' AND k.deleted_at IS NULL
	 JOIN face_templates t ON t.person_id=p.id
	 JOIN face_enrollment_submissions e ON e.id=t.submission_id AND e.person_id=p.id
	  AND e.subject_user_id=u.id AND e.consent_id=t.consent_id AND e.captured_epoch=p.biometric_epoch
	 JOIN consent_records g ON g.id=t.consent_id AND g.person_id=p.id AND g.subject_user_id=u.id
	 JOIN face_enrollments a ON a.id=t.activation_enrollment_id AND a.id=e.activated_enrollment_id AND a.person_id=p.id
	 WHERE m.class_id=? AND m.left_at IS NULL AND p.status='active' AND p.deleted_at IS NULL
	 AND trim(COALESCE(p.identity_reference,''))<>'' AND trim(COALESCE(p.identity_verified_at,''))<>''
	 AND e.status='ACTIVE' AND e.review_decision='APPROVED'
	 AND g.status='granted' AND g.purpose='face_enrollment' AND g.method='digital_explicit'
	 AND a.status='active' AND a.model_name=t.model_id AND a.model_version=t.model_version
	 AND lower(a.model_checksum)=lower(t.model_checksum) AND t.synthetic_only=1
	 AND t.envelope_version=2 AND t.embedding_dim=128 AND t.dtype='float32-le'
	 ORDER BY p.id LIMIT 65`
	if s.pilotDeviceScope != nil {
		query = s.pilotDeviceScope.Tables(query)
	}
	rows, err := conn.QueryContext(ctx, query, classID)
	if err != nil {
		return "", err
	}
	people := []string{}
	for rows.Next() {
		var person string
		if err := rows.Scan(&person); err != nil {
			rows.Close()
			return "", err
		}
		if s.pilotDeviceScope != nil && s.pilotDeviceScope.AdmitTx(ctx, conn, device, sessionID, classID, person) != nil {
			continue
		}
		people = append(people, person)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	if len(people) > 64 {
		return "", ErrRecognitionUnavailable
	}
	scores, err := s.deviceMatcher.ScoreRoster(ctx, conn, people, probe)
	if err != nil {
		return "", err
	}
	if len(scores) != len(people) {
		return "", ErrRecognitionUnavailable
	}
	best, second, winner := -2.0, -2.0, -1
	for i, score := range scores {
		if math.IsNaN(score) || math.IsInf(score, 0) || score < -1 || score > 1 {
			return "", ErrRecognitionUnavailable
		}
		if score > best {
			second, best, winner = best, score, i
		} else if score > second {
			second = score
		}
	}
	decision := "no_match"
	if best >= SyntheticRosterThreshold {
		decision = "ambiguous"
		if second < SyntheticRosterThreshold && best-second >= syntheticAmbiguityMargin {
			decision = "attendance_recorded"
		}
	}
	if g, ok := scanapproval.FromContext(ctx); ok && g.Phase == scanapproval.Attendance {
		log.Printf("capture_match challenge=%s session=%s candidates=%d similarity=%.6f threshold=%.2f decision=%s", g.Challenge, sessionID, len(scores), best, SyntheticRosterThreshold, decision)
	}
	stage := decision
	if decision == "attendance_recorded" {
		stage = "matched"
	}
	if winner >= 0 {
		threshold := float64(SyntheticRosterThreshold)
		livetelemetry.ObserveCapture(ctx, livetelemetry.Observation{Stage: stage, From: "yunet", Similarity: &best, Threshold: &threshold})
	} else {
		livetelemetry.ObserveCapture(ctx, livetelemetry.Observation{Stage: "no_match", From: "yunet"})
	}
	if decision == "attendance_recorded" {
		if g, ok := scanapproval.FromContext(ctx); ok && (g.Phase != scanapproval.Attendance || g.Device != device || g.Session != sessionID || g.Fixture != "A" || g.ExpectedPerson != people[winner]) {
			return "", ErrRecognitionUnavailable
		}
		if s.pilotDeviceScope != nil {
			if e := s.pilotDeviceScope.AdmitTx(ctx, conn, device, sessionID, classID, people[winner]); e != nil {
				return "", ErrRecognitionUnavailable
			}
		}
		record, created, err := s.recordRecognizedTx(ctx, conn, "device", device, session, people[winner], best, true)
		if err != nil {
			return "", err
		}
		if created && s.attendanceNotifications != nil {
			// Notification subsystem errors must not erase valid attendance. Savepoint
			// protects against a partially queued recipient set; reconciler can repair it.
			if _, qe := conn.ExecContext(ctx, "SAVEPOINT push_enqueue"); qe == nil {
				qe = s.attendanceNotifications.QueueAttendanceTx(ctx, conn, record.ID)
				if qe != nil {
					_, _ = conn.ExecContext(ctx, "ROLLBACK TO push_enqueue")
					_ = audit.NewWriter(conn, s.clk).Record(ctx, audit.Event{ActorType: audit.ActorSystem, Action: "push.enqueue_failed", EntityType: "attendance_record", EntityID: record.ID, Result: audit.ResultFailure})
				}
				_, _ = conn.ExecContext(ctx, "RELEASE push_enqueue")
			}
		}
		if !created {
			decision = "already_recorded"
		}
	}
	// A safe decision summary, no person/score/vector/image in camera receipt/audit.
	if err := audit.NewWriter(conn, s.clk).Record(ctx, audit.Event{
		ActorType: audit.ActorDevice, ActorID: device, Action: "device.recognition.decided",
		EntityType: "attendance_session", EntityID: sessionID, Result: audit.ResultSuccess,
		Metadata: map[string]string{"reason_code": decision, "session_id": sessionID},
	}); err != nil {
		return "", err
	}
	return decision, nil
}

// Common recognition mutation used by student 1:1 and device roster matching.
// Existing manual/corrected records are never replaced by a recognition retry.
func (s *Store) recordRecognizedTx(ctx context.Context, conn *sql.Conn, actorType, actor string, session ClassSession, person string, similarity float64, duplicateOK bool) (AttendanceRecord, bool, error) {
	now := core02Time(s.waktuSekarang())
	if err := recognitionWindow(session, now); err != nil {
		return AttendanceRecord{}, false, err
	}
	status := "present"
	if session.LateAfter != nil && now.After(*session.LateAfter) {
		status = "late"
	}
	result, err := conn.ExecContext(ctx, `INSERT INTO attendance_records
	 (id,session_id,person_id,status,source,confidence,checked_in_at,created_at,updated_at)
	 VALUES(?,?,?,?,'recognition',?,?,?,?) ON CONFLICT(session_id,person_id) DO NOTHING`,
		ids.New(), session.ID, person, status, similarity, formatWaktu(now), formatWaktu(now), formatWaktu(now))
	if err != nil {
		return AttendanceRecord{}, false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return AttendanceRecord{}, false, err
	}
	if count == 0 && !duplicateOK {
		return AttendanceRecord{}, false, ErrAlreadyCheckedIn
	}
	record, err := scanAttendanceRecord(conn.QueryRowContext(ctx, `SELECT `+attendanceRecordColumns+` FROM attendance_records r WHERE r.session_id=? AND r.person_id=?`, session.ID, person))
	if err != nil || count == 0 {
		return record, false, err
	}
	err = audit.NewWriter(conn, s.clk).Record(ctx, audit.Event{
		ActorType: audit.ActorType(actorType), ActorID: actor, Action: "attendance.recognition_recorded",
		EntityType: "attendance_record", EntityID: record.ID, Result: audit.ResultSuccess,
		Metadata: map[string]string{"session_id": session.ID, "source_after": "recognition", "status_after": status, "checked_in_at_after": formatWaktu(now)},
	})
	return record, true, err
}

// Explicit optional transport adapter, injected only into the isolated runtime.
type AttendanceNotifications interface {
	QueueAttendanceTx(context.Context, *sql.Conn, string) error
}

func (s *Store) SetAttendanceNotifications(n AttendanceNotifications) { s.attendanceNotifications = n }
