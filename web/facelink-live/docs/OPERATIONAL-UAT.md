# FaceLink Live · aktivasi dan UAT operator

## Hasil 8 Desember 2026

Kandidat SHA-256 `8f89884e7f32d807f38c10c1d0199b7eff6fa55d7fbe29b81ed0af8c05dfea4f` dipasang ke slot private terpisah setelah persetujuan Owner. Binary rollback SHA-256 `d2db69bd193e6fa8fab64b15652eb05bc1b4cbaf9ea6cc77972c1276f5efd749` tetap di tempat. Scope tetap `OFFLINE_SCOPED_FIXTURE`, human OFF, dengan cutoff 9 Desember 2026 pukul 07.51.44 WIB.

Upaya pertama ditolak oleh pemeriksaan ledger. Pada worktree, migrasi 00009 di-checkout dengan CRLF, sementara file canonical dengan LF cocok dengan SHA-256 yang tersimpan di ledger. Launcher kini memakai direktori migrasi dari checkout yang dipilih dengan `--assets-from`. Semua 11 migrasi canonical cocok sebelum retry, dan tidak ada perubahan SQL, ledger, atau skema. Binary kandidat sama.

- Local health/readiness masing-masing 200. Probe memakai CA lokal dan validasi hostname. Probe curl Schannel pertama gagal pada verifikasi revokasi CA privat, lalu probe ulang dengan Python dan CA yang sama lulus tanpa menonaktifkan validasi TLS.
- Public health/readiness masing-masing 200 melalui Cloudflare. Preflight snapshot, stream dengan `Last-Event-ID`, dan request OTP lulus 204 untuk origin `https://live.facelink.online`. Respons Live dinamis dan no-store. Snapshot dan stream tanpa sesi mengembalikan 401. Origin salah dan origin kosong mengembalikan 403.
- Launcher melaporkan telemetry aktif, LAN Android aktif, OTP `resend-dpapi` dan FCM aktif tanpa error konfigurasi. Ini belum bukti pengiriman OTP/push nyata untuk pengujian ini.
- Pembacaan agregat sebelum/sesudah menunjukkan 2 Admin, 2 Dosen dan 2 Mahasiswa aktif, 2 kelas, 2 keanggotaan, 0 sesi akademik, 0 presensi, dan 1 perangkat. Akun Admin yang dipilih Owner aktif.
- Preview lokal `http://127.0.0.1:5178/` tetap tersedia untuk Demo. DNS publik `live.facelink.online` masih NXDOMAIN. Heartbeat, replay dan reconnect backend telah diuji terisolasi. Stream terautentikasi lewat tunnel menunggu domain dashboard dan login Owner.

## UAT setelah domain disetujui dan aktif

1. Owner membuka `https://live.facelink.online`, memilih Live lalu Sign in, dan memakai akun Admin existing. Owner sendiri membuka email dan mengetik OTP. Jangan bagikan kode, cookie, access token atau refresh token dalam chat maupun screenshot.
2. Pastikan Live berubah ke Connected. Pada panel Network, periksa **status dan waktu saja**. Snapshot harus 200, stream harus 200 dengan `text/event-stream`, dan heartbeat harus tiba sekitar 10 detik. Jangan tampilkan header Set-Cookie atau isi request OTP.
3. Biarkan setidaknya satu siklus stream 60 detik. Pastikan klien reconnect, tetap menggunakan cookie, dan event tidak terduplikasi. Dengan aksi kelas atau sesi yang diizinkan, konfirmasi Activity dan node terkait berubah. Uji logout dan penutupan SSE. Akses Mahasiswa/Dosen sudah diuji pada fixture, dan UAT nyata memakai akun perangkat hanya bila Owner mengarahkan.
4. Catat OTP diterima provider hanya jika ada observasi yang mendukung. Cloudflare reachability, ESP32, CV, dan push receipt tetap UNKNOWN/PENDING bila belum teramati.

## Persiapan GitHub dan Vercel

Remote `origin/main` teramati pada `a099720`. Baseline `d0a307d` tidak termasuk di `origin/main` maupun ref lokal `origin/pre-uat/20261208`. Perbandingan terhadap `origin/main` menunjukkan 10 commit di main dan 31 commit di sisi baseline. Untuk review pertama gunakan `git diff d0a307d...feat/facelink-live`. Tentukan jalur publikasi baseline dahulu. Jangan push langsung branch kandidat dari worktree tanpa review perubahan dan riwayat baseline yang ikut terkirim.

Setelah jalur GitHub disetujui, Vercel tetap memakai preset Vite, root `web/facelink-live`, `npm ci`, `npm run build`, dan output `dist`. Set `VITE_API_BASE_URL=https://api.facelink.online` serta `VITE_LIVE_TELEMETRY_ENABLED=true`. Domain HTTPS `live.facelink.online` diperlukan untuk cookie host-only SameSite=Strict lintas origin. Gunakan [runbook operasional](OPERATIONAL-READINESS.md) untuk rollback.
