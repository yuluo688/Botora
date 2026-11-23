@echo off
setlocal
set "BOTHUB_PACKAGE=%~dp0bin\v1-dev-workspace-continuity-20261120\bothub-v1-dev-windows-amd64"
set "BOTHUB_RELEASE=%~dp0bin\v1-dev-interactive-web-20261120\bothub-v1-dev-windows-amd64.zip"
if not exist "%BOTHUB_PACKAGE%\bothub.exe" if not exist "%BOTHUB_PACKAGE%\bothub.next.exe" goto :missing
if not exist "%BOTHUB_PACKAGE%\start-v1-dev.cmd" goto :missing
call "%BOTHUB_PACKAGE%\start-v1-dev.cmd"
exit /b %errorlevel%

:missing
echo The local BotHub installation is incomplete. The current release is:
echo "%BOTHUB_RELEASE%"
echo If reinstalling, keep the existing v1-dev.json and data directory.
pause
exit /b 1
