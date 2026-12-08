"""Launcher operasional FaceLink AI untuk Owner.

Perintah: start | stop | status | esp32 | approve | backup-check

Seluruh jalur bersifat lokal: HTTPS loopback 127.0.0.1:8846, data privat di
%LOCALAPPDATA%\\FaceLinkAI, dan binary backend yang hash-nya dipatok. Tidak ada
fallback diam-diam: setiap prasyarat yang gagal menghentikan startup dengan
pesan yang dapat ditindaklanjuti.
"""
from datetime import datetime, timezone
import argparse
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import socket
import sqlite3
import ssl
import subprocess
import sys
import threading
import time
from queue import SimpleQueue

project = Path(__file__).resolve().parents[2]
appdata = Path(os.environ["LOCALAPPDATA"])
runtime_root = appdata / "FaceLinkAI"
demo_root = runtime_root / "DemoRuntime"
backend_dir = runtime_root / "Backend"
backend = backend_dir / "FaceLink-Staging.exe"
backend_sha256 = "d2db69bd193e6fa8fab64b15652eb05bc1b4cbaf9ea6cc77972c1276f5efd749"
live_backend = backend_dir / "FaceLink-Staging-Live.exe"
live_backend_sha256 = "8f89884e7f32d807f38c10c1d0199b7eff6fa55d7fbe29b81ed0af8c05dfea4f"
live_origin = "https://live.facelink.online"
models = project / "services/face-engine/models"
engine = project / "tools/owner-operations/face-engine"
migrations = project / "tools/owner-operations/migrations"
fixture = project / "tools/owner-operations/fixtures/identity-A.jpg"
tls = runtime_root / "BackendPrivate/TLS/final-20261125"
powershell = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
tunnel_exe = runtime_root / "Backend/cloudflared.exe"
tunnel_config = runtime_root / "BackendPrivate/Tunnel/config.yml"
public_health = "https://api.facelink.online/api/v1/healthz"
leaf = tls / "meong-20261205-10.134.233.103"
active_pointer = demo_root / "active-scope.txt"

MODEL_SHA256 = {
    "face_detection_yunet_2023mar.onnx": "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4",
    "face_recognition_sface_2021dec.onnx": "0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79",
}
ENGINE_REQUIRED = ("__init__.py", "pipeline.py", "pilot_ipc.py", "config.py", "detector.py",
                   "embedder.py", "errors.py", "quality.py")


def fail(message):
    print(f"FaceLink: {message}", file=sys.stderr)
    sys.exit(1)


