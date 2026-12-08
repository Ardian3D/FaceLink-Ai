-- New isolated pilot namespace; historical migrations and synthetic tables unchanged.

CREATE TABLE pilot_consent_records (
  id            TEXT PRIMARY KEY,
  person_id     TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
  purpose       TEXT NOT NULL
                  CHECK (purpose IN ('face_enrollment','attendance_photo','data_retention')),
  status        TEXT NOT NULL
                  CHECK (status IN ('granted','withdrawn')),
  granted_at    TEXT NOT NULL,
  withdrawn_at  TEXT,
  recorded_by   TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  document_ref  TEXT,
  notes         TEXT,
  created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')), method TEXT NOT NULL DEFAULT 'written'
 CHECK (method IN ('written','digital_signature','verbal_witnessed','digital_explicit')), notice_version TEXT, notice_digest TEXT, subject_user_id TEXT REFERENCES users(id) ON DELETE RESTRICT, withdrawn_by TEXT REFERENCES users(id) ON DELETE RESTRICT, withdraw_reason_code TEXT, policy_version TEXT,
  CONSTRAINT ck_consent_withdraw_fields CHECK (
    (status = 'withdrawn') = (withdrawn_at IS NOT NULL))
);

CREATE TABLE pilot_face_enrollments (
  id              TEXT PRIMARY KEY,
  person_id       TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
  status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','active','revoked','failed')),
  model_name      TEXT,
  model_version   TEXT,
  model_checksum  TEXT,
  threshold       REAL,
  sample_count    INTEGER NOT NULL DEFAULT 0 CHECK (sample_count >= 0),
  enrolled_at     TEXT,
  revoked_at      TEXT,
  revoked_reason  TEXT,
  created_by      TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE pilot_face_enrollment_submissions (
 id TEXT PRIMARY KEY,
 person_id TEXT NOT NULL REFERENCES people(id) ON DELETE RESTRICT,
 subject_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
 subject_session_id TEXT NOT NULL,
 subject_session_epoch INTEGER NOT NULL CHECK(subject_session_epoch>=0),
 consent_id TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('PENDING_APPROVAL','APPROVED_PROCESSING','ACTIVE','REJECTED','FAILED_PROCESSING','REVOKED','EXPIRED')),
 submitted_at TEXT NOT NULL,
 photo_expires_at TEXT NOT NULL CHECK(photo_expires_at>submitted_at),
 canonical_sha256 TEXT NOT NULL CHECK(length(canonical_sha256)=64),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 captured_epoch INTEGER NOT NULL CHECK(captured_epoch>=0),
 review_decision TEXT CHECK(review_decision IN ('APPROVED','REJECTED')),
 reviewer_admin_id TEXT REFERENCES users(id) ON DELETE RESTRICT,
 reviewer_epoch INTEGER,
 reviewed_at TEXT,
 identity_check_method TEXT CHECK(identity_check_method IS NULL OR identity_check_method='CAMPUS_AUTHORIZED_CHECK'),
 identity_attestation_version TEXT,
 campus_check_ref TEXT,
 rejection_reason_code TEXT CHECK(rejection_reason_code IS NULL OR rejection_reason_code IN ('IDENTITY_MISMATCH','EVIDENCE_INSUFFICIENT','UNSUITABLE_SUBMISSION')),
 processing_error_code TEXT,
 activated_enrollment_id TEXT UNIQUE REFERENCES pilot_face_enrollments(id) ON DELETE RESTRICT,
 revoked_reason_code TEXT,
 updated_at TEXT NOT NULL,
 FOREIGN KEY(consent_id,person_id,subject_user_id) REFERENCES pilot_consent_records(id,person_id,subject_user_id) ON DELETE RESTRICT,
 CHECK ((review_decision IS NULL AND reviewer_admin_id IS NULL AND reviewed_at IS NULL AND reviewer_epoch IS NULL) OR
        (review_decision IS NOT NULL AND reviewer_admin_id IS NOT NULL AND reviewed_at IS NOT NULL AND reviewer_epoch IS NOT NULL)),
 CHECK (review_decision IS NOT 'APPROVED' OR (identity_check_method IS 'CAMPUS_AUTHORIZED_CHECK' AND identity_attestation_version IS 'pilot-v1' AND campus_check_ref IS NOT NULL)),
 CHECK (review_decision IS NOT 'REJECTED' OR rejection_reason_code IS NOT NULL),
 CHECK (status NOT IN ('APPROVED_PROCESSING','ACTIVE','FAILED_PROCESSING') OR review_decision IS 'APPROVED'),
 CHECK (status<>'REJECTED' OR review_decision IS 'REJECTED'),
 CHECK (status<>'ACTIVE' OR activated_enrollment_id IS NOT NULL),
 CHECK (reviewer_admin_id IS NULL OR reviewer_admin_id<>subject_user_id)
);

