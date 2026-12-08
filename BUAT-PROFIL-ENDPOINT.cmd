@echo off
setlocal
set "IP=%~1"
if "%IP%"=="" set "IP=10.134.233.103"
set "TLS=%LOCALAPPDATA%\FaceLinkAI\BackendPrivate\TLS\final-20261125\meong-20261205-10.134.233.103"
set "CA=%LOCALAPPDATA%\FaceLinkAI\BackendPrivate\TLS\final-20261125\ca-public.pem"
set "DIRP=%LOCALAPPDATA%\FaceLinkAI\EndpointProfiles"
if not exist "%DIRP%" mkdir "%DIRP%"
for /f "tokens=1-4 delims=/: " %%a in ("%DATE%") do set "D=%%a%%b%%c"
set "OUT=%DIRP%\meong-%RANDOM%.txt"
where node >nul 2>nul
if errorlevel 1 (
  echo Node.js tidak ditemukan di PATH. Pasang Node atau jalankan dari folder proyek dengan node.exe tersedia.
  exit /b 1
)
node "%~dp0tools\owner-operations\make-endpoint-profile.mjs" %IP% "%TLS%\server-leaf.pem" "%TLS%\server-leaf-key.pem" "%CA%" "%OUT%"
if errorlevel 1 (
  echo Pembuatan profil gagal. Periksa IP, masa berlaku leaf, dan kecocokan kunci.
  exit /b 1
)
echo Profil dibuat: %OUT%
echo Buka file teks itu, salin SELURUH isinya, lalu tempel di aplikasi FaceLink - Atur server HTTPS.
echo Profil hanya berlaku sekitar 10 menit; buat ulang bila kedaluwarsa.
