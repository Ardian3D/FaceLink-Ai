@echo off
setlocal
set "FL_PY=%~dp0services\face-engine\.venv\Scripts\python.exe"
if defined FACELINK_PYTHON set "FL_PY=%FACELINK_PYTHON%"
if not exist "%FL_PY%" (
  echo Python FaceLink belum tersedia. Setel FACELINK_PYTHON atau pasang lingkungan CV proyek.
  exit /b 1
)
"%FL_PY%" "%~dp0tools\owner-operations\operate.py" esp32 --port COM4 %*
exit /b %ERRORLEVEL%
