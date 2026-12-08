package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentcv"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/faceverify"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
)

type attScores []float64

func (scores attScores) ScoreRoster(context.Context, *sql.Conn, []string, enrollment.ProcessingResult) ([]float64, error) {
	return scores, nil
}

type attExpiringMatcher struct{ expire func() }

func (m attExpiringMatcher) ScoreRoster(context.Context, *sql.Conn, []string, enrollment.ProcessingResult) ([]float64, error) {
	m.expire()
	return []float64{1}, nil
}

func TestATT01SessionExpiryDuringRosterScoring(t *testing.T) {
	f := attSetup(t, &attProcessor{}, enrJPEG(t))
	f.open(t)
	f.h.srv.Accounts.SetDeviceRecognition(attExpiringMatcher{expire: func() { f.h.clk.Advance(2 * time.Hour) }})
	if result := f.capture(t, enrJPEG(t)); result.Status != 503 || f.h.hitung("SELECT count(*) FROM attendance_records") != 0 {
		t.Fatal("expiry during scoring wrote attendance")
	}
}

func TestATT01NearThresholdRunnerUpIsAmbiguous(t *testing.T) {
	f := attSetup(t, &attProcessor{}, enrJPEG(t))
	f.enroll(t, "two", enrJPEG(t))
	f.open(t)
	f.h.srv.Accounts.SetDeviceRecognition(attScores{0.61, 0.58})
	result := f.h.harapSukses(f.capture(t, enrJPEG(t)), 200)
	if result["decision"] != "ambiguous" || f.h.hitung("SELECT count(*) FROM attendance_records") != 0 {
		t.Fatal("near-threshold runner-up was accepted")
	}
}

type attFixture struct {
	h                                                      *harnessAuth
	svc                                                    *enrollment.Service
	keys                                                   enrHTTPKeys
	admin, lecturer, student, person, class, device, token string
}

func attSetup(t *testing.T, p enrollment.Processor, jpeg []byte) attFixture {
	t.Helper()
	h := iotHarness(t, p)
	_, admin := h.adminPertama("att-admin@example.invalid")
	lecturerID, lecturer := h.undangDanMasuk(admin.Access, "att-dosen@example.invalid", "Dosen sintetis", "dosen")
	class := coreClass(h, admin.Access, "ATT01")
	h.harapSukses(h.kirim("PUT", "/api/v1/classes/"+class+"/dosen/"+lecturerID, nil, admin.Access), 201)
	d := h.harapSukses(iotAdminSend(h, "POST", "/api/v1/devices", map[string]any{"display_name": "ATT01 synthetic terminal", "kind": "esp32_cam"}, admin.Access), 201)
	keys := enrHTTPKeys{}
	for _, purpose := range []string{enrollmentsecure.Template, enrollmentsecure.PendingPhoto} {
		keys[purpose] = make([]byte, 32)
		if _, err := rand.Read(keys[purpose]); err != nil {
			t.Fatal(err)
		}
	}
	files, err := enrollmentsecure.NewFileStore(filepath.Join(t.TempDir(), "ciphertext"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := enrollment.New(h.db, h.clk, keys, files, p)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := faceverify.New(h.db, keys, p)
	if err != nil {
		t.Fatal(err)
	}
	h.srv.Accounts.SetDeviceRecognition(verifier)
	if err := h.srv.IoT.EnableSyntheticAttendance(h.srv.Accounts); err != nil {
		t.Fatal(err)
	}
	h.srv.Enrollment = svc
	h.router = NewRouter(h.srv)
	f := attFixture{h: h, svc: svc, keys: keys, admin: admin.Access, lecturer: lecturer.Access, class: class, device: d["id"].(string), token: d["device_token"].(string)}
	f.student, f.person = f.enroll(t, "one", jpeg)
	return f
}

func (f attFixture) enroll(t *testing.T, suffix string, jpeg []byte) (string, string) {
	t.Helper()
	h := f.h
	user, student := h.undangDanMasuk(f.admin, "att-"+suffix+"@example.invalid", "Synthetic "+suffix, "mahasiswa")
	person := corePerson(h, f.admin, "ATT-"+suffix)
	h.harapSukses(h.kirim("PUT", "/api/v1/people/"+person+"/account-link", map[string]any{"user_id": user}, f.admin), 200)
	h.harapSukses(h.kirim("PUT", "/api/v1/classes/"+f.class+"/members/"+person, nil, f.admin), 201)
	consent := enrGrant(h, student.Access)
	submission := h.harapSukses(enrSubmit(h, student.Access, consent, ids.New(), jpeg), 201)["resource_id"].(string)
	path := "/api/v1/face-enrollment-submissions/" + submission
	detail := h.kirim("GET", path, nil, f.admin)
	h.harapSukses(detail, 200)
	h.harapSukses(enrJSON(h, path+"/approve", f.admin, map[string]any{"identity_check_method": "CAMPUS_AUTHORIZED_CHECK", "attestation_version": "synthetic-v1", "campus_check_ref": ids.New(), "confirmed": true}, detail.Rec.Header().Get("ETag"), ids.New()), 202)
	if err := f.svc.ProcessNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	active := h.harapSukses(h.kirim("GET", "/api/v1/me/face-enrollment", nil, student.Access), 200)
	if active["effective_status"] != "ACTIVE" || active["template_ready"] != true {
		t.Fatal("enrollment did not activate")
	}
	return student.Access, person
}

func (f attFixture) open(t *testing.T) string {
	t.Helper()
	id := f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": f.class, "device_id": f.device, "title": "Synthetic attendance", "closes_at": f.h.clk.Now().Add(time.Hour)}, f.lecturer), 201)["id"].(string)
	f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+id+"/open", nil, f.lecturer), 200)
	return id
}

