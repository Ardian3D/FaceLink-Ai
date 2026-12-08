"""Provisi scope sintetis baru melalui jalur bootstrap resmi FaceLink.

Tidak mengubah cutoff scope lama, tidak memperbaiki checkpoint, dan tidak
menulis tabel secara langsung. Semua state dibuat oleh alat resmi:
  1. deploy103-fixture.exe  : akun, kelas, person, device, scope awal
  2. FaceLink-FL-PUSH01-R   : aktivasi akun melalui alur OTP resmi
  3. deploy103-fixture.exe -resume-owned-preparation : penyelesaian state
  4. scope.json             : jendela scope dan bind LAN (sebelum start pertama)

Jalankan hanya untuk runtime baru. Runtime yang sudah punya checkpoint tidak
dapat diperpanjang dengan mengubah scope.
"""
from datetime import datetime, timedelta, timezone
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import ssl
import subprocess
import sys

project = Path(__file__).resolve().parents[2]
appdata = Path(os.environ["LOCALAPPDATA"])
runtime_root = appdata / "FaceLinkAI"
demo_root = runtime_root / "DemoRuntime"
backend_dir = runtime_root / "Backend"
binary = backend_dir / "FaceLink-Staging.exe"
build = project / "tools/owner-operations/FaceLink-Staging.exe"
bootstrap_tools = backend_dir / "tools"
preparer = bootstrap_tools / "deploy103-fixture.exe"
activator = bootstrap_tools / "FaceLink-FL-PUSH01-R-backend.exe"
preparer_sha256 = "81d5ef192cb2d33c5fe9f72880a476bbf2b868507b4cfd9c5574592b3bd878c9"
activator_sha256 = "989210106bb2283c16721df94a475abf6853b419b705666df88d240e3db38ab1"
migrations = project / "tools/owner-operations/migrations"
fixture = project / "tools/owner-operations/fixtures/identity-A.jpg"
tls = runtime_root / "BackendPrivate/TLS/final-20261125"
activation_leaf = tls / "lan-v106-192.168.1.6"
backend_sha256 = "d2db69bd193e6fa8fab64b15652eb05bc1b4cbaf9ea6cc77972c1276f5efd749"
fixture_sha256 = "cf572a3ef381f4b52087c9dac062d0af4da6ca352b1e55742674a1c308e6cabe"
powershell = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"


def fail(message):
    print(f"PROVISI GAGAL: {message}", file=sys.stderr)
    sys.exit(1)


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def run(cmd, env=None):
    done = subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=300)
    if done.returncode:
        fail(f"{Path(cmd[0]).name} keluar {done.returncode}: {done.stdout.strip()} {done.stderr.strip()}")
    return done.stdout.strip()


def activate_accounts(private):
    context = ssl.create_default_context(cafile=str(tls / "ca-public.pem"))
    import http.client
    import time

    def request(path, body):
        conn = http.client.HTTPSConnection("127.0.0.1", 8847, context=context, timeout=10)
        try:
            conn.request("POST", "/api/v1" + path, json.dumps(body), {"Content-Type": "application/json"})
            response = conn.getresponse()
            raw = response.read()
            if response.status not in (200, 202, 204):
                fail(f"aktivasi HTTP {response.status} pada {path}")
            return json.loads(raw)["data"] if raw else None
        finally:
            conn.close()

    args = [str(activator), "-bootstrap-core", "-data-root", str(private / "data"),
            "-migrations", str(migrations), "-addr", "127.0.0.1:8847",
            "-cert", str(activation_leaf / "server-leaf.pem"),
            "-tls-key", str(activation_leaf / "server-leaf-key.pem"),
            "-ca", str(tls / "ca-public.pem"), "-otp-transport", "private-outbox"]
    process = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE, text=True)
    try:
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            try:
                conn = http.client.HTTPSConnection("127.0.0.1", 8847, context=context, timeout=1)
                try:
                    conn.request("GET", "/api/v1/healthz")
                    ready = conn.getresponse().status
                finally:
                    conn.close()
                if ready == 200:
                    break
            except OSError:
                pass
            time.sleep(0.2)
        else:
            fail("backend aktivasi tidak siap pada 127.0.0.1:8847")
        for role in ("admin", "dosen", "mahasiswa"):
            outbox = private / "data/otp.txt"
            prior = outbox.stat().st_mtime_ns if outbox.exists() else 0
            challenge = request("/auth/email/request", {"email": f"{role}.v103synthetic@facelink.online"})
            for _ in range(100):
                try:
                    if outbox.stat().st_mtime_ns > prior:
                        code = outbox.read_text().strip()
                        if len(code) == 4 and code.isascii() and code.isdigit():
                            break
                except (FileNotFoundError, PermissionError):
                    pass
                time.sleep(0.1)
            else:
                fail(f"OTP outbox tidak menerima kode untuk {role}")
            pair = request("/auth/email/verify", {"challenge_id": challenge["challenge_id"], "code": code})
            code = ""
            request("/auth/logout", {"refresh_token": pair["refresh_token"]})
            pair = None
    finally:
        process.communicate("stop\n", timeout=20)
        if process.returncode:
            fail("backend aktivasi tidak berhenti dengan exit 0")


