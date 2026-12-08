//go:build windows

package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pushnotify"
	"strings"
	"testing"
	"time"
)

type pushQueueFault struct{}

func (pushQueueFault) QueueAttendanceTx(context.Context, *sql.Conn, string) error {
	return errors.New("OFFLINE_QUEUE_FAULT")
}

func TestPushIntegratedRealModelAttendanceAndQueueRecovery(t *testing.T) {
	f := integratedPilot(t)
	defer clear(f.jpeg)
	ctx := context.Background()
	state, e := migrations.Run(ctx, f.h.db, "../../../artifacts/migrations")
	if e != nil {
		t.Fatal(e)
	}
	f.h.srv.Migrations = state
	p, e := pushnotify.New(f.h.db, f.h.clk, []byte(strings.Repeat("P", 32)), "ai.facelink.push01staging")
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	f.h.srv.Push = p
	for i, token := range []string{f.student, f.lecturer} {
		session, e := f.h.srv.Sessions.Authenticate(ctx, token)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = p.Register(ctx, session.UserID, session.ID, ids.New(), pushnotify.Registration{Proof: strings.Repeat(string(rune('A'+i)), 43), Token: strings.Repeat(string(rune('S'+i)), 100), Package: "ai.facelink.push01staging", Permission: true, Sequence: 1}); e != nil {
			t.Fatal(e)
		}
	}
	f.h.srv.Accounts.SetAttendanceNotifications(p)
	f.enroll(t) // real Python/YuNet/SFace, pinned nonhuman JPEG; no mock matcher.
	session := f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": f.class, "device_id": f.device, "title": "PUSH REAL MODEL NONHUMAN", "closes_at": f.h.clk.Now().Add(time.Hour)}, f.lecturer), 201)["id"].(string)
	f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+session+"/open", nil, f.lecturer), 200)
	c := f.h.harapSukses(f.deviceSend("POST", "/api/v1/devices/"+f.device+"/capture-challenges", f.token, nil, "", "", f.gate.Config.PilotID), 201)
	path := "/api/v1/devices/" + f.device + "/captures/" + c["challenge_id"].(string)
	result := f.h.harapSukses(f.deviceSend("POST", path, f.token, f.jpeg, c["nonce"].(string), c["challenge_id"].(string), f.gate.Config.PilotID), 200)
	if result["decision"] != "attendance_recorded" || f.h.hitung(`SELECT count(*) FROM attendance_records`) != 1 || f.h.hitung(`SELECT count(*) FROM push_events`) != 2 || f.h.hitung(`SELECT count(*) FROM push_outbox WHERE state='QUEUED'`) != 2 {
		t.Fatal("real attendance did not transactionally queue both recipients")
	}
	if f.deviceSend("POST", path, f.token, f.jpeg, c["nonce"].(string), c["challenge_id"].(string), f.gate.Config.PilotID).Status != 409 || f.h.hitung(`SELECT count(*) FROM push_outbox`) != 2 {
		t.Fatal("replay duplicated notifications")
	}
	// Transport fault must leave the committed attendance intact.
	mock := &pushMock{results: []pushnotify.SendResult{{Code: "UNAVAILABLE"}, {Code: "UNAVAILABLE"}}}
	d := pushnotify.Dispatcher{Service: p, Sender: mock}
	if e = d.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	if f.h.hitung(`SELECT count(*) FROM attendance_records`) != 1 {
		t.Fatal("transport rolled back attendance")
	}
	// Fault injection at the domain transaction boundary; the first image above
	// already crossed real HTTPS/device auth. No second camera/device is simulated.
	f.h.srv.Accounts.SetAttendanceNotifications(pushQueueFault{})
	f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+session+"/close", map[string]any{"reason": "NONHUMAN PUSH TEST"}, f.lecturer), 200)
	second := f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": f.class, "device_id": f.device, "title": "PUSH QUEUE FAULT NONHUMAN", "closes_at": f.h.clk.Now().Add(time.Hour)}, f.lecturer), 201)["id"].(string)
	f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+second+"/open", nil, f.lecturer), 200)
	probe, e := f.processor.Process(ctx, f.jpeg)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(probe.Embedding)
	conn, e := f.h.db.Conn(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
		conn.Close()
		t.Fatal(e)
	}
	decision, e := f.h.srv.Accounts.RecordDeviceAttendanceTx(ctx, conn, f.device, second, f.class, probe)
	if e != nil || decision != "attendance_recorded" {
		conn.ExecContext(ctx, "ROLLBACK")
		conn.Close()
		t.Fatal("queue failure invalidated attendance", e)
	}
	_, e = conn.ExecContext(ctx, "COMMIT")
	conn.Close()
	if e != nil {
		t.Fatal(e)
	}
	if f.h.hitung(`SELECT count(*) FROM attendance_records`) != 2 || f.h.hitung(`SELECT count(*) FROM push_events`) != 2 {
		t.Fatal("queue fault atomicity")
	}
	f.h.srv.Accounts.SetAttendanceNotifications(p)
	if e = d.Tick(ctx); e != nil {
		t.Fatal("queue reconciliation", e)
	}
	if f.h.hitung(`SELECT count(*) FROM push_events`) != 4 || f.h.hitung(`SELECT count(*) FROM push_outbox`) != 4 {
		t.Fatal("missing recipient recovery")
	}
	f.h.harapSukses(enrJSON(f.h, "/api/v1/me/consent/withdraw", f.student, map[string]any{"scope": "ALL_FACE_ENROLLMENT", "confirmed": true}, "", ids.New()), 200)
	if f.h.hitung(`SELECT count(*) FROM pilot_face_templates`) != 0 || f.h.hitung(`SELECT count(*) FROM push_events`) != 4 {
		t.Fatal("withdrawal regression")
	}
}
