@echo off
setlocal
cd /d %~dp0..

if exist android\app\build rmdir /s /q android\app\build
rem sdk.dir is written by build-apk.ps1 from $env:ANDROID_HOME

rem JAVA_HOME is resolved by build-apk.ps1
gradle -p android assembleDebug --no-daemon
if errorlevel 1 exit /b 1

copy /y android\app\build\outputs\apk\debug\app-debug.apk dist\booktorr.apk
echo APK_OK


