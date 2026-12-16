# Baut rawflow für Windows und macOS (Intel + Apple Silicon) nach .\dist\<Ziel>\rawflow(.exe)
# – überall derselbe Dateiname, damit die Suche nach „rawflow“ die App findet.
# Go kann ohne Zusatztools cross-kompilieren: GOOS/GOARCH setzen, fertig.
$ErrorActionPreference = 'Stop'
# Icon, Manifest (scharf bei 150 %) und Versionsinfo der Windows-App – erzeugt aus winres\ (siehe README)
if (-not (Test-Path rsrc_windows_amd64.syso)) { throw 'rsrc_windows_amd64.syso fehlt – erst go-winres laufen lassen (README)' }
$targets = @(
  @{ os = 'windows'; arch = 'amd64'; out = 'windows/rawflow.exe' },
  @{ os = 'darwin';  arch = 'arm64'; out = 'macos-arm64/rawflow' },
  @{ os = 'darwin';  arch = 'amd64'; out = 'macos-amd64/rawflow' }
)
$env:CGO_ENABLED = '0'
foreach ($t in $targets) {
  $env:GOOS = $t.os; $env:GOARCH = $t.arch
  Write-Host "-> dist/$($t.out)"
  New-Item -ItemType Directory -Force (Split-Path "dist/$($t.out)") | Out-Null
  if ($t.os -eq 'windows') {
    # Eigenes Fenster (Wails, Build-Tag production); -H windowsgui: ohne Konsolenfenster
    go build -tags production -trimpath -ldflags '-s -w -H windowsgui' -o "dist/$($t.out)" .
  } else {
    go build -trimpath -ldflags '-s -w' -o "dist/$($t.out)" .
  }
}
Remove-Item Env:GOOS, Env:GOARCH
