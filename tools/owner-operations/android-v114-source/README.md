# Source delta APK v114 (endpoint permanen)

Base build tree: `C:\fr1` (v113). Perubahan:
- `src/features/api/config.ts`: default produksi `https://api.facelink.online`.
- `app/index.tsx`: tombol "Atur server HTTPS" dihapus.
- `AndroidManifest.xml`: `EndpointProvisionActivity` dihapus.
- `EndpointProvisionActivity.kt`: dihapus.
- `MainApplication.kt`: override OkHttp endpoint dihapus.
- `EnrollmentUpload.kt`: origin tetap `https://api.facelink.online`; tanpa BackendEndpoint.
- `nativeUpload.ts`/`pilotScope.ts`: izinkan origin permanen.
- `android/app/build.gradle`: versionCode 114, versionName 1.0.0-rc.15.
- Build env: `EXPO_PUBLIC_FACELINK_DYNAMIC_ENDPOINT=0`, `EXPO_PUBLIC_FACELINK_API_BASE_URL=https://api.facelink.online`.

File `before/` adalah kondisi v113; `after/` kondisi v114.

Catatan build: `node_modules/react-native-vision-camera-face-detector/android/build.gradle` di build tree menunjuk source detector absolut. Setelah konsolidasi, path dipindahkan ke `tools/owner-operations/android-build/detector-kotlin` (berisi `Cam02FrameStore.kt` dkk). Tanpa perbaikan ini, build v114 gagal `Unresolved reference 'Cam02FrameStore'`.
