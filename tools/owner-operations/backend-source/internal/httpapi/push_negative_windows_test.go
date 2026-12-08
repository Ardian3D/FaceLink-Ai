//go:build windows

package httpapi

import (
	"context"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pushnotify"
	"strings"
	"testing"
	"time"
)

// Deliberate CV test double for negative outcomes; this is not image detection
// evidence. The positive integration test uses real YuNet/SFace separately.
type pushNegativeCV struct {
	manifest enrollment.Manifest
	noFace   bool
}

func (p pushNegativeCV) Manifest() enrollment.Manifest { return p.manifest }
func (p pushNegativeCV) Process(context.Context, []byte) (enrollment.ProcessingResult, error) {
	if p.noFace {
		return enrollment.ProcessingResult{}, &enrollment.ProcessingError{Code: "NO_FACE"}
	}
	v := make([]float32, 128)
	v[0] = 1
	return enrollment.ProcessingResult{Embedding: v, FaceCount: 1, Manifest: p.manifest}, nil
}
func TestPushNoFaceAndNoConsentNoMatchNeverQueue(t *testing.T) {
	for _, noFace := range []bool{true, false} {
		name := "no-consent-no-match"
		if noFace {
			name = "no-face-mocked-CV"
		}
		t.Run(name, func(t *testing.T) {
			f := integratedPilot(t)
			defer clear(f.jpeg)
			ctx := context.Background()
			state, e := migrations.Run(ctx, f.h.db, "../../../artifacts/migrations")
			if e != nil {
				t.Fatal(e)
			}
			f.h.srv.Migrations = state
			p, e := pushnotify.New(f.h.db, f.h.clk, []byte(strings.Repeat("N", 32)), "ai.facelink.push01staging")
			if e != nil {
				t.Fatal(e)
			}
			defer p.Close()
			f.h.srv.Accounts.SetAttendanceNotifications(p)
			devices, e := iot.NewPilot(f.h.db, f.h.clk, pushNegativeCV{f.processor.Manifest(), noFace}, f.gate)
			if e != nil {
				t.Fatal(e)
			}
			if e = devices.EnablePilotAttendance(f.h.srv.Accounts); e != nil {
				t.Fatal(e)
			}
			f.h.srv.IoT = devices
			session := f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": f.class, "device_id": f.device, "title": "NEGATIVE PUSH NONHUMAN", "closes_at": f.h.clk.Now().Add(time.Hour)}, f.lecturer), 201)["id"].(string)
			f.h.harapSukses(f.h.kirim("POST", "/api/v1/sessions/"+session+"/open", nil, f.lecturer), 200)
			c := f.h.harapSukses(f.deviceSend("POST", "/api/v1/devices/"+f.device+"/capture-challenges", f.token, nil, "", "", f.gate.Config.PilotID), 201)
			result := f.deviceSend("POST", "/api/v1/devices/"+f.device+"/captures/"+c["challenge_id"].(string), f.token, f.jpeg, c["nonce"].(string), c["challenge_id"].(string), f.gate.Config.PilotID)
			if result.Status >= 500 {
				t.Fatal("negative path server failure", result.Status)
			}
			if f.h.hitung(`SELECT count(*) FROM attendance_records`) != 0 || f.h.hitung(`SELECT count(*) FROM push_events`) != 0 || f.h.hitung(`SELECT count(*) FROM push_outbox`) != 0 {
				t.Fatal("failed recognition created success notification")
			}
		})
	}
}