def digest(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def active_runtime():
    if not active_pointer.is_file():
        fail("Belum ada scope aktif. Jalankan PROVISION-SCOPE.cmd sekali untuk menyiapkan runtime.")
    private = Path(active_pointer.read_text(encoding="utf-8").strip())
    if not private.is_dir() or private.parent != demo_root:
        fail("Penunjuk scope aktif tidak valid. Jangan pindahkan folder runtime secara manual.")
    scope_path = private / "scope.json"
    if not scope_path.is_file():
        fail(f"scope.json tidak ditemukan di {private}")
    return private, json.loads(scope_path.read_text(encoding="utf-8-sig"))


def probe(endpoint, host="127.0.0.1", port=8846):
    context = ssl.create_default_context(cafile=str(tls / "ca-public.pem"))
    connection = http.client.HTTPSConnection(host, port, context=context, timeout=2)
    try:
        connection.request("GET", f"/api/v1/{endpoint}")
        response = connection.getresponse()
        response.read(65536)
        return response.status
    finally:
        connection.close()


def db_query(private, sql):
    path = private / "data/pilot.db"
    if not path.is_file():
        return None
    uri = path.as_uri() + "?mode=ro"
    with sqlite3.connect(uri, uri=True, timeout=2) as connection:
        return connection.execute(sql).fetchall()


def latest_otp(private):
    outbox = private / "data/otp.txt"
    if not outbox.is_file():
        return None
    age = time.time() - outbox.stat().st_mtime
    if age > 600:
        return None
    code = outbox.read_text(encoding="utf-8", errors="replace").strip()
    return code if code.isascii() and len(code) == 4 and code.isdigit() else None


def public_probe():
    import urllib.request
    try:
        with urllib.request.urlopen(public_health, timeout=3) as response:
            return response.status
    except OSError:
        return None


def service_running(name="cloudflared"):
    try:
        done = subprocess.run(["sc.exe", "query", name], capture_output=True, text=True, timeout=3)
        return "RUNNING" in done.stdout
    except OSError:
        return False


def start_tunnel():
    if not tunnel_exe.is_file() or not tunnel_config.is_file():
        return None
    child = subprocess.Popen([str(tunnel_exe), "tunnel", "--config", str(tunnel_config), "run"],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    deadline = time.monotonic() + 25
    while time.monotonic() < deadline:
        if child.poll() is not None:
            return None
        if public_probe() == 200:
            return child
        time.sleep(1)
    child.terminate()
    return None


def status():
    private, scope = active_runtime()
    try:
        print(f"HTTPS health={probe('healthz')} readiness={probe('readyz')}")
    except OSError:
        print("Backend lokal tidak merespons pada 127.0.0.1:8846.")
    print("Scope", private.name, "| mode", scope["Mode"], "| human", scope["HumanEnabled"])
    print("Cutoff", scope["EndsAt"], "| LAN", scope.get("LANBind") or "nonaktif")
    rows = db_query(private, "SELECT status,count(*) FROM attendance_sessions GROUP BY status")
    if rows is not None:
        print("Sesi", dict(rows))
        templates = db_query(private, "SELECT count(*) FROM pilot_face_templates")[0][0]
        print("Template ACTIVE", templates,
              "| presensi", db_query(private, "SELECT count(*) FROM attendance_records")[0][0])
        last = db_query(private, "SELECT max(last_seen_at) FROM devices")[0][0]
        print("ESP32 last seen", last)
    ready_file = private / "owner-operation-ready.json"
    if ready_file.is_file():
        data = json.loads(ready_file.read_text(encoding="utf-8"))
        print("FCM", "aktif" if data.get("live_push_enabled") else "offline",
              "| LAN Android", "aktif" if data.get("android_lan_enabled") else "offline",
              "| OTP", data.get("OTP_transport", "-"))
    pending = sorted(p.name for p in (private / "approval").iterdir()) if (private / "approval").is_dir() else []
    print("Berkas approval", pending or "kosong")
    print("Endpoint publik", public_health.rsplit("/api", 1)[0], "| health", public_probe(),
          "| service cloudflared", "running" if service_running() else "tidak aktif")
    code = latest_otp(private)
    if code:
        print(f"Kode OTP terbaru: {code} (hanya di konsol lokal ini, berlaku sekitar 5 menit)")
    print("Endpoint profil LAN https://" + (scope.get("LANBind") or "10.134.233.103:8844"))


def read_startup(stream, messages):
    with stream:
        for line in stream:
            messages.put(line)


def pid_alive(pid):
    import ctypes
    kernel32 = ctypes.windll.kernel32
    handle = kernel32.OpenProcess(0x1000, False, pid)
    if not handle:
        return False
    try:
        code = ctypes.c_ulong()
        return bool(kernel32.GetExitCodeProcess(handle, ctypes.byref(code))) and code.value == 259
    finally:
        kernel32.CloseHandle(handle)


def clear_stale_control(private):
    control = private / "owner-operation.lock"
    if not control.is_file():
        return
    try:
        pid = int(control.read_text(encoding="ascii").strip())
    except (OSError, ValueError):
        pid = 0
    if pid and pid_alive(pid):
        fail("Backend lain masih berjalan dari launcher ini. Jalankan CHECK-STATUS.cmd atau STOP-BACKEND.cmd.")
    control.unlink(missing_ok=True)
    (private / "owner-operation-ready.json").unlink(missing_ok=True)
    print("Lock lama dari proses yang sudah berhenti dibersihkan.")


def prepare_approval_dir(private):
    directory = private / "approval"
    if not directory.is_dir():
        fail("Direktori approval tidak tersedia; jalankan ulang PROVISION-SCOPE.cmd")
    stale = []
    for name in ("arm.json", "pending.json", "pending.tmp", "approved.json"):
        path = directory / name
        if path.is_file():
            if time.time() - path.stat().st_mtime > 120:
                stale.append(path)
            else:
                fail("Dialog persetujuan frame masih aktif atau frame sedang diproses. "
                     "Tutup dialog atau ulangi setelah 2 menit.")
    for path in stale:
        path.unlink(missing_ok=True)


def select_backend(enable_live):
    return (live_backend, live_backend_sha256) if enable_live else (backend, backend_sha256)


def check_prerequisites(selected, expected_hash, model_dir):
    if not selected.is_file():
        fail(f"Binary {selected.name} belum dipasang. Periksa instruksi instalasi profil ini.")
    if digest(selected) != expected_hash:
        fail("Hash backend berubah. Hentikan dan pulihkan binary resmi; jangan lanjutkan.")
    for name, expected in MODEL_SHA256.items():
        path = model_dir / name
        if not path.is_file():
            fail(f"Model tidak ditemukan: {path}")
        if digest(path) != expected:
            fail(f"Hash model tidak cocok: {name}")
    for name in ENGINE_REQUIRED:
        if not (engine / "face_engine" / name).is_file():
            fail(f"CV worker tidak lengkap: face_engine/{name}")
    import cv2
    if not hasattr(cv2, "FaceDetectorYN") or not hasattr(cv2, "FaceRecognizerSF"):
        fail("OpenCV pada Python launcher tidak mendukung YuNet/SFace")


def start(args):
    private, cfg = active_runtime()
    if cfg["Mode"] != "OFFLINE_SCOPED_FIXTURE" or cfg["HumanEnabled"] or cfg["OwnerApproved"]:
        fail("Scope aktif bukan scope sintetis. Human mode harus tetap OFF sampai disetujui Owner.")
    if not datetime.fromisoformat(cfg["StartsAt"]) <= datetime.now(timezone.utc) < datetime.fromisoformat(cfg["EndsAt"]):
        fail("Jendela scope sudah habis atau belum mulai. Siapkan scope baru lewat PROVISION-SCOPE.cmd; "
             "jangan mengubah cutoff lama.")
    selected, expected_hash = select_backend(args.live_telemetry)
    model_dir = args.assets_from / "services/face-engine/models" if args.assets_from else models
    frame_reference = args.assets_from / "tools/owner-operations/fixtures/identity-A.jpg" if args.assets_from else fixture
    migration_dir = args.assets_from / "tools/owner-operations/migrations" if args.assets_from else migrations
    check_prerequisites(selected, expected_hash, model_dir)
    if not frame_reference.is_file():
        fail("Referensi fixture sintetis yang ada tidak ditemukan.")
    if not (private / "key-root/pilot-checkpoint.json").is_file():
        fail("Checkpoint belum diinisialisasi. Jalankan PROVISION-SCOPE.cmd, bukan start langsung.")
    prepare_approval_dir(private)
    try:
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 8846))
    except OSError:
        fail("Port 8846 sudah dipakai proses lain. Hentikan backend lama atau program yang memakai port itu.")
    command = [
        str(selected), "-offline-fixture", "-config", str(private / "scope.json"),
        "-data-root", str(private / "data"), "-key-root", str(private / "key-root"),
        "-migrations", str(migration_dir), "-addr", "127.0.0.1:8846",
        "-cert", str(leaf / "server-leaf.pem"), "-tls-key", str(leaf / "server-leaf-key.pem"),
        "-ca", str(tls / "ca-public.pem"),
        "-cv-python", sys.executable, "-cv-engine-dir", str(engine), "-cv-model-dir", str(model_dir),
        "-push-package", "ai.facelink.app",
        "-automatic-synthetic-scan",
        "-physical-fixture-approval-dir", str(private / "approval"),
        "-physical-fixture-reference", str(frame_reference),
    ]
    if args.live_telemetry:
        command.extend(["-live-origin", live_origin])
    lan_host = None
    bind = cfg.get("LANBind") or ""
    if not args.no_lan:
        try:
            lan_host, lan_port = bind.rsplit(":", 1)
            lan_port = int(lan_port)
        except ValueError:
            fail("LANBind pada scope tidak valid.")
        host = lan_host
        try:
            with socket.socket() as lan_probe:
                lan_probe.bind((host, lan_port))
            lan_ready = True
        except OSError:
            lan_ready = False
        if lan_ready:
            command.extend(["-activate-approved-lan",
                            "-android-bind", bind,
                            "-android-any-lan",
                            "-android-cert", str(leaf / "server-leaf.pem"),
                            "-android-tls-key", str(leaf / "server-leaf-key.pem"),
                            "-android-lan-approval", "OWNER-OPERATIONAL-LAN"])
            if args.esp_peer:
                command.extend(["-trace-peer", args.esp_peer])
        else:
            print(f"PERINGATAN: laptop belum memiliki IP {host}; backend berjalan loopback saja. "
                  f"Sambungkan Wi-Fi Meong lalu jalankan ulang untuk akses HP.", flush=True)
            lan_host = None
    if args.offline_otp:
        command.extend(["-otp-transport", "private-outbox"])
    else:
        smtp_secret = runtime_root / "BackendPrivate/SMTP/resend-auth/smtp-auth.dpapi"
        if not smtp_secret.is_file():
            fail("Kredensial email Resend tidak tersedia. Jalankan dengan --offline-otp hanya untuk laboratorium, "
                 "atau pulihkan smtp-auth.dpapi.")
        command.extend(["-otp-transport", "resend-dpapi", "-smtp-approval", "OWNER-OPERATIONAL-EMAIL"])
    credential = runtime_root / "BackendPrivate/FCM/facelink-ai-36230/fcm-service-account.json"
    if args.no_push or args.smoke or not credential.is_file():
        command.extend(["-push-offline"])
        if not args.no_push and not args.smoke:
            print("PERINGATAN: kredensial FCM tidak tersedia; push berjalan offline.", flush=True)
    else:
        command.extend(["-enable-live-push", "-live-push-approval", "OWNER-OPERATIONAL-PUSH",
                        "-firebase-project", "facelink-ai-36230", "-fcm-service-account", str(credential)])
    control = private / "owner-operation.lock"
    stop_file = private / "owner-operation.stop"
    ready_file = private / "owner-operation-ready.json"
    clear_stale_control(private)
    try:
        with control.open("x", encoding="ascii") as marker:
            marker.write(str(os.getpid()))
    except FileExistsError:
        fail("Backend lain masih berjalan dari launcher ini. Jalankan CHECK-STATUS.cmd atau STOP-BACKEND.cmd.")
    child = None
    reader = None
    tunnel = None
    try:
        stop_file.unlink(missing_ok=True)
        child = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                 stderr=subprocess.DEVNULL, text=True)
        messages = SimpleQueue()
        reader = threading.Thread(target=read_startup, args=(child.stdout, messages), daemon=True)
        reader.start()
        deadline = time.monotonic() + 25
        while child.poll() is None and time.monotonic() < deadline:
            try:
                if not messages.empty() and probe("healthz") == probe("readyz") == 200:
                    ready = json.loads(messages.get())
                    if not ready.get("ready") or ready.get("human_enabled") is not False:
                        fail("Backend gagal memverifikasi mode sintetis.")
                    if args.live_telemetry and ready.get("live_telemetry_enabled") is not True:
                        fail("Kandidat tidak mengonfirmasi bahwa telemetry Live aktif.")
                    if ready.get("push_configuration_error"):
                        print("PERINGATAN: FCM live gagal disiapkan; presensi tetap berjalan.", flush=True)
                    fields = {k: ready.get(k) for k in ("mode", "human_enabled", "android_lan_enabled",
                                                      "live_push_enabled", "push_configuration_error", "OTP_transport", "live_telemetry_enabled")}
                    ready_file.write_text(json.dumps(fields), encoding="utf-8")
                    print("Backend sintetis siap. HTTPS, SQLite, migrasi, dan CV worker terverifikasi.", flush=True)
                    print("FCM", "aktif (delivery belum diuji)" if fields["live_push_enabled"] else "offline", flush=True)
                    if lan_host:
                        print("LAN aktif pada https://" + (cfg.get("LANBind") or ""), flush=True)
                    if not args.no_public and not args.smoke:
                        if public_probe() == 200:
                            print("Endpoint publik", public_health.rsplit("/api", 1)[0], "aktif.", flush=True)
                        elif service_running():
                            print("Tunnel layanan cloudflared berjalan; route/DNS publik belum aktif "
                                  "atau backend belum terhubung.", flush=True)
                        elif tunnel_config.is_file():
                            tunnel = start_tunnel()
                            print("Endpoint publik", public_health.rsplit("/api", 1)[0],
                                  "aktif" if tunnel else "BELUM aktif (periksa cloudflared/DNS)", flush=True)
                        else:
                            print("Endpoint publik belum aktif (tidak ada service/config tunnel). LAN tetap tersedia.", flush=True)
                    print("Biarkan jendela ini terbuka. Tekan Ctrl+C atau jalankan STOP-BACKEND.cmd untuk berhenti.", flush=True)
                    break
            except OSError:
                pass
            time.sleep(0.25)
        else:
            fail("Startup gagal. Periksa CA/SAN, key-root, migrasi, dan CV worker. "
                 "Jangan menampilkan status siap secara manual.")
        if args.smoke:
            print("SMOKE_OK", flush=True)
        while not args.smoke and not stop_file.exists():
            if child.poll() is not None:
                fail("Backend berhenti sebelum permintaan shutdown.")
            if datetime.now(timezone.utc) >= datetime.fromisoformat(cfg["EndsAt"]):
                print("Cutoff scope tercapai; backend dihentikan.", flush=True)
                break
            time.sleep(0.5)
    finally:
        try:
            if tunnel and tunnel.poll() is None:
                tunnel.terminate()
                try:
                    tunnel.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    tunnel.kill()
        finally:
            if child and child.poll() is None:
                try:
                    with child.stdin:
                        child.stdin.write("stop\n")
                    child.wait(timeout=25)
                except subprocess.TimeoutExpired:
                    child.terminate()
                    child.wait(timeout=5)
                    fail("Backend melebihi waktu shutdown.")
                if child.returncode:
                    fail("Backend mengembalikan error saat shutdown.")
                print("Shutdown backend selesai", flush=True)
            if reader:
                reader.join(timeout=1)
            ready_file.unlink(missing_ok=True)
            control.unlink(missing_ok=True)
            stop_file.unlink(missing_ok=True)


