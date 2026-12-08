//go:build windows

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotcv"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotmode"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotruntime"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

type pilotFixture struct {
	h                                                               *harnessAuth
	runtime                                                         *pilotruntime.Runtime
	gate                                                            *pilotmode.Gate
	keys                                                            *pilotkeys.Ring
	files                                                           *enrollmentsecure.FileStore
	processor                                                       enrollment.Processor
	jpeg                                                            []byte
	admin, student, lecturer, person, class, device, token, keyroot string
}

func integratedPilot(t *testing.T) pilotFixture {
	t.Helper()
	h, _, admin, student, lecturer, person := enrHTTPSetup(t)
	ctx := context.Background()
	dir, e := enrollmentfixture.PrepareMigrations(filepath.Join("..", "..", "migrations"), filepath.Join(t.TempDir(), "migrations"))
	if e != nil {
		t.Fatal(e)
	}
	migration, e := os.ReadFile(filepath.Join("..", "..", "pilot-migrations", "00010_scoped_pilot.sql"))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "00010_scoped_pilot.sql"), migration, 0600); e != nil {
		t.Fatal(e)
	}
	status, e := migrations.Run(ctx, h.db, dir)
	if e != nil || status.CurrentVersion != 10 {
		t.Fatal("scoped migration failed", e)
	}
	var class, reviewer, teacher string
	h.db.QueryRow(`SELECT id FROM classes LIMIT 1`).Scan(&class)
	h.db.QueryRow(`SELECT id FROM users WHERE role='admin'`).Scan(&reviewer)
	h.db.QueryRow(`SELECT id FROM users WHERE role='dosen'`).Scan(&teacher)
	h.harapSukses(h.kirim("PUT", "/api/v1/classes/"+class+"/dosen/"+teacher, nil, admin), 201)
	h.srv.IoT, e = iot.New(h.db, h.clk, enrHTTPProcessor{})
	if e != nil {
		t.Fatal(e)
	}
	h.router = NewRouter(h.srv)
	terminal := h.harapSukses(iotAdminSend(h, "POST", "/api/v1/devices", map[string]any{"display_name": "PILOT nonhuman contract terminal", "kind": "esp32_cam"}, admin), 201)
	device, token := terminal["id"].(string), terminal["device_token"].(string)
	source := `C:/visual-studio-code/facelink-ai-fast02`
	image, e := os.ReadFile(filepath.Join(source, "research/fl-enr02a-host/evidence-local/enr04-r1/fixtures-v1-verified/procedural-mannequin-heightfield-v1-01.jpg"))
	if e != nil {
		t.Fatal(e)
	}
	originalHash := sha256.Sum256(image)
	if hex.EncodeToString(originalHash[:]) != "cf572a3ef381f4b52087c9dac062d0af4da6ca352b1e55742674a1c308e6cabe" {
		t.Fatal("fixture hash mismatch")
	}
	canonical, _, _, e := enrollmentsecure.NormalizeJPEG(image)
	if e != nil {
		t.Fatal(e)
	}
	canonicalHash := sha256.Sum256(canonical)
	clear(canonical)
	keyroot := filepath.Join(t.TempDir(), "keys")
	keys, e := pilotkeys.ProvisionRing(pilotkeys.DPAPIPersistent, keyroot)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(keys.Close)
	cfg := pilotmode.Config{Mode: pilotmode.Fixture, HumanEnabled: false, OwnerApproved: false, PilotID: ids.New(), ClassID: class, DeviceID: device, ReviewerID: reviewer, NoticeText: "OFFLINE NONHUMAN CONTRACT FIXTURE; human mode OFF; voluntary manual fallback; controlled deletion; no PAD claim.", KeyPolicy: "DPAPI_CURRENT_USER", NoBiometricBackup: true, Participants: []string{person}, StartsAt: h.clk.Now().Add(-time.Minute), EndsAt: h.clk.Now().Add(time.Hour), DeleteBy: h.clk.Now().Add(time.Hour + time.Minute), AuditRetentionDays: 30, FixtureSHA256: []string{hex.EncodeToString(originalHash[:]), hex.EncodeToString(canonicalHash[:])}}
	gate, e := pilotmode.Bind(ctx, h.db, keys, cfg, filepath.Join(keyroot, "pilot-checkpoint.json"), h.clk.Now, true)
	if e != nil {
		t.Fatal("scope bind", e)
	}
	t.Cleanup(gate.Close)
	engine, e := filepath.Abs(filepath.Join("..", "..", "..", "services", "face-engine"))
	if e != nil {
		t.Fatal(e)
	}
	processor, e := pilotcv.New(filepath.Join(source, "services/face-engine/.venv/Scripts/python.exe"), engine, filepath.Join(source, "services/face-engine/models"))
	if e != nil {
		t.Fatal(e)
	}
	files, e := enrollmentsecure.NewFileStore(filepath.Join(t.TempDir(), "ciphertext"))
	if e != nil {
		t.Fatal(e)
	}
	runtime, e := pilotruntime.New(ctx, h.db, h.clk, keys, files, processor, h.srv.Accounts, gate)
	if e != nil {
		t.Fatal("runtime construction", e)
	}
	h.srv.Enrollment = runtime.HTTPEnrollment()
	h.srv.IoT = runtime.Devices
	h.srv.Migrations = status
	// Use the Go loopback test certificate with an explicit per-test root pool.
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { NewRouter(h.srv).ServeHTTP(w, r) }))
	server.StartTLS()
	t.Cleanup(server.Close)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}, Timeout: 20 * time.Second}
	t.Cleanup(func() { client.CloseIdleConnections() })
	h.router = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, e := http.NewRequestWithContext(r.Context(), r.Method, server.URL+r.URL.RequestURI(), r.Body)
		if e != nil {
			t.Fatal(e)
		}
		req.ContentLength = r.ContentLength
		if r.ContentLength == 0 {
			req.Body = nil
		}
		req.Header = r.Header.Clone()
		res, e := client.Do(req)
		if e != nil {
			t.Fatal("verified HTTPS transport", e)
		}
		defer res.Body.Close()
		for k, values := range res.Header {
			for _, v := range values {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(res.StatusCode)
		if _, e = io.Copy(w, io.LimitReader(res.Body, 2<<20)); e != nil {
			t.Fatal(e)
		}
	})
	return pilotFixture{h, runtime, gate, keys, files, processor, image, admin, student, lecturer, person, class, device, token, keyroot}
}
func (f pilotFixture) grant(t *testing.T) string {
	notice := f.h.kirim("GET", "/api/v1/me/consent", nil, f.student)
	data := f.h.harapSukses(notice, 200)
	n := data["notice"].(map[string]any)
	if n["version"] != "pilot-v1" || n["digest"] != f.gate.Config.NoticeDigest() {
		t.Fatal("notice binding")
	}
	return f.h.harapSukses(enrJSON(f.h, "/api/v1/me/consent", f.student, map[string]any{"notice_version": "pilot-v1", "accepted": true}, notice.Rec.Header().Get("ETag"), ids.New()), 201)["resource_id"].(string)
}
func (f pilotFixture) enroll(t *testing.T) {
	grant := f.grant(t)
	id := f.h.harapSukses(enrSubmit(f.h, f.student, grant, ids.New(), f.jpeg), 201)["resource_id"].(string)
	detail := f.h.kirim("GET", "/api/v1/face-enrollment-submissions/"+id, nil, f.admin)
	f.h.harapSukses(detail, 200)
	body := map[string]any{"identity_check_method": "CAMPUS_AUTHORIZED_CHECK", "attestation_version": "pilot-v1", "confirmed": true}
	bad := enrJSON(f.h, "/api/v1/face-enrollment-submissions/"+id+"/approve", f.lecturer, body, detail.Rec.Header().Get("ETag"), ids.New())
	if bad.Status != 403 {
		t.Fatal("unauthorized approval", bad.Status)
	}
	route := "/api/v1/face-enrollment-submissions/" + id + "/approve"
	etag := detail.Rec.Header().Get("ETag")
	key := ids.New()
	approved := f.h.harapSukses(enrJSON(f.h, route, f.admin, body, etag, key), 202)
	current := approved["current"].(map[string]any)
	review := current["review"].(map[string]any)
	ref, _ := review["campus_check_ref"].(string)
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(ref) {
		t.Fatal("missing server-generated UUIDv4 review reference")
	}
	replayed := f.h.harapSukses(enrJSON(f.h, route, f.admin, body, etag, key), 200)
	replayedReview := replayed["current"].(map[string]any)["review"].(map[string]any)
	if replayed["operation_id"] != approved["operation_id"] || replayedReview["campus_check_ref"] != ref {
		t.Fatal("replay changed operation or review reference")
	}
	if e := f.runtime.Tick(context.Background()); e != nil {
		t.Fatal("real model worker", e)
	}
	active := f.h.harapSukses(f.h.kirim("GET", "/api/v1/me/face-enrollment", nil, f.student), 200)
	if active["effective_status"] != "ACTIVE" || active["template_ready"] != true || active["data_class"] != pilotmode.Fixture || active["synthetic_only"] != false {
		t.Fatal("scoped activation contract")
	}
}
func (f pilotFixture) deviceSend(method, path, token string, b []byte, nonce, key, scope string) responsUji {
	req := httptest.NewRequest(method, "https://localhost"+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Device "+token)
	req.Header.Set("X-FaceLink-Pilot", scope)
	if b != nil {
		req.Header.Set("Content-Type", "image/jpeg")
	}
	if nonce != "" {
		req.Header.Set("X-Capture-Nonce", nonce)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	f.h.router.ServeHTTP(rec, req)
	out := responsUji{Status: rec.Code, Rec: rec}
	if rec.Body.Len() > 0 {
		if json.Unmarshal(rec.Body.Bytes(), &out.Body) != nil {
			f.h.t.Fatal("invalid device JSON")
		}
	}
	return out
}
func TestPilotIntegratedRealModelsToAttendanceAndWithdrawal(t *testing.T) {
	f := integratedPilot(t)
	ctx := context.Background()
	conn, e := f.h.db.Conn(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if f.gate.AdmitTx(ctx, conn, f.device, "NONEMPTY_TEST_SESSION", f.class, f.person) == nil {
		t.Fatal("missing consent admitted")
	}
	if f.gate.Person(ctx, conn, ids.New()) == nil {
		t.Fatal("wrong participant admitted")
	}
	conn.Close()
	if f.gate.AllowJPEG([]byte("NOT_A_JPEG")) == nil {
		t.Fatal("invalid/foreign fixture admitted")
	}

	defer clear(f.jpeg)
	f.enroll(t)
	if f.h.hitung(`SELECT count(*) FROM face_templates`) != 0 || f.h.hitung(`SELECT count(*) FROM pilot_face_templates WHERE synthetic_only=0 AND envelope_version=2`) != 1 {
		t.Fatal("namespace/encryption separation")
	}
	session := f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": f.class, "device_id": f.device, "title": "OFFLINE PILOT FIXTURE", "closes_at": f.h.clk.Now().Add(time.Hour)}, f.lecturer), 201)["id"].(string)
	f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+session+"/open", nil, f.lecturer), 200)
	challengePath := "/api/v1/devices/" + f.device + "/capture-challenges"
	if f.deviceSend("POST", challengePath, "INVALID_DUMMY", nil, "", "", f.gate.Config.PilotID).Status != 401 {
		t.Fatal("invalid device accepted")
	}
	if f.deviceSend("POST", challengePath, f.token, nil, "", "", "wrong-scope").Status != 403 {
		t.Fatal("scope declaration accepted")
	}
	c := f.h.harapSukses(f.deviceSend("POST", challengePath, f.token, nil, "", "", f.gate.Config.PilotID), 201)
	if c["pilot_id"] != f.gate.Config.PilotID || c["notice_digest"] != f.gate.Config.NoticeDigest() {
		t.Fatal("challenge scope missing")
	}
	path := "/api/v1/devices/" + f.device + "/captures/" + c["challenge_id"].(string)
	response := f.deviceSend("POST", path, f.token, f.jpeg, c["nonce"].(string), c["challenge_id"].(string), f.gate.Config.PilotID)
	result := f.h.harapSukses(response, 200)
	if result["decision"] != "attendance_recorded" || result["synthetic_only"] != false || response.Rec.Header().Get("X-FaceLink-Pilot") != f.gate.Config.PilotID {
		t.Fatal("scoped receipt/attendance", result["decision"])
	}
	if f.deviceSend("POST", path, f.token, f.jpeg, c["nonce"].(string), c["challenge_id"].(string), f.gate.Config.PilotID).Status != 409 {
		t.Fatal("challenge replay accepted")
	}
	if f.h.hitung(`SELECT count(*) FROM attendance_records`) != 1 {
		t.Fatal("duplicate attendance")
	}
	f.h.harapSukses(f.deviceSend("GET", path, f.token, nil, "", "", f.gate.Config.PilotID), 200)
	if res := f.h.kirim("GET", "/api/v1/sessions/"+session+"/attendance", nil, f.lecturer); res.Status != 200 {
		t.Fatal("lecturer recap", res.Status)
	}
	if res := f.h.kirim("GET", "/api/v1/sessions/"+session+"/attendance", nil, f.admin); res.Status != 200 {
		t.Fatal("Admin recap", res.Status)
	} else if rows, ok := res.Body["data"].([]any); !ok || len(rows) != 1 {
		t.Fatal("Admin recap differs from attendance")
	}
	if res := f.h.kirim("GET", "/api/v1/me/attendance", nil, f.student); res.Status != 200 {
		t.Fatal("student attendance", res.Status)
	}
	f.h.harapSukses(enrJSON(f.h, "/api/v1/me/consent/withdraw", f.student, map[string]any{"scope": "ALL_FACE_ENROLLMENT", "confirmed": true}, "", ids.New()), 200)
	if f.h.hitung(`SELECT count(*) FROM pilot_face_templates`) != 0 {
		t.Fatal("withdraw left template")
	}
	tx, e := f.h.db.BeginTx(context.Background(), nil)
	if e != nil {
		t.Fatal(e)
	}
	tx.Rollback()
	if _, e := f.runtime.Verifier.Verify(context.Background(), f.person, f.jpeg); e == nil {
		t.Fatal("withdrawn template recognized")
	}
}

// Same-user runtime reopen preserves ACTIVE; stale database rollback cannot
// silently adopt a checkpoint from after withdrawal. All data is nonhuman.
func TestPilotRestartAndStaleFixtureDatabase(t *testing.T) {
	f := integratedPilot(t)
	defer clear(f.jpeg)
	f.enroll(t)
	ctx := context.Background()
	f.gate.Close()
	f.keys.Close()
	keys, e := pilotkeys.OpenRing(pilotkeys.DPAPIPersistent, f.keyroot, 1)
	if e != nil {
		t.Fatal(e)
	}
	defer keys.Close()
	gate, e := pilotmode.Bind(ctx, f.h.db, keys, f.gate.Config, filepath.Join(f.keyroot, "pilot-checkpoint.json"), f.h.clk.Now, false)
	if e != nil {
		t.Fatal("restart scope", e)
	}
	defer gate.Close()
	runtime, e := pilotruntime.New(ctx, f.h.db, f.h.clk, keys, f.files, f.processor, f.h.srv.Accounts, gate)
	if e != nil {
		t.Fatal("restart runtime", e)
	}
	f.h.srv.Enrollment = runtime.HTTPEnrollment()
	f.h.srv.IoT = runtime.Devices
	v := f.h.harapSukses(f.h.kirim("GET", "/api/v1/me/face-enrollment", nil, f.student), 200)
	if v["effective_status"] != "ACTIVE" || v["template_ready"] != true {
		t.Fatal("restart lost ACTIVE")
	}
	stale := filepath.Join(t.TempDir(), "stale-fixture.db")
	if _, e = f.h.db.ExecContext(ctx, `VACUUM INTO ?`, stale); e != nil {
		t.Fatal(e)
	}
	f.h.harapSukses(enrJSON(f.h, "/api/v1/me/consent/withdraw", f.student, map[string]any{"scope": "ALL_FACE_ENROLLMENT", "confirmed": true}, "", ids.New()), 200)
	gate.Close()
	old, e := database.Open(ctx, stale)
	if e != nil {
		t.Fatal(e)
	}
	defer old.Close()
	_, e = pilotmode.Bind(ctx, old, keys, gate.Config, filepath.Join(f.keyroot, "pilot-checkpoint.json"), f.h.clk.Now, false)
	if !errors.Is(e, pilotmode.ErrStale) {
		t.Fatal("stale database accepted", e)
	}
}
func TestPilotCutoffAndActualRetentionScheduler(t *testing.T) {
	f := integratedPilot(t)
	defer clear(f.jpeg)
	f.enroll(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, e := f.h.db.Exec(`INSERT INTO audit_events(id,occurred_at,actor_type,action,result) VALUES(?,?,'system','pilot.test.expired_audit','success')`, ids.New(), f.h.clk.Now().Add(-31*24*time.Hour).Format("2006-01-02T15:04:05.000Z")); e != nil {
		t.Fatal(e)
	}
	f.h.clk.Advance(time.Hour)
	if f.gate.Work(ctx, f.h.db) == nil {
		t.Fatal("cutoff depends on scheduler")
	}
	f.h.clk.Advance(2 * time.Minute)
	done, e := f.runtime.Start(ctx, 20*time.Millisecond)
	if e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if f.h.hitung(`SELECT count(*) FROM pilot_face_templates`) == 0 && f.h.hitung(`SELECT count(*) FROM audit_events WHERE action='pilot.test.expired_audit'`) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if f.h.hitung(`SELECT count(*) FROM audit_events WHERE action='pilot.test.expired_audit'`) != 0 {
		t.Fatal("configured audit TTL not enforced")
	}
	if f.h.hitung(`SELECT count(*) FROM pilot_face_templates`) != 0 || f.h.hitung(`SELECT count(*) FROM pilot_face_enrollment_photos`) != 0 {
		t.Fatal("scheduler cleanup incomplete")
	}
}
func TestPilotKeyLossDeniesWorkButWithdrawalStillDeletes(t *testing.T) {
	f := integratedPilot(t)
	defer clear(f.jpeg)
	f.enroll(t)
	ctx := context.Background()
	version, k, e := f.keys.Active(ctx, enrollmentsecure.Template)
	clear(k)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(f.keyroot, "versions", version, enrollmentsecure.Template+"-1.key")); e != nil {
		t.Fatal(e)
	}
	if f.gate.Work(ctx, f.h.db) == nil {
		t.Fatal("lost key admitted")
	}
	f.h.harapSukses(enrJSON(f.h, "/api/v1/me/consent/withdraw", f.student, map[string]any{"scope": "ALL_FACE_ENROLLMENT", "confirmed": true}, "", ids.New()), 200)
	if f.h.hitung(`SELECT count(*) FROM pilot_face_templates`) != 0 {
		t.Fatal("key loss blocked withdrawal")
	}
	if _, e := os.Stat(filepath.Join(f.keyroot, "pilot-checkpoint.json.locked")); e != nil {
		t.Fatal("no durable key-loss tombstone")
	}

}

func TestPilotIntegratedKeyRevocationRollbackDenied(t *testing.T) {
	f := integratedPilot(t)
	defer clear(f.jpeg)
	ctx := context.Background()
	f.enroll(t)
	old, e := os.ReadFile(filepath.Join(f.keyroot, "ring-state.json"))
	if e != nil {
		t.Fatal(e)
	}
	defer clear(old)
	if e = f.runtime.RotateAndRevokeCurrent(ctx, f.keys); e != nil {
		t.Fatal("operator rotation", e)
	}
	if _, e = f.runtime.Verifier.Verify(ctx, f.person, f.jpeg); e == nil {
		t.Fatal("revoked template key usable")
	}
	f.gate.Close()
	f.keys.Close()
	if e = os.WriteFile(filepath.Join(f.keyroot, "ring-state.json"), old, 0600); e != nil {
		t.Fatal(e)
	}
	rolled, e := pilotkeys.OpenRing(pilotkeys.DPAPIPersistent, f.keyroot, 1)
	if e != nil {
		return
	}
	defer rolled.Close()
	if _, e = pilotmode.Bind(ctx, f.h.db, rolled, f.gate.Config, filepath.Join(f.keyroot, "pilot-checkpoint.json"), f.h.clk.Now, false); !errors.Is(e, pilotmode.ErrStale) {
		t.Fatal("stale key-ring accepted", e)
	}
}
