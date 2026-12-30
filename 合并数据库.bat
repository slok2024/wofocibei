@echo off
setlocal
cd /d "%~dp0"
echo ============================================
echo  CBETA-Zen Database Merge and SHA-256 Check
echo ============================================
if not exist "cbeta-zen.db.part1" (
  echo [ERROR] cbeta-zen.db.part1 not found in this folder.
  echo Please download cbeta-zen.db.part1 and cbeta-zen.db.part2 from GitHub Releases first.
  pause
  exit /b 1
)
if not exist "cbeta-zen.db.part2" (
  echo [ERROR] cbeta-zen.db.part2 not found in this folder.
  pause
  exit /b 1
)
if exist "cbeta-zen.db" (
  choice /C YN /M "cbeta-zen.db already exists. Re-merge and overwrite?"
  if errorlevel 2 goto verify
)
echo Merging parts... (takes a few seconds)
copy /b "cbeta-zen.db.part1"+"cbeta-zen.db.part2" "cbeta-zen.db" >nul
if errorlevel 1 (
  echo [ERROR] Merge failed. Check free disk space (need 3.6 GB free).
  pause
  exit /b 1
)

:verify
echo Calculating SHA-256 hash of cbeta-zen.db (takes ~20 seconds)...
set "ACTUAL="
for /f "skip=1 tokens=1" %%a in ('certutil -hashfile "cbeta-zen.db" SHA256') do if not defined ACTUAL set "ACTUAL=%%a"
echo Actual SHA-256: %ACTUAL%

if exist "SHA256SUMS.txt" (
  set "EXPECT="
  for /f "tokens=1,2" %%a in (SHA256SUMS.txt) do if "%%b"=="cbeta-zen.db" set "EXPECT=%%a"
  echo Expect SHA-256: %EXPECT%
  if /I "%ACTUAL%"=="%EXPECT%" (
    echo [OK] SHA-256 CHECK PASSED! Database is 100%% intact.
  ) else (
    echo [FAIL] SHA-256 MISMATCH! Please re-download the parts.
  )
) else (
  echo Tip: Download SHA256SUMS.txt into this folder for automatic hash verification.
)

echo.
echo Next step: double-click CBETA-Zen-64.exe (or CBETA-Zen-32.exe) to start!
pause
