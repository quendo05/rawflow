# Baut rawflow für Windows und macOS (Intel + Apple Silicon) nach .\dist
# Go kann ohne Zusatztools cross-kompilieren: GOOS/GOARCH setzen, fertig.
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force dist | Out-Null
$targets = @(
  @{ os = 'windows'; arch = 'amd64'; out = 'rawflow-windows-amd64.exe' },
  @{ os = 'darwin';  arch = 'arm64'; out = 'rawflow-macos-arm64' },
  @{ os = 'darwin';  arch = 'amd64'; out = 'rawflow-macos-amd64' }
)
$env:CGO_ENABLED = '0'
foreach ($t in $targets) {
  $env:GOOS = $t.os; $env:GOARCH = $t.arch
  Write-Host "-> $($t.out)"
  go build -trimpath -ldflags '-s -w' -o "dist/$($t.out)" .
}
Remove-Item Env:GOOS, Env:GOARCH