func (f attFixture) capture(t *testing.T, jpeg []byte) responsUji {
	t.Helper()
	c := challenge(f.h, f.device, f.token)
	id := c["challenge_id"].(string)
	return iotSend(f.h, "POST", "/api/v1/devices/"+f.device+"/captures/"+id, f.token, jpeg, c["nonce"].(string), id)
}

type attProcessor struct {
	hook    func()
	unknown bool
	low     bool
	failure bool
}

func (*attProcessor) Manifest() enrollment.Manifest { return enrHTTPProcessor{}.Manifest() }
func (p *attProcessor) Process(context.Context, []byte) (enrollment.ProcessingResult, error) {
	if p.hook != nil {
		p.hook()
	}
	if p.failure {
		return enrollment.ProcessingResult{}, &enrollment.ProcessingError{Code: "MODEL_UNAVAILABLE"}
	}
	v := make([]float32, 128)
	if p.unknown {
		v[1] = 1
	} else {
		v[0] = 1
	}
	if p.low {
		v[0] = 0.59
		v[1] = 0.807403266
	}
	return enrollment.ProcessingResult{Manifest: p.Manifest(), FaceCount: 1, Embedding: v}, nil
}

func TestATT01RosterDecisionsAndSecurityFences(t *testing.T) {
	for _, mode := range []string{"positive", "unknown", "low-confidence", "ambiguous", "wrong-class", "wrong-roster", "withdrawn", "closed-during-cv", "expired", "token-rotated-during-cv", "python-failure", "audit-failure", "template-key-unavailable", "manual-preserved"} {
		t.Run(mode, func(t *testing.T) {
			p := &attProcessor{}
			f := attSetup(t, p, enrJPEG(t))
			h := f.h
			if mode == "ambiguous" {
				f.enroll(t, "two", enrJPEG(t))
			}
			if mode == "wrong-class" {
				f.class = coreClass(h, f.admin, "ATT-OTHER")
				lecturerID := h.teksKolom("SELECT user_id FROM class_lecturers LIMIT 1")
				h.harapSukses(h.kirim("PUT", "/api/v1/classes/"+f.class+"/dosen/"+lecturerID, nil, f.admin), 201)
			}
			session := f.open(t)
			switch mode {
			case "unknown":
				p.unknown = true
			case "low-confidence":
				p.low = true
			case "wrong-roster":
				if h.kirim("DELETE", "/api/v1/classes/"+f.class+"/members/"+f.person, nil, f.admin).Status != 204 {
					t.Fatal("roster removal failed")
				}
			case "withdrawn":
				h.harapSukses(enrJSON(h, "/api/v1/me/consent/withdraw", f.student, map[string]any{"scope": "ALL_FACE_ENROLLMENT", "confirmed": true}, "", ids.New()), 200)
			case "closed-during-cv":
				p.hook = func() {
					h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/close", map[string]any{"reason": "synthetic close"}, f.lecturer), 200)
				}
			case "token-rotated-during-cv":
				p.hook = func() {
					h.harapSukses(iotAdminSend(h, "POST", "/api/v1/devices/"+f.device+"/rotate-token", nil, f.admin), 200)
				}
			case "python-failure":
				p.failure = true
			case "audit-failure":
				h.execSQL("CREATE TRIGGER att_audit_failure BEFORE INSERT ON audit_events WHEN NEW.action='device.capture.processed' BEGIN SELECT RAISE(ABORT,'test failure'); END")
			case "template-key-unavailable":
				delete(f.keys, enrollmentsecure.Template)
			case "manual-preserved":
				h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/manual-checkins", core02Manual(f.person, "present"), f.lecturer), 201)
			}
			if mode == "expired" {
				h.clk.Advance(2 * time.Hour)
				if r := iotSend(h, "POST", "/api/v1/devices/"+f.device+"/capture-challenges", f.token, nil, "", ""); r.Status != 409 {
					t.Fatal("expired accepted")
				}
				return
			}
			r := f.capture(t, enrJPEG(t))
			expect := map[string]string{"positive": "attendance_recorded", "unknown": "no_match", "low-confidence": "no_match", "ambiguous": "ambiguous", "wrong-class": "no_match", "wrong-roster": "no_match", "withdrawn": "no_match", "manual-preserved": "already_recorded"}[mode]
			if expect != "" {
				v := h.harapSukses(r, 200)
				if v["decision"] != expect {
					t.Fatal("unexpected roster decision")
				}
			} else if r.Status < 400 {
				t.Fatal("security/failure path accepted")
			}
			want := 0
			if mode == "positive" || mode == "manual-preserved" {
				want = 1
			}
			if h.hitung("SELECT count(*) FROM attendance_records") != want {
				t.Fatal("unexpected attendance mutation")
			}
			if mode == "manual-preserved" && h.teksKolom("SELECT source FROM attendance_records") != "manual" {
				t.Fatal("recognition overwrote manual record")
			}
		})
	}
}

