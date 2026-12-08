// Isolated, one-shot nonhuman fixture preparation using existing domain methods.
// Never invoked by the normal server. No direct table writes or credential output.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotmode"
	"os"
	"path/filepath"
	"time"
)

func must(e error) {
	if e != nil {
		panic("DEPLOY03_FIXTURE_PREPARATION_FAILED")
	}
}
func main() {
	root := flag.String("root", "", "new private directory")
	migration := flag.String("migrations", "", "existing ledger")
	fixture := flag.String("jpeg", "", "approved nonhuman JPEG")
	resume := flag.Bool("resume-owned-preparation", false, "resume own pre-scope fixture after official OTP activation")
	flag.Parse()
	if *root == "" {
		panic("EXPLICIT_NEW_ROOT_REQUIRED")
	}
	if _, e := os.Lstat(*root); !os.IsNotExist(e) && !*resume {
		panic("NEW_ROOT_REQUIRED")
	}
	must(enrollmentsecure.PreparePrivateDirectory(*root))
	data := filepath.Join(*root, "data")
	must(enrollmentsecure.PreparePrivateDirectory(data))
	must(os.WriteFile(filepath.Join(data, ".facelink-pilot-staging"), []byte("FACELINK_PILOT_STAGING_V1"), 0600))
	ctx := context.Background()
	db, e := database.Open(ctx, filepath.Join(data, "pilot.db"))
	must(e)
	defer db.Close()
	state, e := migrations.Run(ctx, db, *migration)
	must(e)
	if state.CurrentVersion != 11 {
		panic("LEDGER_MISMATCH")
	}
	s := auth.NewStore(db, clock.Real{})
	var a, l, u auth.User
	if *resume {
		var n int
		must(db.QueryRowContext(ctx, "SELECT count(*) FROM people").Scan(&n))
		if n != 0 {
			panic("RESUME_PHASE_MISMATCH")
		}
		for _, v := range []struct {
			email string
			out   *auth.User
		}{{"admin.v102synthetic@facelink.online", &a}, {"dosen.v102synthetic@facelink.online", &l}, {"mahasiswa.v102synthetic@facelink.online", &u}} {
			var id string
			must(db.QueryRowContext(ctx, "SELECT id FROM users WHERE email=?", v.email).Scan(&id))
			x, e := s.UserByID(ctx, id)
			must(e)
			if x.Status != auth.StatusActive {
				panic("OFFICIAL_ACTIVATION_REQUIRED")
			}
			*v.out = x
		}
	} else {
		a, e = s.CreateFirstAdmin(ctx, "admin.v102synthetic@facelink.online", "Admin Sintetis DEPLOY03")
		must(e)
		l, e = s.InviteUser(ctx, "dosen.v102synthetic@facelink.online", "Dosen Sintetis DEPLOY03", auth.RoleDosen, a.ID)
		must(e)
		u, e = s.InviteUser(ctx, "mahasiswa.v102synthetic@facelink.online", "Mahasiswa Sintetis DEPLOY03", auth.RoleMahasiswa, a.ID)
		must(e)
		fmt.Println("ACTIVATE_THROUGH_OFFICIAL_OTP_BEFORE_RESUME")
		return
	}

	p, e := s.CreatePerson(ctx, a.ID, "SYN-D03-001", "Peserta Sintetis DEPLOY03", "nonhuman fixture only", "DEPLOY03-SYNTHETIC-ROSTER")
	must(e)
	_, e = s.LinkPersonAccount(ctx, a.ID, p.ID, u.ID)
	must(e)
	c, e := s.CreateClass(ctx, a.ID, "SYN-D03", "Kelas Sintetis Push DEPLOY03")
	must(e)
	_, e = s.AssignLecturer(ctx, a.ID, c.ID, l.ID)
	must(e)
	_, e = s.AddClassMember(ctx, a.ID, c.ID, p.ID)
	must(e)
	deviceService, e := iot.NewRegistration(db, clock.Real{})
	must(e)
	dev, e := deviceService.Create(ctx, a.ID, "DEPLOY03 synthetic simulator")
	must(e)
	jpeg, e := os.ReadFile(*fixture)
	must(e)
	h := sha256.Sum256(jpeg)
	if fmt.Sprintf("%x", h) != "cf572a3ef381f4b52087c9dac062d0af4da6ca352b1e55742674a1c308e6cabe" {
		panic("FIXTURE_HASH_MISMATCH")
	}
	canonical, _, _, e := enrollmentsecure.NormalizeJPEG(jpeg)
	must(e)
	canonicalHash := sha256.Sum256(canonical)
	clear(canonical)
	now := time.Now().UTC()
	config := pilotmode.Config{Mode: pilotmode.Fixture, HumanEnabled: false, OwnerApproved: false, NoBiometricBackup: true, PilotID: ids.New(), ClassID: c.ID, DeviceID: dev.ID, ReviewerID: a.ID, NoticeText: "Pengujian sintetis DEPLOY03: hanya gambar mannequin non-manusia yang dipatok hash. Tidak untuk wajah manusia. Dapat ditarik melalui aplikasi.", KeyPolicy: "DPAPI_CURRENT_USER", Participants: []string{p.ID}, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(3 * time.Hour), DeleteBy: now.Add(4 * time.Hour), AuditRetentionDays: 1, FixtureSHA256: []string{fmt.Sprintf("%x", h), fmt.Sprintf("%x", canonicalHash)}, LANBind: "10.132.237.103:8844", LANApprovalReference: "OWNER-FL-FINAL-DEPLOY03"}
	must(config.Validate())
	raw, e := json.MarshalIndent(config, "", "  ")
	must(e)
	must(os.WriteFile(filepath.Join(*root, "scope.json"), raw, 0600))
	private, e := json.Marshal(map[string]any{"device": dev, "class_id": c.ID, "student_person_id": p.ID, "admin_id": a.ID, "lecturer_id": l.ID, "student_id": u.ID})
	must(e)
	must(os.WriteFile(filepath.Join(*root, "fixture-private.json"), private, 0600))
	fmt.Println("DEPLOY03_FIXTURE_READY_SCHEMA11_HUMAN_OFF")
}
