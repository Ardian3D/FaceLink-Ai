"""Tulis satu image ke APP0 dengan dua backup, readback, dan batas partisi.

Hanya APP0 (0x10000-0x150000). Tidak menulis bootloader, partition table,
APP1, NVS, otadata, eFuse, atau filesystem. Memerlukan pengguna hadir karena
board harus tersambung dan identitas chip diverifikasi langsung.
"""
from pathlib import Path
import argparse
import contextlib
import hashlib
import io
import json
import os
import sys

APP0_START = 0x10000
APP0_CAPACITY = 0x140000
PSRAM_MIB = 8


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def fail(message):
    print(f"FLASH DITOLAK: {message}", file=sys.stderr)
    sys.exit(1)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--image", required=True)
    parser.add_argument("--expected-sha256", required=True)
    parser.add_argument("--rollback-sha256", required=True)
    parser.add_argument("--private", required=True)
    parser.add_argument("--port", default="COM4")
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args()

    image = Path(args.image)
    if not image.is_file():
        fail(f"image tidak ditemukan: {image}")
    payload = image.read_bytes()
    if sha256(payload) != args.expected_sha256:
        fail("hash image tidak cocok dengan manifest")
    if len(payload) > APP0_CAPACITY:
        fail(f"image {len(payload)} byte melebihi kapasitas APP0 {APP0_CAPACITY}")
    sectors = (len(payload) + 4095) // 4096
    end = APP0_START + sectors * 4096
    if end > APP0_START + APP0_CAPACITY:
        fail("rentang sektor melewati APP0")
    private = Path(args.private)
    if not private.is_dir() or any(private.iterdir()):
        fail("direktori privat backup harus ada dan kosong")
    print(json.dumps({"image": str(image), "bytes": len(payload), "sha256": args.expected_sha256,
                      "app0_start": hex(APP0_START), "write_end_exclusive": hex(end),
                      "capacity": hex(APP0_CAPACITY)}))
    if args.dry_run:
        print("DRY_RUN_OK")
        return

    import esptool
    from esptool.targets.esp32s3 import ESP32S3ROM
    if esptool.__version__ != "4.14.0":
        fail(f"esptool {esptool.__version__} tidak didukung; pasang 4.14.0")

    loader = None
    result = {"port": args.port, "baud": 460800, "write_attempted": False, "pass": False,
              "image_sha256": args.expected_sha256, "rollback_sha256": args.rollback_sha256}
    try:
        with contextlib.redirect_stdout(io.StringIO()):
            loader = ESP32S3ROM(args.port, 115200, trace_enabled=False)
            loader.connect("default_reset", 1)
            security = loader.get_security_info()
        if security["chip_id"] != 9 or security["flags"] != 0:
            fail("chip bukan ESP32-S3 tanpa Secure Boot/Flash Encryption")
        result["security_flags"] = security["flags"]

        def backup(name):
            data = loader.read_flash(APP0_START, APP0_CAPACITY)
            if len(data) != APP0_CAPACITY:
                fail("backup APP0 tidak lengkap")
            path = private / name
            with path.open("xb") as handle:
                handle.write(data)
                handle.flush()
                os.fsync(handle.fileno())
            if sha256(path.read_bytes()) != sha256(data):
                fail("backup APP0 tidak identik setelah ditulis")
            return data

        first = backup("app0-backup-1.bin")
        second = backup("app0-backup-2.bin")
        if first != second:
            fail("dua backup APP0 tidak identik")
        if sha256(first) != args.rollback_sha256:
            fail("APP0 saat ini bukan image rollback yang diharapkan")
        result["backup_sha256"] = sha256(first)
        result["backup_pair_identical"] = True

        loader.flash_set_parameters(460800)
        result["write_attempted"] = True
        loader.flash_begin(len(payload), APP0_START)
        for offset in range(0, len(payload), 0x4000):
            loader.flash_block(APP0_START + offset, payload[offset:offset + 0x4000])
        loader.flash_finish(reboot=False)
        readback = loader.read_flash(APP0_START, sectors * 4096)
        if readback[:len(payload)] != payload:
            fail("readback tidak identik dengan image")
        tail = loader.read_flash(end, APP0_CAPACITY - sectors * 4096)
        if tail != first[len(payload):]:
            fail("tail APP0 berubah di luar image")
        result["readback_sha256"] = sha256(readback[:len(payload)])
        result["app0_tail_unchanged"] = True
        loader.hard_reset()
        result["pass"] = True
    finally:
        if loader is not None:
            with contextlib.suppress(Exception):
                loader.close()
    (private / "app0-flash-result.json").write_text(json.dumps(result, indent=2), encoding="utf-8")
    print(json.dumps(result))
    print("APP0_FLASH_OK" if result["pass"] else "APP0_FLASH_FAILED")


if __name__ == "__main__":
    main()
