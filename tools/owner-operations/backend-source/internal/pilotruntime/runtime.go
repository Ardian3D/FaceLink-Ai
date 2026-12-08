// Package pilotruntime wires the real scoped enrollment, model IPC, device
// admission, recognition and academic attendance domain. No production imports
// or enables it. Default config is disabled; fixture mode pins non-human hashes.
package pilotruntime

import (
	"context"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotenrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotmode"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotverify"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/scanapproval"
	"sync"
	"time"
)

type scopedProcessor struct {
	base enrollment.Processor
	gate *pilotmode.Gate
}

func (p scopedProcessor) Manifest() enrollment.Manifest { return p.base.Manifest() }
func (p scopedProcessor) Process(ctx context.Context, b []byte) (enrollment.ProcessingResult, error) {
	if p.gate.Work(ctx, p.gate.DB) != nil ||
		(p.gate.AllowJPEG(b) != nil && !(p.gate.Config.Mode == pilotmode.Fixture && scanapproval.PinMatches(ctx, p.gate.Config.PilotID, p.gate.Config.DeviceID, b))) {
		return enrollment.ProcessingResult{}, &enrollment.ProcessingError{Code: "PILOT_NOT_ADMITTED"}
	}
	result, e := p.base.Process(ctx, b)
	if e != nil {
		return result, e
	}
	if p.gate.Work(ctx, p.gate.DB) != nil || !scanapproval.VerifyEnrollmentIdentity(ctx, result.Embedding) {
		clear(result.Embedding)
		return enrollment.ProcessingResult{}, &enrollment.ProcessingError{Code: "PILOT_NOT_ADMITTED"}
	}
	return result, nil
}

type Runtime struct {
	Gate       *pilotmode.Gate
	Enrollment *pilotenrollment.Service
	Devices    *iot.Service
	Verifier   *pilotverify.Verifier
	Accounts   *auth.Store
	mu         sync.Mutex
}

func New(ctx context.Context, db *database.DB, clk clock.Clock, keys enrollmentsecure.KeyProvider, files *enrollmentsecure.FileStore, base enrollment.Processor, accounts *auth.Store, gate *pilotmode.Gate) (*Runtime, error) {
	if gate == nil || base == nil || accounts == nil || base.Manifest().SyntheticOnly || base.Manifest().PipelineRevision != "pilot-native-v1" {
		return nil, pilotmode.ErrDisabled
	}
	processor := scopedProcessor{base, gate}
	service, e := pilotenrollment.NewScoped(db, clk, keys, files, processor, gate)
	if e != nil {
		return nil, e
	}
	verifier, e := pilotverify.New(db, keys, processor)
	if e != nil {
		return nil, e
	}
	devices, e := iot.NewPilot(db, clk, processor, gate)
	if e != nil {
		return nil, e
	}
	accounts.SetPilotDeviceRecognition(verifier, gate)
	if e = devices.EnablePilotAttendance(accounts); e != nil {
		return nil, e
	}
	r := &Runtime{Gate: gate, Enrollment: service, Devices: devices, Verifier: verifier, Accounts: accounts}
	if gate.State(ctx, db) != nil {
		return nil, pilotmode.ErrStale
	}
	if e = service.Reconcile(ctx); e != nil {
		gate.Health(false)
		return nil, e
	}
	return r, nil
}
func (r *Runtime) HTTPEnrollment() pilotenrollment.HTTPBridge {
	return pilotenrollment.HTTPBridge{Service: r.Enrollment}
}

// Tick always enforces cleanup, even after work cutoff. Admission checks the
// cutoff independently; success of the scheduler never enables an expired scope.
func (r *Runtime) Tick(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Gate.State(ctx, r.Gate.DB) != nil {
		r.Gate.Health(false)
		return pilotmode.ErrStale
	}
	c := r.Gate.Config
	if e := r.Enrollment.Reconcile(ctx); e != nil {
		r.Gate.Health(false)
		return e
	}
	_, e := r.Enrollment.ApplyPilotRetention(ctx, pilotenrollment.PilotRetention{DecisionID: c.PilotID, DataClass: "PILOT_SCOPED_RETENTION", PersonAllowlist: c.Participants, EndsAt: c.EndsAt, DeleteBy: c.DeleteBy, PhotoMaxAge: 72 * time.Hour, TemplateMaxAge: c.DeleteBy.Sub(c.StartsAt), BackupPolicy: "NO_BIOMETRIC_BACKUP"})
	if e != nil {
		r.Gate.Health(false)
		return e
	}
	if _, e = r.Gate.DB.ExecContext(ctx, `DELETE FROM audit_events WHERE occurred_at<?`, r.Gate.Now().Add(-time.Duration(c.AuditRetentionDays)*24*time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")); e != nil {
		r.Gate.Health(false)
		return e
	}
	r.Gate.Health(true)
	if r.Gate.Window() {
		if e = r.Enrollment.ProcessNext(ctx); e != nil {
			return e
		}
	}
	return nil
}

// Start runs real scheduling with bounded interval. Caller owns cancellation and
// waits for completion before closing DB/keys. No silent retry of inference.
func (r *Runtime) Start(ctx context.Context, interval time.Duration) (<-chan struct{}, error) {
	if interval < 10*time.Millisecond || interval > time.Minute {
		return nil, errors.New("invalid pilot scheduler interval")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = r.Tick(ctx)
			}
		}
	}()
	return done, nil
}
