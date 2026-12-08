# FaceLink AI 1.0.0-rc.16 (version code 115)

Status: kandidat lokal, ditandatangani, belum dipublikasikan. Perbaikan bug endpoint publik/OTP.

## Artefak

| Item | Nilai |
|---|---|
| Package / ABI | `ai.facelink.app` / `arm64-v8a` |
| Version | `1.0.0-rc.16` (115) |
| Signed SHA-256 | `96579d5762cebffdd7f5d9e219143f21990527d8adb3bbaa3d4654d35ffab91d` |
| Unsigned SHA-256 | `13bc34ba326ef5e80c34c76366632c6e73be53e3a61d054ecd02c9158a183955` |
| Signer SHA-256 | `0b7cd53ecccf7901d276776739d13e715ccb474b0777a1191baf5055acee00d7` |
| Endpoint | `https://api.facelink.online` |

## Perbaikan

- Resolver DNS aplikasi: bila resolver sistem gagal (umum pada Wi-Fi kampus), kueri A diulang ke `1.1.1.1` lalu `8.8.8.8`. Hanya resolusi nama; validasi TLS/hostname tetap.
- Pesan galat jaringan menyebut internet/DNS.
- Tidak ada perubahan endpoint, auth, rate limit, atau otorisasi.

## Bukti backend (8 Des 2026)

- `GET /api/v1/healthz` dan `/api/v1/readyz` publik = 200; `/healthz` tanpa prefix = 404 (memang tidak ada).
- `POST /api/v1/auth/email/request` publik = 202; baris `email_otp_challenges.delivery` menjadi `delivered` (Resend menerima pesan).
- Resend API langsung = 200 dengan message id.
