//go:build windows

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/scanapproval"
)

func TestChunksApprovalAndAttendance(t *testing.T) {
	f := integratedPilot(t)
	broker, e := scanapproval.New(t.TempDir(), f.gate.Config.PilotID, f.device, f.person, f.h.clk.Now)
	if e != nil {
		t.Fatal(e)
	}
	canonical, _, _, e := enrollmentsecure.NormalizeJPEG(f.jpeg)
	if e != nil {
		t.Fatal(e)
	}
	ref, e := f.processor.Process(context.Background(), canonical)
	if e != nil {
		t.Fatal(e)
	}
	if e = broker.SetReference(ref.Embedding, .60); e != nil {
		t.Fatal(e)
	}
	clear(ref.Embedding)
	if e = f.runtime.Devices.EnableAutomaticScan(); e != nil {
		t.Fatal(e)
	}
	if e = f.runtime.Devices.EnablePhysicalFixture(broker); e != nil {
		t.Fatal(e)
	}
	if e = f.runtime.Enrollment.EnablePhysicalFixture(broker); e != nil {
		t.Fatal(e)
	}
	img, e := jpeg.Decode(bytes.NewReader(f.jpeg))
	if e != nil {
		t.Fatal(e)
	}
	var recoded bytes.Buffer
	if e = jpeg.Encode(&recoded, img, &jpeg.Options{Quality: 85}); e != nil {
		t.Fatal(e)
	}
	a := recoded.Bytes()
	distinct, _, _, e := enrollmentsecure.NormalizeJPEG(a)
	if e != nil || scanapproval.Hash(distinct) == scanapproval.Hash(canonical) || f.gate.AllowJPEG(distinct) == nil {
		t.Fatal("test input unexpectedly statically pinned", e)
	}
	clear(canonical)
	clear(distinct)
	grant := f.grant(t)
	var sid string
	if e = f.h.db.QueryRow("SELECT subject_session_id FROM pilot_consent_records WHERE id=?", grant).Scan(&sid); e != nil {
		if e = f.h.db.QueryRow("SELECT s.id FROM session_tokens s JOIN users u ON u.id=s.user_id WHERE u.role='mahasiswa' AND s.revoked_at IS NULL").Scan(&sid); e != nil {
			t.Fatal(e)
		}
	}
	submit := func(key string) responsUji { return enrSubmit(f.h, f.student, grant, key, a) }
	unapproved := submit(ids.New())
	if unapproved.Status != 422 || f.h.hitung("SELECT count(*) FROM pilot_face_enrollment_submissions") != 0 {
		t.Fatal("unapproved image was stored", unapproved.Status)
	}

	arm := func(phase, fixture, session string) {
		t.Helper()
		plan := scanapproval.Arm{Phase: phase, Fixture: fixture, Scope: f.gate.Config.PilotID, Device: f.device, Session: session, ExpiresAt: f.h.clk.Now().Add(45 * time.Second)}
		payload, _ := json.Marshal(plan)
		if e := os.WriteFile(filepath.Join(broker.Dir, "arm.json"), payload, 0600); e != nil {
			t.Fatal(e)
		}
	}
	approve := func(call func() responsUji, phase, fixture, session, challenge string) responsUji {
		t.Helper()
		arm(phase, fixture, session)
		replies := make(chan responsUji, 1)
		go func() { replies <- call() }()
		var pending []byte
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
			pending, _ = os.ReadFile(filepath.Join(broker.Dir, "pending.json"))
			if len(pending) > 0 {
				break
			}
		}
		var g scanapproval.Grant
		if e := json.Unmarshal(pending, &g); e != nil || g.Phase != phase || g.Fixture != fixture || g.Session != session || g.Challenge != challenge || g.Device != f.device {
			t.Fatal("pending did not bind actual request", e)
		}
		tmp := filepath.Join(broker.Dir, "review.tmp")
		if e := os.WriteFile(tmp, pending, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Rename(tmp, filepath.Join(broker.Dir, "approved.json")); e != nil {
			t.Fatal(e)
		}
		select {
		case r := <-replies:
			return r
		case <-time.After(14 * time.Second):
			t.Fatal("request failed to complete")
			return responsUji{}
		}
	}
	key := ids.New()
	enrolled := f.h.harapSukses(approve(func() responsUji { return submit(key) }, scanapproval.Enrollment, "A", sid, key), 201)
	id := enrolled["resource_id"].(string)
	detail := f.h.kirim("GET", "/api/v1/face-enrollment-submissions/"+id, nil, f.admin)
	body := map[string]any{"identity_check_method": "CAMPUS_AUTHORIZED_CHECK", "attestation_version": "pilot-v1", "confirmed": true}
	f.h.harapSukses(enrJSON(f.h, "/api/v1/face-enrollment-submissions/"+id+"/approve", f.admin, body, detail.Rec.Header().Get("ETag"), ids.New()), 202)
	if e = f.runtime.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	active := f.h.harapSukses(f.h.kirim("GET", "/api/v1/me/face-enrollment", nil, f.student), 200)
	if active["effective_status"] != "ACTIVE" {
		t.Fatal("admitted recoded A not active", active["effective_status"])
	}
	session := f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": f.class, "device_id": f.device, "title": "Exact physical-fixture tests", "closes_at": f.h.clk.Now().Add(time.Hour)}, f.lecturer), 201)["id"].(string)
	f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+session+"/open", nil, f.lecturer), 200)
	base := "/api/v1/devices/" + f.device
	issue := func() map[string]any {
		return f.h.harapSukses(f.deviceSend("POST", base+"/capture-challenges", f.token, nil, "", "", f.gate.Config.PilotID), 201)
	}
	capture := func(c map[string]any, p []byte) responsUji {
		cid := c["challenge_id"].(string)
		path := base + "/captures/" + cid
		finish := func() responsUji {
			return f.deviceSend("POST", path+"/finish", f.token, nil, c["nonce"].(string), cid, f.gate.Config.PilotID)
		}
		if f.h.hitung("SELECT count(*) FROM attendance_records") > 1 {
			t.Error("duplicate attendance")
		}
		// A replay already claimed by a prior call must be denied.
		status := f.deviceSend("GET", path, f.token, nil, "", "", f.gate.Config.PilotID)
		if bytes.Contains(status.Rec.Body.Bytes(), []byte(`"state":"COMPLETE"`)) {
			return finish()
		}
		if got := finish().Status; got != 400 {
			t.Errorf("incomplete finalize status=%d", got)
		}
		h := sha256.Sum256(p)
		send := func(offset int, body []byte, token string) int {
			r := httptest.NewRequest("PUT", "https://localhost"+path+"/part", bytes.NewReader(body))
			r.Header.Set("Authorization", "Device "+token)
			r.Header.Set("X-FaceLink-Pilot", f.gate.Config.PilotID)
			r.Header.Set("Content-Type", "application/octet-stream")
			r.Header.Set("Idempotency-Key", cid)
			r.Header.Set("X-Capture-Nonce", c["nonce"].(string))
			r.Header.Set("X-Chunk-Offset", strconv.Itoa(offset))
			r.Header.Set("X-Frame-Bytes", strconv.Itoa(len(p)))
			r.Header.Set("X-Frame-SHA256", hex.EncodeToString(h[:]))
			w := httptest.NewRecorder()
			f.h.router.ServeHTTP(w, r)
			return w.Code
		}
		if send(0, p[:1536], "bad") != 401 {
			t.Error("unauthenticated part accepted")
		}
		if send(1536, p[1536:3072], f.token) != 409 {
			t.Error("out-of-order part accepted")
		}
		for at := 0; at < len(p); at += 1536 {
			part := p[at:min(at+1536, len(p))]
			if got := send(at, part, f.token); got != 200 {
				t.Errorf("part status=%d", got)
				return responsUji{Status: got}
			}
			if at == 0 {
				if send(at, part, f.token) != 200 {
					t.Error("identical retry not acknowledged")
				}
				bad := bytes.Clone(part)
				bad[0] ^= 1
				if send(at, bad, f.token) != 409 {
					t.Error("changed retry accepted")
				}
			}
		}
		return finish()
	}
	first := issue()
	if observed := capture(first, a).Status; observed != 422 || f.h.hitung("SELECT count(*) FROM attendance_records") != 0 {
		t.Fatal("unexpected status without frame approval", observed)
	}
	f.h.clk.Advance(time.Minute)
	wrong := issue()
	r := approve(func() responsUji { return capture(wrong, a) }, scanapproval.Attendance, "B", session, wrong["challenge_id"].(string))
	if r.Status == 200 || f.h.hitung("SELECT count(*) FROM attendance_records") != 0 {
		t.Fatal("B tag permitted attendance for A")
	}
	f.h.clk.Advance(time.Minute)
	valid := issue()
	r = approve(func() responsUji { return capture(valid, a) }, scanapproval.Attendance, "A", session, valid["challenge_id"].(string))
	if out := f.h.harapSukses(r, 200); out["decision"] != "attendance_recorded" {
		t.Fatal(out)
	}
	if capture(valid, a).Status != 409 {
		t.Fatal("replay accepted")
	}
	f.h.clk.Advance(time.Minute)
	next := issue()
	r = approve(func() responsUji { return capture(next, a) }, scanapproval.Attendance, "A", session, next["challenge_id"].(string))
	if out := f.h.harapSukses(r, 200); out["decision"] != "already_recorded" {
		t.Fatal(out)
	}
	if f.h.hitung("SELECT count(*) FROM attendance_records") != 1 {
		t.Fatal("duplicate attendance")
	}
	entries, e := os.ReadDir(broker.Dir)
	if e != nil || len(entries) != 0 {
		t.Fatal("local approval metadata not removed", e)
	}
}