class SerialPort:
    """COM port minimal melalui Win32; tidak menambah dependensi Python."""

    def __init__(self, device):
        if os.name != "nt":
            raise RuntimeError("COM hanya tersedia pada Windows")
        from ctypes import wintypes as w
        import ctypes

        class DCB(ctypes.Structure):
            _fields_ = [("length", w.DWORD), ("baud", w.DWORD), ("flags", w.DWORD),
                        ("reserved", w.WORD), ("xonlim", w.WORD), ("xofflim", w.WORD),
                        ("bytesize", w.BYTE), ("parity", w.BYTE), ("stopbits", w.BYTE),
                        ("xon", ctypes.c_char), ("xoff", ctypes.c_char), ("error", ctypes.c_char),
                        ("eof", ctypes.c_char), ("event", ctypes.c_char), ("reserved1", w.WORD)]

        class Timeouts(ctypes.Structure):
            _fields_ = [("interval", w.DWORD), ("readmult", w.DWORD), ("readconst", w.DWORD),
                        ("writemult", w.DWORD), ("writeconst", w.DWORD)]

        self.k = ctypes.WinDLL("kernel32", use_last_error=True)
        self.k.CreateFileW.argtypes = [w.LPCWSTR, w.DWORD, w.DWORD, ctypes.c_void_p, w.DWORD,
                                       w.DWORD, w.HANDLE]
        self.k.CreateFileW.restype = w.HANDLE
        self.k.CloseHandle.argtypes = [w.HANDLE]
        self.k.GetCommState.argtypes = [w.HANDLE, ctypes.POINTER(DCB)]
        self.k.SetCommState.argtypes = [w.HANDLE, ctypes.POINTER(DCB)]
        self.k.SetCommTimeouts.argtypes = [w.HANDLE, ctypes.POINTER(Timeouts)]
        for name in ("ReadFile", "WriteFile"):
            function = getattr(self.k, name)
            function.argtypes = [w.HANDLE, ctypes.c_void_p, w.DWORD, ctypes.POINTER(w.DWORD),
                                 ctypes.c_void_p]
            function.restype = w.BOOL
        self.handle = self.k.CreateFileW("\\\\.\\" + device, 0xC0000000, 0, None, 3, 0, None)
        if self.handle == ctypes.c_void_p(-1).value:
            self.handle = None
            raise RuntimeError(f"{device} tidak dapat dibuka. Tutup Camera Lab atau konsol serial lain.")
        try:
            dcb = DCB()
            dcb.length = ctypes.sizeof(DCB)
            if not self.k.GetCommState(self.handle, ctypes.byref(dcb)):
                raise RuntimeError("Konfigurasi port gagal.")
            dcb.baud = 115200
            dcb.flags = 1
            dcb.bytesize = 8
            dcb.parity = 0
            dcb.stopbits = 0
            if not self.k.SetCommState(self.handle, ctypes.byref(dcb)):
                raise RuntimeError("Konfigurasi port gagal.")
            if not self.k.SetCommTimeouts(self.handle, ctypes.byref(Timeouts(0xFFFFFFFF, 0, 200, 0, 2000))):
                raise RuntimeError("Konfigurasi timeout port gagal.")
        except Exception:
            self.close()
            raise

    def read(self, count):
        from ctypes import wintypes as w
        import ctypes
        buffer = ctypes.create_string_buffer(count)
        got = w.DWORD()
        if not self.k.ReadFile(self.handle, buffer, count, ctypes.byref(got), None):
            return b""
        return buffer.raw[:got.value]

    def write(self, payload):
        from ctypes import wintypes as w
        import ctypes
        count = w.DWORD()
        buffer = ctypes.create_string_buffer(payload)
        if not self.k.WriteFile(self.handle, buffer, len(payload), ctypes.byref(count), None):
            raise RuntimeError("Penulisan serial gagal.")
        if count.value != len(payload):
            raise RuntimeError("Penulisan serial tidak lengkap.")

    def close(self):
        if self.handle is not None:
            self.k.CloseHandle(self.handle)
            self.handle = None


