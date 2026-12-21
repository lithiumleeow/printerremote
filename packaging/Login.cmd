@echo off
setlocal
set "arch=amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "arch=arm64"
if /i "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "arch=arm64"
set "PB_APP=%~dp0clients\windows-%arch%\PrintBridge.exe"
echo PrintBridge - Start in the system tray at sign-in for this Windows user
echo [1] Enable   [2] Disable   [3] Cancel
choice /c 123 /n
if errorlevel 3 exit /b 0
set "PB_CHANGE=%errorlevel%"
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -Command "$ErrorActionPreference='Stop'; $path=Join-Path ([Environment]::GetFolderPath('Startup')) 'PrintBridge.lnk'; $link=(New-Object -ComObject WScript.Shell).CreateShortcut($path); if ((Test-Path -LiteralPath $path) -and $link.Description -ne 'PrintBridge login shortcut') {throw 'An unrelated shortcut already exists'}; if ($env:PB_CHANGE -eq '1') {if (!(Test-Path -LiteralPath $env:PB_APP)) {throw 'Extract the full ZIP first'}; $link.TargetPath=$env:PB_APP; $link.WorkingDirectory=[IO.Path]::GetDirectoryName($env:PB_APP); $link.Description='PrintBridge login shortcut'; $link.Arguments='-no-browser'; $link.WindowStyle=7; $link.Save(); Write-Output 'Enabled'} elseif ($env:PB_CHANGE -eq '2') {if(Test-Path -LiteralPath $path){Remove-Item -LiteralPath $path}; Write-Output 'Disabled'}"
pause
