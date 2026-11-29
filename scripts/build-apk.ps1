param(
    [switch]$SkipGo,
    [switch]$Offline,
    [string]$GradlePath = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$androidDir = Join-Path $root "android"
$jniDir = Join-Path $androidDir "app\src\main\jniLibs\arm64-v8a"
$distDir = Join-Path $root "dist"

Write-Host "BookTorr Android build"
Write-Host "  project: $root"

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    $goSdkBin = Join-Path $env:USERPROFILE "go_sdk\go\bin"
    if (-not (Test-Path (Join-Path $goSdkBin "go.exe"))) {
        $goSdkBin = "C:\Users\sofya\go_sdk\go\bin"
    }
    if (Test-Path (Join-Path $goSdkBin "go.exe")) {
        $env:PATH = "$goSdkBin;$env:PATH"
        Write-Host "  go:      added $goSdkBin to PATH"
    } else {
        throw "go not found in PATH and C:\Users\sofya\go_sdk\go\bin\go.exe is missing."
    }
}

if (-not $SkipGo) {
    New-Item -ItemType Directory -Force -Path $jniDir | Out-Null
    $oldGOOS = $env:GOOS
    $oldGOARCH = $env:GOARCH
    $oldCGO = $env:CGO_ENABLED
    try {
        $env:GOOS = "android"
        $env:GOARCH = "arm64"
        $env:CGO_ENABLED = "0"
        Push-Location $root
        # anet uses go:linkname to net.zoneCache; Go 1.23+ requires the check
        # to be disabled for Android network interface enumeration.
        & go build -tags fts5 -trimpath -ldflags "-s -w -checklinkname=0" -o (Join-Path $jniDir "libbooktorr.so") ./cmd/booktorr
        if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
        Pop-Location
    } finally {
        $env:GOOS = $oldGOOS
        $env:GOARCH = $oldGOARCH
        $env:CGO_ENABLED = $oldCGO
    }
    Write-Host "  native:  $jniDir\libbooktorr.so"
}

$sdk = $env:ANDROID_HOME
if (-not $sdk) { $sdk = $env:ANDROID_SDK_ROOT }
if (-not $sdk) { $sdk = Join-Path $env:LOCALAPPDATA "Android\Sdk" }
if (-not (Test-Path $sdk)) {
    throw "Android SDK not found. Set ANDROID_HOME or install the SDK."
}
$localProperties = Join-Path $androidDir "local.properties"
$sdkForProperties = $sdk.Replace("\", "/")
Set-Content -LiteralPath $localProperties -Value "sdk.dir=$sdkForProperties" -Encoding ASCII
Write-Host "  sdk:     $sdk"

# Gradle 7.5.x is the last series that works with AGP 7.4 and JDK 17.
$jdk17 = Get-ChildItem "C:\Program Files\Microsoft\jdk-17*" -Directory -ErrorAction SilentlyContinue |
    Select-Object -First 1
if ($jdk17) {
    $env:JAVA_HOME = $jdk17.FullName
}
Write-Host "  java:    $env:JAVA_HOME"

if (-not $GradlePath) {
    $gradleCommand = Get-Command gradle -ErrorAction SilentlyContinue
    if ($gradleCommand) {
        $GradlePath = $gradleCommand.Source
    }
}
if (-not $GradlePath) {
    $cached = Get-ChildItem (Join-Path $env:USERPROFILE ".gradle\wrapper\dists") -Directory -ErrorAction SilentlyContinue |
        ForEach-Object { Get-ChildItem $_.FullName -Recurse -File -Filter gradle.bat -ErrorAction SilentlyContinue } |
        Where-Object { $_.FullName -match "gradle-7\.5\.1" } |
        Select-Object -First 1
    if ($cached) { $GradlePath = $cached.FullName }
}
if (-not $GradlePath) {
    throw "Gradle not found. Install Gradle 7.5.1 or pass -GradlePath."
}
Write-Host "  gradle:  $GradlePath"

$keystorePropertiesFile = Join-Path $androidDir "keystore.properties"
$hasKeystoreFile = Test-Path $keystorePropertiesFile
$hasKeystoreEnv = $env:BOOKTORR_KEYSTORE_FILE -or $env:BOOKTORR_KEYSTORE_PASSWORD -or $env:BOOKTORR_KEY_ALIAS -or $env:BOOKTORR_KEY_PASSWORD
$signingConfigured = $hasKeystoreFile -or $hasKeystoreEnv

if ($signingConfigured) {
    if ($hasKeystoreFile) {
        Write-Host "  signing: android/keystore.properties found -> assembleRelease"
    } else {
        Write-Host "  signing: BOOKTORR_* env vars found -> assembleRelease"
    }
    $arguments = @("-p", $androidDir, "assembleRelease", "--no-daemon")
    if ($Offline) { $arguments += "--offline" }
    & $GradlePath @arguments
    if ($LASTEXITCODE -ne 0) { throw "Gradle build failed with exit code $LASTEXITCODE" }

    $apk = Join-Path $androidDir "app\build\outputs\apk\release\app-release.apk"
    if (-not (Test-Path $apk)) { throw "Release APK was not produced: $apk" }
    New-Item -ItemType Directory -Force -Path $distDir | Out-Null
    Copy-Item -LiteralPath $apk -Destination (Join-Path $distDir "booktorr.apk") -Force
    Write-Host "  apk:     $(Join-Path $distDir 'booktorr.apk') (release, signed)"
} else {
    Write-Host "  signing: no android/keystore.properties and no BOOKTORR_* env vars -> assembleDebug (unsigned)"
    $arguments = @("-p", $androidDir, "assembleDebug", "--no-daemon")
    if ($Offline) { $arguments += "--offline" }
    & $GradlePath @arguments
    if ($LASTEXITCODE -ne 0) { throw "Gradle build failed with exit code $LASTEXITCODE" }

    $apk = Join-Path $androidDir "app\build\outputs\apk\debug\app-debug.apk"
    if (-not (Test-Path $apk)) { throw "APK was not produced: $apk" }
    New-Item -ItemType Directory -Force -Path $distDir | Out-Null
    Copy-Item -LiteralPath $apk -Destination (Join-Path $distDir "booktorr.apk") -Force
    Write-Host "  apk:     $(Join-Path $distDir 'booktorr.apk') (debug)"
}