# rawflow

Fotos und Videos von der SD-Karte in eine saubere Ordnerstruktur importieren, mit dem
NAS abgleichen und lokal wieder Platz schaffen. Gedacht für einen Workflow mit
Lightroom Classic: importieren → lokal sichten und bearbeiten → aufs NAS sichern →
lokal aufräumen.

![Import: Karte einlesen, Tage zu Events zusammenfassen](docs/import.png)

## Download

Unter [Releases](../../releases/latest):

- **Windows 10/11:** `rawflow-<Version>-setup.exe` installiert rawflow pro Benutzer, ohne
  Admin-Rechte, mit Startmenü-Eintrag. `rawflow.exe` ist dieselbe App ohne Installer.
  Die App ist nicht signiert: Bei der SmartScreen-Warnung *Weitere Informationen →
  Trotzdem ausführen* wählen.
- **macOS (ungetestet):** `rawflow-macos-arm64` (Apple Silicon) bzw. `rawflow-macos-amd64`
  (Intel), die Browser-Version. Vor dem ersten Start `chmod +x` auf die Datei, dann per
  Rechtsklick → *Öffnen* bestätigen.

## Features

**Import**

- Liest Kameramodell und Aufnahmedatum aus JPG, RAF, CR2, CR3, RW2, ORF, NEF, ARW, DNG,
  MP4/MOV – in reinem Go, **kein exiftool nötig**
- Vorschau als Ordnerbaum mit Vorschaubildern: Aufnahmetage per Maus, Drag & Drop oder
  Tastatur zu Events zusammenfassen
- Events heißen nach ihrem Starttag (`2024-07-13 Japan - Tokyo`), dürfen über Monate
  gehen, aber nicht über Jahre
- Bestehende Event-Ordner werden erkannt: Fotos lassen sich nachträglich dazulegen,
  Tage im Zeitraum eines Events werden automatisch zugeordnet
- Einzelne Tage lassen sich überspringen: Sie bleiben auf der Karte und erscheinen beim
  nächsten Einlesen wieder als neu
- Import-Historie: Lokal gelöschte Fotos (Ausschuss) gelten beim nächsten Einlesen nicht
  wieder als neu, sondern als „gelöscht“ – erneut importiert werden sie nur auf Wunsch
- Duplikate werden erkannt (Name + Größe, bestätigt per SHA-256) und übersprungen
- Jede Kopie wird nach dem Schreiben erneut gelesen und per SHA-256 geprüft
- Die SD-Karte wird nie verändert

**NAS**

![NAS: Abgleich mit Vorschau, was kopiert wird](docs/nas.png)

- Abgleich mit einem NAS-Ordner: zeigt vorab pro Ordner, was kopiert wird, und kopiert
  nur auf Knopfdruck – jede Kopie wird vom NAS zurückgelesen und per SHA-256 geprüft
- rawflow schreibt nur in den eingestellten NAS-Ordner, Ordner daneben fasst es nie an
- **Auf dem NAS löschen:** Was lokal gelöscht wurde und vorher per Sync aufs NAS kam,
  lässt sich dort gezielt entfernen – mit Liste und Rückfrage, nie ganze fremde Ordner
- **Lokal Platz schaffen:** Ordner, die komplett auf dem NAS liegen, lokal löschen –
  vorher liest rawflow jede Datei lokal und auf dem NAS und vergleicht beide per SHA-256

**Einstellungen**

![Einstellungen: Ordnerstruktur mit Vorschau](docs/settings.png)

- Ordnerstruktur aus Vorlagen: `Kamera \ Jahr`, `Jahr \ Kamera`, `Jahr` oder
  `Jahr \ Monat`, Tage ohne Event monatlich oder täglich – mit Live-Vorschau
- Namen der Unterordner für Fotos, Videos und Exporte
- Kameranamen-Mapping (EXIF `X-T2` → Ordner `Fujifilm X-T2`)
- Größe (klein, normal, groß) und Farben (System, hell, dunkel)

## Benutzung

rawflow starten – unter Windows öffnet sich ein eigenes Fenster, unter macOS der Browser.
Unter *Einstellungen* Arbeitsordner, NAS-Ordner und Ordnerstruktur festlegen, dann unter
*Import* die Karte einlesen, Tage zu Events zusammenfassen, importieren. Unter *NAS*
abgleichen und lokal Platz schaffen.

Einstellungen, Import-Historie und Sync-Protokoll liegen in `%APPDATA%\rawflow`
(macOS: `~/Library/Application Support/rawflow`), Log und WebView2-Cache der Windows-App in
`%LOCALAPPDATA%\rawflow`. Beim Deinstallieren bleiben beide erhalten. **Portabel:** Liegt neben
der Programmdatei schon eine `rawflow.config.json`, bleibt alles dort.

Optionen: `-config <pfad>`; nur Browser-Version: `-addr 127.0.0.1:8080` (fester Port),
`-no-browser`. Die Windows-App lässt sich nur einmal starten – ein zweiter Start holt das
offene Fenster nach vorn.

## Bauen

Voraussetzung: [Go](https://go.dev/dl/) ≥ 1.26. Die Windows-App nutzt
[Wails v2](https://wails.io) mit WebView2 (in Windows 11 eingebaut) – ohne cgo, ohne npm.

```powershell
go test ./...
go run . -config dev/rawflow.config.json   # Browser-Version zum Entwickeln
go run -tags production .   # Windows-Fenster
```

Ohne `-config` nutzt auch `go run .` die echten Einstellungen, die Historie und das Sync-Protokoll
aus `%APPDATA%\rawflow` – läuft daneben die App, schreiben beide in dieselben Dateien.

Releases für Windows (Fenster) und macOS (Browser-Version, Cross-Compile von Windows aus):

```powershell
./build.ps1
```

Die Dateien landen in `dist/windows/rawflow.exe`, `dist/macos-arm64/rawflow` und
`dist/macos-amd64/rawflow`. Ist [Inno Setup 6](https://jrsoftware.org/isinfo.php) installiert
(`winget install JRSoftware.InnoSetup`), baut das Skript zusätzlich den Installer
`dist/rawflow-<Version>-setup.exe` aus `installer/rawflow.iss`: pro Benutzer, ohne Admin-Rechte,
mit Startmenü-Eintrag und Deinstallation unter „Apps“. Die Version steht nur in
`winres/winres.json` (dort an allen Stellen ändern, dann go-winres, siehe unten; sonst bricht
`build.ps1` ab). Icon, Manifest und Versionsinfo der Windows-App
stecken in `rsrc_windows_amd64.syso`, erzeugt aus `winres/` mit
`go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --in winres/winres.json`
(nur nötig, wenn sich dort etwas ändert). Hinweis macOS: Die Binärdatei ist nicht signiert –
beim ersten Start per Rechtsklick → *Öffnen* bestätigen.

## Aufbau

| Paket | Aufgabe |
|---|---|
| `internal/meta` | EXIF-/Video-Metadaten lesen (eigener minimaler TIFF-Parser) |
| `internal/importer` | Scannen, Zielpfade planen, verifiziert kopieren |
| `internal/archive` | NAS-Abgleich, Löschen auf dem NAS, lokal Platz schaffen |
| `internal/config` | Einstellungen laden/speichern |
| `internal/web` | HTTP-API + eingebettete Oberfläche (`go:embed`) |
| `run_desktop.go` | Windows-Fenster (Wails), nur mit `-tags production` |
| `run_browser.go` | Browser-Version: Server auf localhost, Browser öffnen |
| `installer/` | Windows-Installer (Inno Setup) |

## Lizenz

MIT
