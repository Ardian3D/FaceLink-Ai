package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pushnotify"
	"strings"
	"testing"
	"time"
)

// Domain fixture uses disposable accounts/class/session and explicitly seeded
// NONHUMAN attendance/audit rows. Actual ESP32+real-model path has a separate test.
type pushFixture struct {
	h                                                                                                     *harnessAuth
	p                                                                                                     *pushnotify.Service
	admin, student, teacher, person, class, session, studentID, teacherID, studentSession, teacherSession string
}

func pushSetup(t *testing.T) pushFixture {
	h, _, admin, student, teacher, person := enrHTTPSetup(t)
	ctx := context.Background()
	dir := "../../../artifacts/migrations"
	state, e := migrations.Run(ctx, h.db, dir)
	if e != nil || state.CurrentVersion != 11 {
		t.Fatal("push migrations", e)
	}
	a, e := h.srv.Sessions.Authenticate(ctx, student)
	if e != nil {
		t.Fatal(e)
	}
	b, e := h.srv.Sessions.Authenticate(ctx, teacher)
	if e != nil {
		t.Fatal(e)
	}
	var class string
	h.db.QueryRow(`SELECT id FROM classes LIMIT 1`).Scan(&class)
	h.harapSukses(h.kirim("PUT", "/api/v1/classes/"+class+"/dosen/"+b.UserID, nil, admin), 201)
	session := h.harapSukses(h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": class, "title": "PUSH SYNTHETIC FIXTURE", "closes_at": h.clk.Now().Add(time.Hour)}, teacher), 201)["id"].(string)
	h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/open", nil, teacher), 200)
	p, e := pushnotify.New(h.db, h.clk, []byte(strings.Repeat("K", 32)), "ai.facelink.push01staging")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(p.Close)
	h.srv.Push = p
	h.srv.Accounts.SetAttendanceNotifications(p)
	h.srv.Migrations = state
	h.router = NewRouter(h.srv)
	return pushFixture{h, p, admin, student, teacher, person, class, session, a.UserID, b.UserID, a.ID, b.ID}
}
func (f pushFixture) register(t *testing.T, user, session, id, proof, token string, seq int64) pushnotify.Binding {
	t.Helper()
	b, e := f.p.Register(context.Background(), user, session, id, pushnotify.Registration{Proof: proof, Token: token, Package: "ai.facelink.push01staging", Permission: true, Sequence: seq})
	if e != nil {
		t.Fatal("register fixture", e)
	}
	return b
}
func (f pushFixture) record(t *testing.T, rollback bool) string {
	t.Helper()
	ctx := context.Background()
	c, e := f.h.db.Conn(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if _, e = c.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
		t.Fatal(e)
	}
	defer c.ExecContext(ctx, "ROLLBACK")
	id := ids.New()
	at := f.h.clk.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if _, e = c.ExecContext(ctx, `INSERT INTO attendance_records(id,session_id,person_id,status,source,checked_in_at,created_at,updated_at) VALUES(?,?,?,'present','recognition',?,?,?)`, id, f.session, f.person, at, at, at); e != nil {
		t.Fatal(e)
	}
	if _, e = c.ExecContext(ctx, `INSERT INTO audit_events(id,actor_type,actor_id,action,entity_type,entity_id,result,occurred_at) VALUES(?,'device',?,'attendance.recognition_recorded','attendance_record',?,'success',?)`, ids.New(), ids.New(), id, at); e != nil {
		t.Fatal(e)
	}
	if e = f.p.QueueAttendanceTx(ctx, c, id); e != nil {
		t.Fatal("queue", e)
	}
	if !rollback {
		if _, e = c.ExecContext(ctx, "COMMIT"); e != nil {
			t.Fatal(e)
		}
	}
	return id
}
func (f pushFixture) bindings(t *testing.T) (pushnotify.Binding, pushnotify.Binding) {
	return f.register(t, f.studentID, f.studentSession, ids.New(), strings.Repeat("A", 43), strings.Repeat("S", 100), 1), f.register(t, f.teacherID, f.teacherSession, ids.New(), strings.Repeat("B", 43), strings.Repeat("T", 100), 1)
}

type pushMock struct {
	calls   []pushnotify.Payload
	results []pushnotify.SendResult
}

func (m *pushMock) Send(_ context.Context, _ string, p pushnotify.Payload) pushnotify.SendResult {
	m.calls = append(m.calls, p)
	if len(m.results) > 0 {
		v := m.results[0]
		m.results = m.results[1:]
		return v
	}
	return pushnotify.SendResult{Accepted: true, Code: "FCM_ACCEPTED"}
}

func TestPushSuccessfulAttendanceRecipientsPrivacyAndDedup(t *testing.T) {
	f := pushSetup(t)
	f.bindings(t)
	id := f.record(t, false)
	if f.h.hitung(`SELECT count(*) FROM push_events`) != 2 || f.h.hitung(`SELECT count(*) FROM push_outbox`) != 2 {
		t.Fatal("recipient/outbox cardinality")
	}
	c, e := f.h.db.Conn(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	e = f.p.QueueAttendanceTx(context.Background(), c, id)
	c.Close()
	if e != nil {
		t.Fatal(e)
	}
	if f.h.hitung(`SELECT count(*) FROM push_outbox`) != 2 {
		t.Fatal("duplicate event")
	}
	m := &pushMock{}
	d := pushnotify.Dispatcher{Service: f.p, Sender: m}
	if e = d.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(m.calls) != 2 {
		t.Fatal("not both recipients")
	}
	for _, p := range m.calls {
		raw, _ := json.Marshal(p)
		for _, secret := range []string{f.person, f.class, f.studentID, f.teacherID, f.student, f.teacher, "confidence", "embedding", "email", "nim"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("payload privacy")
			}
		}
		var v map[string]any
		json.Unmarshal(raw, &v)
		if len(v) != 3 {
			t.Fatal("payload not minimal")
		}
	}
	if e = d.Tick(context.Background()); e != nil || len(m.calls) != 2 {
		t.Fatal("accepted job resent")
	}
	var cipher []byte
	f.h.db.QueryRow(`SELECT token_cipher FROM push_installations LIMIT 1`).Scan(&cipher)
	if strings.Contains(string(cipher), strings.Repeat("S", 100)) || strings.Contains(string(cipher), strings.Repeat("T", 100)) {
		t.Fatal("plaintext token")
	}
}
func TestPushRollbackAndFailedRecognitionQueueNothing(t *testing.T) {
	f := pushSetup(t)
	f.bindings(t)
	f.record(t, true)
	if f.h.hitung(`SELECT count(*) FROM attendance_records`) != 0 || f.h.hitung(`SELECT count(*) FROM push_events`) != 0 || f.h.hitung(`SELECT count(*) FROM push_outbox`) != 0 {
		t.Fatal("orphan rollback")
	}
	c, e := f.h.db.Conn(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	e = f.p.QueueAttendanceTx(context.Background(), c, ids.New())
	c.Close()
	if e != nil || f.h.hitung(`SELECT count(*) FROM push_events`) != 0 {
		t.Fatal("nonexistent/no-match queued")
	}
}
func TestPushRegistrationAuthorizationAndOwnership(t *testing.T) {
	f := pushSetup(t)
	id := ids.New()
	body := map[string]any{"proof": strings.Repeat("A", 43), "token": strings.Repeat("S", 100), "package_id": "ai.facelink.push01staging", "permission_granted": true, "sequence": 1}
	if f.h.kirim("PUT", "/api/v1/me/push-installations/"+id, body, "").Status != 401 {
		t.Fatal("unauthenticated registration")
	}
	if f.h.kirim("PUT", "/api/v1/me/push-installations/"+id, body, f.admin).Status != 403 {
		t.Fatal("nonrecipient role")
	}
	f.h.harapSukses(f.h.kirim("PUT", "/api/v1/me/push-installations/"+id, body, f.student), 200)
	body["proof"] = strings.Repeat("Z", 43)
	body["sequence"] = 2
	if f.h.kirim("PUT", "/api/v1/me/push-installations/"+id, body, f.teacher).Status != 403 {
		t.Fatal("installation stolen")
	}
	if _, e := f.p.Register(context.Background(), f.teacherID, f.teacherSession, ids.New(), pushnotify.Registration{Proof: strings.Repeat("B", 43), Token: strings.Repeat("S", 100), Package: "ai.facelink.push01staging", Permission: true, Sequence: 1}); !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("token stolen via different installation")
	}
}
func TestPushAccountSwitchRotationAndLateRequests(t *testing.T) {
	f := pushSetup(t)
	id := ids.New()
	proof := strings.Repeat("A", 43)
	old := f.register(t, f.studentID, f.studentSession, id, proof, strings.Repeat("S", 100), 1)
	f.record(t, false)
	next := f.register(t, f.teacherID, f.teacherSession, id, proof, strings.Repeat("S", 100), 2)
	if old.BindingID == next.BindingID {
		t.Fatal("switch did not change epoch")
	}
	if f.h.hitung(`SELECT count(*) FROM push_outbox WHERE state='QUEUED'`) != 0 {
		t.Fatal("old account pending push")
	}
	_, e := f.p.Register(context.Background(), f.studentID, f.studentSession, id, pushnotify.Registration{Proof: proof, Token: strings.Repeat("S", 100), Package: "ai.facelink.push01staging", Permission: true, Sequence: 1})
	if !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("late registration won switch")
	}
	if e = f.p.Unregister(context.Background(), f.studentID, id, proof, old.BindingID, 4); !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("late unregister affected new owner")
	}
	rotated := f.register(t, f.teacherID, f.teacherSession, id, proof, strings.Repeat("R", 100), 3)
	if next.BindingID == rotated.BindingID {
		t.Fatal("token rotation retained stale epoch")
	}
	if e = f.p.Unregister(context.Background(), f.teacherID, id, proof, next.BindingID, 5); !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("late same-account unregister affected newer epoch")
	}
}
func TestPushLogoutCancelsAndDisplayTapReauthorize(t *testing.T) {
	f := pushSetup(t)
	ctx := context.Background()
	pair, e := f.h.srv.Sessions.Issue(ctx, f.studentID, "synthetic-push-test")
	if e != nil {
		t.Fatal(e)
	}
	b := f.register(t, f.studentID, pair.SessionID, ids.New(), strings.Repeat("A", 43), strings.Repeat("S", 100), 1)
	f.record(t, false)
	var event string
	f.h.db.QueryRow(`SELECT id FROM push_events WHERE recipient_id=?`, f.studentID).Scan(&event)
	if _, e = f.p.Display(ctx, b.ID, strings.Repeat("A", 43), event, b.BindingID); e != nil {
		t.Fatal("display should authorize", e)
	}
	if _, e = f.p.Detail(ctx, f.teacherID, event, b.BindingID); !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("cross account tap")
	}
	if _, e = f.p.Detail(ctx, f.studentID, event, b.BindingID); e != nil {
		t.Fatal("own detail", e)
	}
	if e = f.h.srv.Sessions.Logout(ctx, pair.RefreshToken, "synthetic-push-logout"); e != nil {
		t.Fatal(e)
	}
	if f.h.hitung(`SELECT count(*) FROM push_installations WHERE enabled=1`) != 0 || f.h.hitung(`SELECT count(*) FROM push_outbox WHERE state='QUEUED'`) != 0 {
		t.Fatal("logout retained binding")
	}
	if _, e = f.p.Display(ctx, b.ID, strings.Repeat("A", 43), event, b.BindingID); !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("logged-out display")
	}
}
func TestPushWrongClassPermissionDeniedAndExpiredBinding(t *testing.T) {
	f := pushSetup(t)
	_, teacher := f.bindings(t)
	f.record(t, false)
	var event string
	f.h.db.QueryRow(`SELECT id FROM push_events WHERE recipient_id=?`, f.teacherID).Scan(&event)
	if r := f.h.kirim("DELETE", "/api/v1/classes/"+f.class+"/dosen/"+f.teacherID, nil, f.admin); r.Status != 204 {
		t.Fatal("remove class lecturer", r.Status)
	}
	if _, e := f.p.Detail(context.Background(), f.teacherID, event, teacher.BindingID); !errors.Is(e, pushnotify.ErrDenied) {
		t.Fatal("former lecturer could tap")
	}
	m := &pushMock{}
	d := pushnotify.Dispatcher{Service: f.p, Sender: m}
	if e := d.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(m.calls) != 1 {
		t.Fatal("wrong-class recipient dispatched")
	}
	_, e := f.p.Register(context.Background(), f.studentID, f.studentSession, ids.New(), pushnotify.Registration{Proof: strings.Repeat("N", 43), Package: "ai.facelink.push01staging", Permission: false, Sequence: 1})
	if e != nil {
		t.Fatal(e)
	}
	if f.h.hitung(`SELECT count(*) FROM push_installations`) != 2 {
		t.Fatal("permission denied persisted a token")
	}
}
func TestPushRetryPermanentTokenAndDispatcherRestart(t *testing.T) {
	f := pushSetup(t)
	f.bindings(t)
	f.record(t, false)
	m := &pushMock{results: []pushnotify.SendResult{{Code: "UNAVAILABLE", RetryAfter: 10 * time.Second}, {Permanent: true, Code: "UNREGISTERED"}}}
	d := pushnotify.Dispatcher{Service: f.p, Sender: m}
	if e := d.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(m.calls) != 2 {
		t.Fatal("initial dispatch")
	}
	if e := d.Tick(context.Background()); e != nil || len(m.calls) != 2 {
		t.Fatal("backoff ignored")
	}
	f.h.clk.Advance(15 * time.Second)
	restarted := pushnotify.Dispatcher{Service: f.p, Sender: m}
	if e := restarted.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(m.calls) != 3 || f.h.hitung(`SELECT count(*) FROM push_outbox WHERE state='ACCEPTED'`) != 1 || f.h.hitung(`SELECT count(*) FROM push_installations WHERE enabled=0`) != 1 {
		t.Fatal("retry/permanent outcome")
	}
	// Simulate a worker that died after claiming. A new worker recovers the lease.
	if _, e := f.h.db.Exec(`UPDATE push_outbox SET state='LEASED',lease_until=?,lease_id='abandoned',attempts=1 WHERE state='ACCEPTED'`, f.h.clk.Now().Add(-time.Second).Format("2006-01-02T15:04:05.000Z")); e != nil {
		t.Fatal(e)
	}
	if e := restarted.Tick(context.Background()); e != nil || len(m.calls) != 4 {
		t.Fatal("abandoned lease not recovered")
	}
	if f.h.hitung(`SELECT count(*) FROM attendance_records`) != 1 {
		t.Fatal("notification affected attendance")
	}
}

