@echo off
setlocal
if "%~1"=="" (
  echo Pemakaian: PROVISION-SCOPE.cmd DEPLOY03-YYYYMMDD-NAMA
  echo Contoh:   PROVISION-SCOPE.cmd DEPLOY03-20261208-DEMO
  echo Perintah ini hanya untuk runtime baru; jangan dipakai pada scope yang sudah berjalan.
  exit /b 1
)
set "FL_PY=%~dp0services\face-engine\.venv\Scripts\python.exe"
if defined FACELINK_PYTHON set "FL_PY=%FACELINK_PYTHON%"
if not exist "%FL_PY%" (
  echo Python FaceLink belum tersedia. Setel FACELINK_PYTHON atau pasang lingkungan CV proyek.
  exit /b 1
)
"%FL_PY%" "%~dp0tools\owner-operations\provision-scope.py" --run %*
exit /b %ERRORLEVEL%
