$roots = @("C:\Users\sofya\Desktop", "C:\Users\sofya\Documents", "C:\Users\sofya\Downloads", "C:\Users\sofya\Desktop\booktorr")
foreach ($r in $roots) {
  if (Test-Path $r) {
    Get-ChildItem -Path $r -Directory -Recurse -Depth 3 -ErrorAction SilentlyContinue |
      Where-Object { $_.Name -match "BookTorrGit|booktorr-git|BookTorr" } |
      ForEach-Object { Write-Host ("DIR: " + $_.FullName) }
  }
}
Get-ChildItem -Path "C:\Users\sofya" -Directory -Depth 0 -ErrorAction SilentlyContinue | ForEach-Object { Write-Host ("TOP: " + $_.FullName) }
