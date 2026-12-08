package scanapproval

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScopedGrant(t *testing.T) {
	for _, name := range []string{"valid", "near preparation expiry", "wrong hash", "wrong device", "wrong session", "expired arm", "expired challenge", "cancel before approval"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			b, err := New(dir, "scope", "terminal", "fixture-A-person", time.Now)
			if err != nil {
				t.Fatal(err)
			}
			arm := Arm{Phase: Attendance, Scope: "scope", Device: "terminal", Session: "class", Fixture: "A", ExpiresAt: time.Now().Add(30 * time.Second)}
			bind := Binding{Phase: Attendance, Scope: "scope", Device: "terminal", Session: "class", Challenge: "actual-nonce-challenge"}
			deadline := time.Now().Add(5 * time.Second)
			switch name {
			case "wrong device":
				bind.Device = "other"
			case "wrong session":
				bind.Session = "other"
			case "near preparation expiry":
				arm.ExpiresAt = time.Now().Add(3 * time.Second)
				deadline = time.Now().Add(30 * time.Second)
			case "expired arm":
				arm.ExpiresAt = time.Now().Add(-time.Second)
			case "expired challenge":
				deadline = time.Now().Add(-time.Second)
			}
			raw, canon := []byte("one physical jpeg"), []byte("canonical jpeg")
			p, _ := json.Marshal(arm)
			if err = os.WriteFile(filepath.Join(dir, "arm.json"), p, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type response struct {
				ctx context.Context
				g   Grant
				err error
			}
			done := make(chan response, 1)
			go func() { got, g, e := b.Await(ctx, bind, raw, canon, deadline); done <- response{got, g, e} }()
			valid := name == "valid" || name == "near preparation expiry"
			if valid || name == "wrong hash" || name == "cancel before approval" {
				var pending []byte
				for until := time.Now().Add(time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
					pending, _ = os.ReadFile(filepath.Join(dir, "pending.json"))
					if len(pending) > 0 {
						break
					}
				}
				var g Grant
				if err = json.Unmarshal(pending, &g); err != nil || g.Binding != bind || g.Fixture != "A" || g.ReviewNonce == "" ||
					g.CanonicalSHA256 != Hash(canon) || g.RawSHA256 != Hash(raw) || g.ExpectedPerson != "fixture-A-person" {
					t.Fatal("pending binding invalid", err)
				}
				if name == "near preparation expiry" && g.ExpiresAt.Sub(time.Now()) < 10*time.Second {
					t.Fatal("preparation expiry shortened attendance review")
				}
				if name == "valid" && !g.ExpiresAt.Equal(deadline) {
					t.Fatal("challenge expiry must bound attendance review")
				}
				if name == "cancel before approval" {
					cancel()
				} else {
					if name == "wrong hash" {
						g.CanonicalSHA256 = Hash(raw)
						pending, _ = json.Marshal(g)
					}
					tmp := filepath.Join(dir, "review.tmp")
					if err = os.WriteFile(tmp, pending, 0600); err != nil {
						t.Fatal(err)
					}
					if err = os.Rename(tmp, filepath.Join(dir, "approved.json")); err != nil {
						t.Fatal(err)
					}
				}
			}
			got := <-done
			if (got.err == nil) != valid {
				t.Fatal("unexpected grant", got.err)
			}
			if valid {
				if !PinMatches(got.ctx, "scope", "terminal", canon) || PinMatches(got.ctx, "other", "terminal", canon) || PinMatches(got.ctx, "scope", "terminal", raw) {
					t.Fatal("grant not scoped to exact bytes")
				}
				if _, _, e := b.Await(ctx, bind, raw, canon, deadline); e == nil {
					t.Fatal("arm replay accepted")
				}
			}
			for _, name := range []string{"pending.json", "approved.json", "pending.tmp"} {
				if _, e := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(e) {
					t.Fatal("metadata remains", name, e)
				}
			}
		})
	}
}