CREATE TABLE pilot_face_enrollment_photos (
 submission_id TEXT PRIMARY KEY REFERENCES pilot_face_enrollment_submissions(id) ON DELETE RESTRICT,
 key_version TEXT NOT NULL,
 nonce BLOB NOT NULL CHECK(length(nonce)=12),
 storage_state TEXT NOT NULL CHECK(storage_state IN ('STAGED','READY')),
 mime TEXT NOT NULL DEFAULT 'image/jpeg' CHECK(mime='image/jpeg'),
 width INTEGER NOT NULL CHECK(width BETWEEN 112 AND 1920),
 height INTEGER NOT NULL CHECK(height BETWEEN 112 AND 1920),
 byte_length INTEGER NOT NULL CHECK(byte_length BETWEEN 1 AND 1048576),
 canonical_sha256 TEXT NOT NULL CHECK(length(canonical_sha256)=64),
 expires_at TEXT NOT NULL,
 CHECK(width*height<=2073600),
 UNIQUE(key_version,nonce)
);

CREATE TABLE pilot_enrollment_processing_jobs (
 submission_id TEXT PRIMARY KEY REFERENCES pilot_face_enrollment_submissions(id) ON DELETE RESTRICT,
 attempt_id TEXT NOT NULL UNIQUE,
 attempts_started INTEGER NOT NULL CHECK(attempts_started BETWEEN 1 AND 3),
 expected_revision INTEGER NOT NULL,
 expected_epoch INTEGER NOT NULL,
 expected_photo_hash TEXT NOT NULL CHECK(length(expected_photo_hash)=64),
 state TEXT NOT NULL CHECK(state IN ('QUEUED','RUNNING','FINISHED')),
 lease_until TEXT,
 last_error_code TEXT
);

CREATE TABLE pilot_biometric_deletion_jobs (
 person_id TEXT PRIMARY KEY REFERENCES people(id) ON DELETE RESTRICT,
 requested_at TEXT NOT NULL,
 reason_code TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('PENDING','COMPLETE','FAILED')),
 completed_at TEXT,
 last_error_code TEXT,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
);

CREATE TABLE pilot_enrollment_file_deletions (
 submission_id TEXT PRIMARY KEY,
 person_id TEXT NOT NULL REFERENCES people(id) ON DELETE RESTRICT
);

CREATE TABLE pilot_enrollment_rate_buckets (
 scope TEXT NOT NULL, window_start INTEGER NOT NULL,
 count INTEGER NOT NULL CHECK(count>0), expires_at INTEGER NOT NULL,
 PRIMARY KEY(scope,window_start)
);

