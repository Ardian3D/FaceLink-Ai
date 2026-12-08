package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestADMIN01ClassTitleAuthorizationAuditAndImmutableCode(t *testing.T) {
	h := newHarnessAuth(t)
	_, admin := h.adminPertama("admin01@kampus.example")
	_, lecturer := h.undangDanMasuk(admin.Access, "lecturer01@kampus.example", "Dosen", "dosen")
	_, student := h.undangDanMasuk(admin.Access, "student01@kampus.example", "Mahasiswa", "mahasiswa")
	id := coreClass(h, admin.Access, "ADMIN01")
	path := "/api/v1/classes/" + id
	for _, token := range []string{lecturer.Access, student.Access} {
		h.harapGalat(h.kirim(http.MethodPatch, path, map[string]any{"title": "Forbidden"}, token), http.StatusForbidden, codeForbiddenRole)
	}
	for _, body := range []map[string]any{{"title": ""}, {"title": "\n"}, {"title": strings.Repeat("x", 121)}, {"title": "Valid", "code": "CHANGED"}} {
		response := h.kirim(http.MethodPatch, path, body, admin.Access)
		if response.Status != 400 {
			t.Fatalf("invalid class patch status=%d", response.Status)
		}
	}
	updated := h.harapSukses(h.kirim(http.MethodPatch, path, map[string]any{"title": "Judul terbaru"}, admin.Access), http.StatusOK)
	if updated["title"] != "Judul terbaru" || updated["code"] != "ADMIN01" {
		t.Fatal("title/code contract violated")
	}
	h.harapSukses(h.kirim(http.MethodPatch, path, map[string]any{"title": "Judul terbaru"}, admin.Access), http.StatusOK)
	var count int
	if err := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM audit_events WHERE action='class.updated' AND entity_id=?`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one atomic class.updated audit, count=%d err=%v", count, err)
	}
}

func TestADMIN01UserNameUpdateAuditedWithoutNameInMetadata(t *testing.T) {
	h := newHarnessAuth(t)
	_, admin := h.adminPertama("admin-name@kampus.example")
	id, _ := h.undangDanMasuk(admin.Access, "target-name@kampus.example", "Before", "mahasiswa")
	h.harapSukses(h.kirim(http.MethodPatch, "/api/v1/users/"+id, map[string]any{"display_name": "Nama Baru Sintetis"}, admin.Access), http.StatusOK)
	var count int
	if err := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM audit_events WHERE action='user.updated' AND entity_id=?`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("user.updated audit count=%d err=%v", count, err)
	}
	for _, metadata := range h.metadataAudit() {
		if strings.Contains(metadata, "Nama Baru Sintetis") || strings.Contains(metadata, "target-name@") {
			t.Fatal("user identity leaked in audit metadata")
		}
	}
}

func TestADMIN01ClassTitleRollsBackWhenAuditFails(t *testing.T) {
	h := newHarnessAuth(t)
	_, admin := h.adminPertama("atomic@kampus.example")
	id := coreClass(h, admin.Access, "ATOMIC")
	h.execSQL(`CREATE TRIGGER admin01_audit_failure BEFORE INSERT ON audit_events WHEN NEW.action='class.updated' BEGIN SELECT RAISE(ABORT,'synthetic audit failure'); END`)
	response := h.kirim(http.MethodPatch, "/api/v1/classes/"+id, map[string]any{"title": "Must roll back"}, admin.Access)
	if response.Status < 500 {
		t.Fatalf("audit failure must fail mutation, status=%d", response.Status)
	}
	if title := h.teksKolom("SELECT title FROM classes WHERE id=?", id); title != "Kelas Sintetis ATOMIC" {
		t.Fatal("class title changed without its audit event")
	}
}