def esp32(args):
    port = SerialPort(args.port)
    try:
        port.write(b"\nstatus\n")
        deadline = time.monotonic() + 8
        buffer = b""
        while time.monotonic() < deadline:
            chunk = port.read(256)
            if chunk:
                buffer += chunk
                while b"\n" in buffer:
                    line, buffer = buffer.split(b"\n", 1)
                    text = line.decode("ascii", "replace").strip()
                    if text.startswith("STATUS "):
                        print(text)
                        print("ESP32 merespons pada", args.port)
                        return
                    if text:
                        print(text)
            time.sleep(0.05)
        fail("Tidak ada balasan STATUS dari ESP32. Periksa kabel USB, tombol reset, dan port COM.")
    finally:
        port.close()


def approval_target(private):
    rows = db_query(private, "SELECT id FROM attendance_sessions WHERE status='open' ORDER BY opens_at DESC LIMIT 1")
    if rows:
        return "ATTENDANCE", rows[0][0]
    rows = db_query(private, """SELECT s.id FROM session_tokens s JOIN users u ON u.id=s.user_id
                                WHERE s.revoked_at IS NULL AND u.role='mahasiswa' AND u.status='active'
                                ORDER BY s.created_at DESC LIMIT 1""")
    if rows:
        return "ENROLLMENT", rows[0][0]
    return None, None