CREATE TABLE "pilot_face_templates" (
 id TEXT PRIMARY KEY,
 person_id TEXT NOT NULL UNIQUE REFERENCES people(id) ON DELETE RESTRICT,
 activation_enrollment_id TEXT NOT NULL UNIQUE REFERENCES pilot_face_enrollments(id) ON DELETE RESTRICT,
 consent_id TEXT NOT NULL REFERENCES pilot_consent_records(id) ON DELETE RESTRICT,
 submission_id TEXT NOT NULL UNIQUE REFERENCES pilot_face_enrollment_submissions(id) ON DELETE RESTRICT,
 ciphertext BLOB NOT NULL CHECK(length(ciphertext)=528),
 nonce BLOB NOT NULL CHECK(length(nonce)=12),
 aad TEXT NOT NULL,
 envelope_version INTEGER NOT NULL CHECK(envelope_version IN (1,2)),
 algorithm TEXT NOT NULL CHECK(algorithm='AES-256-GCM'),
 key_version TEXT NOT NULL,
 embedding_dim INTEGER NOT NULL CHECK(embedding_dim=128),
 dtype TEXT NOT NULL CHECK(dtype='float32-le'),
 model_id TEXT NOT NULL, model_version TEXT NOT NULL, model_checksum TEXT NOT NULL CHECK(length(model_checksum)=64),
 detector_id TEXT NOT NULL, detector_version TEXT NOT NULL, detector_checksum TEXT NOT NULL CHECK(length(detector_checksum)=64),
 pipeline_revision TEXT NOT NULL,
 synthetic_only INTEGER NOT NULL CHECK(synthetic_only=0),
 created_at TEXT NOT NULL,
 UNIQUE(key_version,nonce)
);

CREATE UNIQUE INDEX pilot_uq_consent_active_per_purpose
  ON pilot_consent_records (person_id, purpose) WHERE status = 'granted';

CREATE INDEX pilot_idx_consent_person ON pilot_consent_records (person_id, purpose);

CREATE INDEX pilot_idx_face_enrollments_person ON pilot_face_enrollments (person_id, status);

CREATE UNIQUE INDEX pilot_uq_face_enrollments_active
  ON pilot_face_enrollments (person_id) WHERE status = 'active';

CREATE UNIQUE INDEX pilot_uq_consent_enrollment_binding ON pilot_consent_records(id,person_id,subject_user_id);

CREATE UNIQUE INDEX pilot_uq_enrollment_live_person ON pilot_face_enrollment_submissions(person_id) WHERE status IN ('PENDING_APPROVAL','APPROVED_PROCESSING','FAILED_PROCESSING','ACTIVE');

CREATE UNIQUE INDEX pilot_uq_enrollment_live_subject ON pilot_face_enrollment_submissions(subject_user_id) WHERE status IN ('PENDING_APPROVAL','APPROVED_PROCESSING','FAILED_PROCESSING','ACTIVE');

CREATE INDEX pilot_idx_enrollment_queue ON pilot_face_enrollment_submissions(status,submitted_at,id);

CREATE TRIGGER pilot_enrollment_consent_evidence_immutable BEFORE UPDATE ON pilot_consent_records
WHEN OLD.notice_version IS NOT NULL AND (
 NEW.id IS NOT OLD.id OR NEW.person_id IS NOT OLD.person_id OR NEW.purpose IS NOT OLD.purpose OR
 NEW.subject_user_id IS NOT OLD.subject_user_id OR NEW.notice_version IS NOT OLD.notice_version OR
 NEW.notice_digest IS NOT OLD.notice_digest OR NEW.policy_version IS NOT OLD.policy_version OR
 NEW.method IS NOT OLD.method OR NEW.granted_at IS NOT OLD.granted_at OR NEW.recorded_by IS NOT OLD.recorded_by OR
 (OLD.status='withdrawn' AND NEW.status<>'withdrawn'))
BEGIN SELECT RAISE(ABORT,'immutable enrollment consent evidence'); END;

CREATE TRIGGER pilot_enrollment_consent_evidence_required BEFORE INSERT ON pilot_consent_records
WHEN NEW.method='digital_explicit' AND (NEW.purpose<>'face_enrollment' OR NEW.subject_user_id IS NULL OR
 NEW.recorded_by IS NOT NEW.subject_user_id OR NEW.notice_version IS NULL OR length(NEW.notice_digest)<>64 OR NEW.policy_version IS NULL)
BEGIN SELECT RAISE(ABORT,'incomplete enrollment consent evidence'); END;

