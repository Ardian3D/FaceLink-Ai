package auth

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
)

type recognitionFixture struct {
	s        *Store
	db       *database.DB
	clock    *clock.Fake
	admin    User
	lecturer User
	student  User
	class    Class
	person   Person
	session  ClassSession
}

// bukaSchema8 menerapkan migrasi sintetis 00007/00008 pada database disposable.
func bukaSchema8(t *testing.T) (*Store, *database.DB, *clock.Fake) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(root, "facelink.db"))
	if err != nil {
		t.Fatalf("database.Open() gagal: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, source, _, _ := runtime.Caller(0)
	combined, err := enrollmentfixture.PrepareMigrations(filepath.Join(filepath.Dir(source), "..", "..", "migrations"), filepath.Join(root, "migration-files"))
	if err != nil {
		t.Fatalf("PrepareMigrations() gagal: %v", err)
	}
	if _, err = migrations.Run(ctx, db, combined); err != nil {
		t.Fatalf("migrasi schema8 gagal: %v", err)
	}
	jam := clock.NewFake(waktuUji)
	return NewStore(db, jam), db, jam
}

func newRecognitionFixture(t *testing.T) recognitionFixture {
	t.Helper()
	s, db, clk := bukaSchema8(t)
	admin := core01Admin(t, s, db)
	lecturer := core01User(t, s, db, admin.ID, "fast02-lecturer", RoleDosen, StatusActive)
	student := core01User(t, s, db, admin.ID, "fast02-student", RoleMahasiswa, StatusActive)
	class, err := s.CreateClass(context.Background(), admin.ID, "FAST02-SYN", "Kelas Sintetis")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignLecturer(context.Background(), admin.ID, class.ID, lecturer.ID); err != nil {
		t.Fatal(err)
	}
	person := core01Person(t, s, admin.ID, "FAST02-NIM")
	if _, err := s.LinkPersonAccount(context.Background(), admin.ID, person.ID, student.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddClassMember(context.Background(), admin.ID, class.ID, person.ID); err != nil {
		t.Fatal(err)
	}
	late := clk.Now().Add(10 * time.Minute)
	draft, err := s.CreateClassSession(context.Background(), lecturer.ID, CreateClassSessionInput{ClassID: class.ID, Title: "Pertemuan", ClosesAt: clk.Now().Add(time.Hour), LateAfter: &late}, "")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := s.OpenClassSession(context.Background(), lecturer.ID, draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	return recognitionFixture{s, db, clk, admin, lecturer, student, class, person, opened}
}

// seedEnrollment membuat rantai consent→enrollment→submission→template yang
// memenuhi seluruh CHECK dan trigger sintetis. Envelope boleh dummy untuk uji
// keputusan attendance; faceverify diuji terpisah dengan envelope nyata.
func (f recognitionFixture) seedConsent(t *testing.T) string {
	t.Helper()
	consentID := ids.New()
	now := formatWaktu(f.clock.Now())
	if _, err := f.db.ExecContext(context.Background(), `INSERT INTO consent_records
		(id,person_id,purpose,status,granted_at,method,recorded_by,subject_user_id,created_at)
		VALUES(?,?,'face_enrollment','granted',?,'written',?,?,?)`, consentID, f.person.ID, now, f.admin.ID, f.student.ID, now); err != nil {
		t.Fatalf("consent: %v", err)
	}
	return consentID
}

func (f recognitionFixture) seedEnrollment(t *testing.T, ciphertext, nonce []byte, aad, keyVersion string) string {
	t.Helper()
	templateID, enrollmentID, submissionID := ids.New(), ids.New(), ids.New()
	consentID := f.seedConsent(t)
	now := formatWaktu(f.clock.Now())
	photoExpires := formatWaktu(f.clock.Now().Add(time.Hour))
	if _, err := f.db.ExecContext(context.Background(), `INSERT INTO face_enrollments
		(id,person_id,status,sample_count,enrolled_at,created_by,created_at,updated_at)
		VALUES(?,?,'active',1,?,?,?,?)`, enrollmentID, f.person.ID, now, f.admin.ID, now, now); err != nil {
		t.Fatalf("enrollment: %v", err)
	}
	if _, err := f.db.ExecContext(context.Background(), `INSERT INTO face_enrollment_submissions
		(id,person_id,subject_user_id,subject_session_id,subject_session_epoch,consent_id,status,submitted_at,photo_expires_at,
		 canonical_sha256,revision,captured_epoch,review_decision,reviewer_admin_id,reviewer_epoch,reviewed_at,identity_check_method,
		 identity_attestation_version,campus_check_ref,updated_at)
		VALUES(?,?,?,'synthetic-session',0,?,'APPROVED_PROCESSING',?,?,?,1,0,'APPROVED',?,1,?,'CAMPUS_AUTHORIZED_CHECK','synthetic-v1','synthetic-check',?)`,
		submissionID, f.person.ID, f.student.ID, consentID, now, photoExpires, repeatHex('c'), f.admin.ID, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(context.Background(), `INSERT INTO face_templates
		(id,person_id,activation_enrollment_id,consent_id,submission_id,ciphertext,nonce,aad,envelope_version,algorithm,key_version,
		 embedding_dim,dtype,model_id,model_version,model_checksum,detector_id,detector_version,detector_checksum,pipeline_revision,synthetic_only,created_at)
		VALUES(?,?,?,?,?,?,?,?,2,'AES-256-GCM',?,128,'float32-le','yunet','2023mar',?,'sface','2021dec',?,'revision-1',1,?)`,
		templateID, f.person.ID, enrollmentID, consentID, submissionID, ciphertext, nonce, aad, keyVersion,
		repeatHex('a'), repeatHex('b'), now); err != nil {
		t.Fatal(err)
	}
	return templateID
}

func repeatHex(c byte) string {
	b := make([]byte, 64)
	for i := range b {
		b[i] = c
	}
	return string(b)
}

func (f recognitionFixture) attendanceCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM attendance_records WHERE session_id=?`, f.session.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func dummyEnvelope() ([]byte, []byte, string, string) {
	ciphertext := make([]byte, 528)
	nonce := make([]byte, 12)
	for i := range nonce {
		nonce[i] = byte(i + 1)
	}
	return ciphertext, nonce, "dummy-aad", "test-key-v1"
}

func seedDummyEnvelope(t *testing.T, f recognitionFixture) string {
	t.Helper()
	ciphertext, nonce, aad, keyVersion := dummyEnvelope()
	return f.seedEnrollment(t, ciphertext, nonce, aad, keyVersion)
}

// fakeVerifier mengembalikan skor tetap atau galat, dan dapat menjalankan efek
// samping untuk mensimulasikan perubahan sesi saat pemrosesan berlangsung.
type fakeVerifier struct {
	score float64
	err   error
	hook  func()
	calls int
}

func (f *fakeVerifier) Verify(ctx context.Context, personID string, jpeg []byte) (float64, error) {
	f.calls++
	if f.hook != nil {
		f.hook()
	}
	return f.score, f.err
}
