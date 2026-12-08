# Konsolidasi direktori FaceLink AI — 8 Desember 2026

Tujuan: satu pusat proyek di `C:\visual-studio-code\facelink-ai`, tanpa menghapus bukti, source unik, firmware rollback, atau material privat.

## Hasil

| Metrik | Sebelum | Sesudah |
|---|---|---|
| Folder FaceLink eksternal (root C: + `C:\visual-studio-code`, di luar proyek) | 36 | **1** |
| Worktree Git | 3 | **1** |
| Ruang bebas C: | 71.047.475.200 B (awal 8 Des) | **105.653.383.168 B** |
| Pertambahan bebas | — | **34.605.907.968 B (32,23 GiB)** |

Rincian: penghapusan `node_modules` historis = 21.881.417.728 B; konsolidasi direktori = 12.724.490.240 B (11,85 GiB). Selisih kecil berasal dari aktivitas sistem selama pengukuran.

## Folder yang dikonsolidasikan (bukan dihapus isinya)

| Asal | Tujuan | Alasan |
|---|---|---|
| `C:\visual-studio-code\.facelink-demo-runtimes` (9,7 GB) | `artifacts/demo-runtimes/` | Evidence, deploy03, checkpoint, Camera Lab, APK |
| `C:\visual-studio-code\.facelink-local-snapshots` (2,0 GB) | `artifacts/local-snapshots/` | Snapshot source per tugas |
| `C:\visual-studio-code\facelink-camera-diagnostics-20261103` | `artifacts/camera-diagnostics-20261103/` | Diagnostik kamera R1–R3 |
| `C:\visual-studio-code\.fl-idf555` (1,18 GB) | `artifacts/idf-legacy/` (dokumen) + sisa dihapus | Lingkungan IDF lama; toolchain pengganti di `C:\fl-idf555` |
| 12 direktori staging Android di root C: | `artifacts/android-staging/<nama>/` + `artifacts/apk/archive/` | Source, config, stage JSON, APK |
| 11 direktori build firmware | `artifacts/firmware/builds/<nama>/` (`facelink_hardened.bin` + partition table) | Image lama dan bukti build |
| `fl005drv-*`, `fl005tmp-*`, `fl02-audit` | `artifacts/misc/` | Eksperimen kecil dan bukti audit UI |
| `facelink-ai-fast02`, `facelink-ai-integration-fl-git01` | Branch Git `wip/fast02-20261208` dan riwayat `integration/fl-git01-source-preservation` | Source unik dipertahankan sebagai commit |

## Folder yang dihapus

`flc03`, `flenr06f`, `flfinal01`, `flfix01`, `flg4r`, `flg4r2`, `flg5b0`, `flkyc01`, `flotp04`, `flqa01`, `flrel01`, `fluni01` (setelah source + APK diarsipkan), `fld4cam01`, `fld4cam01b`, `fld4diag01`, `fld4diag01b`, `fltd`, `fltdb`, `fltdf`, `fltdfb`, `fltsa`, `fltsab`, `fltsp`, `fltspb`, `fl-human01`, `fl-human01b` (setelah komponen/sdkconfig dan image diarsipkan), `.fl-idf555`, serta dua worktree (metadata Git + folder) setelah commit.

## Folder eksternal yang wajib dipertahankan

| Path | Alasan |
|---|---|
| `C:\fl-idf555` | Satu-satunya build root eksternal: source ESP-IDF v5.5.5, toolchain esp-x32, Python env, dan workspace `ws/` (source + build). Path pendek menghindari batas panjang Windows. Terdokumentasi di quickstart. |

`%LOCALAPPDATA%\FaceLinkAI` bukan folder pengembangan: itu runtime privat (database, key DPAPI, TLS, FCM, scope). Tetap di luar repository.

## Rekonsiliasi worktree

- Canonical: commit `df171d1` pada `wip/consolidation-20261208` (583 file).
- fast02: commit `604cbfe` pada `wip/fast02-20261208` (714 file).
- Integration: worktree bersih, branch `integration/fl-git01-source-preservation` dipertahankan.
- Ditemukan **39 tracked path** berubah di kedua worktree dengan isi berbeda (laporan awal 28; daftar bertambah karena perubahan setelahnya). Tidak ada merge buta. Setiap sisi disimpan sebagai commit pada branch masing-masing; divergensi tidak hilang dan dapat ditinjau per file dengan `git diff wip/consolidation-20261208 wip/fast02-20261208`.
- Tidak ada push, tag, atau merge publik.

## Build firmware

- Workspace aktif: `C:\fl-idf555\ws\src` (source) dan `C:\fl-idf555\ws\out` (build).
- Rebuild dari workspace terkonsolidasi: exit 0, image 929.440 byte, SHA-256 `0b4b844ca75f6d266a928ff139e10b3a1ec82f18d69698c0aad76537b2f09248` (sumber dan konfigurasi identik dengan kandidat `e0a840ed…`; hash berbeda karena path build ikut terekam).
- Komponen pihak ketiga (`components/arduino`, `managed_components`, `sdkconfig`) disalin ke `firmware/esp32s3-attendance/` dan di-gitignore; source proyek tetap dilacak Git.

## Verifikasi setelah konsolidasi

- `START-BACKEND.cmd`: health 200, readiness 200, CV worker siap, shutdown exit 0.
- `CHECK-STATUS.cmd`: scope `DEPLOY03-20261208-OWNER28`, cutoff 2026-12-09 07:51 WIB, sesi kosong, 0 template.
- `PROVISION-SCOPE.cmd --check-only`: `PRASYARAT_BOOTSTRAP_OK`.
- Tidak ada proses FaceLink, lock, atau COM yang tertinggal.

## Batasan

- Evidence di `artifacts/demo-runtimes` adalah arsip statis; skrip lama yang menunjuk path lama (mis. venv fast02) tidak lagi dijalankan apa adanya. Tool operasional proyek menggantikannya.
- Arsip tidak masuk Git; kehilangan disk berarti kehilangan evidence. Jangan hapus `artifacts/` tanpa menyalin evidence artikel lebih dulu.
