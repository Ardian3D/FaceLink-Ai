# FaceLink AI — Panduan Owner

Status terverifikasi: **8 Desember 2026, 13.15 WIB**. Satu kelas, satu terminal, demo sintetis. Human mode **OFF**. UAT Owner: login OTP nyata dengan `<email-akun-terdaftar>` **LULUS** (request HP tercatat, email diterima, dashboard terbuka setelah roster ditautkan); langkah presensi fisik belum dijalankan. Semua angka di dokumen ini berasal dari pemeriksaan file dan uji yang benar-benar dijalankan hari ini.

## 1. Ringkasan status

| Komponen | Status | Bukti |
|---|---|---|
| Backend staging (sintetis) | **SIAP** | `START-BACKEND.cmd` → health 200/readiness 200; binary `d2db69bd…` dengan access log tersanitasi |
| Scope aktif | `DEPLOY03-20261208-OWNER28` | provisioning resmi + checkpoint terikat, cutoff 2026-12-09 07:51 WIB |
| Launcher | Mandiri di proyek ini | Python, model, engine, migrasi, dan binary tidak lagi bergantung pada `facelink-ai-fast02` |
| APK | v115 `1.0.0-rc.16` ARM64 | endpoint permanen + fallback DNS; SHA-256 `96579d57…` |
| Firmware terpasang | APP0 `df565ca7…` (sintetis) | readback identik, dua backup identik |
| Firmware human-capable | **Dibangun** `e0a840ed…` (929.440 B); belum di-flash | Board belum tersambung; lihat §4a |
| Backup/VSS exclusion | **BELUM TERBUKTI** | 3 shadow copy + 1 restore point pada volume C: |
| Human pilot | **OFF** (8/11 cek siap) | `prepare-human-pilot.py`; 3 blocker: VSS, flash, dua HP |

## 2. Menjalankan backend

1. `START-BACKEND.cmd` — backend HTTPS loopback `127.0.0.1:8846`, data privat di `%LOCALAPPDATA%\FaceLinkAI`. Biarkan jendelanya terbuka.
2. `CHECK-STATUS.cmd` — menampilkan health/readiness, mode scope, cutoff, sesi, template ACTIVE, presensi, ESP32 terakhir terlihat, status FCM, endpoint publik, dan isi folder approval. Kode OTP **tidak** ditampilkan; kode dikirim ke email akun. Log request tersanitasi ada di `%LOCALAPPDATA%\FaceLinkAI\DemoRuntime\<scope>\data\http-access.log`.
3. `STOP-BACKEND.cmd` — shutdown rapi. Tunggu pesan “Shutdown backend selesai”, lalu periksa status lagi.

Mode operasional (default, tanpa argumen):

```text
START-BACKEND.cmd
```

- HTTPS LAN aktif otomatis pada `https://<LANBind scope>:8844` selama laptop memiliki IP tersebut (Wi-Fi Meong). Bila IP belum ada, backend tetap berjalan loopback dan mencetak peringatan jelas.
- **Tidak ada pendaftaran IP per HP.** Semua perangkat Android di subnet LAN yang sama diterima setelah TLS dan login; firewall tetap tanggung jawab operator.
- **OTP email nyata** aktif otomatis (Resend, kredensial DPAPI privat). Tidak ada fallback diam-diam ke outbox lokal.
- **FCM live** aktif otomatis bila kredensial privat tersedia; notifikasi ditargetkan berdasarkan identitas/role/sesi, bukan daftar perangkat.
- **Endpoint publik** `https://api.facelink.online` menyala otomatis bila tunnel Cloudflare sudah dikonfigurasi (lihat `docs/PERMANENT-ENDPOINT.md`); tanpa konfigurasi, backend tetap LAN/loopback dan status publik dilaporkan belum aktif.
- Opsi diagnostik: `--no-lan`, `--no-push`, `--offline-otp`, `--smoke`. `--esp-peer <IP>` hanya untuk trace diagnostik.

Scope berlaku sampai **2026-12-09 07:51 WIB**. Setelah cutoff backend menolak start (dirancang fail-closed). Jangan mengubah cutoff atau checkpoint; untuk sesi berikutnya jalankan:

```text
PROVISION-SCOPE.cmd DEPLOY03-YYYYMMDD-NAMA
```

Perintah itu memakai jalur resmi: akun/kelas/device dibuat alat bootstrap, akun diaktivasi lewat alur OTP resmi, scope ditulis, ACL dikunci ke pengguna Windows aktif, lalu checkpoint diinisialisasi. Runtime baru berarti enrollment wajib diulang.

