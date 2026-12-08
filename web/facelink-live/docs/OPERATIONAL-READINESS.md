# FaceLink Live · kesiapan operasional

**Status: kandidat aktif untuk uji operasional setelah persetujuan Owner.** Konfigurasi Cloudflare tetap sama. Lihat [hasil aktivasi dan rencana UAT](OPERATIONAL-UAT.md). Kandidat dibangun dan diuji di worktree `feat/facelink-live`, berbasis `4f17a40` dengan `d0a307d` sebagai ancestor. Working tree canonical tetap di `d0a307d`. Tidak ada perubahan terhadap APK v115, provisioning akun, launcher `START-BACKEND.cmd`, migration SQL, threshold, scope guard, atau firmware.

| Artefak | Lokasi / SHA-256 |
| --- | --- |
| Kandidat Windows amd64 | `artifacts/live-operational/FaceLink-Staging-Live.exe` di worktree, SHA-256 `8f89884e7f32d807f38c10c1d0199b7eff6fa55d7fbe29b81ed0af8c05dfea4f` |
| Slot instalasi kandidat | `%LOCALAPPDATA%\FaceLinkAI\Backend\FaceLink-Staging-Live.exe`. Slot terpisah dan hanya dipilih dengan `--live-telemetry`. |
| Backend rollback existing | `%LOCALAPPDATA%\FaceLinkAI\Backend\FaceLink-Staging.exe`. SHA-256 terpasang `d2db69bd193e6fa8fab64b15652eb05bc1b4cbaf9ea6cc77972c1276f5efd749`, cocok dengan pin. |
| APK v115 existing | `artifacts/release/v115/FaceLink-AI-1.0.0-rc.16-v115-arm64.apk` di canonical, SHA-256 terukur `96579d5762cebffdd7f5d9e219143f21990527d8adb3bbaa3d4654d35ffab91d`. |
| Build frontend produksi | `artifacts/live-operational/web-dist` di worktree, dengan Live aktif dan API `https://api.facelink.online`. |

## Review keamanan

- Snapshot dan SSE membutuhkan sesi akun **Admin aktif**. Test menolak Mahasiswa dan Dosen pada kedua route. OTP browser memakai aturan eligibility dan rate limit yang sudah ada, ditambah pembatasan Admin. Sesi ditolak saat kedaluwarsa atau dicabut.
- Cookie host-only, Secure, HttpOnly, SameSite=Strict, dengan path berbeda untuk akses dan pencabutan. Semua route Live wajib TLS dan Origin yang tepat. POST logout dari origin asing, kosong, atau `null` ditolak walau browser uji memiliki cookie. Browser tidak memperoleh token dari respons JSON dan tidak menyimpan token di URL atau storage.
- Stream dan snapshot memakai `Cache-Control: no-store, no-transform`. Hanya GET stream yang melewati timeout HTTP biasa. Deadline tulis tiap frame dan jeda heartbeat terpisah. Pengujian HTTP/1.1 dan HTTP/2 menerima tiga heartbeat selama 30 detik dengan `WriteTimeout` server 20 detik, kemudian stream ditutup setelah logout. Tidak ada perubahan timeout pada route OTP, IoT atau operasi lain.
- ID korelasi dibuat buram. Telemetry tidak mengirim OTP, email, token, nama, frame, atau embedding. Peta tidak menandai Resend accepted sebagai inbox delivered, atau FCM accepted sebagai receipt perangkat. Scope sintetis, izin kamera dan cutoff tetap ditegakkan.
- Frontend produksi tidak bergantung pada localhost. Pemindaian bundle tidak menemukan URL localhost atau pola kredensial yang diperiksa. Header statis Vercel membatasi skrip dan koneksi. Smoke Chrome dengan header tersebut lulus tanpa pelanggaran CSP dan tanpa mengirim request eksternal yang mengubah data.

## Bukti uji

Build Go dan Vite lulus. Tes browser TLS dengan OTP fixture, snapshot, replay, role, expiry dan logout lulus. Tes scope/push/transport dan dry-run launcher lulus. Suite HTTP IoT/push awalnya menemukan referensi fixture historis yang tidak tersedia pada checkout default. Setelah path fixture sintetis dan migration diarahkan ke aset existing hanya pada salinan test, suite tersebut lulus dalam 46,8 detik. Tidak ada perangkat fisik, akun operasional, atau provider publik yang dipakai untuk pengujian tersebut.

