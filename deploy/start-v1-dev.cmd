@echo off
setlocal
chcp 65001 >nul
cd /d "%~dp0" || exit /b 1
if exist bothub.next.exe (
  move /y "bothub.next.exe" "bothub.exe" >nul 2>nul
  if errorlevel 1 (
    echo Close the running BotHub window, then start BotHub again to apply the update.
    pause
    exit /b 1
  )
)
if not exist bothub.next.exe if exist SHA256SUMS.next move /y "SHA256SUMS.next" "SHA256SUMS" >nul
if not exist bothub.exe (
  echo Run this launcher from the extracted Windows development package.
  pause
  exit /b 1
)
set "BOTHUB_CONFIG=deploy\bothub.v1-dev.example.json"
if exist v1-dev.json set "BOTHUB_CONFIG=v1-dev.json"
bothub.exe serve -open -config "%BOTHUB_CONFIG%"
set "BOTHUB_EXIT=%errorlevel%"
if not "%BOTHUB_EXIT%"=="0" pause
exit /b %BOTHUB_EXIT%
