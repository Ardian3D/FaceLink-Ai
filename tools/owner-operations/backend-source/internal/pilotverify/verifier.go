// Package faceverify membandingkan probe sintetis terhadap template ACTIVE
// yang terenkripsi AAD v2. Paket ini hanya memegang dekripsi dan perbandingan
// embedding; keputusan absensi tetap milik paket auth dan pemanggil HTTP.
package pilotverify

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
)

// ErrIntegrity menandai envelope/AAD/manifest tidak cocok. Tidak ada absensi
// yang boleh ditulis setelah galat ini.
var ErrIntegrity = errors.New("faceverify: integritas template tidak cocok")

// Failure adalah kode kegagalan model/kualitas yang sudah stabil untuk API.
type Failure struct{ Code string }

func (e *Failure) Error() string { return e.Code }

// FailureCode memenuhi kontrak bersama dengan paket auth tanpa impor melingkar.
func (e *Failure) FailureCode() string { return e.Code }

// Verifier membandingkan satu gambar dengan template milik person tertentu.
type Verifier struct {
	db        *database.DB
	keys      enrollmentsecure.KeyProvider
	processor enrollment.Processor
}

// New membuat verifier. Semua dependensi wajib; konfigurasi tidak berasal dari
// permintaan HTTP.
func New(db *database.DB, keys enrollmentsecure.KeyProvider, processor enrollment.Processor) (*Verifier, error) {
	if db == nil || keys == nil || processor == nil {
		return nil, errors.New("faceverify: dependensi tidak lengkap")
	}
	if !validManifest(processor.Manifest()) {
		return nil, errors.New("faceverify: manifest model tidak sah")
	}
	return &Verifier{db: db, keys: keys, processor: processor}, nil
}

// Manifest mengembalikan manifest prosesor yang aktif.
func (v *Verifier) Manifest() enrollment.Manifest { return v.processor.Manifest() }

// Verify menjalankan deteksi/embedding nyata lalu membandingkan hasilnya dengan
// template person. Nilai similarity adalah kosinus embedding ternormalisasi.
func (v *Verifier) Verify(ctx context.Context, personID string, jpeg []byte) (float64, error) {
	if len(jpeg) == 0 || personID == "" {
		return 0, &Failure{Code: "INVALID_IMAGE"}
	}
	plain, err := v.openTemplate(ctx, v.db, personID)
	if err != nil {
		return 0, err
	}
	defer wipe(plain)
	active := v.processor.Manifest()
	return v.verifyProbe(ctx, plain, active, jpeg)
}

type templateReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// openTemplate is shared by 1:1 and roster matching. The caller owns/wipes plain.
func (v *Verifier) openTemplate(ctx context.Context, reader templateReader, personID string) ([]byte, error) {
	var (
		templateID, submissionID, consentID, keyVersion, aad string
		ciphertext, nonce                                    []byte
		modelID, modelVersion, modelChecksum                 string
		detectorID, detectorVersion, detectorChecksum        string
		pipelineRevision                                     string
	)
	err := reader.QueryRowContext(ctx, `SELECT id,submission_id,consent_id,ciphertext,nonce,aad,key_version,
		model_id,model_version,model_checksum,detector_id,detector_version,detector_checksum,pipeline_revision
		FROM pilot_face_templates WHERE person_id=?`, personID).Scan(
		&templateID, &submissionID, &consentID, &ciphertext, &nonce, &aad, &keyVersion,
		&modelID, &modelVersion, &modelChecksum, &detectorID, &detectorVersion, &detectorChecksum, &pipelineRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &Failure{Code: "TEMPLATE_UNAVAILABLE"}
	}
	if err != nil {
		return nil, err
	}
	stored := enrollment.Manifest{
		SyntheticOnly: false, ModelID: modelID, ModelVersion: modelVersion, ModelChecksum: modelChecksum,
		DetectorID: detectorID, DetectorVersion: detectorVersion, DetectorChecksum: detectorChecksum,
		PipelineRevision: pipelineRevision,
	}
	active := v.processor.Manifest()
	if stored != active || !validManifest(active) {
		return nil, &Failure{Code: "MODEL_REVISION_MISMATCH"}
	}
	plain, err := enrollmentsecure.Open(ctx, v.keys, enrollmentsecure.Binding{
		Purpose: enrollmentsecure.Template, RecordID: templateID, SubmissionID: submissionID,
		PersonID: personID, ConsentID: consentID, ModelID: stored.ModelID,
		ModelVersion: stored.ModelVersion, ModelFingerprint: stored.Fingerprint(),
	}, enrollmentsecure.Envelope{
		Version: 2, Algorithm: "AES-256-GCM", KeyVersion: keyVersion, AAD: aad,
		Nonce: nonce, Ciphertext: ciphertext,
	})
	if err != nil {
		if errors.Is(err, enrollmentsecure.ErrUnavailable) {
			return nil, &Failure{Code: "BIOMETRIC_UNAVAILABLE"}
		}
		return nil, &Failure{Code: "BIOMETRIC_INTEGRITY"}
	}
	if !validTemplate(plain) {
		wipe(plain)
		return nil, &Failure{Code: "BIOMETRIC_INTEGRITY"}
	}
	return plain, nil
}

