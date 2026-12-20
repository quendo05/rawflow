# Builds the Windows app into .\dist\windows\rawflow.exe and, with Inno Setup, the installer.
# The Mac app is built by build-mac.sh on a Mac (or by the macOS workflow on GitHub).
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot   # all paths below are relative to the repo, no matter where it's started from
# Icon, manifest (sharp at 150 %) and version info of the Windows app – generated from winres\ (see README)
if (-not (Test-Path rsrc_windows_amd64.syso)) { throw 'rsrc_windows_amd64.syso fehlt – erst go-winres laufen lassen (README)' }
$env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
Write-Host '-> dist/windows/rawflow.exe'
New-Item -ItemType Directory -Force dist/windows | Out-Null
# Own window (Wails, build tag production); -H windowsgui: no console window
go build -tags production -trimpath -ldflags '-s -w -H windowsgui' -o dist/windows/rawflow.exe .
# $ErrorActionPreference doesn't apply to programs – otherwise an old exe would end up in the installer.
if ($LASTEXITCODE) { throw 'go build für dist/windows/rawflow.exe ist fehlgeschlagen' }
Remove-Item Env:GOOS, Env:GOARCH

# Installer for Windows (Inno Setup 6, installer\rawflow.iss) → dist\rawflow-<Version>-setup.exe.
# Without Inno Setup just a notice: the exe is done anyway.
$iscc = @("$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe", "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:ProgramFiles\Inno Setup 6\ISCC.exe") |
  Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $iscc) {
  Write-Warning 'Inno Setup 6 nicht gefunden – kein Installer (winget install JRSoftware.InnoSetup)'
  return
}
# The version lives only in winres\winres.json (the same as in the exe).
$version = (Get-Content winres/winres.json -Raw | ConvertFrom-Json).RT_VERSION.'#1'.'0000'.info.'0409'.ProductVersion
# The exe gets its version from the .syso – after changing winres.json, run go-winres first.
$exeVersion = (Get-Item dist/windows/rawflow.exe).VersionInfo.ProductVersion
if ($exeVersion -ne $version) { throw "rawflow.exe hat Version $exeVersion, winres.json sagt $version – erst go-winres laufen lassen (README)" }
# Inno Setup needs an .ico: one with the 256 px PNG inside (works since Windows Vista).
$png = [IO.File]::ReadAllBytes("$PWD/winres/icon.png")
$ico = New-Object IO.MemoryStream
$w = New-Object IO.BinaryWriter $ico
$w.Write([uint16]0); $w.Write([uint16]1); $w.Write([uint16]1)                 # header: icon, 1 image
$w.Write([byte]0); $w.Write([byte]0); $w.Write([byte]0); $w.Write([byte]0)  # 256 x 256, no palette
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
