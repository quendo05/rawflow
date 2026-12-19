<h1 align="center">rawflow</h1>

<p align="center">
  From SD card to NAS, without ever writing to the card.<br />
  Import photos into a clean folder structure, back them up to your NAS and free local space again.
</p>

<p align="center">
  <a href="https://go.dev"><img alt="Go" src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white"></a>
  <a href="https://wails.io"><img alt="Wails" src="https://img.shields.io/badge/Wails-v2.17-DF0000?style=flat-square"></a>
  <a href="https://developer.microsoft.com/microsoft-edge/webview2/"><img alt="WebView2" src="https://img.shields.io/badge/WebView2-Windows-0078D4?style=flat-square&logo=microsoftedge&logoColor=white"></a>
  <a href="https://webkit.org"><img alt="WebKit" src="https://img.shields.io/badge/WebKit-macOS-8E8E93?style=flat-square&logo=safari&logoColor=white"></a>
  <img alt="Vanilla JS" src="https://img.shields.io/badge/UI-vanilla%20JS%20%2B%20CSS-F7DF1E?style=flat-square&logo=javascript&logoColor=black">
  <a href="https://jrsoftware.org/isinfo.php"><img alt="Inno Setup" src="https://img.shields.io/badge/installer-Inno%20Setup%206-264DE4?style=flat-square"></a>
</p>

<p align="center">
  <img alt="Windows" src="https://img.shields.io/badge/Windows-supported-0078D4?style=flat-square&logo=windows&logoColor=white">
  <img alt="macOS" src="https://img.shields.io/badge/macOS-12%2B-000000?style=flat-square&logo=apple&logoColor=white">
  <img alt="Tests" src="https://img.shields.io/badge/tests-174%20passing-brightgreen?style=flat-square">
  <a href="https://github.com/quendo05/rawflow/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/quendo05/rawflow?style=flat-square&labelColor=343b41"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-blue?style=flat-square"></a>
  <a href="https://github.com/quendo05/rawflow/commits/main"><img alt="Last commit" src="https://img.shields.io/github/last-commit/quendo05/rawflow?style=flat-square&labelColor=343b41"></a>
</p>

---

## Overview

rawflow is a small desktop app for a Lightroom Classic workflow: **import** from the SD card,
**sort and edit** locally, **back up** to the NAS, **clean up** locally. It reads camera model
and capture date straight from the files, sorts them by camera, year and event, and checks
every copy it makes with SHA-256 – on your disk and on the NAS.

It is a single Go binary with an embedded web UI in its own window (Wails – WebView2 on
Windows, WebKit on macOS). No exiftool, no database, no npm.

![Import: read the card, group days into events](docs/import.png)

```
E:\Photos\
└── Fujifilm X-T2\
    └── 2024\
        ├── 2024-07\                    ← days without an event, per month
        │   └── RAW\
        └── 2024-07-13 Japan - Tokyo\   ← event, named after its first day
            ├── RAW\      DSCF1234.RAF, DSCF1234.JPG
            ├── Video\    DSCF1240.MOV
            └── Export\   (empty, for Lightroom exports)
```

## Download