func (v *Verifier) verifyProbe(ctx context.Context, plain []byte, active enrollment.Manifest, jpeg []byte) (float64, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	result, processErr := v.processor.Process(probeCtx, jpeg)
	// Process may return a partial result together with an error or deadline.
	defer wipeEmbedding(result.Embedding)
	deadline := probeCtx.Err()
	cancel()
	if deadline != nil {
		return 0, &Failure{Code: "AI_ENGINE_TIMEOUT"}
	}
	if processErr != nil {
		var pe *enrollment.ProcessingError
		if errors.As(processErr, &pe) {
			return 0, &Failure{Code: pe.Code}
		}
		return 0, &Failure{Code: "EXTRACTION_FAILED"}
	}
	if result.Manifest != active || !validManifest(result.Manifest) {
		return 0, &Failure{Code: "MODEL_REVISION_MISMATCH"}
	}
	if result.FaceCount == 0 {
		return 0, &Failure{Code: "NO_FACE"}
	}
	if result.FaceCount != 1 {
		return 0, &Failure{Code: "MULTIPLE_FACES"}
	}
	if !validProbe(result.Embedding) {
		return 0, &Failure{Code: "INVALID_EMBEDDING"}
	}
	return cosine(plain, result.Embedding), nil
}

// ScoreRoster only decrypts server-selected candidates on the caller's existing
// transaction. Probe extraction happens once, outside the write transaction.
// No identity selection, attendance decision, or template is returned to devices.
func (v *Verifier) ScoreRoster(ctx context.Context, conn *sql.Conn, people []string, probe enrollment.ProcessingResult) ([]float64, error) {
	if conn == nil || len(people) > 64 || probe.Manifest != v.Manifest() || !validManifest(probe.Manifest) || probe.FaceCount != 1 || !validProbe(probe.Embedding) {
		return nil, &Failure{Code: "INVALID_EMBEDDING"}
	}
	scores := make([]float64, 0, len(people))
	for _, person := range people {
		plain, err := v.openTemplate(ctx, conn, person)
		if err != nil {
			return nil, err // A broken eligible template must not silently disappear.
		}
		scores = append(scores, cosine(plain, probe.Embedding))
		wipe(plain)
	}
	return scores, nil
}

func validManifest(m enrollment.Manifest) bool {
	if m.SyntheticOnly || m.PipelineRevision != "pilot-native-v1" {
		return false
	}
	for _, value := range []string{m.ModelID, m.ModelVersion, m.DetectorID, m.DetectorVersion, m.PipelineRevision} {
		if value == "" || len(value) > 128 {
			return false
		}
	}
	return m.ModelChecksum != "" && m.DetectorChecksum != ""
}

func validProbe(embedding []float32) bool {
	if len(embedding) != 128 {
		return false
	}
	var norm float64
	for _, value := range embedding {
		f := float64(value)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
		norm += f * f
	}
	return norm > 0 && math.Abs(math.Sqrt(norm)-1) <= 1e-5
}

// Authenticated ciphertext must also contain the expected finite unit vector.
// Do not clamp a malformed stored vector into an apparently valid match.
func validTemplate(plain []byte) bool {
	if len(plain) != 128*4 {
		return false
	}
	var norm float64
	for i := 0; i < 128; i++ {
		value := float64(math.Float32frombits(binary.LittleEndian.Uint32(plain[i*4:])))
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
		norm += value * value
	}
	return norm > 0 && math.Abs(math.Sqrt(norm)-1) <= 1e-5
}

// cosine menghitung dot product dua vektor float32-le yang sudah ternormalisasi.
func cosine(template []byte, probe []float32) float64 {
	var sum float64
	for i, value := range probe {
		stored := math.Float32frombits(binary.LittleEndian.Uint32(template[i*4:]))
		sum += float64(stored) * float64(value)
	}
	if sum > 1 {
		return 1
	}
	if sum < -1 {
		return -1
	}
	return sum
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func wipeEmbedding(values []float32) {
	for i := range values {
		values[i] = 0
	}
}
