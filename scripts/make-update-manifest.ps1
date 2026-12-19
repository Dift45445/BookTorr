param(
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$Channel = "stable",
    [Parameter(Mandatory = $true)][string]$BaseURL,
    [string]$Dir = "dist",
    [string]$NotesFile = "",
    [int]$VersionCode = 0,
    [string]$Output = ""
)

# Builds the latest.json consumed by BookTorr's in-app updater.
# BaseURL is the directory containing the release assets, for example:
#   https://github.com/Dift45445/BookTorr/releases/download/v1.0.4
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$assetsDir = if ([System.IO.Path]::IsPathRooted($Dir)) { $Dir } else { Join-Path $root $Dir }
if (-not (Test-Path $assetsDir)) { throw "assets directory not found: $assetsDir" }
$base = $BaseURL.TrimEnd("/")

$notes = ""
if ($NotesFile) {
    $notesPath = if ([System.IO.Path]::IsPathRooted($NotesFile)) { $NotesFile } else { Join-Path $root $NotesFile }
    if (Test-Path $notesPath) { $notes = Get-Content -LiteralPath $notesPath -Raw -Encoding UTF8 }
}

function Add-Asset($assets, $key, $fileName, $versionCode) {
    $path = Join-Path $assetsDir $fileName
    if (-not (Test-Path $path)) { return }
    $item = Get-Item -LiteralPath $path
    $hash = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
    $asset = [ordered]@{
        url    = "$base/$fileName"
        size   = $item.Length
        sha256 = $hash
    }
    if ($versionCode -gt 0) { $asset.version_code = $versionCode }
    $assets[$key] = $asset
}

$assets = [ordered]@{}
Add-Asset $assets "windows-amd64" "booktorr.exe" 0
Add-Asset $assets "linux-amd64" "booktorr-linux-amd64" 0
Add-Asset $assets "linux-arm64" "booktorr-linux-arm64" 0
Add-Asset $assets "linux-armv7" "booktorr-linux-armv7" 0
Add-Asset $assets "android-arm64" "booktorr.apk" $VersionCode

$manifest = [ordered]@{
    version    = $Version
    channel    = $Channel
    released_at = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    notes      = $notes
    assets     = $assets
}
if ($VersionCode -gt 0) { $manifest.version_code = $VersionCode }

$json = $manifest | ConvertTo-Json -Depth 8
$outPath = if ($Output) {
    if ([System.IO.Path]::IsPathRooted($Output)) { $Output } else { Join-Path $root $Output }
} else {
    Join-Path $assetsDir "latest.json"
}
[System.IO.File]::WriteAllText($outPath, $json, (New-Object System.Text.UTF8Encoding($false)))
Write-Host "update manifest: $outPath"
