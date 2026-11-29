# Builds static BookTorr binaries for Linux from Windows.
#
# Usage:
#   powershell -File scripts\build-linux.ps1            # amd64 + arm64
#   powershell -File scripts\build-linux.ps1 -Armv7     # + 32-bit ARM (Pi 2/Zero 2)
#
# CGO is disabled on purpose: modernc.org/sqlite and the BitTorrent stack are
# pure Go, so the result runs on any glibc/musl distro without extra packages.
param(
    [switch]$Armv7,
    [string]$GoPath = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$dist = Join-Path $root "dist"
New-Item -ItemType Directory -Force -Path $dist | Out-Null

$go = if ($GoPath) { $GoPath } else { (Get-Command go -ErrorAction SilentlyContinue).Source }
if (-not $go) {
    $candidates = @(
        (Join-Path $env:ProgramFiles "Go\bin\go.exe"),
        "$env:ProgramFiles\Go\bin\go.exe",
        (Join-Path $env:USERPROFILE "go\bin\go.exe")
    )
    foreach ($candidate in $candidates) {
        if (Test-Path $candidate) {
            $go = $candidate
            break
        }
    }
}
if (-not $go) {
    throw "go not found; pass -GoPath <path to go.exe>"
}

$oldGOOS = $env:GOOS
$oldGOARCH = $env:GOARCH
$oldGOARM = $env:GOARM
$oldCGO = $env:CGO_ENABLED
$env:CGO_ENABLED = "0"
$env:GOOS = "linux"

function Build-Target([string]$arch, [string]$arm, [string]$output) {
    $env:GOARCH = $arch
    $env:GOARM = $arm
    $label = $arch + $(if ($arm) { "/v$arm" } else { "" })
    Write-Host "building $output (GOARCH=$label)"
    & $go build -tags fts5 -trimpath -ldflags "-s -w" -o (Join-Path $dist $output) ./cmd/booktorr
    if ($LASTEXITCODE -ne 0) { throw "go build failed for $output (exit $LASTEXITCODE)" }
}

try {
    Push-Location $root
    Build-Target "amd64" "" "booktorr-linux-amd64"
    Build-Target "arm64" "" "booktorr-linux-arm64"
    if ($Armv7) { Build-Target "arm" "7" "booktorr-linux-armv7" }
} finally {
    Pop-Location
    $env:GOOS = $oldGOOS
    $env:GOARCH = $oldGOARCH
    $env:GOARM = $oldGOARM
    $env:CGO_ENABLED = $oldCGO
}

Write-Host ""
Get-ChildItem (Join-Path $dist "booktorr-linux-*") |
    ForEach-Object { "{0} | {1} bytes" -f $_.Name, $_.Length }
































































