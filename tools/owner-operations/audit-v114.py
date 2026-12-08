"""Audit kandidat APK v114 dengan endpoint permanen. Tanpa signing atau perangkat."""
from pathlib import Path
import hashlib
import json
import os
import re
import subprocess
import sys
import zipfile

PERMANENT = "https://api.facelink.online"
FORBIDDEN_UI = ["Atur server HTTPS", "Tempel profil bertanda tangan", "Profil server tidak sah"]
PACKAGE = "ai.facelink.app"
VERSION_CODE = sys.argv[2] if len(sys.argv) > 2 else "114"


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    apk = Path(sys.argv[1]).resolve()
    if not apk.is_file():
        raise SystemExit("APK tidak ditemukan")
    tools = Path(os.environ["LOCALAPPDATA"]) / "Android/Sdk/build-tools/37.0.0"
    aapt = tools / "aapt.exe"
    badging = subprocess.check_output([str(aapt), "dump", "badging", str(apk)], encoding="utf-8", errors="replace")
    assert f"package: name='{PACKAGE}'" in badging, "package mismatch"
    assert f"versionCode='{VERSION_CODE}'" in badging, "versionCode mismatch"
    assert f"versionName='{sys.argv[3] if len(sys.argv) > 3 else '1.0.0-rc.15'}'" in badging, "versionName mismatch"
    code_line = next((line for line in badging.splitlines() if line.startswith("native-code:")), "")
    assert code_line.strip() == "native-code: 'arm64-v8a'", f"ABI harus arm64-v8a saja: {code_line}"
    assert "application-debuggable" not in badging, "debuggable APK"

    manifest = subprocess.check_output([str(aapt), "dump", "xmltree", str(apk), "AndroidManifest.xml"],
                                       encoding="utf-8", errors="replace")
    assert "EndpointProvisionActivity" not in manifest, "endpoint activity masih terdaftar"
    assert "IMPORT_ENDPOINT" not in manifest, "endpoint intent masih terdaftar"

    with zipfile.ZipFile(apk) as archive:
        bundle = archive.read("assets/index.android.bundle").decode("utf-8", "replace")
    assert PERMANENT in bundle, "bundle tidak memuat endpoint permanen"
    present_ui = [item for item in FORBIDDEN_UI if item in bundle]
    assert not present_ui, f"UI konfigurasi server masih ada: {present_ui}"
    assert "192.168.1.5" not in bundle, "endpoint uji lama masih tertanam"

    scan_script = Path(__file__).resolve().parents[2] / "artifacts/demo-runtimes/FLFINALDEPLOY01-20261125/scripts/scan-public-apk.py"
    scan = None
    if scan_script.is_file():
        scan = json.loads(subprocess.check_output([sys.executable, str(scan_script), str(apk)], text=True))
        if scan.get("private_key_or_service_account_patterns", 0):
            raise SystemExit("pola material privat ditemukan")

    result = {
        "path": str(apk),
        "sha256": sha(apk),
        "bytes": apk.stat().st_size,
        "package": PACKAGE,
        "versionCode": int(VERSION_CODE),
        "versionName": sys.argv[3] if len(sys.argv) > 3 else "1.0.0-rc.15",
        "abi": "arm64-v8a",
        "permanent_endpoint": PERMANENT,
        "endpoint_setup_ui": "removed",
        "old_endpoint_literal": "absent",
        "scan": scan,
    }
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
