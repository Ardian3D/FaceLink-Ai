# Kontrak telemetry FaceLink Live

Backend yang dipakai Owner adalah modul Go `backend/` dengan overlay `tools/owner-operations/backend-source/`. Nyalakan route Live dengan flag `-live-origin` pada kandidat server yang sudah ditinjau. Nilai kosong menonaktifkan Live. Gunakan `https://live.facelink.online` setelah akses produksi disetujui. Origin harus tepat, termasuk skema dan port. Browser mengirim kredensial lewat HTTPS dan backend memvalidasi TLS serta origin pada setiap route Live. Tidak ada access atau refresh token di JSON login, query SSE, log, atau browser storage.

| Method dan route | Input/hasil |
| --- | --- |
| `POST /api/v1/live/otp/request` | `{email}` → 202 dengan `data.challenge_id`, masa berlaku dan respons generik. Memakai OTP existing dan batas laju persistent, dengan pengiriman khusus akun Admin yang memenuhi syarat. |
| `POST /api/v1/live/otp/verify` | `{challenge_id, code}` → 204 dan cookie akses serta cookie khusus pencabutan. Role Admin divalidasi sebelum sesi browser diterbitkan. |
| `POST /api/v1/live/logout` | → 204. Memakai cookie khusus logout untuk revoke sesi server, termasuk ketika cookie akses sudah kedaluwarsa, lalu menghapus kedua cookie. |
| `GET /api/v1/live/status` | Snapshot JSON tanpa cache. Hanya sesi Admin aktif. |
| `GET /api/v1/live/events` | Stream SSE dengan header `Last-Event-ID` opsional. Hanya sesi Admin aktif. |

Cookie host-only, Secure, HttpOnly, SameSite=Strict. Cookie akses dibatasi ke `/api/v1/live` dan cookie penyegar hanya ke `/api/v1/live/logout`. Route browser tidak melakukan refresh, sehingga operator harus sign in lagi saat masa akses habis. Kedua domain produksi harus tetap berada di site HTTPS yang sama agar cookie Strict bisa dipakai. Backend membatasi 240 request Live per menit per proses sebelum autentikasi, 60 request baca per menit per Admin, dan delapan stream paralel. Batas OTP existing tetap berlaku. CORS mencakup metode GET/POST, `Content-Type`, `Last-Event-ID`, ekspos `Retry-After` dan `Vary: Origin`. Validasi Origin juga berlaku pada mutasi OTP dan logout.

```json
{
  "asOf": "2026-12-08T08:00:00.000Z",
  "lastEventId": "b12fb5ccb034-17",
  "metrics": {"activeUsers":3,"activeSessions":1,"attendanceRecorded":8},
  "states": {"go":"backend_ready","sqlite":"sqlite_ready","session":"session_open"},
  "session": {"ref":"0152bbbde27ada54f1bf530b106e8742","startedAt":"2026-12-08T07:55:00.000Z",
    "expiresAt":"2026-12-08T09:00:00.000Z","open":true,"registeredStudents":24,"attendanceCount":8}
}
```

`asOf`, cursor dan status transient berasal dari collector di bawah satu lock. Agregat SQLite ditambahkan dengan pembacaan terpisah berbatas satu detik, sehingga agregat merupakan snapshot berkala dan bisa sedikit lebih baru dari cursor. Count sesi memakai sesi dengan status open dan cutoff di masa depan. Ringkasan kelas ditampilkan jika tepat satu sesi terbuka. `activeUsers` menghitung akun unik yang diamati lewat OTP sukses, pembacaan profil atau operasi akademik yang diinstrumentasi selama lima menit terakhir pada proses ini. Ini bukan hitungan pengguna online. `authenticatedSessions` menghitung sesi dengan akses dan batas absolut yang belum kedaluwarsa dan belum dicabut. Device last seen berasal dari check-in terminal terautentikasi yang berhasil. TTL 45 detik. Jika suatu field belum didukung atau observasi sudah lewat TTL, field dihilangkan. Agregat yang menjadi kadaluwarsa akibat event dihilangkan sampai snapshot berikutnya.

```text
: connected

event: telemetry
id: b12fb5ccb034-18
data: {"id":"b12fb5ccb034-18","at":"2026-12-08T08:00:01.000Z","stage":"upload","from":"device","correlation":"7fc2f5252d287a47796d6a4e96ca7195","values":{"jpegBytes":34128,"lastSeenAgeSec":0}}

```

Catalog stage yang diterima ada di `src/lib/contracts.ts`. ID korelasi untuk OTP, capture, dan push serta referensi sesi merupakan HMAC dengan kunci acak per proses. Kunci dan identifier sumber tidak keluar. Field telemetry terbatas pada kode stage, angka tervalidasi, role, referensi buram dan metadata waktu. DTO tidak menerima payload mentah, body OTP, email, token, nama, IP, frame, atau embedding. Presentation Mode menyembunyikan timeline dan inspector.

Go menyimpan hingga 256 event dalam memori, dengan replay maksimal lima menit. Tidak ada DB telemetry. Route SSE hanya melewati timeout respons biasa untuk metode GET pada path stream, memakai deadline tulis per frame, heartbeat 10 detik, revalidasi role/sesi maksimal setiap 10 detik dan durasi koneksi maksimal 60 detik. Cursor kadaluwarsa atau milik proses lain mendapat 409. Klien membuang cursor lama dan memulai dari snapshot baru. 401/403 menghapus state Live, 404 menunjukkan route belum tersedia, dan 429 menghormati `Retry-After`. Klien menutup upaya awal setelah 12 detik, mendeteksi stale setelah 45 detik, dan reconnect dengan backoff. Riwayat maksimal 200 event dengan deduplikasi 500 ID. Demo tidak memasok event ke Live.