def bootstrap(private, scope_path, scope):
    """Start sekali dengan -init-keys -init-scope, verifikasi ready, lalu stop.

    Hanya dijalankan saat key-root belum ada. Checkpoint mengikat digest scope;
    setelah langkah ini scope tidak boleh diubah lagi.
    """
    import time
    key_root = private / "key-root"
    if key_root.exists():
        fail("key-root sudah ada; runtime ini tidak boleh diinisialisasi ulang")
    args = [str(binary), "-offline-fixture", "-init-keys", "-init-scope",
            "-config", str(scope_path), "-data-root", str(private / "data"),
            "-key-root", str(key_root), "-migrations", str(migrations),
            "-addr", "127.0.0.1:8846",
            "-cert", str(tls / "meong-20261205-10.134.233.103/server-leaf.pem"),
            "-tls-key", str(tls / "meong-20261205-10.134.233.103/server-leaf-key.pem"),
            "-ca", str(tls / "ca-public.pem"),
            "-cv-python", sys.executable,
            "-cv-engine-dir", str(project / "tools/owner-operations/face-engine"),
            "-cv-model-dir", str(project / "services/face-engine/models"),
            "-otp-transport", "private-outbox", "-push-offline", "-push-package", "ai.facelink.app",
            "-automatic-synthetic-scan",
            "-physical-fixture-approval-dir", str(private / "approval"),
            "-physical-fixture-reference", str(fixture)]
    process = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.DEVNULL, text=True)
    try:
        deadline = time.monotonic() + 25
        ready = None
        while time.monotonic() < deadline:
            line = process.stdout.readline()
            if not line:
                break
            try:
                record = json.loads(line)
            except json.JSONDecodeError:
                continue
            if record.get("ready"):
                ready = record
                break
        if ready is None or ready.get("human_enabled") is not False:
            fail("backend tidak melaporkan ready sintetis saat inisialisasi")
    finally:
        try:
            if process.poll() is None:
                with process.stdin:
                    process.stdin.write("stop\n")
                process.wait(timeout=25)
        except subprocess.TimeoutExpired:
            process.terminate()
            fail("inisialisasi backend tidak berhenti tepat waktu")
    if process.returncode:
        fail(f"inisialisasi backend keluar {process.returncode}")
    checkpoint = key_root / "pilot-checkpoint.json"
    if not checkpoint.exists():
        fail("checkpoint tidak dibuat")
    print("CHECKPOINT_BOUND", scope["PilotID"])


def main():
    parser = argparse.ArgumentParser(description="Provisi scope sintetis FaceLink resmi")
    parser.add_argument("--run", required=True, help="DEPLOY03-YYYYMMDD-NAMA, folder runtime baru")
    parser.add_argument("--lan-bind", default="10.134.233.103:8844")
    parser.add_argument("--hours", type=int, default=24)
    parser.add_argument("--check-only", action="store_true")
    args = parser.parse_args()
    if not re.fullmatch(r"DEPLOY03-\d{8}-[A-Z0-9]+", args.run):
        fail("nama run harus berbentuk DEPLOY03-YYYYMMDD-NAMA")
    if not 1 <= args.hours <= 24:
        fail("durasi scope harus 1-24 jam")
    private = demo_root / args.run
    if private.exists():
        fail(f"{private} sudah ada; gunakan runtime yang ada atau nama baru")

    for tool in (preparer, activator, build, migrations, fixture):
        if not tool.exists():
            fail(f"prasyarat bootstrap tidak tersedia: {tool}")
    if digest(migrations / "00011_android_push.sql") != "c978576d4bdb9e620eefe4337dda6dffc8f7fb78040564751480dc4aea8e3f20":
        fail("migrasi 00011 tidak cocok hash")
    if digest(fixture) != fixture_sha256:
        fail("fixture A tidak cocok hash")
    if digest(preparer) != preparer_sha256:
        fail("alat bootstrap deploy103-fixture tidak cocok hash")
    if digest(activator) != activator_sha256:
        fail("backend aktivasi OTP tidak cocok hash")

    backend_dir.mkdir(parents=True, exist_ok=True)
    if not binary.exists():
        shutil.copyfile(build, binary)
    if digest(binary) != backend_sha256:
        fail("binary backend tidak cocok hash; jangan menyalin ulang secara manual")

    if args.check_only:
        print("PRASYARAT_BOOTSTRAP_OK")
        return

    demo_root.mkdir(parents=True, exist_ok=True)
    base = [str(preparer), "-root", str(private), "-migrations", str(migrations), "-jpeg", str(fixture)]
    print(run(base))
    activate_accounts(private)
    print(run(base + ["-resume-owned-preparation"]))

    scope_path = private / "scope.json"
    scope = json.loads(scope_path.read_text(encoding="utf-8-sig"))
    now = datetime.now(timezone.utc)
    scope.update(StartsAt=(now - timedelta(minutes=1)).isoformat(),
                 EndsAt=(now + timedelta(hours=args.hours)).isoformat(),
                 DeleteBy=(now + timedelta(hours=args.hours + 2)).isoformat(),
                 LANBind=args.lan_bind,
                 LANApprovalReference="OWNER-LOCAL-MEONG-SYNTHETIC")
    if scope["Mode"] != "OFFLINE_SCOPED_FIXTURE" or scope["HumanEnabled"] or scope["OwnerApproved"]:
        fail("scope hasil bootstrap bukan scope sintetis")
    scope_path.write_text(json.dumps(scope, indent=2), encoding="utf-8")

    print(run([str(powershell), "-NoProfile", "-File",
               str(project / "tools/owner-operations/protect-runtime.ps1"), "-Run", str(private)]))
    bootstrap(private, scope_path, scope)
    (demo_root / "active-scope.txt").write_text(str(private), encoding="utf-8")
    print("SCOPE_READY", args.run)
    print("PilotID", scope["PilotID"])
    print("ClassID", scope["ClassID"])
    print("DeviceID", scope["DeviceID"])
    print("LANBind", scope["LANBind"])
    print("EndsAt", scope["EndsAt"])
    print("Akun sintetis: admin/dosen/mahasiswa.v103synthetic@facelink.online")
    print("Langkah berikut: START-BACKEND.cmd, lalu enrol fixture A dari aplikasi.")


if __name__ == "__main__":
    main()