func TestATT01ConcurrentDuplicateAndReplay(t *testing.T) {
	f := attSetup(t, &attProcessor{}, enrJPEG(t))
	f.open(t)
	c := challenge(f.h, f.device, f.token)
	cid := c["challenge_id"].(string)
	statuses := make(chan int, 2)
	jpeg := enrJPEG(t)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- iotSend(f.h, "POST", "/api/v1/devices/"+f.device+"/captures/"+cid, f.token, jpeg, c["nonce"].(string), cid).Status
		}()
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for code := range statuses {
		counts[code]++
	}
	if counts[200] != 1 || counts[409] != 1 || f.h.hitung("SELECT count(*) FROM attendance_records") != 1 {
		t.Fatal("concurrent replay wrote duplicate")
	}
	f.h.clk.Advance(91 * time.Second)
	if f.h.harapSukses(f.capture(t, jpeg), 200)["decision"] != "already_recorded" || f.h.hitung("SELECT count(*) FROM attendance_records") != 1 {
		t.Fatal("new challenge duplicated attendance")
	}
}

func TestATT01RealHTTPSDeviceToDosenRecap(t *testing.T) {
	python, engine, models, fixture := os.Getenv("FACELINK_CV_PYTHON"), os.Getenv("FACELINK_CV_ENGINE_DIR"), os.Getenv("FACELINK_CV_MODEL_DIR"), os.Getenv("FACELINK_SYNTHETIC_FIXTURE")
	if python == "" || engine == "" || models == "" || fixture == "" {
		t.Skip("real model prerequisites not set")
	}
	jpeg, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(jpeg)
	hash := sha256.Sum256(jpeg)
	if hex.EncodeToString(hash[:]) != "cf572a3ef381f4b52087c9dac062d0af4da6ca352b1e55742674a1c308e6cabe" {
		t.Fatal("fixture not verified nonhuman")
	}
	p, err := enrollmentcv.New(python, engine, models)
	if err != nil {
		t.Fatal(err)
	}
	f := attSetup(t, p, jpeg)
	srv := httptest.NewTLSServer(f.h.router)
	defer srv.Close()
	client := srv.Client() // Explicit test CA, hostname verification remains ON.
	client.Timeout = 15 * time.Second
	userRequest := func(method, path, token string, body any) responsUji {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		r, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		response, err := client.Do(r)
		if err != nil {
			t.Fatal("user HTTPS request failed")
		}
		defer response.Body.Close()
		rec := httptest.NewRecorder()
		rec.WriteHeader(response.StatusCode)
		io.Copy(rec, response.Body)
		out := responsUji{Status: response.StatusCode, Rec: rec}
		if json.Unmarshal(rec.Body.Bytes(), &out.Body) != nil {
			t.Fatal("invalid user response")
		}
		return out
	}
	session := f.h.harapSukses(userRequest("POST", "/api/v1/sessions", f.lecturer, map[string]any{"class_id": f.class, "device_id": f.device, "title": "Real synthetic E2E", "closes_at": f.h.clk.Now().Add(time.Hour)}), 201)["id"].(string)
	f.h.harapSukses(userRequest("POST", "/api/v1/sessions/"+session+"/open", f.lecturer, nil), 200)
	dir := t.TempDir()
	ca, private := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "private.json")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	credentials, _ := json.Marshal(map[string]string{"device_id": f.device, "device_token": f.token})
	if os.WriteFile(private, credentials, 0600) != nil {
		t.Fatal("private fixture unavailable")
	}
	script, _ := filepath.Abs(filepath.Join("..", "..", "..", "scripts", "iot02_simulator.py"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, python, "-B", script, "--base-url", srv.URL, "--ca", ca, "--credentials-file", private, "--jpeg", fixture, "--expect-decision", "attendance_recorded").CombinedOutput()
	var result map[string]any
	if err != nil || json.Unmarshal(output, &result) != nil || result["result"] != "PASS" {
		t.Fatal("real HTTPS simulator attendance failed (private output withheld)")
	}
	if strings.Contains(string(output), f.person) || strings.Contains(string(output), f.token) {
		t.Fatal("device output leaked identity/secret")
	}
	response := userRequest("GET", "/api/v1/sessions/"+session+"/attendance?include=counts", f.lecturer, nil)
	f.h.harapSuksesLarik(response, 200)
	counts := response.Body["counts"].(map[string]any)
	if counts["present"] != float64(1) || f.h.hitung("SELECT count(*) FROM attendance_records WHERE source='recognition'") != 1 {
		t.Fatal("Dosen recap mismatch")
	}
	if f.h.teksKolom("PRAGMA journal_mode") != "wal" {
		t.Fatal("not WAL")
	}
	f.h.harapSukses(userRequest("POST", "/api/v1/sessions/"+session+"/close", f.lecturer, map[string]any{"reason": "Synthetic E2E complete"}), 200)
}
