# Baut die Windows-App nach .\dist\windows\rawflow.exe und, mit Inno Setup, den Installer.
# Die Mac-App baut build-mac.sh auf einem Mac (oder der macOS-Workflow auf GitHub).
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot   # alle Pfade unten relativ zum Repo, egal von wo gestartet
# Icon, Manifest (scharf bei 150 %) und Versionsinfo der Windows-App – erzeugt aus winres\ (siehe README)
if (-not (Test-Path rsrc_windows_amd64.syso)) { throw 'rsrc_windows_amd64.syso fehlt – erst go-winres laufen lassen (README)' }
$env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
Write-Host '-> dist/windows/rawflow.exe'
New-Item -ItemType Directory -Force dist/windows | Out-Null
# Eigenes Fenster (Wails, Build-Tag production); -H windowsgui: ohne Konsolenfenster
go build -tags production -trimpath -ldflags '-s -w -H windowsgui' -o dist/windows/rawflow.exe .
# $ErrorActionPreference greift bei Programmen nicht – sonst landete eine alte Exe im Installer.
if ($LASTEXITCODE) { throw 'go build für dist/windows/rawflow.exe ist fehlgeschlagen' }
Remove-Item Env:GOOS, Env:GOARCH

# Installer für Windows (Inno Setup 6, installer\rawflow.iss) → dist\rawflow-<Version>-setup.exe.
# Ohne Inno Setup nur ein Hinweis: die Exe ist trotzdem fertig.
$iscc = @("$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe", "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:ProgramFiles\Inno Setup 6\ISCC.exe") |
  Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $iscc) {
  Write-Warning 'Inno Setup 6 nicht gefunden – kein Installer (winget install JRSoftware.InnoSetup)'
  return
}
# Die Version steht nur in winres\winres.json (dieselbe wie in der Exe).
$version = (Get-Content winres/winres.json -Raw | ConvertFrom-Json).RT_VERSION.'#1'.'0000'.info.'0409'.ProductVersion
# Die Exe hat ihre Version aus der .syso – nach einer Änderung in winres.json erst go-winres laufen lassen.
$exeVersion = (Get-Item dist/windows/rawflow.exe).VersionInfo.ProductVersion
if ($exeVersion -ne $version) { throw "rawflow.exe hat Version $exeVersion, winres.json sagt $version – erst go-winres laufen lassen (README)" }
# Inno Setup braucht ein .ico: eins mit dem 256-px-PNG darin (geht seit Windows Vista).
$png = [IO.File]::ReadAllBytes("$PWD/winres/icon.png")
$ico = New-Object IO.MemoryStream
$w = New-Object IO.BinaryWriter $ico
$w.Write([uint16]0); $w.Write([uint16]1); $w.Write([uint16]1)                 # Kopf: Icon, 1 Bild
$w.Write([byte]0); $w.Write([byte]0); $w.Write([byte]0); $w.Write([byte]0)  # 256 x 256, keine Palette
$w.Write([uint16]1); $w.Write([uint16]32); $w.Write([uint32]$png.Length); $w.Write([uint32]22)
$w.Write($png)
[IO.File]::WriteAllBytes("$PWD/dist/rawflow.ico", $ico.ToArray())
Write-Host "-> dist/rawflow-$version-setup.exe"
try {
  & $iscc /Q "/DAppVersion=$version" "/DIconFile=$PWD\dist\rawflow.ico" installer/rawflow.iss
  if ($LASTEXITCODE) { throw "Inno Setup ist fehlgeschlagen ($LASTEXITCODE)" }
} finally {
  Remove-Item dist/rawflow.ico
}
