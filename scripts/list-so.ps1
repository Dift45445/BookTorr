$files = @(
  "C:\Users\sofya\Desktop\booktorr\android\app\build\intermediates\merged_jni_libs\debug\out\arm64-v8a\libbooktorr.so",
  "C:\Users\sofya\Desktop\booktorr\android\app\build\intermediates\stripped_native_libs\debug\out\lib\arm64-v8a\libbooktorr.so",
  "C:\Users\sofya\Desktop\booktorr\android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so",
  "C:\Users\sofya\Desktop\booktorr\dist\booktorr.apk",
  "C:\Users\sofya\Desktop\booktorr\android\app\build\outputs\apk\debug\app-debug.apk"
)
foreach ($f in $files) {
  if (Test-Path $f) {
    $h = (Get-FileHash $f -Algorithm SHA256).Hash
    $fi = Get-Item $f
    Write-Host ("{0} | {1} | {2} bytes" -f $h, $fi.LastWriteTime.ToString("yyyy-MM-dd HH:mm:ss"), $fi.Length)
  } else {
    Write-Host "MISSING: $f"
  }
}
