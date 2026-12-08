@echo off
setlocal
set "FL_PY=%~dp0services\face-engine\.venv\Scripts\python.exe"
if defined FACELINK_PYTHON set "FL_PY=%FACELINK_PYTHON%"
if not exist "%FL_PY%" (
  echo Python FaceLink belum tersedia di "%FL_PY%".
  echo Pasang lingkungan CV proyek atau setel FACELINK_PYTHON ke python.exe yang memiliki OpenCV.
  exit /b 1
)
"%FL_PY%" "%~dp0tools\owner-operations\operate.py" start %*
exit /b %ERRORLEVEL%
