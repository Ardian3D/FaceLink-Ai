# Persiapan Vercel

Lihat juga [runbook operasional](OPERATIONAL-READINESS.md) untuk aktivasi kandidat, rollback, dan uji tunnel.

Status publik **BLOCKED** sampai Owner menyetujui aktivasi backend kandidat dan validasi sesi operator serta SSE dari origin produksi. Build frontend statis dan dapat dibuka secara lokal dalam mode Demo.

1. Import repository FaceLink AI yang ada setelah perubahan ditinjau dan diintegrasikan.
2. Atur Root Directory ke `web/facelink-live`, preset Vite, install `npm ci`, build `npm run build`, dan output `dist`. Gunakan versi Node yang memenuhi Vite. Halaman menggunakan satu URL root dan tidak memerlukan rewrite SPA.
3. Atur `VITE_API_BASE_URL=https://api.facelink.online`. Tetapkan `VITE_LIVE_TELEMETRY_ENABLED=true` setelah backend yang ditinjau diaktifkan dengan `-live-origin https://live.facelink.online` dan sesi browser serta CORS tervalidasi melalui rute final. Variabel Vite bersifat publik.
4. Tambahkan `live.facelink.online` setelah Owner menyetujui. Gunakan nilai DNS yang Vercel berikan untuk domain tersebut. Cek HTTPS, cookie same-site, CORS, heartbeat SSE dan reconnect melalui tunnel sebelum penggunaan operator.

Backend Go dan SQLite tetap di deployment FaceLink utama. Proyek Vercel berisi hasil build statis dan aset publik. Tidak diperlukan Vercel Functions atau database baru. Jangan sertakan runtime privat, cadangan, credential atau data biometrik.
