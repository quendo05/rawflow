# rawflow

Kleines lokales Tool, das Fotos und Videos von der SD-Karte in eine saubere
Ordnerstruktur kopiert – sortiert nach Kamera, Jahr und Event. Gedacht für
einen Workflow mit Lightroom Classic: importieren → lokal sichten/bearbeiten →
fertige Events später aufs NAS archivieren (geplant für v2).

```
E:\Fotos\
└── Fujifilm X-T2\
    └── 2024\
        ├── 2024-07\                    ← Tage ohne Event, pro Monat
        │   └── RAW\
        └── 2024-07-13 Japan - Tokyo\   ← Event, benannt nach dem Starttag
            ├── RAW\      DSCF1234.RAF, DSCF1234.JPG
            ├── Video\    DSCF1240.MOV
            └── Export\   (leer, für Lightroom-Exporte)
```

## Features (v1)

- Eine einzige Binärdatei, Oberfläche läuft im Browser auf `localhost`
- Liest Kameramodell + Aufnahmedatum aus JPG, RAF, CR2, CR3, RW2, ORF, NEF, ARW, DNG, MP4/MOV
  – in reinem Go, **kein exiftool nötig**
- Vorschau als Ordnerbaum: Aufnahmetage per Drag & Drop oder Tastatur zu Events zusammenfassen
- Events heißen nach ihrem Starttag (`2024-07-13 Japan - Tokyo`), dürfen über Monate gehen, aber nicht über Jahre
- Bestehende Event-Ordner werden erkannt: Fotos lassen sich nachträglich dazulegen, Tage im Zeitraum eines Events werden automatisch zugeordnet
- Einzelne Tage lassen sich überspringen: Sie bleiben auf der Karte und erscheinen beim nächsten Einlesen wieder als neu
- Import-Historie: Lokal gelöschte Fotos (Ausschuss) gelten beim nächsten Einlesen nicht wieder als neu,
  sondern als „gelöscht“ – erneut importiert werden sie nur auf Wunsch, einzeln über die Kachel oder für ganze Tage. Die Historie (`rawflow.history.json` neben der
  Config) räumt sich selbst auf: Was von einer Karte verschwindet, fliegt raus (Karten erkennt rawflow
  an der Seriennummer – manche Kameras wie die X-T2 vergeben keine, dann gilt nur die nächste Regel);
  Einträge, die 6 Monate auf keiner Karte mehr gesehen wurden, verschwinden ebenfalls
- Einstellbar: Ordnerebenen (Kamera \ Jahr, Jahr \ Kamera, Jahr), Tage ohne Event pro Monat
  oder pro Tag, Namen der Unterordner für Fotos, Videos und Exporte
- Kameranamen-Mapping (EXIF `X-T2` → Ordner `Fujifilm X-T2`)
- Duplikate werden erkannt (Name + Größe, bestätigt per SHA-256) und übersprungen
- Jede Kopie wird nach dem Schreiben erneut gelesen und per SHA-256 mit dem Original verglichen
- Die SD-Karte wird nie verändert

## Benutzung

`rawflow.exe` starten – der Browser öffnet sich. Unter *Einstellungen* Arbeitsordner
und Ordnerstruktur festlegen, dann unter *Import* die Karte einlesen, Tage zu Events
zusammenfassen, importieren.

Die Einstellungen landen in `rawflow.config.json` neben der Programmdatei.

Optionen: `-addr 127.0.0.1:8080` (fester Port), `-no-browser`, `-config <pfad>`.

## Bauen

Voraussetzung: [Go](https://go.dev/dl/) ≥ 1.24.

```powershell
go test ./...
go run .
```

Releases für Windows und macOS (Cross-Compile von Windows aus):

```powershell
./build.ps1
```

Die Dateien landen in `dist/`. Hinweis macOS: Die Binärdatei ist nicht signiert –
beim ersten Start per Rechtsklick → *Öffnen* bestätigen.

## Aufbau

| Paket | Aufgabe |
|---|---|
| `internal/meta` | EXIF-/Video-Metadaten lesen (eigener minimaler TIFF-Parser) |
| `internal/importer` | Scannen, Zielpfade planen, verifiziert kopieren |
| `internal/config` | Einstellungen laden/speichern |
| `internal/web` | HTTP-API + eingebettete Oberfläche (`go:embed`) |

## Roadmap

- **v2 – Archivieren:** fertige Event-Ordner (`RAW\` + `Export\`) auf eine
  NAS-Freigabe verschieben: kopieren, verifizieren, dann lokal löschen
- Screenshots

## Lizenz

MIT
