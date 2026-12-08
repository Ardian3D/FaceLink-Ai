package faceverify

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
)

type memoryKeys struct{ key []byte }

func (m memoryKeys) Active(context.Context, string) (string, []byte, error) {
	return "test-v1", append([]byte(nil), m.key...), nil
}
func (m memoryKeys) ByVersion(context.Context, string, string) ([]byte, error) {
	return append([]byte(nil), m.key...), nil
}

type stubProcessor struct {
	manifest enrollment.Manifest
	result   enrollment.ProcessingResult
	err      error
}

func (s stubProcessor) Manifest() enrollment.Manifest { return s.manifest }
func (s stubProcessor) Process(context.Context, []byte) (enrollment.ProcessingResult, error) {
	if s.err != nil {
		return enrollment.ProcessingResult{}, s.err
	}
	return s.result, nil
}

func testManifest() enrollment.Manifest {
	return enrollment.Manifest{
		SyntheticOnly: true, ModelID: "yunet", ModelVersion: "2023mar", ModelChecksum: hex.EncodeToString(bytesOf(0xaa)),
		DetectorID: "sface", DetectorVersion: "2021dec", DetectorChecksum: hex.EncodeToString(bytesOf(0xbb)),
		PipelineRevision: "revision-1",
	}
}

func bytesOf(b byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = b
	}
	return out
}

func normalizedEmbedding(seed float32) []float32 {
	v := make([]float32, 128)
	v[0] = seed
	return v
}

type verifyFixture struct {
	db       *database.DB
	verifier *Verifier
	personID string
	keys     memoryKeys
	manifest enrollment.Manifest
}

func setupVerify(t *testing.T, processor enrollment.Processor) *verifyFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(root, "verify.db"))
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
	keys := memoryKeys{key: bytesOf(0x11)}
	verifier, err := New(db, keys, processor)
	if err != nil {
		t.Fatal(err)
	}
	return &verifyFixture{db: db, verifier: verifier, keys: keys, manifest: processor.Manifest()}
}

