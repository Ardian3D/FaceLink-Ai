# FaceLink Live

Visualisasi interaktif arsitektur FaceLink AI. Peta sistem menampilkan jalur dari terminal kelas hingga commit presensi dan penerimaan notifikasi, dengan timeline dan detail per event.

## Menjalankan

Jalankan perintah berikut dari direktori ini. Gunakan Node.js 22.12 atau lebih baru.

```powershell
npm ci
npm run dev
```

Buka http://127.0.0.1:5178. Dashboard dimulai di Demo dengan tujuh event sintetis pertama pada alur presensi. Tekan **Play** untuk melanjutkan atau pilih skenario untuk memulai dari awal. **Live** mengosongkan data Demo. Jika koneksi Live dikonfigurasi, pilih **Sign in** untuk masuk dengan OTP akun Admin. Tekan **Presentation** untuk tampilan proyektor, lalu gunakan **Fullscreen** bila diperlukan.

```powershell
npm run typecheck
npm run build
npm run preview
$env:FACELINK_BROWSER_CHANNEL = 'chrome'
npm test
```

Preview produksi menggunakan port 4178. Pengujian memakai preview produksi dan Vite kedua pada port 5179 untuk SSE sintetis yang dicegat oleh browser. Gunakan Chrome terpasang atau hapus variabel channel dan jalankan `npx playwright install chromium`. Tambahkan `FACELINK_SCREENSHOT` dengan path keluaran untuk menjalankan pengambilan screenshot aktual.

## Status

- **Selesai di frontend:** peta 11 komponen, pan/zoom/drag, minimap, fokus dan reset, inspector, timeline, Presentation, fullscreen, serta build produksi statis.
- **Sintetis:** akun, sesi, perangkat, seluruh event, skor, kotak deteksi, dan ilustrasi kamera pada Demo. Empat belas skenario mencakup jalur sukses dan penolakan.
- **Telemetry nyata:** adapter, OTP Admin, snapshot dan SSE tersedia pada kandidat backend opt-in. Jalankan skrip pengujian di catatan integrasi untuk runtime lokal terisolasi.
- **Produksi:** konfigurasi statis tersedia. Aktivasi publik menunggu persetujuan Owner, uji tunnel dan validasi dari origin produksi.

Logo transparan berasal dari `apps/mobile/assets/branding/logo-mark.png`. Favicon memakai aset yang sama dengan bingkai transparan yang dipersempit agar mark lebih terbaca di tab. Palet hitam, putih dan merah serta Poppins mengikuti `apps/mobile/src/theme/tokens.ts`. Ketiga pin Pinterest tidak dapat diinspeksi saat implementasi.

[Rancangan frontend](docs/ARCHITECTURE.md) · [Kontrak telemetry](docs/TELEMETRY-CONTRACT.md) · [Catatan integrasi](docs/INTEGRATION-NOTES.md) · [Vercel](docs/VERCEL-DEPLOYMENT.md)