Akun operasional pada scope aktif (dibuat dengan metode domain resmi, bukan SQL langsung):

| Email | Role | Status | Keterangan |
|---|---|---|---|
| `<email-akun-terdaftar>` | mahasiswa | **active** | tertaut peserta `MHS-PILOT`, anggota kelas `IF-PILOT` |
| `<email-akun-terdaftar>` | dosen | invited | aktif otomatis saat login OTP pertama |
| `<email-akun-terdaftar>` | admin | invited | aktif otomatis saat login OTP pertama |

Setelah scope baru dibuat, akun harus di-provisioning ulang. **Hentikan backend dulu**, lalu jalankan (PowerShell). Isi variabel email secara lokal dari akun yang sudah diotorisasi, tanpa mencatat nilainya di repository:

```text
$R = "$env:LOCALAPPDATA\FaceLinkAI\DemoRuntime\<NAMA-SCOPE>"
& "$env:LOCALAPPDATA\FaceLinkAI\Backend\account-provision.exe" -run-root $R -actor-email $env:FACELINK_ADMIN_EMAIL `
  -mahasiswa-email $env:FACELINK_STUDENT_EMAIL -mahasiswa-name "Pemilik FaceLink" `
  -dosen-email $env:FACELINK_LECTURER_EMAIL -dosen-name "Dosen FaceLink" `
  -admin-email $env:FACELINK_EXTRA_ADMIN_EMAIL -admin-name "Admin FaceLink" `
  -class-code IF-PILOT -class-title "Kelas Pilot FaceLink" `
  -external-code MHS-PILOT -identity-ref NIM-PILOT
```

Jalankan ulang perintah yang sama dengan `-link` setelah pemilik akun mahasiswa menyelesaikan login OTP pertama (akun menjadi `active`; tautan peserta/kelas hanya boleh dibuat untuk akun aktif). Sumber alat: `tools/owner-operations/backend-source/cmd/account-provision`. Backend harus berhenti selama alat ini berjalan karena checkpoint scope dipegang satu proses.

## 3. Persetujuan satu frame (khusus scope sintetis)

Firmware tidak mengirim JPEG apa pun tanpa persetujuan hash per frame.

1. Buka `SETUJUI-FRAME.cmd` (dialog `FaceLink | Persetujuan satu frame sintetis`).
2. Dialog menyiapkan arm otomatis untuk **presensi** bila ada sesi terbuka, atau **enrollment** bila ada login Mahasiswa. Mode bisa dipilih manual.
3. Lakukan satu capture. Dalam 8–11 detik dialog menampilkan SHA-256 frame. Periksa objeknya, lalu tekan **Setujui hash yang tampil**.
4. Hash yang tampil harus sama dengan frame aktual; jika dialog menutup atau kedaluwarsa, ulangi capture. Persetujuan lama tidak dipakai ulang.

## 4. ESP32

* `SETUP-ESP32.cmd` membuka COM4 melalui Win32 (tanpa pyserial) dan menampilkan baris `STATUS …` (`synthetic_only`, `pilot_scope_armed`, `mode`, `security_ready`, `configured`, `provisioning`, `camera_idle`).
* Jika COM4 sibuk: tutup Camera Lab/konsol serial. Port lain: `SETUP-ESP32.cmd --port COM5`.
* Provisioning LAN + arm scope RAM (kredensial hanya di RAM, clock UTC, expiry ≤ 10 menit):

```text
services\face-engine\.venv\Scripts\python.exe tools\owner-operations\provision-esp32.py ^
  --ssid Meong --arm