CREATE TRIGGER pilot_enrollment_submission_immutable BEFORE UPDATE ON pilot_face_enrollment_submissions
WHEN NEW.id IS NOT OLD.id OR NEW.person_id IS NOT OLD.person_id OR NEW.subject_user_id IS NOT OLD.subject_user_id OR
 NEW.subject_session_id IS NOT OLD.subject_session_id OR NEW.subject_session_epoch IS NOT OLD.subject_session_epoch OR
 NEW.consent_id IS NOT OLD.consent_id OR NEW.submitted_at IS NOT OLD.submitted_at OR NEW.photo_expires_at IS NOT OLD.photo_expires_at OR NEW.captured_epoch IS NOT OLD.captured_epoch OR
 NEW.canonical_sha256 IS NOT OLD.canonical_sha256 OR
 (OLD.review_decision IS NOT NULL AND (NEW.review_decision IS NOT OLD.review_decision OR NEW.reviewer_admin_id IS NOT OLD.reviewer_admin_id OR NEW.reviewer_epoch IS NOT OLD.reviewer_epoch OR NEW.reviewed_at IS NOT OLD.reviewed_at OR NEW.identity_check_method IS NOT OLD.identity_check_method OR NEW.identity_attestation_version IS NOT OLD.identity_attestation_version OR NEW.campus_check_ref IS NOT OLD.campus_check_ref OR NEW.rejection_reason_code IS NOT OLD.rejection_reason_code)) OR
 (OLD.status IN ('REJECTED','REVOKED','EXPIRED') AND NEW.status<>OLD.status) OR
 (NEW.status<>OLD.status AND NOT (
 (OLD.status='PENDING_APPROVAL' AND NEW.status IN ('APPROVED_PROCESSING','REJECTED','REVOKED','EXPIRED')) OR
 (OLD.status='APPROVED_PROCESSING' AND NEW.status IN ('ACTIVE','FAILED_PROCESSING','REVOKED','EXPIRED')) OR
 (OLD.status='FAILED_PROCESSING' AND NEW.status IN ('APPROVED_PROCESSING','REVOKED','EXPIRED')) OR
 (OLD.status='ACTIVE' AND NEW.status='REVOKED'))) OR NEW.revision<>OLD.revision+1
BEGIN SELECT RAISE(ABORT,'immutable enrollment submission or decision'); END;

CREATE TRIGGER pilot_enrollment_photo_immutable BEFORE UPDATE ON pilot_face_enrollment_photos
WHEN NOT (OLD.storage_state='STAGED' AND NEW.storage_state='READY' AND NEW.submission_id=OLD.submission_id AND NEW.key_version=OLD.key_version AND NEW.nonce=OLD.nonce AND NEW.mime=OLD.mime AND NEW.width=OLD.width AND NEW.height=OLD.height AND NEW.byte_length=OLD.byte_length AND NEW.expires_at=OLD.expires_at AND NEW.canonical_sha256=OLD.canonical_sha256)
BEGIN SELECT RAISE(ABORT,'immutable enrollment photo'); END;

CREATE TRIGGER pilot_enrollment_photo_insert_guard BEFORE INSERT ON pilot_face_enrollment_photos
WHEN NOT EXISTS(SELECT 1 FROM pilot_face_enrollment_submissions s WHERE s.id=NEW.submission_id AND s.status='PENDING_APPROVAL' AND s.photo_expires_at=NEW.expires_at AND s.canonical_sha256=NEW.canonical_sha256)
BEGIN SELECT RAISE(ABORT,'photo submission mismatch'); END;

CREATE TRIGGER pilot_enrollment_photo_delete BEFORE DELETE ON pilot_face_enrollment_photos BEGIN
 INSERT OR IGNORE INTO pilot_enrollment_file_deletions(submission_id,person_id) SELECT OLD.submission_id,person_id FROM pilot_face_enrollment_submissions WHERE id=OLD.submission_id;
END;

CREATE TRIGGER pilot_enrollment_consent_withdraw_fence AFTER UPDATE OF status ON pilot_consent_records
WHEN NEW.purpose='face_enrollment' AND OLD.status='granted' AND NEW.status='withdrawn' BEGIN
 UPDATE people SET biometric_epoch=biometric_epoch+1 WHERE id=NEW.person_id;
END;

