"""Cek kesiapan Human Pilot dan tulis kebijakan privat yang disetujui Owner.

Tidak membuat scope human, tidak menginisialisasi kunci, dan tidak mengaktifkan
human mode. Aktivasi tetap membutuhkan keputusan Owner dan prosedur terpisah.
"""
from datetime import datetime, timezone
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

project = Path(__file__).resolve().parents[2]
appdata = Path(os.environ["LOCALAPPDATA"])
runtime_root = appdata / "FaceLinkAI"
pilot_dir = runtime_root / "HumanPilot"
backend = runtime_root / "Backend/FaceLink-Staging.exe"
backend_sha256 = "d2db69bd193e6fa8fab64b15652eb05bc1b4cbaf9ea6cc77972c1276f5efd749"
models = project / "services/face-engine/models"
engine = project / "tools/owner-operations/face-engine/face_engine"
tls = runtime_root / "BackendPrivate/TLS/final-20261125"
leaf = tls / "meong-20261205-10.134.233.103/server-leaf.pem"
apk = project / "artifacts/demo-runtimes/FLFINALDEPLOY01-20261125/deploy03/endpoint-import-v113/FaceLink-AI-1.0.0-rc.14-v113-arm64.apk"
apk_sha256 = "905e78c268f9db7e1408079190d34d554d5c7d98ec02751f75c63a28fd9b67ba"
firmware_manifest = project / "tools/owner-operations/firmware-human/MANIFEST.json"
powershell = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"

POLICY = {
    "policy_version": "human-pilot-20261208",
    "decision": "Owner menerima risiko residual VSS untuk pilot terbatas dengan wajahnya sendiri",
    "storage": {
        "root": str(pilot_dir),
        "profile": "DPAPI_CURRENT_USER + AES-256-GCM, NO_BIOMETRIC_BACKUP",
        "vss_exclusion_verified": False,
        "compensating_control": "inventaris snapshot sebelum/sesudah pilot, purge data biometrik sesuai DeleteBy, bukti tertulis",
        "restrictions": ["tidak menghapus restore point", "tidak mengubah partisi", "tidak menonaktifkan System Protection"]
    },
    "retention": {
        "photo_max_age_hours": 72,
        "biometric_delete_within_hours_after_cutoff": 24,
        "audit_retention_days": 30
    },
    "participants": {"max": 1, "adult_cohort": True, "manual_attendance_alternative": True},
    "activation": {
        "state": "OFF",
        "requires": ["Owner approval reference", "firmware human flashed", "dua HP + impor profil lulus", "readiness.json tanpa kegagalan"]
    }
}

CHECKS = []


def add(name, ok, detail):
    CHECKS.append({"check": name, "ok": bool(ok), "detail": detail})