```

  Kata sandi Wi-Fi diminta interaktif dan tidak disimpan. Script menolak bila board belum idle, scope sudah armed, atau device pada scope tidak cocok. Untuk mematikan arm: kirim `scan stop` lewat konsol serial.
* Provisioning hanya membutuhkan scope + record device aktif; capture presensi tetap membutuhkan sesi kelas terbuka dan dialog persetujuan.
* Installed APP0: `df565ca7651d432f401fe4979c11c9eaac101f0a30a5b1cd79a90474fcfe2cb0` (929.392 byte, APP0 0x10000–0xF2E6F). Dua backup APP0 identik tersedia; jangan menulis APP1, bootloader, partition table, NVS, otadata, atau eFuse.

### 4a. Menulis firmware human-capable (APP0 saja)

Dua hash pernah dilaporkan (`e0a840ed…` dan `0b4b844c…`). Keduanya berasal dari source, konfigurasi, dan toolchain yang sama; perbandingan strings membuktikan perbedaan hanya pada jam kompilasi yang tertanam. Kandidat flash ditetapkan **`e0a840ed…`** karena file dan manifestnya dipertahankan; rebuild di `C:\fl-idf555\ws` menghasilkan hash lain (`0b4b84…`, `e4a0e4…`) untuk alasan yang sama. Manifest lengkap: `tools/owner-operations/firmware-human/MANIFEST.json`.

Image: `%LOCALAPPDATA%\FaceLinkAI\Firmware\FaceLink-ESP32S3-Human-20261208.bin`
SHA-256 `e0a840edd0213a3c5086bdedb82c85467e0cc03ac8e8d390dde8b9a2c97ba924`, 929.440 byte, rentang tulis `0x10000–0xF3000`. Sumber: `C:\fl-idf555\ws\src` (base firmware terverifikasi + `human-scope.patch`), ESP-IDF v5.5.5, GCC 14.2.0. Manifest: `tools/owner-operations/firmware-human/MANIFEST.json`.

```text
C:\fl-idf555\python-env\flash\Scripts\python.exe tools\owner-operations\flash-app0.py ^
  --image "%LOCALAPPDATA%\FaceLinkAI\Firmware\FaceLink-ESP32S3-Human-20261208.bin" ^
  --expected-sha256 e0a840edd0213a3c5086bdedb82c85467e0cc03ac8e8d390dde8b9a2c97ba924 ^
  --rollback-sha256 df565ca7651d432f401fe4979c11c9eaac101f0a30a5b1cd79a90474fcfe2cb0 ^
  --private "%LOCALAPPDATA%\FaceLinkAI\Firmware\backup-20261208" --port COM4
```

Alat menolak bila chip bukan ESP32-S3 tanpa Secure Boot/Flash Encryption, dua backup APP0 tidak identik, APP0 saat ini bukan `df565ca7…`, readback berbeda, atau tail berubah. Buat folder `backup-20261208` kosong lebih dulu. Jangan menulis APP1, bootloader, partition table, NVS, otadata, SPIFFS, atau eFuse; jangan full erase. Rollback: tulis `app0-backup-1.bin` ke `0x10000` dengan alat yang sama (image 1.310.720 byte) setelah mengganti hash yang diharapkan.

## 5. APK (dua HP)

* v115 signed (endpoint permanen + fallback DNS): `artifacts/release/v115/FaceLink-AI-1.0.0-rc.16-v115-arm64.apk` — SHA-256 `96579d5762cebffdd7f5d9e219143f21990527d8adb3bbaa3d4654d35ffab91d`, signer `0b7cd53e…`.
* v114 signed (cadangan): `artifacts/release/v114/FaceLink-AI-1.0.0-rc.15-v114-arm64.apk` — SHA-256 `1692107c…`.
* v113 fallback LAN: `artifacts/demo-runtimes/.../endpoint-import-v113/FaceLink-AI-1.0.0-rc.14-v113-arm64.apk` — SHA-256 `905e78c2…`.
* Application ID `ai.facelink.app`, ARM64, signer sama dengan v112.
* Pasang lewat Files; **tidak ada pengaturan server**. Aplikasi otomatis memakai `https://api.facelink.online`. Login memakai akun yang diundang Admin; kode OTP dikirim ke email akun. Instalasi bersih v115 pada dua HP belum diuji; ADB bukan syarat pemakaian normal.

## 6. Alur UAT manual

Persiapan sekali:

1. `START-BACKEND.cmd` (jendela 1). Konfirmasi `CHECK-STATUS.cmd`: health 200, readiness 200.
2. Instal APK v115 di kedua HP lewat Files. Tidak ada profil/endpoint yang perlu dimasukkan.
3. `SETUP-ESP32.cmd` → `STATUS … camera_idle=1`, `pilot_scope_armed=0`. Lalu provisioning (§4) **sebelum** sesi kelas.
4. Login Mahasiswa memakai `<email-akun-terdaftar>`; kode OTP dikirim ke email akun. Akun ini sudah aktif dan tertaut ke `MHS-PILOT` / `IF-PILOT`.
5. Consent + enrollment (fixture sintetis atau wajah Owner setelah human pilot disetujui) dengan `SETUJUI-FRAME.cmd` terbuka.
6. Login Admin memakai `<email-akun-terdaftar>` (aktif saat OTP pertama) → setujui pengajuan → template ACTIVE.
7. Login Dosen memakai `<email-akun-terdaftar>` (aktif saat OTP pertama) → buka sesi kelas.
8. Arm scan (`provision-esp32.py --arm` atau `scan arm`), arahkan kamera, setujui hash presensi di dialog.
9. Pastikan presensi tercatat; ulangi pada sesi sama untuk uji duplikasi.
10. Periksa riwayat Mahasiswa dan rekap Dosen/Admin.
11. Pastikan push native FCM diterima pada HP Mahasiswa dan Dosen yang login; launcher mengaktifkan live push otomatis bila kredensial privat tersedia.
12. Tutup sesi dari UI Dosen; pastikan ESP32 standby (`scan stop` bila perlu).
13. `STOP-BACKEND.cmd`; status kembali “tidak merespons”.
14. Catat hasil tiap langkah apa adanya; jangan menandai PASS tanpa konfirmasi Owner.

