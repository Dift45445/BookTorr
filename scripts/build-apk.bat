@echo off
setlocal
cd /d C:\Users\sofya\Desktop\booktorr

if exist android\app\build rmdir /s /q android\app\build
if not exist android\local.properties echo sdk.dir=C:/Users/sofya/AppData/Local/Android/Sdk> android\local.properties

set JAVA_HOME=C:\Program Files\Microsoft\jdk-17.0.20.101-hotspot
"C:\Users\sofya\.gradle\wrapper\dists\gradle-7.5.1-bin\7jzzequgds1hbszbhq3npc5ng\gradle-7.5.1\bin\gradle.bat" -p android assembleDebug --no-daemon
if errorlevel 1 exit /b 1

copy /y android\app\build\outputs\apk\debug\app-debug.apk dist\booktorr.apk
echo APK_OK
