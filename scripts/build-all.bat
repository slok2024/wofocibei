@echo off
setlocal
cd /d "%~dp0\.."
echo ============================================
echo  CBETA-Zen Build Script (32-bit and 64-bit)
echo  Using CGO_ENABLED=0 and tag sqlite_fts5
echo ============================================

if not exist "bin" mkdir bin
set CGO_ENABLED=0
set GOOS=windows

echo [1/4] Building server windows/amd64...
set GOARCH=amd64
go build -tags sqlite_fts5 -ldflags "-s -w -H windowsgui" -o CBETA-Zen-64.exe ./cmd/server
if errorlevel 1 goto fail

echo [2/4] Building server windows/386...
set GOARCH=386
go build -tags sqlite_fts5 -ldflags "-s -w -H windowsgui" -o CBETA-Zen-32.exe ./cmd/server
if errorlevel 1 goto fail

echo [3/4] Building builddb windows/amd64...
set GOARCH=amd64
go build -tags sqlite_fts5 -ldflags "-s -w" -o bin\builddb-64.exe ./cmd/builddb
if errorlevel 1 goto fail

echo [4/4] Building builddb windows/386...
set GOARCH=386
go build -tags sqlite_fts5 -ldflags "-s -w" -o bin\builddb-32.exe ./cmd/builddb
if errorlevel 1 goto fail

echo.
echo All binaries built successfully!
dir CBETA-Zen-*.exe bin\builddb-*.exe
pause
exit /b 0

:fail
echo Build failed! Make sure Go 1.26+ is installed and in PATH.
pause
exit /b 1
