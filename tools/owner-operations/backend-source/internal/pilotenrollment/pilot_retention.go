package pilotenrollment

import (
	"context"
	"database/sql"
	"time"
)

// PilotRetention is trusted operator configuration, never decoded from an HTTP
// request. There is no default policy. Human datasets are not supported here.
type PilotRetention struct {
	DecisionID      string
	DataClass       string
	PersonAllowlist []string
	EndsAt          time.Time
	// Optional explicit cleanup deadline; admission still stops at EndsAt.
	// Zero preserves the prior immediate-end cleanup behavior.
	DeleteBy                    time.Time
	PhotoMaxAge, TemplateMaxAge time.Duration
	BackupPolicy                string
}

func (p PilotRetention) Validate() error {
	if !p.DeleteBy.IsZero() && (p.DeleteBy.Before(p.EndsAt) || p.DeleteBy.After(p.EndsAt.Add(24*time.Hour))) {
		return failure("PILOT_POLICY_UNDECIDED", 503)
	}
	if !uuid(p.DecisionID) || p.DataClass != "PILOT_SCOPED_RETENTION" || p.EndsAt.IsZero() || p.PhotoMaxAge <= 0 || p.PhotoMaxAge > PhotoTTL || p.TemplateMaxAge <= 0 || p.BackupPolicy != "NO_BIOMETRIC_BACKUP" || len(p.PersonAllowlist) == 0 || len(p.PersonAllowlist) > 10 {
		return failure("PILOT_POLICY_UNDECIDED", 503)
	}
	seen := map[string]bool{}
	for _, id := range p.PersonAllowlist {
		if !uuid(id) || seen[id] {
			return failure("PILOT_SCOPE_INVALID", 503)
		}
		seen[id] = true
	}
	return nil
}
func (p PilotRetention) AllowsNewBiometricWork(now time.Time) bool {
	return p.Validate() == nil && now.Before(p.EndsAt)
}

type RetentionResult struct {
	Expired           int    `json:"expired"`
	ControlledCleanup string `json:"controlled_cleanup"`
	BackupsVerified   bool   `json:"backups_verified"`
}

// ApplyPilotRetention expires only the supplied synthetic cohort, preserving
// consent history and never pretending that operator expiry is student withdrawal.
// This explicit job is not a human-mode admission hook or an autonomous scheduler.
func (s *Service) ApplyPilotRetention(ctx context.Context, p PilotRetention) (RetentionResult, error) {
	out := RetentionResult{ControlledCleanup: "NOT_RUN"}
	if err := p.Validate(); err != nil {
		return out, err
	}
	err := s.transaction(ctx, func(c *sql.Conn) error {
		for _, person := range p.PersonAllowlist {
			rows, err := c.QueryContext(ctx, `SELECT `+submissionColumns+` FROM pilot_face_enrollment_submissions WHERE person_id=? AND status IN ('PENDING_APPROVAL','APPROVED_PROCESSING','FAILED_PROCESSING','ACTIVE')`, person)
			if err != nil {
				return err
			}
			var work []submission
			for rows.Next() {
				row, e := scanSubmission(rows)
				if e != nil {
					rows.Close()
					return e
				}
				work = append(work, row)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			for _, row := range work {
				created, err := time.Parse(time.RFC3339Nano, row.submitted)
				if err != nil {
					return err
				}
				deadline := created.Add(p.PhotoMaxAge)
				templates := row.status == "ACTIVE"
				if templates {
					var text string
					var synthetic int
					if err = c.QueryRowContext(ctx, `SELECT created_at,synthetic_only FROM pilot_face_templates WHERE submission_id=?`, row.id).Scan(&text, &synthetic); err != nil {
						return err
					}
					if synthetic != 0 {
						return failure("PILOT_DATA_CLASS_MISMATCH", 503)
					}
					at, e := time.Parse(time.RFC3339Nano, text)
					if e != nil {
						return e
					}
					deadline = at.Add(p.TemplateMaxAge)
				} else {
					baseline, e := time.Parse(time.RFC3339Nano, row.expires)
					if e != nil {
						return e
					}
					if baseline.Before(deadline) {
						deadline = baseline
					}
				}
				cleanupEnd := p.EndsAt
				if !p.DeleteBy.IsZero() {
					cleanupEnd = p.DeleteBy
				}
				if cleanupEnd.Before(deadline) {
					deadline = cleanupEnd
				}
				if s.clk.Now().Before(deadline) {
					continue
				}
				status := "EXPIRED"
				if templates {
					status = "REVOKED"
				}
				const reason = "PILOT_RETENTION_EXPIRED"
				if _, err = c.ExecContext(ctx, `UPDATE pilot_face_enrollment_submissions SET status=?,revoked_reason_code=?,revision=revision+1,updated_at=? WHERE id=? AND revision=?`, status, reason, nowText(s.clk.Now()), row.id, row.revision); err != nil {
					return err
				}
				if _, err = c.ExecContext(ctx, `UPDATE pilot_enrollment_processing_jobs SET state='FINISHED',lease_until=NULL,last_error_code=? WHERE submission_id=?`, reason, row.id); err != nil {
					return err
				}
				if err = s.purge(ctx, c, Request{}, person, row.id, reason, templates); err != nil {
					return err
				}
				if templates {
					if _, err = c.ExecContext(ctx, `UPDATE people SET biometric_epoch=biometric_epoch+1 WHERE id=?`, person); err != nil {
						return err
					}
				}
				if err = s.record(ctx, c, Request{}, "pilot.retention.expired", "face_enrollment_submission", row.id, reason); err != nil {
					return err
				}
				out.Expired++
			}
		}
		return nil
	})
	if err != nil {
		out.Expired = 0 // transaction rolled back; never report uncommitted deletion
		return out, safe(err)
	}
	out.ControlledCleanup = "PENDING"
	if err = s.Reconcile(ctx); err != nil {
		out.ControlledCleanup = "FAILED"
		return out, err
	}
	var pending int
	for _, id := range p.PersonAllowlist {
		var n int
		if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM pilot_biometric_deletion_jobs WHERE person_id=? AND state<>'COMPLETE'`, id).Scan(&n); err != nil {
			return out, safe(err)
		}
		pending += n
	}
	if pending == 0 {
		out.ControlledCleanup = "CONTROLLED_LOCAL_STORAGE_COMPLETE"
	}
	// External copies/backup inventory require operator verification, never inferred.
	return out, nil
}