def approve(args):
    """Dialog persetujuan satu frame sintetis. Hanya menulis berkas protokol."""
    import tkinter as tk
    from tkinter import ttk

    private, scope = active_runtime()
    if scope["Mode"] != "OFFLINE_SCOPED_FIXTURE" or scope["HumanEnabled"] or scope["OwnerApproved"]:
        fail("Dialog ini hanya untuk scope sintetis.")
    directory = private / "approval"
    if not directory.is_dir():
        fail("Direktori approval tidak tersedia.")
    root = tk.Tk()
    fixture_choice = tk.StringVar(value="Otomatis")
    root.title("FaceLink | Persetujuan satu frame sintetis")
    root.geometry("760x320")
    root.attributes("-topmost", True)
    info = tk.Label(root, justify="left", anchor="w",
                    text="Pastikan kamera hanya menghadap objek uji. Tombol Setujui aktif hanya saat hash aktual tampil.")
    info.pack(fill="x", padx=12, pady=(10, 4))
    mode_frame = tk.Frame(root)
    mode_frame.pack(fill="x", padx=12)
    ttk.Label(mode_frame, text="Mode:").pack(side="left")
    for value in ("Otomatis", "Presensi", "Enrollment"):
        ttk.Radiobutton(mode_frame, text=value, value=value, variable=fixture_choice).pack(side="left", padx=6)
    view = tk.Text(root, height=7, wrap="word", state="disabled")
    view.pack(fill="both", expand=True, padx=12, pady=8)
    buttons = tk.Frame(root)
    buttons.pack(fill="x", padx=12, pady=(0, 10))
    approve_button = tk.Button(buttons, text="Setujui hash yang tampil", state="disabled")
    approve_button.pack(side="right")
    phase_label = ttk.Label(buttons, text="")
    phase_label.pack(side="left")

    state = {"displayed": None, "published": False, "armed_for": None, "arm_time": 0.0}

    def write_text(text):
        view.configure(state="normal")
        view.delete("1.0", "end")
        view.insert("1.0", text)
        view.configure(state="disabled")

    def write_atomic(name, text):
        temporary = directory / "owner.tmp"
        temporary.write_text(text, encoding="utf-8")
        os.replace(temporary, directory / name)

    def files():
        return {name for name in ("arm.json", "pending.json", "pending.tmp", "approved.json")
                if (directory / name).exists()}

    def arm():
        phase, session = approval_target(private)
        if not session:
            return None
        from datetime import timedelta
        record = {"Phase": phase, "Scope": scope["PilotID"], "Device": scope["DeviceID"],
                  "Session": session, "Fixture": "A",
                  "ExpiresAt": (datetime.now(timezone.utc) + timedelta(seconds=50)).isoformat()}
        write_atomic("arm.json", json.dumps(record, separators=(",", ":")))
        state["armed_for"] = (phase, session)
        state["arm_time"] = time.monotonic()
        return phase

    def tick():
        try:
            present = files()
            if "pending.json" in present:
                raw = (directory / "pending.json").read_text(encoding="utf-8")
                record = json.loads(raw)
                expires = datetime.fromisoformat(record["ExpiresAt"].replace("Z", "+00:00"))
                if expires > datetime.now(timezone.utc):
                    if state["displayed"] != raw:
                        state["displayed"] = raw
                        phase_label.configure(text=f"Fase {record['Phase']}, target {record['Fixture']}")
                        write_text("Target: " + str(record.get("Fixture")) +
                                   "\nSHA256 frame: " + str(record.get("RawSHA256")) +
                                   "\nSHA256 kanonis: " + str(record.get("CanonicalSHA256")) +
                                   "\nBatas UTC: " + str(record.get("ExpiresAt")) +
                                   "\n\nTekan Setujui hanya bila objek pada frame benar.")
                        approve_button.configure(state="normal")
                        root.bell()
            else:
                if state["displayed"] is not None or approve_button["state"] == "normal":
                    approve_button.configure(state="disabled")
                    state["displayed"] = None
                    phase_label.configure(text="Menunggu frame berikutnya")
                    write_text("Belum ada frame baru. Ambil satu capture dari ESP32/aplikasi.")
            needs_arm = not present or (present == {"arm.json"} and
                                        time.monotonic() - state["arm_time"] > 40)
            if needs_arm:
                choice = fixture_choice.get()
                phase, session = approval_target(private)
                wanted = {"Otomatis": None, "Presensi": "ATTENDANCE", "Enrollment": "ENROLLMENT"}[choice]
                if session and (wanted is None or phase == wanted):
                    armed = arm()
                    if armed:
                        phase_label.configure(text=f"Siap: {armed}. Silakan capture satu frame.")
                        write_text("Persetujuan disiapkan untuk satu frame. "
                                   "Lakukan capture sekarang; jendela review sekitar 8-11 detik.")
        except (OSError, ValueError, KeyError):
            pass
        root.after(250, tick)

    def on_approve():
        try:
            raw = (directory / "pending.json").read_text(encoding="utf-8")
            if state["displayed"] != raw:
                raise ValueError("frame berubah")
            write_atomic("approved.json", raw)
            state["published"] = True
            view.insert("end", "\n\nPersetujuan dikirim. Hasil diproses backend.")
        except (OSError, ValueError):
            write_text("Frame kedaluwarsa atau berubah. Ulangi capture.")
        approve_button.configure(state="disabled")
        state["displayed"] = None

    approve_button.configure(command=on_approve)
    root.after(300, tick)
    if args.auto_close:
        root.after(args.auto_close * 1000, root.destroy)
    root.mainloop()


