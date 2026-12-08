package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRecognitionAttendanceRecordsReplaysAndAudits(t *testing.T) {
	f := newRecognitionFixture(t)
	seedDummyEnvelope(t, f)
	verifier := &fakeVerifier{score: 0.985}
	f.s.SetRecognition(verifier, 0.80)

	first, status, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("fixture-bytes"), "recognition-key-0001")
	if err != nil || status != 201 {
		t.Fatalf("status=%d err=%v", status, err)
	}
	if first.Status != "present" || first.Source == nil || *first.Source != "recognition" || first.Confidence == nil || *first.Confidence != 0.985 {
		t.Fatalf("record=%+v", first)
	}
	if got := f.attendanceCount(t); got != 1 {
		t.Fatalf("attendance rows=%d", got)
	}
	if got := hitung(t, f.db, `SELECT COUNT(*) FROM audit_events WHERE action='attendance.recognition_recorded'`); got != 1 {
		t.Fatalf("audit=%d", got)
	}

	replay, replayStatus, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("fixture-bytes"), "recognition-key-0001")
	if err != nil || replayStatus != 201 || replay.ID != first.ID {
		t.Fatalf("replay status=%d id=%s err=%v", replayStatus, replay.ID, err)
	}
	if verifier.calls != 1 {
		t.Fatalf("replay menjalankan model lagi: calls=%d", verifier.calls)
	}
	if got := f.attendanceCount(t); got != 1 {
		t.Fatalf("replay menambah baris: %d", got)
	}
	if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("different-image"), "recognition-key-0001"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("key reuse err=%v", err)
	}
}

func TestRecognitionAttendanceLatencyDerivation(t *testing.T) {
	f := newRecognitionFixture(t)
	seedDummyEnvelope(t, f)
	f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
	f.clock.Advance(11 * time.Minute)
	record, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("late"), "recognition-late-0001")
	if err != nil {
		t.Fatal(err)
	}
	if record.Status != "late" {
		t.Fatalf("status=%s", record.Status)
	}
}

func TestRecognitionAttendanceRejectsIneligibleWithoutWriting(t *testing.T) {
	base := func(t *testing.T) recognitionFixture {
		f := newRecognitionFixture(t)
		seedDummyEnvelope(t, f)
		return f
	}
	t.Run("low score", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.42}, 0.8)
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrRecognitionNoMatch) {
			t.Fatalf("err=%v", err)
		}
		if f.attendanceCount(t) != 0 {
			t.Fatal("baris ditulis")
		}
	})
	t.Run("draft session", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if _, err := f.s.CloseClassSession(context.Background(), f.lecturer.ID, f.session.ID, "ganti draft"); err != nil {
			t.Fatal(err)
		}
		draft, err := f.s.CreateClassSession(context.Background(), f.lecturer.ID, CreateClassSessionInput{ClassID: f.class.ID, ClosesAt: f.clock.Now().Add(2 * time.Hour)}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, draft.ID, []byte("x"), ""); !errors.Is(err, ErrSessionNotOpen) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("closed session", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if _, err := f.s.CloseClassSession(context.Background(), f.lecturer.ID, f.session.ID, "selesai"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrSessionClosed) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("class mismatch", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if err := f.s.RemoveClassMember(context.Background(), f.admin.ID, f.class.ID, f.person.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrClassMismatch) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("consent withdrawn", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if _, err := f.db.ExecContext(context.Background(), `UPDATE consent_records SET status='withdrawn',withdrawn_at=? WHERE person_id=?`, formatWaktu(f.clock.Now()), f.person.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrConsentNotGranted) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("no active template", func(t *testing.T) {
		f := newRecognitionFixture(t)
		f.seedConsent(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrEnrollmentNotActive) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("unlinked account", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if err := f.s.UnlinkPersonAccount(context.Background(), f.admin.ID, f.person.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("non student actor", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.lecturer.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrActorUnauthorized) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("model failure", func(t *testing.T) {
		f := base(t)
		f.s.SetRecognition(&fakeVerifier{err: &RecognitionFailure{Code: "NO_FACE"}}, 0.8)
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !isRecognitionCode(err, "NO_FACE") {
			t.Fatalf("err=%v", err)
		}
		if f.attendanceCount(t) != 0 {
			t.Fatal("baris ditulis saat model gagal")
		}
	})
	t.Run("session closed during processing", func(t *testing.T) {
		f := base(t)
		verifier := &fakeVerifier{score: 0.99}
		verifier.hook = func() {
			if _, err := f.s.CloseClassSession(context.Background(), f.lecturer.ID, f.session.ID, "ditutup saat proses"); err != nil {
				t.Errorf("close: %v", err)
			}
		}
		f.s.SetRecognition(verifier, 0.8)
		if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrSessionClosed) {
			t.Fatalf("err=%v", err)
		}
		if f.attendanceCount(t) != 0 {
			t.Fatal("baris ditulis setelah sesi ditutup")
		}
	})
}

func TestRecognitionDuplicateAndConcurrency(t *testing.T) {
	f := newRecognitionFixture(t)
	seedDummyEnvelope(t, f)
	f.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
	if _, _, err := f.s.RecordManualAttendance(context.Background(), f.lecturer.ID, f.session.ID, ManualAttendanceInput{PersonID: f.person.ID, Reason: "fallback manual", Status: "present"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !errors.Is(err, ErrAlreadyCheckedIn) {
		t.Fatalf("duplicate err=%v", err)
	}

	f2 := newRecognitionFixture(t)
	seedDummyEnvelope(t, f2)
	f2.s.SetRecognition(&fakeVerifier{score: 0.99}, 0.8)
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, results[i] = f2.s.RecordRecognitionAttendance(context.Background(), f2.student.ID, f2.session.ID, []byte("x"), "concurrent-key-"+string(rune('a'+i)))
		}(i)
	}
	wg.Wait()
	success, duplicate := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrAlreadyCheckedIn):
			duplicate++
		default:
			t.Fatalf("err=%v", err)
		}
	}
	if success != 1 || duplicate != 1 || f2.attendanceCount(t) != 1 {
		t.Fatalf("success=%d duplicate=%d rows=%d", success, duplicate, f2.attendanceCount(t))
	}
}

func isRecognitionCode(err error, code string) bool {
	var failure *RecognitionFailure
	return errors.As(err, &failure) && failure.Code == code
}

// foreignFailure meniru verifier nyata yang memakai tipe failure berbeda.
type foreignFailure struct{ code string }

func (f *foreignFailure) Error() string       { return f.code }
func (f *foreignFailure) FailureCode() string { return f.code }

func TestRecognitionPreservesForeignFailureCode(t *testing.T) {
	f := newRecognitionFixture(t)
	seedDummyEnvelope(t, f)
	f.s.SetRecognition(&fakeVerifier{err: &foreignFailure{code: "NO_FACE"}}, 0.8)
	if _, _, err := f.s.RecordRecognitionAttendance(context.Background(), f.student.ID, f.session.ID, []byte("x"), ""); !isRecognitionCode(err, "NO_FACE") {
		t.Fatalf("kode mesin lintas tipe hilang: %v", err)
	}
	if f.attendanceCount(t) != 0 {
		t.Fatal("baris ditulis saat model gagal")
	}
}
