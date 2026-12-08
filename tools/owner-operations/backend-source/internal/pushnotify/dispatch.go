package pushnotify

import (
	"context"
	"database/sql"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
	"time"
)

// Payload contains only opaque routing references, never participant identifiers.
type Payload struct {
	EventID   string `json:"event_id"`
	BindingID string `json:"binding_id"`
	Version   string `json:"version"`
}
type SendResult struct {
	Accepted   bool
	Permanent  bool
	Code       string
	RetryAfter time.Duration
}
type Sender interface {
	Send(context.Context, string, Payload) SendResult
}
type Dispatcher struct {
	Service *Service
	Sender  Sender
	Observe func(livetelemetry.Observation)
}
type job struct {
	id, event, install, binding, lease string
	attempts                           int
}

func (d *Dispatcher) Tick(ctx context.Context) error {
	if d.Service == nil || d.Sender == nil {
		return ErrInvalid
	}
	s := d.Service
	var jobs []job
	e := s.tx(ctx, func(c *sql.Conn) error {
		now := stamp(s.Clock.Now())
		// Reconcile only authoritative DEVICE attendance audit, never manual/no_match.
		rowsFix, er := c.QueryContext(ctx, `SELECT DISTINCT a.id FROM attendance_records a JOIN audit_events au ON au.entity_id=a.id AND au.action='attendance.recognition_recorded' AND au.actor_type='device' WHERE a.checked_in_at>? AND NOT EXISTS(SELECT 1 FROM push_events e WHERE e.attendance_id=a.id) ORDER BY a.checked_in_at LIMIT 16`, stamp(s.Clock.Now().Add(-24*time.Hour)))
		if er != nil {
			return er
		}
		var fix []string
		for rowsFix.Next() {
			var id string
			if er = rowsFix.Scan(&id); er != nil {
				rowsFix.Close()
				return er
			}
			fix = append(fix, id)
		}
		er = rowsFix.Err()
		rowsFix.Close()
		if er != nil {
			return er
		}
		for _, id := range fix {
			if er = s.QueueAttendanceTx(ctx, c, id); er != nil {
				return er
			}
		}

		if _, e := c.ExecContext(ctx, `UPDATE push_outbox SET state='QUEUED',lease_id=NULL,lease_until=NULL WHERE state='LEASED' AND lease_until<=?`, now); e != nil {
			return e
		}
		if _, e := c.ExecContext(ctx, `UPDATE push_outbox SET state='DEAD',last_code='EXPIRED_OR_ATTEMPTS' WHERE state IN('QUEUED','LEASED') AND (attempts>=8 OR event_id IN(SELECT id FROM push_events WHERE expires_at<=?))`, now); e != nil {
			return e
		}
		rows, e := c.QueryContext(ctx, `SELECT id,event_id,installation_id,binding_id,attempts FROM push_outbox WHERE state='QUEUED' AND next_at<=? ORDER BY next_at,id LIMIT 16`, now)
		if e != nil {
			return e
		}
		for rows.Next() {
			var j job
			if e = rows.Scan(&j.id, &j.event, &j.install, &j.binding, &j.attempts); e != nil {
				rows.Close()
				return e
			}
			j.lease = ids.New()
			jobs = append(jobs, j)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		for _, j := range jobs {
			if _, e = c.ExecContext(ctx, `UPDATE push_outbox SET state='LEASED',lease_id=?,lease_until=?,attempts=attempts+1 WHERE id=? AND state='QUEUED'`, j.lease, stamp(s.Clock.Now().Add(time.Minute)), j.id); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return e
	}
	for _, j := range jobs {
		var token string
		e = s.tx(ctx, func(c *sql.Conn) error {
			var user, binding string
			var sealed []byte
			e := c.QueryRowContext(ctx, `SELECT i.user_id,i.binding_id,i.token_cipher FROM push_installations i JOIN push_outbox o ON o.installation_id=i.id JOIN session_tokens st ON st.id=i.session_id WHERE o.id=? AND o.state='LEASED' AND o.lease_id=? AND i.enabled=1 AND i.binding_id=o.binding_id AND st.revoked_at IS NULL AND st.absolute_expires_at>? AND st.refresh_expires_at>?`, j.id, j.lease, stamp(s.Clock.Now()), stamp(s.Clock.Now())).Scan(&user, &binding, &sealed)
			if errors.Is(e, sql.ErrNoRows) || e == nil && !authorized(ctx, c, j.event, user, stamp(s.Clock.Now())) {
				_, e = c.ExecContext(ctx, `UPDATE push_outbox SET state='CANCELLED',last_code='NOT_AUTHORIZED' WHERE id=? AND lease_id=?`, j.id, j.lease)
				return e
			}
			if e != nil {
				return e
			}
			if _, e = c.ExecContext(ctx, `UPDATE push_outbox SET lease_until=? WHERE id=? AND lease_id=? AND state='LEASED'`, stamp(s.Clock.Now().Add(time.Minute)), j.id, j.lease); e != nil {
				return e
			}
			token, e = s.open(j.install, sealed)
			clear(sealed)
			return e
		})
		if e != nil {
			return e
		}
		if token == "" {
			continue
		}
		// No SQLite lock crosses a cloud call. Unbind can race an already-sent message;
		// the client must reject its stale opaque binding before displaying/fetching.
		sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		if d.Observe != nil {
			d.Observe(livetelemetry.Observation{Stage: "push_dispatch", Scope: "push", Reference: j.event})
		}
		res := d.Sender.Send(sendCtx, token, Payload{j.event, j.binding, "1"})
		if d.Observe != nil {
			stage := "push_failed"
			if res.Accepted {
				stage = "push_accepted"
			}
			d.Observe(livetelemetry.Observation{Stage: stage, Scope: "push", Reference: j.event})
		}
		cancel()
		token = ""
		if ctx.Err() != nil {
			return ctx.Err()
		} // lease recovery handles uncertain outcomes.
		e = s.tx(ctx, func(c *sql.Conn) error {
			code := res.Code
			if !safeCode.MatchString(code) {
				code = "TRANSPORT_ERROR"
			}
			state := "QUEUED"
			accepted := any(nil)
			next := s.Clock.Now()
			if res.Accepted {
				state = "ACCEPTED"
				accepted = stamp(next)
			} else if res.Permanent {
				state = "DEAD"
			} else {
				delay := time.Second * time.Duration(1<<min(j.attempts+1, 10))
				if res.RetryAfter > delay {
					delay = res.RetryAfter
				}
				if delay > time.Hour {
					delay = time.Hour
				}
				delay += time.Duration((j.attempts+len(j.id))%5) * 137 * time.Millisecond
				next = next.Add(delay)
			}
			// Stale sender responses cannot reactivate/cancel a newer account binding.
			updated, e := c.ExecContext(ctx, `UPDATE push_outbox SET state=?,last_code=?,accepted_at=?,next_at=?,lease_id=NULL,lease_until=NULL WHERE id=? AND state='LEASED' AND lease_id=? AND binding_id=?`, state, code, accepted, stamp(next), j.id, j.lease, j.binding)
			if e != nil {
				return e
			}
			n, e := updated.RowsAffected()
			if e != nil || n == 0 {
				return e
			}
			if res.Permanent && (code == "UNREGISTERED" || code == "INVALID_TOKEN" || code == "SENDER_ID_MISMATCH") {
				_, e = c.ExecContext(ctx, `UPDATE push_installations SET enabled=0,revoked_at=? WHERE id=? AND binding_id=?`, stamp(s.Clock.Now()), j.install, j.binding)
				if e != nil {
					return e
				}
				_, e = c.ExecContext(ctx, `UPDATE push_outbox SET state='CANCELLED',last_code='UNREGISTERED' WHERE installation_id=? AND binding_id=? AND state IN('QUEUED','LEASED')`, j.install, j.binding)
			}
			return e
		})
		if e != nil {
			return e
		}
	}
	return nil
}
func (d *Dispatcher) Start(ctx context.Context, interval time.Duration) (<-chan struct{}, error) {
	if interval < time.Second || interval > time.Minute {
		return nil, ErrInvalid
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				_ = d.Tick(ctx)
			}
		}
	}()
	return done, nil
}
