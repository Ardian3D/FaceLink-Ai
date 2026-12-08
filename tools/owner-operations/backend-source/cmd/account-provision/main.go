// Perintah lokal untuk menyiapkan akun operasional nyata pada runtime scope.
// Memakai metode domain resmi (InviteUser/CreatePerson/LinkPersonAccount/
// AddClassMember/AssignLecturer), bukan tulis tabel langsung.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotmode"
)

func main() {
	runRoot := flag.String("run-root", "", "private scope directory (contains scope.json, data/, key-root/)")
	actorEmail := flag.String("actor-email", "", "existing active admin")
	mahasiswa := flag.String("mahasiswa-email", "", "real mahasiswa email")
	mahasiswaName := flag.String("mahasiswa-name", "Mahasiswa FaceLink", "")
	dosen := flag.String("dosen-email", "", "real dosen email")
	dosenName := flag.String("dosen-name", "Dosen FaceLink", "")
	adminEmail := flag.String("admin-email", "", "additional real admin email")
	adminName := flag.String("admin-name", "Admin FaceLink", "")
	classCode := flag.String("class-code", "IF-PILOT", "class code to create/use")
	classTitle := flag.String("class-title", "Kelas Pilot FaceLink", "")
	externalCode := flag.String("external-code", "", "person external code (default derived)")
	identityRef := flag.String("identity-ref", "NIM-PILOT", "campus identity reference")
	link := flag.Bool("link", true, "link person and roster when the user is already active")
	flag.Parse()
	if *runRoot == "" || *actorEmail == "" {
		fmt.Fprintln(os.Stderr, "run-root dan actor-email wajib")
		os.Exit(2)
	}
	root, err := filepath.Abs(*runRoot)
	must(err, "resolve run-root")
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(root, "data", "pilot.db"))
	must(err, "open database")
	defer db.Close()
	raw, err := os.ReadFile(filepath.Join(root, "scope.json"))
	must(err, "read scope")
	var cfg pilotmode.Config
	must(json.Unmarshal(raw, &cfg), "parse scope")
	keys, err := pilotkeys.OpenRing(pilotkeys.DPAPIPersistent, filepath.Join(root, "key-root"), 1)
	must(err, "open key ring")
	defer keys.Close()
	gate, err := pilotmode.Bind(ctx, db, keys, cfg, filepath.Join(root, "key-root", "pilot-checkpoint.json"), func() time.Time { return time.Now().UTC() }, false)
	must(err, "bind pilot scope")
	defer gate.Close()
	store := auth.NewStore(db, clock.Real{})

	var actorID string
	must(db.QueryRowContext(ctx, `SELECT id FROM users WHERE email=? AND role='admin' AND status='active'`, *actorEmail).Scan(&actorID), "actor admin")

	type result struct {
		Email  string `json:"email"`
		Role   string `json:"role"`
		Status string `json:"status"`
		Action string `json:"action"`
	}
	var results []result
	ensure := func(email, name, role string) (string, string, string) {
		if email == "" {
			return "", "", ""
		}
		var id, status string
		err := db.QueryRowContext(ctx, `SELECT id,status FROM users WHERE email=?`, email).Scan(&id, &status)
		if err == nil {
			return id, status, "exists"
		}
		user, e := store.InviteUser(ctx, email, name, auth.Role(role), actorID)
		must(e, "invite "+email)
		return user.ID, string(user.Status), "invited"
	}

	mhsID, mhsStatus, mhsAction := ensure(*mahasiswa, *mahasiswaName, "mahasiswa")
	results = append(results, result{*mahasiswa, "mahasiswa", mhsStatus, mhsAction})
	dosID, dosStatus, dosAction := ensure(*dosen, *dosenName, "dosen")
	results = append(results, result{*dosen, "dosen", dosStatus, dosAction})
	admID, admStatus, admAction := ensure(*adminEmail, *adminName, "admin")
	results = append(results, result{*adminEmail, "admin", admStatus, admAction})

	var classID, createdClass string
	if *classCode != "" {
		err := db.QueryRowContext(ctx, `SELECT id FROM classes WHERE code=? AND deleted_at IS NULL`, *classCode).Scan(&classID)
		if err != nil {
			class, e := store.CreateClass(ctx, actorID, *classCode, *classTitle)
			must(e, "create class")
			classID = class.ID
			createdClass = class.ID
		}
	}

	capability := map[string]any{
		"mahasiswa_id": mhsID, "mahasiswa_status": mhsStatus,
		"dosen_id": dosID, "dosen_status": dosStatus,
		"admin_id": admID, "admin_status": admStatus,
		"class_id": classID, "class_created": createdClass,
	}

	if *mahasiswa != "" && *link {
		code := *externalCode
		if code == "" {
			code = "MHS-PILOT"
		}
		var personID string
		err := db.QueryRowContext(ctx, `SELECT id FROM people WHERE external_code=? AND deleted_at IS NULL`, code).Scan(&personID)
		if err != nil {
			person, e := store.CreatePerson(ctx, actorID, code, *mahasiswaName, "Peserta pilot operasional", *identityRef)
			must(e, "create person")
			personID = person.ID
		}
		capability["person_id"] = personID
		if mhsStatus == string(auth.StatusActive) {
			_, e := store.LinkPersonAccount(ctx, actorID, personID, mhsID)
			capability["linked"] = e == nil
			capability["link_error"] = errText(e)
			if classID != "" {
				added, e := store.AddClassMember(ctx, actorID, classID, personID)
				capability["class_member"] = added
				capability["member_error"] = errText(e)
			}
		} else {
			capability["linked"] = false
			capability["link_note"] = "menunggu akun aktif setelah verifikasi OTP"
		}
	}
	if *dosen != "" && *link && dosStatus == string(auth.StatusActive) && classID != "" {
		added, e := store.AssignLecturer(ctx, actorID, classID, dosID)
		capability["lecturer_assigned"] = added
		capability["lecturer_error"] = errText(e)
	}
	out, _ := json.MarshalIndent(map[string]any{"accounts": results, "capability": capability}, "", "  ")
	fmt.Println(string(out))
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func must(err error, label string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "GAGAL %s: %v\n", label, err)
		os.Exit(1)
	}
}
