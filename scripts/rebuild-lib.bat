@echo off
setlocal
cd /d "%~dp0.."
set "GO=%GOEXE%"
if not defined GO (
    for %%I in (go.exe) do set "GO=%%~$PATH:I"
)
if not defined GO if exist "%USERPROFILE%\go_sdk\go\bin\go.exe" set "GO=%USERPROFILE%\go_sdk\go\bin\go.exe"
if not defined GO (
    echo go not found; set GOEXE or add go to PATH
    exit /b 1
)

echo [1/1] android jniLibs libbooktorr.so
set "GOOS=android"
set "GOARCH=arm64"
set "CGO_ENABLED=0"
if not exist "android\app\src\main\jniLibs\arm64-v8a" mkdir "android\app\src\main\jniLibs\arm64-v8a"
"%GO%" build -tags fts5 -trimpath -ldflags "-s -w -checklinkname=0" -o android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so ./cmd/booktorr
if errorlevel 1 exit /b 1

if not exist "dist" mkdir "dist"
copy /Y android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so dist\libbooktorr.so
if errorlevel 1 exit /b 1

echo LIBBOOKTORR_SO_BUILT
endlocal
