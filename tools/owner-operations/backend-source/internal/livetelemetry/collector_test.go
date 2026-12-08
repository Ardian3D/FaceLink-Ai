package livetelemetry

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBoundedReplayAndPrivacy(t *testing.T) {
	now := time.Now()
	c := New(func() time.Time { return now })
	origin := c.Snapshot()
	faceCount := 1
	c.Emit(Observation{Stage: "untrusted_email@example.invalid"})
	c.Emit(Observation{Stage: "upload", Scope: "capture", Reference: "raw-reference", ClassSession: "raw-session", Role: "untrusted-role", From: "device"})
	c.Emit(Observation{Stage: "detected", Scope: "capture", Reference: "raw-reference", FaceCount: &faceCount, From: "go"})
	faceCount = 8
	replayed, wake, ok := c.Read(origin.LastEventID)
	if !ok || len(replayed) != 2 || replayed[0].Correlation != replayed[1].Correlation || *replayed[1].Values.FaceCount != 1 {
		t.Fatal("invalid replay or correlation")
	}
	body, _ := json.Marshal(replayed)
	if strings.Contains(string(body), "raw-") || strings.Contains(string(body), "untrusted") {
		t.Fatal("raw fields escaped collector")
	}
	cursor := replayed[1].ID
	c.Emit(Observation{Stage: "armed", Heartbeat: true})
	select {
	case <-wake:
	default:
		t.Fatal("subscriber was not woken")
	}
	for range Capacity {
		c.Emit(Observation{Stage: "login", Actor: "actor", Role: "admin"})
	}
	if _, _, ok := c.Read(cursor); ok {
		t.Fatal("evicted cursor accepted")
	}
	if c.Snapshot().DeviceAge == nil {
		t.Fatal("fresh device omitted")
	}
	now = now.Add(Retention + time.Second)
	snap := c.Snapshot()
	if snap.DeviceAge != nil || snap.Metrics["activeUsers"] != 0 || len(snap.States) != 0 {
		t.Fatal("stale observations surfaced as active")
	}
}
