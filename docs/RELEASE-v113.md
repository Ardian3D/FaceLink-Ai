# FaceLink AI 1.0.0-rc.14 (version code 113)

Status: **kandidat rilis lokal — belum dipublikasikan**. Tidak ada GitHub Release, tag, atau push.

## Artefak

| Item | Nilai |
|---|---|
| Package | `ai.facelink.app` |
| Version | `1.0.0-rc.14` (code 113) |
| ABI | `arm64-v8a` |
| Ukuran | 74.987.749 byte |
| SHA-256 | `905e78c268f9db7e1408079190d34d554d5c7d98ec02751f75c63a28fd9b67ba` |
| Signer SHA-256 | `0b7cd53ecccf7901d276776739d13e715ccb474b0777a1191baf5055acee00d7` (sama dengan v112) |
| Endpoint bawaan | `https://192.168.1.5:8844` (ganti lewat Atur server HTTPS) |

## Perubahan

- Tombol **Atur server HTTPS** pada halaman awal: impor profil endpoint bertanda tangan dari operator, konfirmasi, lalu login ulang.
- Perbaikan alur endpoint/native capture yang dibawa dari v112.

## Kebutuhan

- Android ARM64 (8.0+).
- Profil endpoint bertanda tangan (berlaku ±10 menit) untuk jaringan yang dipakai.
- Backend FaceLink berjalan dan CA FaceLink tepercaya.

## Instalasi

1. Salin APK ke perangkat, buka lewat Files, izinkan pemasangan dari sumber ini.
2. Jalankan `BUAT-PROFIL-ENDPOINT.cmd` di laptop server; buka file yang dicetak.
3. Di aplikasi: **Atur server HTTPS** → tempel seluruh isi profil → **Gunakan server** → buka ulang aplikasi.
4. Login dengan OTP. Kode OTP ditampilkan `CHECK-STATUS.cmd` pada mode private outbox.

## Batasan yang diketahui

- Instalasi bersih pada dua HP dan impor profil belum diuji pada perangkat.
- Dual push simultan, duplikasi fisik, dan kestabilan kamera belum lulus.
- Human mode OFF; aplikasi saat ini dipakai dengan scope sintetis.
- Endpoint final `api.facelink.online` belum dikonfigurasi.

## Publikasi (belum dilakukan)

Lihat `PUBLISHING.md` di folder artefak. Jangan publikasikan sebelum persetujuan Owner dan penyelesaian butir batasan di atas.
