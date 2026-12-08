# Arsitektur FaceLink Live

Vite menyajikan halaman React dengan React Flow sebagai peta utama. Quick controls mengatur viewport, sementara pemilihan node, koneksi, atau event membuka inspector. Komponen visual membaca snapshot, status dan riwayat yang sama melalui reducer. Tailwind menyediakan utility dan reset, CSS lokal memuat gaya canvas serta tokens merek, dan Lucide menyediakan ikon. Font dilayani dari bundle lokal.

- `src/lib/contracts.ts` mendefinisikan komponen, link, kode stage, event, snapshot dan antarmuka observer.
- `src/lib/demo.ts` menyediakan fixture dan urutan deterministik. Jam berjalan hanya saat Play. Pause menghentikan penjadwalan event berikutnya.
- `src/lib/live.ts` membaca snapshot lalu HTTPS SSE terautentikasi. Adapter memetakan field yang diterima ke skema aman sebelum mengirimnya ke reducer.
- `src/lib/state.ts` menyimpan snapshot dan paling banyak 200 event. Saat koneksi putus, ringkasan dan status live disembunyikan dan timeline dibiarkan sebagai Historical. Penolakan akses menghapus snapshot dan riwayat dari state, termasuk pilihan inspector.
- `src/components` merender peta, rel aktivitas dan inspector. Highlight mengacu pada stage serta arah link yang diobservasi. Peringatan dan penolakan mempertahankan highlight tanpa melanjutkan aliran seolah sukses.

API browser memakai OTP Admin dan cookie HTTPS host-only dari backend Go Owner. Backend menyimpan replay telemetry di memori dan mengalirkan event terotorisasi melalui SSE. Source backend dan cara reproduksi dimuat di catatan integrasi.

Terminal ESP32-S3 mengirim JPEG ke Go melalui LAN. Cloudflare Tunnel melayani jalur API publik Android. Activity mengelompokkan event berdasarkan correlation ID dan memakai zona waktu browser dengan opsi WIB (Jakarta).

Liveness backend, kesehatan tunnel, deteksi wajah, kemiripan, commit presensi, penerimaan provider, dan penerimaan perangkat diperlakukan sebagai observasi berbeda. Mode Presentation menyembunyikan timeline dan inspector. Skema frontend hanya memuat role, referensi buram dan metrik operasional. Gambar sintetis kamera berada di Demo dan tidak mengambil gambar dari perangkat.
