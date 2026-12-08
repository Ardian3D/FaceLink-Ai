# Endpoint permanen `https://api.facelink.online`

Status 8 Desember 2026: konfigurasi siap; aktivasi menunggu otorisasi Owner untuk Cloudflare (DNS/tunnel) dan signing APK v114. Human mode OFF.

## Arsitektur

```text
Android (APK v114) --HTTPS publik--> Cloudflare edge --tunnel--> cloudflared --> https://127.0.0.1:8846 (backend)
ESP32 (LAN, firmware terpasang) --HTTPS LAN--> https://10.134.233.103:8844 (backend)
```

- Aplikasi memakai satu alamat tetap; tidak ada profil, IP, atau menu server.
- TLS edge memakai sertifikat publik Cloudflare; validasi TLS standar Android tetap aktif. Tidak ada pinning per perangkat.
- Backend tetap memverifikasi TLS origin lewat `caPool` FaceLink pada konfigurasi tunnel.
- Pindah laptop: jalankan backend + tunnel dengan hostname yang sama; APK tidak berubah. Kredensial tunnel bersifat privat di `%LOCALAPPDATA%\FaceLinkAI\BackendPrivate\Tunnel`.
- ESP32 tidak berubah: tetap memakai LAN dan CA FaceLink. Jika nanti ESP32 harus via internet, diperlukan firmware/CA baru.

## Prasyarat aktivasi (tindakan Owner)

1. Akun Cloudflare yang mengelola zona `facelink.online` (nameserver: elisa/vasilii.ns.cloudflare.com).
2. Otorisasi login browser: `powershell -File tools\owner-operations\setup-tunnel.ps1`.
   Script menyalin `cloudflared.exe` ke runtime privat, membuat tunnel `facelink-api`, menulis `config.yml`, dan membuat CNAME `api.facelink.online` ke tunnel.
3. Password release keystore untuk menandatangani APK v114 (`tools\owner-operations\sign-v114.ps1`).
4. Persetujuan aktivasi akses publik (DNS + tunnel).

## Menjalankan

```text
START-BACKEND.cmd
```

- Bila `%LOCALAPPDATA%\FaceLinkAI\BackendPrivate\Tunnel\config.yml` ada dan `cloudflared.exe` tersedia, launcher menyalakan tunnel setelah backend siap dan memverifikasi `https://api.facelink.online/api/v1/healthz` = 200.
- Bila belum ada, backend tetap berjalan (loopback + LAN) dan status publik dilaporkan belum aktif.
- `--no-public` mematikan tunnel untuk sesi itu.

## Keamanan

- Satu-satunya jalur publik adalah tunnel keluar; tidak ada port masuk yang dibuka di router.
- Backend publik hanya mendengar di loopback; LAN listener tetap dibatasi subnet untuk ESP32.
- Autentikasi, otorisasi role, OTP email, dan FCM tidak berubah.
- Tidak ada rahasia di repository; kredensial tunnel dan keystore berada di penyimpanan privat.
- Cloudflare free tier tidak memberi SLA; untuk UAT lokal, LAN tetap tersedia sebagai fallback.

## Batasan

- DNS `api.facelink.online` saat ini **belum ada** (NXDOMAIN) sampai langkah 2 dijalankan.
- APK v114 belum ditandatangani; hanya build unsigned + audit.
- Pengujian end-to-end publik belum dilakukan (menunggu tunnel + APK).

## Troubleshooting (8 Des 2026)

- `GET https://api.facelink.online/healthz` → 404 adalah benar. Endpoint kesehatan berada di `/api/v1/healthz` dan `/api/v1/readyz`.
- Resolver Wi-Fi kampus (`10.134.233.250`) dapat mengembalikan NXDOMAIN walau DNS publik benar. APK v115 menambahkan fallback DNS (1.1.1.1/8.8.8.8) setelah resolver sistem gagal.
- OTP nyata: request 202 bukan bukti kirim. Bukti yang dipakai: baris `email_otp_challenges.delivery` berubah `pending → delivered`, dan Resend menerima pesan (message id). Pengiriman berjalan asinkron ±5–10 detik.