def digest(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def ensure_private_dir():
    if not pilot_dir.exists():
        pilot_dir.mkdir(parents=True)
    # protect-runtime hanya menerima pola DEPLOY03; ACL disetel langsung di sini.
    command = (
        "$p=$env:FL_PILOT_DIR;$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User;"
        "$a=New-Object Security.AccessControl.DirectorySecurity;"
        "$a.SetAccessRuleProtection($true,$false);"
        "$a.SetAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($sid,'FullControl',"
        "'ContainerInherit,ObjectInherit','None','Allow')));"
        "if($PSVersionTable.PSEdition -eq 'Desktop'){(Get-Item -LiteralPath $p).SetAccessControl($a)}"
        "else{[IO.FileSystemAclExtensions]::SetAccessControl((Get-Item -LiteralPath $p),$a)};"
        "$v=Get-Acl -LiteralPath $p;"
        "if($v.AreAccessRulesProtected -and @($v.Access).Count -eq 1){'ACL_OK'}else{'ACL_FAIL'}"
    )
    done = subprocess.run([str(powershell), "-NoProfile", "-Command", command],
                          capture_output=True, text=True,
                          env={**os.environ, "FL_PILOT_DIR": str(pilot_dir)})
    add("acl_private", "ACL_OK" in done.stdout, "ACL pengguna aktif + tanpa warisan")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check-only", action="store_true", help="hanya tulis policy dan readiness")
    parser.add_argument("--print-activation-plan", action="store_true")
    args = parser.parse_args()
    ensure_private_dir()
    add("backend_binary", backend.is_file() and digest(backend) == backend_sha256, "FaceLink-Staging.exe")
    for name, expected in (("face_detection_yunet_2023mar.onnx",
                            "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4"),
                           ("face_recognition_sface_2021dec.onnx",
                            "0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79")):
        path = models / name
        add("model_" + name, path.is_file() and digest(path) == expected, name)
    add("engine", (engine / "pilot_ipc.py").is_file(), str(engine.parent))
    leaf_ok = False
    leaf_detail = "leaf tidak ditemukan"
    if leaf.is_file():
        import ssl
        info = ssl._ssl._test_decode_cert(str(leaf))
        expires = datetime(*__import__("time").strptime(info["notAfter"], "%b %d %H:%M:%S %Y %Z")[:6], tzinfo=timezone.utc)
        san = [value for kind, value in info.get("subjectAltName", ()) if kind == "IP Address"]
        leaf_ok = expires > datetime.now(timezone.utc) + __import__("datetime").timedelta(days=1) and "10.134.233.103" in san
        leaf_detail = f"berlaku sampai {expires.date()}, SAN {san}"
    add("tls_leaf", leaf_ok, leaf_detail)
    add("apk", apk.is_file() and digest(apk) == apk_sha256, "v113 signed")
    ready_firmware = False
    if firmware_manifest.is_file():
        manifest = json.loads(firmware_manifest.read_text(encoding="utf-8"))
        selected = manifest.get("selected", {})
        image = runtime_root / "Firmware/FaceLink-ESP32S3-Human-20261208.bin"
        ready_firmware = image.is_file() and digest(image) == selected.get("sha256")
    add("firmware_human_image", ready_firmware, "BUILT_NOT_FLASHED")
    add("vss_exclusion", False, "3 shadow copy / 1 restore point; risiko residual diterima Owner")
    add("firmware_flashed", False, "board/COM4 belum tersedia")
    add("two_phones", False, "APK v113 belum dipasang dan profil belum diimpor")

    (pilot_dir / "policy.json").write_text(json.dumps(POLICY, indent=2), encoding="utf-8")
    scope_template = {
        "Mode": "HUMAN_PILOT_STAGING",
        "HumanEnabled": True,
        "OwnerApproved": True,
        "AdultCohortConfirmed": True,
        "ApprovalReference": "<referensi persetujuan tertulis Owner>",
        "NoBiometricBackup": True,
        "KeyPolicy": "DPAPI_CURRENT_USER",
        "PilotID": "<uuid>",
        "ClassID": "<uuid>",
        "DeviceID": "<uuid>",
        "ReviewerID": "<uuid admin>",
        "Participants": ["<uuid person>"],
        "NoticeText": "<notice Bahasa Indonesia yang disetujui>",
        "StartsAt": "<UTC RFC3339>",
        "EndsAt": "<UTC RFC3339>",
        "DeleteBy": "<UTC RFC3339, <= EndsAt+24h>",
        "AuditRetentionDays": 30,
        "LANBind": "10.134.233.103:8844",
        "LANApprovalReference": "OWNER-LOCAL-MEONG-SYNTHETIC"
    }
    (pilot_dir / "scope.template.json").write_text(json.dumps(scope_template, indent=2), encoding="utf-8")
    report = {"generated_utc": datetime.now(timezone.utc).isoformat(), "pilot_dir": str(pilot_dir),
              "activation": "OFF", "checks": CHECKS}
    (pilot_dir / "readiness.json").write_text(json.dumps(report, indent=2), encoding="utf-8")
    for check in CHECKS:
        print(("OK   " if check["ok"] else "BLOCK") + " " + check["check"] + " — " + check["detail"])
    if args.print_activation_plan:
        print("\nRencana aktivasi (setelah semua BLOCK hilang dan Owner menyetujui):")
        print("1. Flash firmware human (OWNER-QUICKSTART §4a).")
        print("2. Buat runtime human baru dari template; jangan ubah scope sintetis yang berjalan.")
        print("3. Bootstrap admin lewat -bootstrap-core, undang Dosen/Mahasiswa, buat kelas dan device.")
        print("4. Isi scope.template.json dengan ID nyata, approval reference, notice, waktu UTC.")
        print("5. Inisialisasi kunci+checkpoint (-init-keys -init-scope, -activate-approved-human-pilot) pada runtime baru.")
        print("6. Jalankan backend human dengan operator privat yang sama; consent peserta sebelum capture.")
        print("7. Selesai pilot: revoke/withdraw, purge sesuai DeleteBy, verifikasi snapshot.")
    failed = [c for c in CHECKS if not c["ok"]]
    print(f"\n{len(CHECKS) - len(failed)}/{len(CHECKS)} siap. Human mode OFF.")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
