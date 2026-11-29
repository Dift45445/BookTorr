@echo off
setlocal
set ROOT=C:\Users\sofya\Desktop\booktorr
set DST=%ROOT%\BookTorrGit
cd /d %ROOT%

echo [sync] cmd
robocopy cmd %DST%\cmd /E /XD build >nul
echo [sync] internal
robocopy internal %DST%\internal /E >nul
echo [sync] web
robocopy web %DST%\web /E >nul
echo [sync] scripts
robocopy scripts %DST%\scripts /E /XF find-git.ps1 list-so.ps1 verify-and-sha.ps1 >nul
if exist .github (
  echo [sync] .github
  robocopy .github %DST%\.github /E >nul
)

echo [sync] android sources
robocopy android\app\src\main\java %DST%\android\app\src\main\java /E >nul
robocopy android\app\src\main\res %DST%\android\app\src\main\res /E >nul
copy /y android\app\src\main\AndroidManifest.xml %DST%\android\app\src\main\AndroidManifest.xml >nul
copy /y android\app\build.gradle %DST%\android\app\build.gradle >nul
copy /y android\app\proguard-rules.pro %DST%\android\app\proguard-rules.pro >nul
copy /y android\build.gradle %DST%\android\build.gradle >nul
copy /y android\gradle.properties %DST%\android\gradle.properties >nul
copy /y android\settings.gradle %DST%\android\settings.gradle >nul
if exist android\gradlew.bat copy /y android\gradlew.bat %DST%\android\gradlew.bat >nul
if exist android\gradle\wrapper robocopy android\gradle\wrapper %DST%\android\gradle\wrapper /E >nul

echo [sync] dist binaries
robocopy dist %DST%\dist /E /XD data >nul
copy /y dist\SHA256SUMS.txt %DST%\dist\SHA256SUMS.txt >nul

echo [sync] cleanup stale build artefacts in public tree
if exist %DST%\android\app\src\main\jniLibs rmdir /s /q %DST%\android\app\src\main\jniLibs
if exist %DST%\android\app\build rmdir /s /q %DST%\android\app\build
if exist %DST%\android\.gradle rmdir /s /q %DST%\android\.gradle
if exist %DST%\android\local.properties del /q %DST%\android\local.properties
if exist %DST%\android\app\build\outputs rmdir /s /q %DST%\android\app\build\outputs

cd /d %DST%
"C:\Users\sofya\AppData\Local\GitHubDesktop\app-3.6.4\resources\app\git\cmd\git.exe" add -A
echo [sync] staged changes:
"C:\Users\sofya\AppData\Local\GitHubDesktop\app-3.6.4\resources\app\git\cmd\git.exe" status --porcelain
echo SYNC_DONE
