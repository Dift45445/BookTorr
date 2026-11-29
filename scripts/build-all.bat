@echo off
setlocal
set GOEXE=%GOEXE%
if "%GOEXE%"=="" set GOEXE=go
cd /d %~dp0..

echo [1/5] booktorr.exe (windows)
"%GOEXE%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr.exe ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [2/5] booktorr-linux-amd64
set GOOS=linux
set GOARCH=amd64
set CGO_ENABLED=0
"%GOEXE%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr-linux-amd64 ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [3/5] booktorr-linux-arm64
set GOARCH=arm64
"%GOEXE%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr-linux-arm64 ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [4/5] booktorr-linux-armv7
set GOARCH=arm
set GOARM=7
"%GOEXE%" build -tags fts5 -trimpath -ldflags "-s -w" -o dist\booktorr-linux-armv7 ./cmd/booktorr
if errorlevel 1 exit /b 1

echo [5/5] android jniLibs libbooktorr.so
set GOOS=android
set GOARCH=arm64
"%GOEXE%" build -tags fts5 -trimpath -ldflags "-s -w -checklinkname=0" -o android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so ./cmd/booktorr
if errorlevel 1 exit /b 1

echo ALL_GO_BUILDS_OK
