# Manual UAT Owner — FaceLink AI

Versi dokumen: 8 Desember 2026. Human mode **OFF**. Semua langkah dijalankan sendiri oleh Owner; hasil dicatat apa adanya. Jangan menandai PASS sebelum langkah benar-benar diamati.

## Persiapan

- [ ] Laptop tersambung Wi-Fi **Meong** (IP laptop `10.134.233.103`).
- [ ] Dua HP dengan APK v113 terpasang (`artifacts/release/v113`).
- [ ] ESP32 tersambung ke COM4 dengan kabel data.
- [ ] `START-BACKEND.cmd` berjalan di jendela 1.
- [ ] `CHECK-STATUS.cmd` menunjukkan `health=200 readiness=200`.

## Langkah dan hasil

| # | Langkah | Hasil yang diharapkan | Hasil aktual |
|---|---|---|---|
| 1 | `BUAT-PROFIL-ENDPOINT.cmd` | file profil dibuat, berlaku ±10 menit | |
| 2 | HP 1: Atur server HTTPS → tempel profil → Gunakan server → buka ulang | alamat `https://10.134.233.103:8844` tampil dan login terbuka | |
| 3 | HP 2: ulangi langkah 2 | sama | |
| 4 | Login Mahasiswa via OTP (kode dari `CHECK-STATUS.cmd`) | dashboard Mahasiswa terbuka | |
| 5 | Buka enrollment, baca notice, beri consent | consent tercatat; tombol capture aktif | |
| 6 | Jalankan `SETUJUI-FRAME.cmd`, capture (fixture atau wajah sesuai scope) | dialog menampilkan SHA-256, persetujuan diterima, pengajuan PENDING | |
| 7 | Login Admin, buka pengajuan, setujui | status ACTIVE, template siap | |
| 8 | Login Dosen, buka sesi kelas | sesi `open`, ESP32 dapat scan | |
| 9 | Provisioning/arm ESP32 (`provision-esp32.py --arm`), capture wajah | presensi tercatat satu kali | |
| 10 | Login Mahasiswa, periksa riwayat | presensi tampil | |
| 11 | Login Dosen/Admin, periksa rekap | rekap sesuai | |
| 12 | Uji duplikat: capture lagi pada sesi sama | ditolak sebagai duplikat, tidak ada record ganda | |
| 13 | Push: HP Mahasiswa dan Dosen | notifikasi native diterima (bila `--live-push`) | |
| 14 | Tutup sesi dari UI Dosen | status sesi `closed`, ESP32 standby | |
| 15 | `STOP-BACKEND.cmd` | shutdown rapi; status “tidak merespons” | |

## Bukti yang dikumpulkan

- Tangkapan layar riwayat/rekap (tanpa menampilkan data biometrik mentah).
- Kode penolakan bila ada (`NO_FACE`, `NO_MATCH`, `PHYSICAL_FRAME_NOT_APPROVED`, dll.).
- Baris `STATUS`/`SCAN_*` dari `SETUP-ESP32.cmd` bila relevan.
- Catatan waktu UTC tiap langkah.

## Batasan yang diketahui

- Ambang tetap 0,60; jangan diubah untuk memaksa hasil.
- Kacamata, sudut, dan pencahayaan memengaruhi hasil; kegagalan bukan bukti spoofing.
- `NO_FACE`/`LOW_QUALITY` berarti framing/objek, bukan izin mengubah threshold.
- Push memerlukan `--live-push`, `--android-peer` kedua HP, dan kredensial FCM privat.
- Scope demo memiliki cutoff; backend menolak start setelah batas. Sesi baru = `PROVISION-SCOPE.cmd` + enrollment ulang.

## Setelah UAT

1. Simpan hasil tiap baris dan bukti.
2. Tutup sesi, hentikan backend, pastikan ESP32 standby (`scan stop`, `logout`).
3. Untuk human pilot: withdrawal/revoke, purge sesuai `DeleteBy`, verifikasi snapshot, dan catat bukti.
