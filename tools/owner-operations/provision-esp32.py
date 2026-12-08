"""Provisioning ESP32 lewat serial RAM-only untuk scope aktif.

Kredensial Wi-Fi dibaca dari argumen/getpass dan tidak ditulis ke disk atau log.
Frame provisioning memakai format firmware FLCFG01. Tidak ada token yang dicetak.
"""
from datetime import datetime, timezone
import argparse
import getpass
import hashlib
import json
import os
from pathlib import Path
import struct
import sys
import time
import zlib

project = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(project / "tools/owner-operations"))
from operate import SerialPort, active_runtime  # noqa: E402


def fail(message):
    print(f"PROVISION GAGAL: {message}", file=sys.stderr)
    sys.exit(1)


class Serial:
    def __init__(self, port):
        self.port = port
        self.buffer = bytearray()

    def command(self, data, prefix, timeout=7, newline=True):
        self.port.write(data + (b"\n" if newline else b""))
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            self.buffer.extend(self.port.read(256))
            if len(self.buffer) > 8192:
                raise RuntimeError("buffer serial melebihi batas")
            while b"\n" in self.buffer:
                limit = self.buffer.index(10)
                line = bytes(self.buffer[:limit]).strip()
                del self.buffer[:limit + 1]
                if line.startswith(prefix):
                    return line
                if line.startswith((b"ERR ", b"SECURITY_BLOCKED")):
                    raise RuntimeError(line.decode("ascii", "replace"))
        raise RuntimeError(f"timeout menunggu {prefix!r}")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--ssid", required=True)
    parser.add_argument("--port", default="COM4")
    parser.add_argument("--prefix", type=int, default=24)
    parser.add_argument("--ttl", type=int, default=360, help="detik; firmware membatasi 60-600")
    parser.add_argument("--arm", action="store_true", help="arm scope RAM setelah provisioning")
    parser.add_argument("--password-stdin", action="store_true")
    args = parser.parse_args()
    if not 60 <= args.ttl <= 600:
        fail("TTL harus 60-600 detik")
    private, scope = active_runtime()
    device = json.loads((private / "fixture-private.json").read_text(encoding="utf-8"))["device"]
    if device["id"] != scope["DeviceID"]:
        fail("device pada scope dan fixture-private tidak sama")
    bind = scope.get("LANBind") or ""
    if ":" not in bind:
        fail("scope tidak memiliki LANBind")
    host_ip, _ = bind.rsplit(":", 1)
    if args.password_stdin:
        password = sys.stdin.readline(256).rstrip("\r\n")
    else:
        password = getpass.getpass("Kata sandi Wi-Fi (tidak disimpan): ")
    if not password:
        fail("kata sandi kosong")
    origin = f"https://{bind}"

    port = SerialPort(args.port)
    serial = Serial(port)
    try:
        for _ in range(8):
            serial.buffer.extend(port.read(256))
        status = serial.command(b"\nstatus", b"STATUS ")
        if b"pilot_scope_armed=0" not in status:
            fail("scope sudah armed; jalankan 'scan stop' atau reset board lebih dulu")
        serial.command(f"time {int(time.time())}".encode(), b"UTC_SET_BY_OPERATOR")
        values = [args.ssid.encode(), password.encode(), origin.encode(),
                  device["id"].encode(), device["device_token"].encode(),
                  struct.pack("<I", args.ttl)]
        payload = bytearray()
        for index, value in enumerate(values, 1):
            payload.extend(struct.pack("<BH", index, len(value)) + value)
        del password, values
        serial.command(b"provision begin", b"PROVISION_WINDOW ")
        frame = b"FLCFG01\n" + struct.pack("<II", len(payload), zlib.crc32(payload) & 0xFFFFFFFF) + payload
        serial.command(frame, b"PROVISIONED_RAM;", newline=False)
        payload[:] = bytes(len(payload))
        del frame
        wifi = serial.command(b"wifi-check", b"TRANSPORT_WIFI ", 18)
        print(wifi.decode("ascii", "replace"))
        if args.arm:
            notice = hashlib.sha256(scope["NoticeText"].encode("utf-8")).hexdigest()
            expiry = int(datetime.now(timezone.utc).timestamp() * 1000) + 600_000
            command = f"pilot {scope['PilotID']} {notice} {scope['Mode']} {expiry}".encode()
            armed = serial.command(command, b"PILOT_SCOPE_RAM_ARMED")
            print(armed.decode("ascii", "replace"))
        print("PROVISIONING_SELESAI")
    finally:
        port.close()


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError) as error:
        fail(str(error))