CREATE TRIGGER pilot_enrollment_job_binding_insert BEFORE INSERT ON pilot_enrollment_processing_jobs
WHEN NOT EXISTS(SELECT 1 FROM pilot_face_enrollment_submissions s WHERE s.id=NEW.submission_id AND s.status='APPROVED_PROCESSING' AND s.revision=NEW.expected_revision AND s.captured_epoch=NEW.expected_epoch AND s.canonical_sha256=NEW.expected_photo_hash)
BEGIN SELECT RAISE(ABORT,'job binding mismatch'); END;

CREATE TRIGGER pilot_enrollment_job_binding_update BEFORE UPDATE ON pilot_enrollment_processing_jobs
WHEN NEW.submission_id IS NOT OLD.submission_id OR NEW.expected_epoch IS NOT OLD.expected_epoch OR NEW.expected_photo_hash IS NOT OLD.expected_photo_hash OR
 (NEW.attempt_id=OLD.attempt_id AND (NEW.expected_revision<>OLD.expected_revision OR NEW.attempts_started<>OLD.attempts_started)) OR
 (NEW.attempt_id<>OLD.attempt_id AND NOT (OLD.state='FINISHED' AND NEW.state='QUEUED' AND NEW.attempts_started=OLD.attempts_started+1 AND NEW.expected_revision>OLD.expected_revision))
BEGIN SELECT RAISE(ABORT,'immutable job binding'); END;

CREATE TRIGGER pilot_enrollment_template_immutable BEFORE UPDATE ON pilot_face_templates BEGIN SELECT RAISE(ABORT,'immutable enrollment template'); END;

CREATE TRIGGER pilot_enrollment_template_binding BEFORE INSERT ON pilot_face_templates
WHEN NEW.envelope_version<>2 OR NOT EXISTS(
 SELECT 1 FROM pilot_face_enrollment_submissions s
 JOIN pilot_face_enrollments a ON a.id=NEW.activation_enrollment_id
 JOIN pilot_consent_records c ON c.id=s.consent_id AND c.person_id=s.person_id AND c.subject_user_id=s.subject_user_id
 WHERE s.id=NEW.submission_id AND s.person_id=NEW.person_id AND s.consent_id=NEW.consent_id
 AND s.status='APPROVED_PROCESSING' AND s.review_decision='APPROVED'
 AND a.person_id=s.person_id AND a.status='active' AND c.status='granted')
