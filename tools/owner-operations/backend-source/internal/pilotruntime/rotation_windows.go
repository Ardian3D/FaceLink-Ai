//go:build windows

package pilotruntime

import (
	"context"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
)

// Explicit operator operation; not invoked by startup, HTTP or scheduler.
// Existing encrypted templates become unreadable and require new enrollment.
func (r *Runtime) RotateAndRevokeCurrent(ctx context.Context, keys *pilotkeys.Ring) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Gate.Health(false)
	c, e := r.Gate.DB.Conn(ctx)
	if e != nil {
		return e
	}
	defer c.Close()
	if e = r.Gate.State(ctx, c); e != nil {
		return e
	}
	old, k, e := keys.Active(ctx, enrollmentsecure.Template)
	clear(k)
	if e != nil {
		return e
	}
	if _, e = keys.Rotate(); e != nil {
		return e
	}
	revision, e := keys.Revision(ctx)
	if e != nil {
		return e
	}
	if e = r.Gate.ReserveKeyFloor(ctx, c, revision+1); e != nil {
		return e
	}
	if e = keys.Revoke(old); e != nil {
		return e
	}
	if e = r.Gate.State(ctx, c); e != nil {
		return e
	}
	r.Gate.Health(true)
	return nil
}