## 7. Human pilot (belum diaktifkan)

Kode sudah tersedia: consent/withdrawal di aplikasi + API, penyimpanan AES-256-GCM dengan kunci DPAPI, retensi `ApplyPilotRetention`, presensi manual terotorisasi/teraudit, dan mode `HUMAN_PILOT_STAGING` dengan gate approval eksplisit. Yang **belum**:

| Prasyarat | Status | Tindakan |
|---|---|---|
| Backup/VSS exclusion | Laptop hanya punya satu volume C: dengan System Protection aktif; pengecualian per-folder tidak ada di Windows | **Keputusan Owner 8 Des 2026:** tetap di C: di `%LOCALAPPDATA%\FaceLinkAI\HumanPilot` (ACL + AES-GCM/DPAPI), risiko residual VSS diterima untuk pilot terbatas; **tidak** mengubah partisi, tidak menghapus restore point, tidak menonaktifkan System Protection. Pengecualian VSS dicatat **belum terverifikasi**; kontrol kompensasi: inventaris snapshot + purge sesuai `DeleteBy` + bukti |
| Firmware human-capable | Built: SHA-256 `e0a840ed…`, 929.440 byte, sisa 29% APP0 | Sambungkan board ke COM4 lalu jalankan perintah di §4a |
| Otentikasi perangkat human | Belum diuji | setelah firmware human terpasang |
| Persetujuan Owner | Belum ada | satu persetujuan tertulis sebelum aktivasi |

### Mekanisme penyimpanan privat (belum dijalankan)

`tools/owner-operations/prepare-private-volume.ps1` **tidak** menonaktifkan System Protection, tidak menghapus snapshot C:, dan tidak menyentuh partisi sistem selain mengecilkan ruang kosong C:.

1. Syarat: PowerShell elevasi, token `-ConfirmPlan CREATE-ISOLATED-PRIVATE-VOLUME`, tepat satu disk GPT, dan ruang shrink ≥ ukuran + 2 GB.
2. Tindakan: `Resize-Partition` C: sebesar `-SizeGB` (default 20), `New-Partition`, format NTFS berlabel `FACELINK-PRIVATE`, ACL hanya pengguna aktif.
3. Verifikasi pada volume baru: 0 shadow copy, 0 restore point, tanpa asosiasi `vssadmin`, tanpa File History. Hasil ditulis `storage-verification.json`; script **gagal** bila salah satu tidak nol.
4. Tidak ada enkripsi volume tambahan (BitLocker tidak diaktifkan). Kerahasiaan data tetap dari AES-256-GCM + DPAPI dan kebijakan `NO_BIOMETRIC_BACKUP`.
5. Ini **mengubah tata letak partisi SSD**. Dibutuhkan persetujuan Owner sebelum dijalankan. Alternatif non-destruktif: tetap di C: dengan inventaris snapshot sebelum/sesudah pilot, purge snapshot yang dibuat selama pilot, dan verifikasi — itu kontrol kompensasi, bukan pengecualian VSS.

Cek kesiapan kapan saja:

```text
services\face-engine\.venv\Scripts\python.exe tools\owner-operations\prepare-human-pilot.py --print-activation-plan
```

Perintah itu menulis `policy.json`, `scope.template.json`, dan `readiness.json` di folder privat, tanpa membuat scope human atau kunci baru. Aktivasi hanya setelah semua BLOCK hilang dan persetujuan tertulis Owner ada.

Human mode tidak diaktifkan oleh launcher: `START-BACKEND.cmd` menolak scope non-sintetis.

Prosedur lengkap tetap di `…\deploy03\DEPLOY04-C-HUMAN-E2E-PROCEDURE.md`. Scope 19 tetap fail-closed (DB revisi 136, checkpoint 137, satu template sintetis terenkripsi); jangan mengubah revisi, menghapus key, atau memaksa purge. Scope 20/21/23/24/25 sudah dipurge sebelumnya.

## 8. Blocker aktual