BEGIN SELECT RAISE(ABORT,'template binding mismatch or unsupported write version'); END;
CREATE TABLE pilot_runtime_state(singleton INTEGER PRIMARY KEY CHECK(singleton=1),scope_hash TEXT NOT NULL,revision INTEGER NOT NULL CHECK(revision>=0),mode TEXT NOT NULL);
CREATE TRIGGER pilot_checkpoint_pilot_consent_records_insert AFTER INSERT ON pilot_consent_records WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_consent_records_update AFTER UPDATE ON pilot_consent_records WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_consent_records_delete AFTER DELETE ON pilot_consent_records WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollments_insert AFTER INSERT ON pilot_face_enrollments WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollments_update AFTER UPDATE ON pilot_face_enrollments WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollments_delete AFTER DELETE ON pilot_face_enrollments WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollment_submissions_insert AFTER INSERT ON pilot_face_enrollment_submissions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollment_submissions_update AFTER UPDATE ON pilot_face_enrollment_submissions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollment_submissions_delete AFTER DELETE ON pilot_face_enrollment_submissions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollment_photos_insert AFTER INSERT ON pilot_face_enrollment_photos WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollment_photos_update AFTER UPDATE ON pilot_face_enrollment_photos WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_enrollment_photos_delete AFTER DELETE ON pilot_face_enrollment_photos WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_processing_jobs_insert AFTER INSERT ON pilot_enrollment_processing_jobs WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_processing_jobs_update AFTER UPDATE ON pilot_enrollment_processing_jobs WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_processing_jobs_delete AFTER DELETE ON pilot_enrollment_processing_jobs WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_biometric_deletion_jobs_insert AFTER INSERT ON pilot_biometric_deletion_jobs WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_biometric_deletion_jobs_update AFTER UPDATE ON pilot_biometric_deletion_jobs WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_biometric_deletion_jobs_delete AFTER DELETE ON pilot_biometric_deletion_jobs WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_file_deletions_insert AFTER INSERT ON pilot_enrollment_file_deletions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_file_deletions_update AFTER UPDATE ON pilot_enrollment_file_deletions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_file_deletions_delete AFTER DELETE ON pilot_enrollment_file_deletions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_rate_buckets_insert AFTER INSERT ON pilot_enrollment_rate_buckets WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_rate_buckets_update AFTER UPDATE ON pilot_enrollment_rate_buckets WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_enrollment_rate_buckets_delete AFTER DELETE ON pilot_enrollment_rate_buckets WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_templates_insert AFTER INSERT ON pilot_face_templates WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_templates_update AFTER UPDATE ON pilot_face_templates WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_pilot_face_templates_delete AFTER DELETE ON pilot_face_templates WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_users_insert AFTER INSERT ON users WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_users_update AFTER UPDATE ON users WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_users_delete AFTER DELETE ON users WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_people_insert AFTER INSERT ON people WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_people_update AFTER UPDATE ON people WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_people_delete AFTER DELETE ON people WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_classes_insert AFTER INSERT ON classes WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_classes_update AFTER UPDATE ON classes WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_classes_delete AFTER DELETE ON classes WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_class_memberships_insert AFTER INSERT ON class_memberships WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_class_memberships_update AFTER UPDATE ON class_memberships WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_class_memberships_delete AFTER DELETE ON class_memberships WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_class_lecturers_insert AFTER INSERT ON class_lecturers WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_class_lecturers_update AFTER UPDATE ON class_lecturers WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_class_lecturers_delete AFTER DELETE ON class_lecturers WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_session_tokens_insert AFTER INSERT ON session_tokens WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_session_tokens_update AFTER UPDATE ON session_tokens WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_session_tokens_delete AFTER DELETE ON session_tokens WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_attendance_sessions_insert AFTER INSERT ON attendance_sessions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_attendance_sessions_update AFTER UPDATE ON attendance_sessions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_attendance_sessions_delete AFTER DELETE ON attendance_sessions WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_attendance_records_insert AFTER INSERT ON attendance_records WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_attendance_records_update AFTER UPDATE ON attendance_records WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;
CREATE TRIGGER pilot_checkpoint_attendance_records_delete AFTER DELETE ON attendance_records WHEN EXISTS(SELECT 1 FROM pilot_runtime_state WHERE singleton=1) BEGIN
 UPDATE pilot_runtime_state SET revision=revision+1 WHERE singleton=1;
 SELECT facelink_pilot_checkpoint(scope_hash,revision) FROM pilot_runtime_state WHERE singleton=1;
 END;

ALTER TABLE pilot_consent_records ADD COLUMN adult_attested INTEGER NOT NULL DEFAULT 0 CHECK(adult_attested IN(0,1));
ALTER TABLE pilot_consent_records ADD COLUMN voluntary_attested INTEGER NOT NULL DEFAULT 0 CHECK(voluntary_attested IN(0,1));
ALTER TABLE pilot_consent_records ADD COLUMN scope_expires_at TEXT;
CREATE TRIGGER pilot_human_consent_attestation BEFORE INSERT ON pilot_consent_records
WHEN (SELECT mode FROM pilot_runtime_state WHERE singleton=1)='HUMAN_PILOT_STAGING'
AND (NEW.adult_attested<>1 OR NEW.voluntary_attested<>1 OR NEW.scope_expires_at IS NULL)
BEGIN SELECT RAISE(ABORT,'PILOT_EXPLICIT_CONSENT_REQUIRED'); END;
CREATE TRIGGER pilot_consent_attestation_immutable BEFORE UPDATE OF adult_attested,voluntary_attested,scope_expires_at ON pilot_consent_records
BEGIN SELECT RAISE(ABORT,'PILOT_CONSENT_IMMUTABLE'); END;
