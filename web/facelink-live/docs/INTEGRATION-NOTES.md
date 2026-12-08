# Catatan integrasi Live

Baseline dashboard memuat commit `d0a307d` yang memperbaiki OTP operasional. API Live opt-in terpasang pada source runtime Owner. Jalur OTP Android, scope cutoff, threshold, guard biometrik, firmware, konfigurasi Cloudflare dan skema database tidak diubah. Test runtime memakai database sekali pakai, OTP sender lokal serta sertifikat fixture loopback. Human mode tetap OFF.

## Status

| Status | Cakupan |
| --- | --- |
| LIVE terverifikasi pada runtime terisolasi | OTP Admin melalui handler Go dan sender fixture, cookie HTTPS, CORS, snapshot, SSE terautentikasi, event kelas dari perubahan SQLite, replay, penolakan role/akses, expiry dan logout. Browser Live berubah ketika event kelas diterima. |
| LIVE instrumentation | OTP request/worker/hasil transport, login/logout email, aktivitas profil dan operasi kelas, anggota dan dosen, sesi akademik, check-in perangkat, status standby/armed, JPEG LAN, hasil deteksi, skor dan threshold ketika matcher melaporkan nilai, commit/duplicate dan penolakan scoped IoT, absensi manual, serta push dispatch/outcome/display request. Jalur hardware, model dan provider belum diuji end-to-end untuk integrasi dashboard ini. |
| DEMO | Simulator dan fixture visual lama, terpisah dari koneksi SSE nyata. |
| UNKNOWN | Bounding box dan confidence YuNet tidak tersedia pada DTO processor saat ini. Capture fisik hanya dapat diinferensikan dari JPEG yang sudah diterima dan tidak dibuat sebagai event kamera. Health di edge Cloudflare, bukti inbox OTP atau bounce, dan bukti notifikasi tampil di OS belum tersedia. Provider push accepted dan fetch konten oleh perangkat adalah observasi berbeda. |
| PENDING | UAT dengan akun Admin yang diotorisasi, deployment proxy dan build sumber yang direview. |
| BLOCKED | Uji stream melalui hostname Cloudflare existing dan aktivasi operasional/Vercel menunggu persetujuan Owner. Belum ada akses ke API operasional untuk pengujian tugas ini. |

## Reproduksi

Di worktree `feat/facelink-live`, jalankan `npm ci` pada `web/facelink-live`, lalu dari root worktree:

```powershell
./web/facelink-live/tests/test-live.ps1 -Browser -BuildServer
```

Skrip menyalin source yang tercatat di Git ke direktori berprefix `artifacts/live-test-`, menumpuk overlay pilot, menjalankan pengujian Go terfokus dan Chrome, serta membangun binary kandidat tanpa menjalankannya. Browser hanya mempercayai SPKI sertifikat fixture untuk test. Test browser mengikat frontend HTTPS loopback port 5181 dan backend HTTPS loopback pada port dinamis. Test menggunakan akun dan kelas fiktif. Sertifikat fixture dan database test tidak dapat dipakai sebagai konfigurasi operasional.

Dua prasyarat build overlay dipulihkan dari source yang ada. DTO dasar memiliki field opsional yang sudah dipakai serialisasi overlay. Aset template OTP merupakan salinan identik logo transparan publik dari Android. Tidak ada perubahan template atau mekanisme pengiriman OTP.

## Hasil uji 8 Desember 2026

- Build kandidat Go `pilot-staging-serve` dan build produksi Vite lulus.
- Collector lulus uji batas replay, korelasi dan penyaringan field. Empat tes Go Live lulus, termasuk snapshot sesi yang benar-benar dibuka, replay, autentikasi, expiry, heartbeat dan stream yang berhenti setelah logout.
- Chrome menerima event pembuatan kelas dari handler Go melalui HTTPS dan SSE, memperbarui node Academic Session, kemudian mengosongkan Live setelah logout dan mengembalikan dataset Demo hanya setelah mode dipilih lagi.
- Sembilan regresi HTTP OTP dan kedua paket `emailotp` serta `smtpemail` lulus. Uji MIME menormalkan akhir baris agar hasil tes sama pada checkout Windows dan LF.
- Empat tes frontend lulus. Tes screenshot opsional dilewati karena tidak meminta artefak screenshot pada run integrasi.

## Cloudflare

Respons SSE memakai `Content-Type: text/event-stream`, `Cache-Control: no-store, no-transform` dan flush per frame. Cloudflare Tunnel memakai content type SSE untuk streaming tanpa buffering biasa. Heartbeat 10 detik dan stream maksimum 60 detik dipilih untuk koneksi singkat yang dapat diulang. Ini pemeriksaan desain berdasarkan [dokumentasi Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/troubleshoot-tunnels/common-errors/), bukan hasil runtime tunnel. Setelah Owner menyetujui uji, ukur waktu event pertama, heartbeat pertama, isi SSE setelah reconnect, akses ditolak, dan preflight dari origin final. Periksa apakah aturan cache, middleware, atau proxy mengubah header atau buffering. Jangan lakukan perubahan DNS untuk uji source ini.
