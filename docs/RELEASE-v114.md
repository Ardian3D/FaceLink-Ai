# FaceLink AI 1.0.0-rc.15 (version code 114)

Status: **kandidat rilis lokal, ditandatangani, belum dipublikasikan**.

## Artefak

| Item | Nilai |
|---|---|
| Package | `ai.facelink.app` |
| Version | `1.0.0-rc.15` (code 114) |
| ABI | `arm64-v8a` |
| Ukuran signed | 64.940.523 byte |
| SHA-256 signed | `1692107c3ab598a3ac2de01bebabf23e52ec277b18ac023c654d879efb2c68a9` |
| SHA-256 unsigned | `816c98b1aeecc3aeb9665c3d95cf9cdc4c389d63777e5e4a365dc442e9b3dcb2` |
| Signer SHA-256 | `0b7cd53ecccf7901d276776739d13e715ccb474b0777a1191baf5055acee00d7` (sama v112/v113) |
| Endpoint | `https://api.facelink.online` (tetap, tanpa profil) |

## Perubahan

- Endpoint server permanen dan otomatis; tidak ada menu **Atur server HTTPS**, impor profil, atau aktivitas provisioning endpoint.
- Satu APK untuk seluruh mahasiswa, dosen, dan admin.
- Pinning/override endpoint per perangkat dihapus; TLS tetap divalidasi standar Android.
- Native enrollment upload memakai origin permanen yang sama.

## Instalasi

1. Pastikan endpoint publik aktif (`CHECK-STATUS.cmd` menunjukkan health publik 200).
2. Pasang APK di perangkat ARM64.
3. Buka aplikasi, login OTP, gunakan sesuai role.

## Batasan

- Route DNS `api.facelink.online` belum diaktifkan saat build ini; APK v114 belum dapat dipakai sebelum tunnel route tersedia.
- Pengujian instalasi bersih dan impor akun pada dua HP belum dilakukan.
- Human mode OFF.
- v113 tetap tersedia sebagai fallback UAT LAN (dengan profil).
