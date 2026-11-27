@echo off
setlocal
chcp 65001 >nul
cd /d "%~dp0" || exit /b 1
if exist botora.next.exe (
  move /y "botora.next.exe" "botora.exe" >nul 2>nul
  if errorlevel 1 (
    echo Close the running Botora window, then start Botora again to apply the update.
    pause
    exit /b 1
  )
)
if not exist botora.next.exe if exist SHA256SUMS.next move /y "SHA256SUMS.next" "SHA256SUMS" >nul
if not exist botora.exe (
  echo Run this launcher from the extracted Windows development package.
  pause
  exit /b 1
)
set "BOTORA_CONFIG=deploy\botora.v1-dev.example.json"
if exist v1-dev.json set "BOTORA_CONFIG=v1-dev.json"
botora.exe serve -open -config "%BOTORA_CONFIG%"
set "BOTORA_EXIT=%errorlevel%"
if not "%BOTORA_EXIT%"=="0" pause
exit /b %BOTORA_EXIT%