// Exported hook compatibility is compiled against the actual sql.Conn contract.
var _ interface {
	QueueAttendanceTx(context.Context, *sql.Conn, string) error
} = (*pushnotify.Service)(nil)

func TestPushRetryLimitAndExpiredEvents(t *testing.T) {
	for _, expired := range []bool{false, true} {
		name := "attempt-limit"
		if expired {
			name = "event-expired"
		}
		t.Run(name, func(t *testing.T) {
			f := pushSetup(t)
			f.bindings(t)
			f.record(t, false)
			mock := &pushMock{results: []pushnotify.SendResult{{Code: "UNAVAILABLE"}, {Code: "UNAVAILABLE"}}}
			if expired {
				f.h.clk.Advance(25 * time.Hour)
			} else {
				if _, e := f.h.db.Exec(`UPDATE push_outbox SET attempts=7`); e != nil {
					t.Fatal(e)
				}
			}
			dispatcher := pushnotify.Dispatcher{Service: f.p, Sender: mock}
			if e := dispatcher.Tick(context.Background()); e != nil {
				t.Fatal(e)
			}
			calls := len(mock.calls)
			if expired && calls != 0 || !expired && calls != 2 {
				t.Fatal("expiry/attempt delivery boundary")
			}
			if e := dispatcher.Tick(context.Background()); e != nil || len(mock.calls) != calls {
				t.Fatal("retry limit ignored")
			}
			if f.h.hitung(`SELECT count(*) FROM push_outbox WHERE state='DEAD'`) != 2 || f.h.hitung(`SELECT count(*) FROM attendance_records`) != 1 {
				t.Fatal("expiry or retry changed attendance")
			}
		})
	}
}

func TestPushUnregisterSequenceFencesInFlightRegistration(t *testing.T) {
	f := pushSetup(t)
	id := ids.New()
	proof := strings.Repeat("A", 43)
	binding := f.register(t, f.studentID, f.studentSession, id, proof, strings.Repeat("S", 100), 1)
	if e := f.p.Unregister(context.Background(), f.studentID, id, proof, binding.BindingID, 3); e != nil {
		t.Fatal(e)
	}
	_, e := f.p.Register(context.Background(), f.studentID, f.studentSession, id, pushnotify.Registration{Proof: proof, Token: strings.Repeat("S", 100), Package: "ai.facelink.push01staging", Permission: true, Sequence: 2})
	if !errors.Is(e, pushnotify.ErrDenied) || f.h.hitung(`SELECT count(*) FROM push_installations WHERE enabled=1`) != 0 {
		t.Fatal("older request resurrected unbound installation")
	}
	next := f.register(t, f.studentID, f.studentSession, id, proof, strings.Repeat("S", 100), 4)
	if next.BindingID == binding.BindingID {
		t.Fatal("explicit re-registration reused revoked epoch")
	}
}
