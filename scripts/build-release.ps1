# BookTorr release build v1.0.3.
#
# Builds the signed release artifact set into dist/ without touching dist/data.
# The Android APK is signed with the release keystore from
# android/keystore.properties (or BOOKTORR_* environment vars).
#
# Usage:
#   powershell -File scripts\build-release.ps1
#   powershell -File scripts\build-release.ps1 -Offline
param(
    [switch]$Offline,
    [switch]$SkipApk,
    [string]$GradlePath = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$dist = Join-Path $root "dist"
$androidDir = Join-Path $root "android"
$jniDir = Join-Path $androidDir "app\src\main\jniLibs\arm64-v8a"

function Find-Go {
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    foreach ($candidate in @(
        (Join-Path $env:USERPROFILE "go_sdk\go\bin\go.exe"),
        (Join-Path $env:USERPROFILE "go\bin\go.exe"),
        "C:\Program Files\Go\bin\go.exe",
        "C:\Go\bin\go.exe"
    )) {
        if (Test-Path $candidate) { return $candidate }
    }
    throw "go not found; add it to PATH"
}

$keystorePropertiesFile = Join-Path $androidDir "keystore.properties"
$hasKeystoreFile = Test-Path $keystorePropertiesFile
$hasKeystoreEnv = $env:BOOKTORR_KEYSTORE_FILE -or $env:BOOKTORR_KEYSTORE_PASSWORD -or $env:BOOKTORR_KEY_ALIAS -or $env:BOOKTORR_KEY_PASSWORD
if (-not $hasKeystoreFile -and -not $hasKeystoreEnv -and -not $SkipApk) {
    throw "release signing is not configured: android/keystore.properties or BOOKTORR_* env vars are required"
}

$go = Find-Go
New-Item -ItemType Directory -Force -Path $dist | Out-Null

# Only remove previous release artifact files; preserve dist/data and other folders.
$releaseNames = @(
    "booktorr.exe",
    "booktorr-linux-amd64",
    "booktorr-linux-arm64",
    "booktorr-linux-armv7",
    "booktorr-linux-arm",
    "booktorr.apk",
    "libbooktorr.so",
    "SHA256SUMS.txt"
)
foreach ($name in $releaseNames) {
    $path = Join-Path $dist $name
    if (Test-Path -LiteralPath $path) {
        Remove-Item -LiteralPath $path -Force
    }
}

Write-Host "BookTorr release build"
Write-Host "  output: $dist"

$oldGOOS = $env:GOOS
$oldGOARCH = $env:GOARCH
$oldGOARM = $env:GOARM
$oldCGO = $env:CGO_ENABLED
$env:CGO_ENABLED = "0"
$appVersion = "1.0.3"
$appChannel = "release"
$appCommit = "v1.0.3"
$buildDate = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$ldflags = "-s -w -X booktorr/internal/version.Version=$appVersion -X booktorr/internal/version.Channel=$appChannel -X booktorr/internal/version.Commit=$appCommit -X booktorr/internal/version.BuildDate=$buildDate"

function Build-Go([string]$goos, [string]$goarch, [string]$goarm, [string]$output, [string]$extraLdflags = "") {
    $env:GOOS = $goos
    $env:GOARCH = $goarch
    $env:GOARM = $goarm
    if ($goarm) {
        $env:GOARM = $goarm
    } else {
        Remove-Item Env:GOARM -ErrorAction SilentlyContinue
    }
    $flags = $ldflags
    if ($extraLdflags) { $flags = "$flags $extraLdflags" }
    $outPath = Join-Path $dist $output
    Write-Host ("building {0} (GOOS={1} GOARCH={2}{3})" -f $output, $goos, $goarch, $(if ($goarm) { " GOARM=$goarm" } else { "" }))
    & $go build -tags fts5 -trimpath -ldflags $flags -o $outPath ./cmd/booktorr
    if ($LASTEXITCODE -ne 0) { throw "go build failed for $output (exit $LASTEXITCODE)" }
}

try {
    Push-Location $root
    Build-Go "windows" "amd64" "" "booktorr.exe"
    Build-Go "linux" "amd64" "" "booktorr-linux-amd64"
    Build-Go "linux" "arm64" "" "booktorr-linux-arm64"
    Build-Go "linux" "arm" "7" "booktorr-linux-armv7"
    Build-Go "linux" "arm" "6" "booktorr-linux-arm"
    Build-Go "android" "arm64" "" "libbooktorr.so" "-checklinkname=0"

    New-Item -ItemType Directory -Force -Path $jniDir | Out-Null
    Copy-Item -LiteralPath (Join-Path $dist "libbooktorr.so") -Destination (Join-Path $jniDir "libbooktorr.so") -Force
    Write-Host "  native: $jniDir\libbooktorr.so"
} finally {
    Pop-Location
    $env:GOOS = $oldGOOS
    $env:GOARCH = $oldGOARCH
    if ($oldGOARM) { $env:GOARM = $oldGOARM } else { Remove-Item Env:GOARM -ErrorAction SilentlyContinue }
    $env:CGO_ENABLED = $oldCGO
}

if (-not $SkipApk) {
    $sdk = $env:ANDROID_HOME
    if (-not $sdk) { $sdk = $env:ANDROID_SDK_ROOT }
    if (-not $sdk) { $sdk = Join-Path $env:LOCALAPPDATA "Android\Sdk" }
    if (-not (Test-Path $sdk)) { throw "Android SDK not found" }
    $localProperties = Join-Path $androidDir "local.properties"
    Set-Content -LiteralPath $localProperties -Value ("sdk.dir=" + $sdk.Replace("\", "/")) -Encoding ASCII

    $jdk17 = Get-ChildItem "C:\Program Files\Microsoft\jdk-17*" -Directory -ErrorAction SilentlyContinue |
        Select-Object -First 1
    if ($jdk17) { $env:JAVA_HOME = $jdk17.FullName }

    if (-not $GradlePath) {
        $gradleCommand = Get-Command gradle -ErrorAction SilentlyContinue
        if ($gradleCommand) { $GradlePath = $gradleCommand.Source }
    }
    if (-not $GradlePath) {
        $cached = Get-ChildItem (Join-Path $env:USERPROFILE ".gradle\wrapper\dists") -Directory -ErrorAction SilentlyContinue |
            ForEach-Object { Get-ChildItem $_.FullName -Recurse -File -Filter gradle.bat -ErrorAction SilentlyContinue } |
            Where-Object { $_.FullName -match "gradle-7\.5\.1" } |
            Select-Object -First 1
        if ($cached) { $GradlePath = $cached.FullName }
    }
    if (-not $GradlePath) { throw "Gradle not found; pass -GradlePath" }

    $arguments = @("-p", $androidDir, "assembleRelease", "--no-daemon")
    if ($Offline) { $arguments += "--offline" }
    Write-Host "gradle: assembleRelease (release signing)"
    & $GradlePath @arguments
    if ($LASTEXITCODE -ne 0) { throw "Gradle build failed with exit code $LASTEXITCODE" }

    $apk = Join-Path $androidDir "app\build\outputs\apk\release\app-release.apk"
    if (-not (Test-Path $apk)) { throw "release APK was not produced: $apk" }
    Copy-Item -LiteralPath $apk -Destination (Join-Path $dist "booktorr.apk") -Force

    # Verify that the native library inside the APK is exactly the built .so.
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead($apk)
    try {
        $entry = $zip.GetEntry("lib/arm64-v8a/libbooktorr.so")
        if (-not $entry) { throw "APK does not contain lib/arm64-v8a/libbooktorr.so" }
        $sha = [System.Security.Cryptography.SHA256]::Create()
        try {
            $stream = $entry.Open()
            try { $insideHash = ([BitConverter]::ToString($sha.ComputeHash($stream))).Replace("-", "") }
            finally { $stream.Dispose() }
        } finally { $sha.Dispose() }
    } finally { $zip.Dispose() }
    $builtHash = (Get-FileHash (Join-Path $dist "libbooktorr.so") -Algorithm SHA256).Hash
    if ($insideHash -ne $builtHash) {
        throw "APK native library mismatch: apk=$insideHash built=$builtHash"
    }
    Write-Host "  apk:    booktorr.apk (release, signed)"
    Write-Host "  so:     $builtHash (APK match)"
}

$names = Get-ChildItem -LiteralPath $dist -File |
    Where-Object { $_.Name -ne "SHA256SUMS.txt" -and $releaseNames -contains $_.Name } |
    Sort-Object Name
$lines = @()
foreach ($file in $names) {
    $hash = (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash
    $lines += "{0}  {1}" -f $hash, $file.Name
}
if ($lines.Count -lt 7 -and -not $SkipApk) {
    throw "expected 7 release artifacts, got $($lines.Count)"
}
Set-Content -LiteralPath (Join-Path $dist "SHA256SUMS.txt") -Value $lines -Encoding ASCII

Write-Host ""
Write-Host "=== dist (release) ==="
Get-ChildItem -LiteralPath $dist -File | ForEach-Object {
    "{0}  {1} bytes" -f $_.Name, $_.Length
}
Write-Host ""
Write-Host "=== SHA256SUMS ==="
Get-Content -LiteralPath (Join-Path $dist "SHA256SUMS.txt")
Write-Host "RELEASE_BUILD_OK"
