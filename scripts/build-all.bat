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

echo [1/5] booktorr.exe (windows)
"%GO%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr.exe ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [2/5] booktorr-linux-amd64
set GOOS=linux
set GOARCH=amd64
set CGO_ENABLED=0
"%GO%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr-linux-amd64 ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [3/5] booktorr-linux-arm64
set GOARCH=arm64
"%GO%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr-linux-arm64 ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [4/5] booktorr-linux-armv7
set GOARCH=arm
set GOARM=7
"%GO%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr-linux-armv7 ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [5/5] android jniLibs libbooktorr.so
set GOOS=android
set GOARCH=arm64
set GOARM=
if not exist "android\app\src\main\jniLibs\arm64-v8a" mkdir "android\app\src\main\jniLibs\arm64-v8a"
"%GO%" build -tags fts5 -trimpath -ldflags "-s -w -checklinkname=0" -o android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so ./cmd/booktorr
if errorlevel 1 exit /b 1

echo ALL_GO_BUILDS_OK
