package faceverify_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentcv"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/faceverify"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
)

type memoryKey struct{}

func (memoryKey) Active(context.Context, string) (string, []byte, error) {
	return "e2e-v1", keyBytes(), nil
}
func (memoryKey) ByVersion(context.Context, string, string) ([]byte, error) { return keyBytes(), nil }

func keyBytes() []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = byte(i + 1)
	}
	return out
}

func envOrSkip(t *testing.T, key string) string {
	t.Helper()
	value := os.Getenv(key)
	if value == "" {
		t.Skipf("%s tidak diatur; E2E model nyata dilewati", key)
	}
	return value
}

// TestRealModelRecognitionAttendanceEndToEnd membuktikan rantai sintetis penuh:
// enrollment ACTIVE dengan YuNet/SFace nyata, lalu absensi pengenalan 1:1,
// rekap dosen, dan riwayat mahasiswa. Hanya berjalan bila model/fixture lokal
// diberikan lewat environment.
func TestRealModelRecognitionAttendanceEndToEnd(t *testing.T) {
	python := envOrSkip(t, "FACELINK_CV_PYTHON")
	engineDir := envOrSkip(t, "FACELINK_CV_ENGINE_DIR")
	modelDir := envOrSkip(t, "FACELINK_CV_MODEL_DIR")
	fixturePath := envOrSkip(t, "FACELINK_SYNTHETIC_FIXTURE")
	fixture, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	processor, err := enrollmentcv.New(python, engineDir, modelDir)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	root := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(root, "e2e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, source, _, _ := runtime.Caller(0)
	combined, err := enrollmentfixture.PrepareMigrations(filepath.Join(filepath.Dir(source), "..", "..", "migrations"), filepath.Join(root, "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Run(ctx, db, combined); err != nil {
		t.Fatal(err)
	}

	clk := clock.NewFake(time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC))
	now := clk.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	adminID, studentID := ids.New(), ids.New()
	personID := ids.New()
	userSession, adminSession := ids.New(), ids.New()
	classID := ids.New()
	for _, u := range []struct{ id, role string }{{studentID, "mahasiswa"}, {adminID, "admin"}} {
		if _, err = db.ExecContext(ctx, `INSERT INTO users(id,email,display_name,role,status) VALUES(?,?,?,?,'active')`, u.id, u.id+"@example.invalid", "Synthetic", u.role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO people(id,external_code,display_name,account_user_id,identity_reference,identity_verified_at) VALUES(?,?,'Synthetic',?,'roster',?)`, personID, ids.New(), studentID, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO classes(id,code,title) VALUES(?,?,'Synthetic class')`, classID, ids.New()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO class_memberships(class_id,person_id,created_by) VALUES(?,?,?)`, classID, personID, adminID); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct{ id, user string }{{userSession, studentID}, {adminSession, adminID}} {
		if _, err = db.ExecContext(ctx, `INSERT INTO session_tokens(id,user_id,access_hash,refresh_hash,access_expires_at,refresh_expires_at,absolute_expires_at) VALUES(?,?,?,?,?,?,?)`,
			s.id, s.user, ids.New(), ids.New(), clk.Now().Add(time.Hour).UTC().Format("2006-01-02T15:04:05.000Z"), clk.Now().Add(7*24*time.Hour).UTC().Format("2006-01-02T15:04:05.000Z"), clk.Now().Add(30*24*time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")); err != nil {
			t.Fatal(err)
		}
	}

	keys := memoryKey{}
	files, err := enrollmentsecure.NewFileStore(filepath.Join(root, "ciphertext"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := enrollment.New(db, clk, keys, files, processor)
	if err != nil {
		t.Fatal(err)
	}
	run := func(r enrollment.Request) enrollment.Result {
		t.Helper()
		result, err := service.Execute(ctx, r)
		if err != nil {
			t.Fatalf("%s: %v", r.Action, err)
		}
		return result
	}
	studentRequest := func(a enrollment.Action) enrollment.Request {
		return enrollment.Request{Action: a, ActorID: studentID, SessionID: userSession, RequestID: ids.New(), IdempotencyKey: ids.New()}
	}
	adminRequest := func(a enrollment.Action) enrollment.Request {
		return enrollment.Request{Action: a, ActorID: adminID, SessionID: adminSession, RequestID: ids.New(), IdempotencyKey: ids.New()}
	}
	notice := run(studentRequest(enrollment.Notice))
	grant := studentRequest(enrollment.Grant)
	grant.IfMatch = notice.ETag
	grant.NoticeVersion = enrollment.NoticeVersion
	grant.Accepted = true
	consent := run(grant).Data.(enrollment.MutationReceipt).ResourceID

	submit := studentRequest(enrollment.Submit)
	submit.ConsentID = consent
	submit.JPEG = fixture
	submission := run(submit).Data.(enrollment.MutationReceipt).ResourceID
	detail := adminRequest(enrollment.Detail)
	detail.TargetID = submission
	view := run(detail)
	approve := adminRequest(enrollment.Approve)
	approve.TargetID = submission
	approve.IfMatch = view.ETag
	approve.Confirmed = true
	approve.IdentityCheckMethod = "CAMPUS_AUTHORIZED_CHECK"
	approve.AttestationVersion = "synthetic-v1"
	approve.CampusCheckRef = ids.New()
	run(approve)
	if err = service.ProcessNext(ctx); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	var templateCount int
	if err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM face_templates WHERE person_id=?`, personID).Scan(&templateCount); err != nil || templateCount != 1 {
		t.Fatalf("template=%d err=%v", templateCount, err)
	}

	store := auth.NewStore(db, clk)
	verifier, err := faceverify.New(db, keys, processor)
	if err != nil {
		t.Fatal(err)
	}
	store.SetRecognition(verifier, 0.60) // test-only; bukan threshold production
	lecturerID := ids.New()
	if _, err = db.ExecContext(ctx, `INSERT INTO users(id,email,display_name,role,status) VALUES(?,?,?,'dosen','active')`, lecturerID, lecturerID+"@example.invalid", "Dosen E2E"); err != nil {
		t.Fatal(err)
	}
	lecturer := auth.User{ID: lecturerID, Role: auth.RoleDosen, Status: auth.StatusActive}
	class, err := store.CreateClass(ctx, adminID, "FAST02-E2E", "Kelas E2E")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AssignLecturer(ctx, adminID, class.ID, lecturer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AddClassMember(ctx, adminID, class.ID, personID); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateClassSession(ctx, lecturer.ID, auth.CreateClassSessionInput{ClassID: class.ID, Title: "Pertemuan", ClosesAt: clk.Now().Add(time.Hour)}, "")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.OpenClassSession(ctx, lecturer.ID, draft.ID)
	if err != nil {
		t.Fatal(err)
	}

	record, status, err := store.RecordRecognitionAttendance(ctx, studentID, opened.ID, fixture, "e2e-recognition-0001")
	if err != nil || status != 201 {
		t.Fatalf("recognition status=%d err=%v", status, err)
	}
	if record.Status != "present" || record.Source == nil || *record.Source != "recognition" {
		t.Fatalf("record=%+v", record)
	}
	if record.Confidence == nil || *record.Confidence < 0.6 {
		t.Fatalf("confidence=%v", record.Confidence)
	}
	recap, counts, err := store.ListSessionAttendance(ctx, lecturer.ID, opened.ID, auth.AttendanceQuery{})
	if err != nil || len(recap) != 1 || counts.Present != 1 {
		t.Fatalf("recap=%d counts=%+v err=%v", len(recap), counts, err)
	}
	own, err := store.ListOwnAttendance(ctx, studentID, auth.OwnAttendanceQuery{})
	if err != nil || len(own) != 1 || own[0].Status != "present" {
		t.Fatalf("own=%+v err=%v", own, err)
	}
}
