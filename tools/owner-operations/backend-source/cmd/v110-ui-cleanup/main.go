package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotmode"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/session"
)

func main() {
	if err := cleanup(); err != nil {
		os.Stderr.WriteString("synthetic session cleanup failed\n")
		os.Exit(1)
	}
}

func cleanup() error {
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "FaceLinkAI", "DemoRuntime", "DEPLOY03-20261204-D04CV110", "data", "pilot.db")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("fixture database missing")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, path)
	if err != nil {
		return err
	}
	defer db.Close()
	run := filepath.Dir(filepath.Dir(path))
	raw, err := os.ReadFile(filepath.Join(run, "scope.json"))
	if err != nil {
		return err
	}
	var cfg pilotmode.Config
	if err = json.Unmarshal(raw, &cfg); err != nil || cfg.Mode != pilotmode.Fixture || cfg.HumanEnabled || cfg.OwnerApproved {
		return errors.New("nonfixture scope")
	}
	keyRoot := filepath.Join(run, "key-root")
	keys, err := pilotkeys.OpenRing(pilotkeys.DPAPIPersistent, keyRoot, 1)
	if err != nil {
		return err
	}
	defer keys.Close()
	gate, err := pilotmode.Bind(ctx, db, keys, cfg, filepath.Join(keyRoot, "pilot-checkpoint.json"), (clock.Real{}).Now, false)
	if err != nil {
		return err
	}
	defer gate.Close()
	rows, err := db.QueryContext(ctx, "SELECT s.id,u.email FROM session_tokens s JOIN users u ON u.id=s.user_id WHERE s.revoked_at IS NULL")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id, email string
		if err = rows.Scan(&id, &email); err != nil {
			rows.Close()
			return err
		}
		switch email {
		case "admin.v103synthetic@facelink.online", "mahasiswa.v103synthetic@facelink.online", "dosen.v103synthetic@facelink.online":
		default:
			rows.Close()
			return errors.New("nonfixture session")
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	if err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	store := session.NewStore(db, clock.Real{}, session.Config{})
	for _, id := range ids {
		if err = store.Revoke(ctx, id, "v110_ui_fixture_closeout"); err != nil {
			return err
		}
	}
	var remaining, bindings int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM session_tokens WHERE revoked_at IS NULL").Scan(&remaining); err != nil {
		return err
	}
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM push_installations i JOIN session_tokens s ON s.id=i.session_id WHERE i.enabled=1 AND s.revoked_at IS NULL").Scan(&bindings); err != nil {
		return err
	}
	if remaining != 0 || bindings != 0 {
		return errors.New("active fixture sessions remain")
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]int{"sessions_revoked": len(ids), "active_sessions": remaining, "eligible_bindings": bindings})
}
