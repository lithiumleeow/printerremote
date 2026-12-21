@echo off
setlocal
set "arch=amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "arch=arm64"
if /i "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "arch=arm64"
set "app=%~dp0clients\windows-%arch%\PrintBridge.exe"
if not exist "%app%" (
  echo Please extract the entire PrintBridge ZIP before running Start.cmd.
  pause
  exit /b 1
)
if /i "%~1"=="-no-browser" (
  start "PrintBridge" /min "%app%" -no-browser
) else (
  start "PrintBridge" /min "%app%"
)