## Temuan preflight baca-saja

Pada 8 Desember 2026, service `cloudflared` berjalan, tetapi port loopback 8846 tidak mendengarkan. Public health/readiness dan route Live menjawab 502. DNS publik mengembalikan NXDOMAIN untuk `live.facelink.online`. Karena itu, OTP nyata dan SSE melalui tunnel belum dapat disahkan. Scope aktif terbaca sintetis dan Human Off, dengan cutoff **9 Desember 2026 pukul 07.51.44 WIB** pada preflight. Cek ulang jendela tepat sebelum start. Jika habis, hentikan aktivasi dan minta keputusan Owner untuk scope baru. Jangan edit cutoff existing.

## Cutover setelah persetujuan Owner

1. Pastikan launcher/backend lama berhenti, port 8846 tersedia, service `cloudflared` tetap berjalan, dan scope sintetis masih dalam jendela yang telah disetujui. Verifikasi SHA-256 kandidat serta binary rollback.
2. Salin hanya executable kandidat ke slot private **baru**. Verifikasi ulang hash salinan. Jika slot sudah ada dengan hash berbeda, hentikan pemasangan. Tidak perlu provisioning ulang atau mengubah migrasi, akun, kelas, database, model, TLS maupun konfigurasi tunnel.
3. Jalankan launcher existing dari worktree dengan `--live-telemetry`. `--assets-from` memakai model terverifikasi, fixture sintetis, dan direktori migrasi yang cocok dengan ledger dari checkout canonical. `--no-public` mencegah launcher membuat proses tunnel kedua. Service existing tetap melayani publik. Jangan menambahkan flag aktivasi human.

```powershell
$env:FACELINK_PYTHON = 'C:\visual-studio-code\facelink-ai\services\face-engine\.venv\Scripts\python.exe'
.\START-BACKEND.cmd --live-telemetry --assets-from 'C:\visual-studio-code\facelink-ai' --no-public
```

4. Verifikasi local dan public health/readiness, serta state launcher `live_telemetry_enabled=true` dan `human_enabled=false`. Dari origin produksi yang benar, preflight harus mengizinkan origin tepat dan GET tanpa sesi harus 401. Origin lain harus ditolak. Untuk uji agent gunakan status HTTP dan header terpilih. Jangan membaca OTP dari Console, outbox, log, atau DevTools.
5. Setelah izin Vercel/DNS terpisah dan domain tersedia, Owner melakukan sign-in Admin existing dan mengetik OTP di browser sendiri. Minta satu aksi Android yang diizinkan dan satu perubahan kelas/sesi yang diizinkan. Bandingkan OTP request, provider accepted, node dan correlation ID tanpa membuka informasi privat. Periksa heartbeat, reconnect/replay, serta logout. Public reachability hanya ditandai pada bukti jaringan yang sah. ESP32, CV dan receipt push tetap UNKNOWN/PENDING jika belum teramati.

## Rollback

Hentikan kandidat lewat `STOP-BACKEND.cmd` atau Ctrl+C pada launcher, tunggu 8846 bebas, lalu jalankan `START-BACKEND.cmd` dari checkout **canonical** tanpa `--live-telemetry`. Gunakan binary lama dengan pin yang telah diverifikasi. Jangan copy database lama ke atas database aktif. Kandidat tidak menambah migrasi sehingga rollback binary mempertahankan perubahan domain yang sah. Pertahankan service cloudflared yang sama. Ulangi probe health/readiness dan pastikan route Live kembali tidak tersedia bila rollback berhasil.

## Vercel

Preset **Vite**, project root `web/facelink-live`, install `npm ci`, build `npm run build`, output `dist`. Set `VITE_API_BASE_URL=https://api.facelink.online` dan `VITE_LIVE_TELEMETRY_ENABLED=true` pada konfigurasi produksi yang disetujui. Domain `live.facelink.online` harus HTTPS dan tetap same-site dengan API agar SameSite=Strict berfungsi. Pastikan SSE langsung ke API. [Dokumentasi Vite di Vercel](https://vercel.com/docs/frameworks/frontend/vite) dan [panduan streaming Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/troubleshoot-tunnels/common-errors/).