From [Releases](https://github.com/quendo05/rawflow/releases/latest):

- **Windows 10/11:** `rawflow-<version>-setup.exe` installs rawflow per user, without admin
  rights, with a Start menu entry. `rawflow.exe` is the same app without an installer.
  The app is not signed: on the SmartScreen warning choose *More info → Run anyway*.
- **macOS 12 or later:** `rawflow-<version>-macos.zip` holds `rawflow.app` for Apple Silicon
  and Intel. Unzip it and drag `rawflow.app` into *Applications*.
  The app is not notarized, so macOS blocks the first start: open it once, click *Done*, then
  go to *System Settings → Privacy & Security*, scroll down to *Security* and click
  *Open Anyway*. If macOS says the app is damaged, or the button is missing, run
  `xattr -dr com.apple.quarantine /Applications/rawflow.app` in Terminal instead.
  This repeats after every update, and so do the prompts for access to folders and drives.

The interface is available in German and English (*Settings → Appearance → Language*,
default: system language).

## Features

**Import**

- Reads camera model and capture date from JPG, RAF, CR2, CR3, RW2, ORF, NEF, ARW, DNG and
  MP4/MOV – in pure Go, **no exiftool needed**
- Preview as a folder tree with thumbnails: group capture days into events by mouse,
  drag & drop or keyboard
- Events are named after their first day (`2024-07-13 Japan - Tokyo`) and may span months,
  but not years
- Existing event folders are recognised: photos can be added later, and days within an
  event's range are assigned to it automatically
- Single days can be skipped: they stay on the card and show up as new next time
- Import history: photos you deleted locally (rejects) are not offered as new again but as
  “deleted” – they are only imported again on request
- Duplicates are detected (name + size, confirmed with SHA-256) and skipped
- Every copy is read back after writing and checked with SHA-256
- The SD card is never modified

**NAS**

![NAS: sync preview showing what will be copied](docs/nas.png)

- Sync with a NAS folder: shows per folder what will be copied and only copies when you
  click – every copy is read back from the NAS and checked with SHA-256
- rawflow only writes inside the configured NAS folder and never touches folders next to it
- **Delete on the NAS:** what you deleted locally after it was synced can be removed on the
  NAS as well – with a list and a confirmation, never whole foreign folders
- **Free local space:** delete folders locally once they are completely on the NAS – before
  that, rawflow reads every file locally and on the NAS and compares both with SHA-256

**Settings**

![Settings: folder structure with live preview](docs/settings.png)

- Folder structure from templates: `Camera \ Year`, `Year \ Camera`, `Year` or
  `Year \ Month`, days without an event sorted monthly or daily – with a live preview
- Names of the sub-folders for photos, videos and exports
- Camera name mapping (EXIF `X-T2` → folder `Fujifilm X-T2`)
- Size (small, normal, large), colours (system, light, dark) and language (system, German, English)

## Usage

Start rawflow – it opens its own window. Under *Settings*
choose the work folder, the NAS folder and the folder structure, then under *Import* read
the card, group days into events and import. Under *NAS* sync and free local space.

Settings, import history and sync log are stored in `%APPDATA%\rawflow`
(macOS: `~/Library/Application Support/rawflow`), the log file and WebView2 cache of the app
in `%LOCALAPPDATA%\rawflow` (macOS: `~/Library/Caches/rawflow`). **Portable:** if a
`rawflow.config.json` already sits next to the program, everything stays there.

On macOS, rawflow asks for access to removable volumes, network volumes and the Desktop,
Documents and Downloads folders the first time it needs them. If you declined, allow it under
*System Settings → Privacy & Security → Files and Folders*; a `~` in folder paths means your
home folder.

Options: `-config <path>`; browser version only: `-addr 127.0.0.1:8080` (fixed port),
`-no-browser`. The app runs only once – starting it again brings the open window to the front.

## Building

Requires [Go](https://go.dev/dl/) ≥ 1.26. The app uses [Wails v2](https://wails.io) – no npm.
On Windows it uses WebView2 (built into Windows 11) and needs no cgo; on macOS it needs cgo
and the Xcode Command Line Tools (`xcode-select --install`).

```powershell
go test ./...
go run . -config dev/rawflow.config.json   # browser version for development
go run -tags production .   # app window (Windows)
```

Without `-config`, `go run .` also uses the real settings, history and sync log from
`%APPDATA%\rawflow` – if the app is running at the same time, both write to the same files.

Release build for Windows:

```powershell
./build.ps1
```

The app ends up in `dist/windows/rawflow.exe`. With [Inno Setup 6](https://jrsoftware.org/isinfo.php) installed
(`winget install JRSoftware.InnoSetup`), the script also builds the installer
`dist/rawflow-<version>-setup.exe` from `installer/rawflow.iss`: per user, without admin rights,
with a Start menu entry and uninstall under *Apps*.

The version lives only in `winres/winres.json` – change it in every place there, then run
`go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --in winres/winres.json` to
regenerate `rsrc_windows_amd64.syso` (icon, manifest and version info of the Windows app);
otherwise `build.ps1` stops. `build-mac.sh` reads the version from the same file.

The macOS app has to be built on a Mac: `sh build-mac.sh` builds `dist/rawflow.app` for Apple
Silicon and Intel, signs it ad hoc (no developer account) and packs it into
`dist/rawflow-<version>-macos.zip`. GitHub does the same in the *macOS* workflow
(`.github/workflows/macos.yml`), which also runs the tests on macOS and attaches the ZIP to
every published release.

## Structure

| Package | Purpose |
|---|---|
| `internal/meta` | Read EXIF and video metadata (own minimal TIFF parser) |
| `internal/importer` | Scan, plan target paths, copy with verification |
| `internal/archive` | NAS sync, delete on the NAS, free local space |
| `internal/config` | Load and save settings |
| `internal/web` | HTTP API + embedded UI (`go:embed`) |
| `run_desktop.go` | App window (Wails), only with `-tags production` |
| `desktop_windows.go`, `desktop_darwin.go` | What differs per system: dialogs, theme, menu |
| `run_browser.go` | Browser version: server on localhost, opens the browser |
| `installer/` | Windows installer (Inno Setup) |
| `macos/`, `build-mac.sh` | macOS app bundle: Info.plist, permission texts, build script |

## License

[MIT](LICENSE)
