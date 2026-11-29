@echo off
setlocal
set GO=C:\Users\sofya\go_sdk\go\bin\go.exe
cd /d C:\Users\sofya\Desktop\booktorr

echo [1/1] android jniLibs libbooktorr.so
set GOOS=android
set GOARCH=arm64
set CGO_ENABLED=0
%GO% build -tags fts5 -trimpath -ldflags "-s -w -checklinkname=0" -o android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so ./cmd/booktorr
if errorlevel 1 exit /b 1

copy /Y android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so dist\libbooktorr.so
if errorlevel 1 exit /b 1

echo LIBBOOKTORR_SO_BUILT
endlocal