1. **VSS/backup exclusion** — volume C: punya snapshot; solusi non-destruktif tidak tersedia di Windows. Menunggu keputusan Owner (volume privat vs kontrol kompensasi).
2. **Firmware human-capable belum di-flash** — image `e0a840ed…` siap; board belum tersambung ke COM4. Human mode tetap OFF.
3. **Uji instalasi bersih APK v115 pada dua HP** belum dilakukan (perlu perangkat fisik).
4. **Dual push simultan, duplikasi fisik, dan kestabilan kamera** belum lulus; jangan diklaim lulus.
5. **Laptop cadangan** belum diuji restart di perangkat tujuan.
6. **Provenance source Android v113** tidak dipin ke commit (hanya hash APK + scan); merge canonical/fast02 tetap pekerjaan tersisa.
7. **Scope berakhir 2026-12-09 07:51 WIB**; setelah itu backend menolak start. Scope baru memerlukan provisioning ulang akun (`account-provision.exe`, §2) dan enrollment ulang.

## 9. Disk cleanup

Ruang bebas C: **71.047.475.200 → 105.653.383.168 byte** (delta **34.605.907.968 byte ≈ 32,23 GiB**). Rincian: 21.881.417.728 byte dari 12 tree `node_modules` historis, 12.724.490.240 byte dari konsolidasi direktori. Seluruh evidence, source unik, APK, image firmware lama, checkpoint, dan rollback dipindahkan ke `artifacts/` (tidak masuk Git) lalu direktori asal dihapus. Worktree fast02 dan integration dipreservasi sebagai branch Git. Detail: `docs/CONSOLIDATION_20261208.md`.

## 10. Endpoint, profil, dan laptop cadangan

* Endpoint demo LAN: `https://10.134.233.103:8844` (profil bertanda tangan, berlaku 10 menit).
* Endpoint permanen `https://api.facelink.online` — APK v115 tidak memiliki menu/profil server. Tunnel `facelink-backend` sudah berjalan sebagai service Windows; atur route di dashboard Cloudflare: hostname `api.facelink.online`, type HTTPS, URL `https://127.0.0.1:8846`, No TLS Verify (origin loopback). Verifikasi: `powershell -File tools\owner-operations\check-tunnel.ps1`.
* APK v113 (cadangan) masih memakai profil: `BUAT-PROFIL-ENDPOINT.cmd`, jendela import ±10 menit, sekali pakai per perangkat.
* `api.facelink.online` sudah aktif dan dipakai APK v115; tidak ada perubahan DNS/publikasi tanpa persetujuan Owner.

## 11. Jika gagal

* **Tidak terhubung** — periksa Wi-Fi Meong, IP laptop `10.134.233.103`, IP HP, masa berlaku leaf/profil, rule firewall per perangkat, dan health backend.
* **OTP tidak masuk** — hanya email akun yang sudah diundang/aktif yang dikirimi kode; alamat asing tetap mendapat HTTP 202 (anti-enumerasi) tetapi tidak ada email. Periksa `http-access.log` (request `POST /api/v1/auth/email/request`), lalu status `delivery` pada `email_otp_challenges` (`delivered`/`failed`). Akun baru harus dibuat Admin atau lewat `account-provision.exe`.
* **Presensi tersimpan, notifikasi tidak terlihat** — cek role/binding, izin notifikasi, dan panel kedua HP; `live_push_enabled` harus `true`.
* **Frame ditolak** — buka dialog persetujuan **sebelum** capture; status `NO_FACE`/`LOW_QUALITY` berarti framing/objek, bukan threshold yang perlu diubah. Ambang tetap 0,60.
* **Purge ditolak** — simpan kode penolakan dan berhenti pada scope itu; gunakan jalur recovery resmi.

## 11a. Struktur setelah konsolidasi

- Pusat proyek: `C:isual-studio-codeacelink-ai` (source, tools, docs).
- Arsip lokal (tidak masuk Git): `artifacts/` — demo-runtimes, local-snapshots, android-staging, apk/archive, firmware/builds, idf-legacy.
- Satu-satunya folder build eksternal: `C:l-idf555` (ESP-IDF v5.5.5, toolchain, Python env, workspace `ws/src` + `ws/out`). Wajib dipertahankan; path pendek menghindari batas panjang Windows.
- Runtime privat: `%LOCALAPPDATA%\FaceLinkAI` (database, kunci DPAPI, TLS, FCM, scope). Tidak pernah masuk repository.
- Tidak ada lagi folder FaceLink di root C: selain `C:l-idf555`, dan tidak ada worktree tambahan.