func (f *verifyFixture) seed(t *testing.T, embedding []float32, manifest enrollment.Manifest, tamperAAD bool) string {
	t.Helper()
	ctx := context.Background()
	personID, userID, adminID := ids.New(), ids.New(), ids.New()
	templateID, consentID, enrollmentID, submissionID := ids.New(), ids.New(), ids.New(), ids.New()
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	expires := time.Now().UTC().Add(time.Hour).Format("2006-01-02T15:04:05.000Z")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO users(id,email,display_name,role,status) VALUES(?,?,'Synthetic','mahasiswa','active')`, userID, userID+"@example.invalid")
	exec(`INSERT INTO users(id,email,display_name,role,status) VALUES(?,?,'Admin','admin','active')`, adminID, adminID+"@example.invalid")
	exec(`INSERT INTO people(id,external_code,display_name,account_user_id,identity_reference,identity_verified_at) VALUES(?,?,'Synthetic',?,'roster',?)`, personID, ids.New(), userID, now)
	exec(`INSERT INTO consent_records(id,person_id,purpose,status,granted_at,method,recorded_by,subject_user_id,created_at) VALUES(?,?,'face_enrollment','granted',?,'written',?,?,?)`, consentID, personID, now, adminID, userID, now)
	exec(`INSERT INTO face_enrollments(id,person_id,status,sample_count,enrolled_at,created_by,created_at,updated_at) VALUES(?,?,'active',1,?,?,?,?)`, enrollmentID, personID, now, adminID, now, now)
	exec(`INSERT INTO face_enrollment_submissions(id,person_id,subject_user_id,subject_session_id,subject_session_epoch,consent_id,status,submitted_at,photo_expires_at,canonical_sha256,revision,captured_epoch,review_decision,reviewer_admin_id,reviewer_epoch,reviewed_at,identity_check_method,identity_attestation_version,campus_check_ref,updated_at)
		VALUES(?,?,?,'session',0,?,'APPROVED_PROCESSING',?,?,?,1,0,'APPROVED',?,1,?,'CAMPUS_AUTHORIZED_CHECK','synthetic-v1','check',?)`,
		submissionID, personID, userID, consentID, now, expires, hex.EncodeToString(bytesOf(0xcc)), adminID, now, now)
	plain := make([]byte, 512)
	for i, v := range embedding {
		bits := math.Float32bits(v)
		plain[i*4], plain[i*4+1], plain[i*4+2], plain[i*4+3] = byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24)
	}
	envelope, err := enrollmentsecure.Seal(ctx, f.keys, enrollmentsecure.Binding{
		Purpose: enrollmentsecure.Template, RecordID: templateID, SubmissionID: submissionID,
		PersonID: personID, ConsentID: consentID, ModelID: manifest.ModelID,
		ModelVersion: manifest.ModelVersion, ModelFingerprint: manifest.Fingerprint(),
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	if tamperAAD {
		envelope.AAD = "00"
	}
	exec(`INSERT INTO face_templates(id,person_id,activation_enrollment_id,consent_id,submission_id,ciphertext,nonce,aad,envelope_version,algorithm,key_version,embedding_dim,dtype,model_id,model_version,model_checksum,detector_id,detector_version,detector_checksum,pipeline_revision,synthetic_only,created_at)
		VALUES(?,?,?,?,?,?,?,?,2,'AES-256-GCM',?,128,'float32-le',?,?,?,?,?,?,?,1,?)`,
		templateID, personID, enrollmentID, consentID, submissionID, envelope.Ciphertext, envelope.Nonce, envelope.AAD,
		envelope.KeyVersion, manifest.ModelID, manifest.ModelVersion, manifest.ModelChecksum,
		manifest.DetectorID, manifest.DetectorVersion, manifest.DetectorChecksum, manifest.PipelineRevision, now)
	f.personID = personID
	return templateID
}

func TestVerifyMatchesAndRejects(t *testing.T) {
	ctx := context.Background()
	embedding := normalizedEmbedding(1)
	manifest := testManifest()
	processor := stubProcessor{manifest: manifest, result: enrollment.ProcessingResult{Embedding: embedding, FaceCount: 1, Manifest: manifest}}
	f := setupVerify(t, processor)
	f.seed(t, embedding, manifest, false)
	score, err := f.verifier.Verify(ctx, f.personID, []byte("jpeg"))
	if err != nil || score < 0.999 {
		t.Fatalf("score=%f err=%v", score, err)
	}

	t.Run("aad mismatch", func(t *testing.T) {
		f2 := setupVerify(t, processor)
		f2.seed(t, normalizedEmbedding(1), manifest, true)
		if _, err := f2.verifier.Verify(ctx, f2.personID, []byte("jpeg")); !isCode(err, "BIOMETRIC_INTEGRITY") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("unknown template", func(t *testing.T) {
		f2 := setupVerify(t, processor)
		if _, err := f2.verifier.Verify(ctx, ids.New(), []byte("jpeg")); !isCode(err, "TEMPLATE_UNAVAILABLE") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("manifest mismatch", func(t *testing.T) {
		other := manifest
		other.PipelineRevision = "revision-2"
		f2 := setupVerify(t, stubProcessor{manifest: other, result: enrollment.ProcessingResult{Embedding: embedding, FaceCount: 1, Manifest: other}})
		f2.seed(t, normalizedEmbedding(1), manifest, false)
		if _, err := f2.verifier.Verify(ctx, f2.personID, []byte("jpeg")); !isCode(err, "MODEL_REVISION_MISMATCH") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("no face", func(t *testing.T) {
		f2 := setupVerify(t, stubProcessor{manifest: manifest, result: enrollment.ProcessingResult{FaceCount: 0, Manifest: manifest}})
		f2.seed(t, normalizedEmbedding(1), manifest, false)
		if _, err := f2.verifier.Verify(ctx, f2.personID, []byte("jpeg")); !isCode(err, "NO_FACE") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("multiple faces", func(t *testing.T) {
		f2 := setupVerify(t, stubProcessor{manifest: manifest, result: enrollment.ProcessingResult{FaceCount: 2, Manifest: manifest}})
		f2.seed(t, normalizedEmbedding(1), manifest, false)
		if _, err := f2.verifier.Verify(ctx, f2.personID, []byte("jpeg")); !isCode(err, "MULTIPLE_FACES") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("processor failure", func(t *testing.T) {
		f2 := setupVerify(t, stubProcessor{manifest: manifest, err: &enrollment.ProcessingError{Code: "LOW_QUALITY"}})
		f2.seed(t, normalizedEmbedding(1), manifest, false)
		if _, err := f2.verifier.Verify(ctx, f2.personID, []byte("jpeg")); !isCode(err, "LOW_QUALITY") {
			t.Fatalf("err=%v", err)
		}
	})
}

func isCode(err error, code string) bool {
	var failure *Failure
	return errors.As(err, &failure) && failure.Code == code
}