def backup_check():
    private, scope = active_runtime()
    script = project / "tools/owner-operations/inspect-backup-vss.ps1"
    done = subprocess.run([str(powershell), "-NoProfile", "-File", str(script),
                           "-Runtime", str(private)], capture_output=True, text=True)
    if done.returncode:
        message = (done.stderr.strip() or done.stdout.strip()).splitlines()
        print(message[0] if message else "Pemeriksaan backup gagal.")
        print("Pemeriksaan ini hanya membaca. Jalankan di PowerShell elevasi:")
        print(f'powershell -File "{script}" -Runtime "{private}"')
        return
    print(done.stdout.strip())
    print("Simpan hasil di backup-vss-inventory.json. Kesiapan human tetap dinilai Owner.")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["start", "stop", "status", "esp32", "approve", "backup-check"])
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--esp-peer")
    parser.add_argument("--no-lan", action="store_true", help="loopback saja (diagnostik)")
    parser.add_argument("--offline-otp", action="store_true", help="outbox lokal, bukan email nyata")
    parser.add_argument("--no-push", action="store_true", help="matikan FCM live")
    parser.add_argument("--no-public", action="store_true", help="jangan jalankan tunnel publik")
    parser.add_argument("--live-telemetry", action="store_true", help="pilih binary Live yang dipatok; origin produksi tetap")
    parser.add_argument("--assets-from", type=Path, help="baca aset terverifikasi dan migrasi dari checkout FaceLink yang ada")
    parser.add_argument("--port", default="COM4")
    parser.add_argument("--auto-close", type=int, default=0)
    args = parser.parse_args()
    if args.action != "start" and (args.live_telemetry or args.assets_from):
        parser.error("--live-telemetry dan --assets-from hanya berlaku untuk start")
    if args.action == "start":
        start(args)
    elif args.action == "stop":
        private, _ = active_runtime()
        if (private / "owner-operation.lock").is_file():
            (private / "owner-operation.stop").touch()
            print("Shutdown diminta. Periksa CHECK-STATUS.cmd setelah jendela START selesai.")
        else:
            print("Tidak ada backend milik launcher yang sedang berjalan.")
    elif args.action == "status":
        status()
    elif args.action == "esp32":
        esp32(args)
    elif args.action == "approve":
        approve(args)
    else:
        backup_check()


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, RuntimeError, sqlite3.Error) as error:
        print(f"FaceLink: {error}", file=sys.stderr)
        sys.exit(1)
