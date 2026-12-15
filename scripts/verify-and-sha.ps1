$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$dist = Join-Path $root "dist"
$apk = Join-Path $dist "booktorr.apk"
$jni = Join-Path $root "android\app\src\main\jniLibs\arm64-v8a\libbooktorr.so"
$tmp = Join-Path $env:TEMP "booktorr-apk-check2"
if (Test-Path $tmp) { Remove-Item -Recurse -Force $tmp }
New-Item -ItemType Directory -Path $tmp | Out-Null
tar -xf $apk -C $tmp "lib/arm64-v8a/libbooktorr.so" 2>$null
$apkSo = Join-Path $tmp "lib\arm64-v8a\libbooktorr.so"
if (-not (Test-Path $apkSo)) { Write-Host "MISSING libbooktorr.so inside APK"; exit 1 }
$a = (Get-FileHash $jni -Algorithm SHA256).Hash
$b = (Get-FileHash $apkSo -Algorithm SHA256).Hash
if ($a -eq $b) { Write-Host "SO_MATCH_OK $a" } else { Write-Host "SO_MISMATCH jni=$a apk=$b"; exit 1 }

$names = @("booktorr.exe", "booktorr-linux-amd64", "booktorr-linux-arm", "booktorr-linux-arm64", "booktorr-linux-armv7", "booktorr.apk")
$lines = @()
foreach ($n in $names) {
    $p = Join-Path $dist $n
    if (-not (Test-Path $p)) { Write-Host "MISSING $n"; exit 1 }
    $h = (Get-FileHash $p -Algorithm SHA256).Hash
    $lines += "$h  $n"
    Write-Host "$h  $n"
}
Set-Content -LiteralPath (Join-Path $dist "SHA256SUMS.txt") -Value $lines -Encoding ASCII
Write-Host "SHA256SUMS_UPDATED"
