package archive

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/quendo05/rawflow/internal/config"
)

// photoDepth: auf welcher Ebene die Fotoordner (Event- und Monatsordner) liegen.
// Kamera\Jahr\Ordner, Jahr\Kamera\Ordner und Jahr\Monat\Ordner: 3; Jahr\Ordner: 2.
func photoDepth(cfg config.Config) int {
	if cfg.Layout == config.LayoutYear {
		return 2
	}
	return 3
}

// partSuffix: So heißen halbe Kopien von importer.CopyVerified.
const partSuffix = ".part"

// ReadTree liest alle Dateien in den Fotoordnern unter root: nur Namen, Größen
// und Änderungszeiten, keine Inhalte. Lose Dateien in Kamera- und Jahresordnern
// zählen nicht mit – der Sync fasst nur Fotoordner an. Systemdateien
// (desktop.ini, Thumbs.db, .rawflow-check-…, @eaDir, #recycle) auch nicht.
//
// Die Jahresebene muss wie ein Jahr aussehen ("2024"): So landet ein fremder
// Ordner oben (etwa "Papa\Urlaub\…") nicht im Abgleich. ReadTree prüft ctx
// zwischen den Einträgen – übers Netz kann das Durchlaufen dauern.
//
// top (nil = alle) wählt die Ordner ganz oben aus: Auf dem NAS nur die, die auch
// lokal oder als Kamera/Jahr erwartet sind (ExpectedTop) – ein fremder Ordner
// wie "Papa\2023\…" zählt dann nicht mit und kann den Abgleich nicht stören.
//
// seen (darf nil sein) wird für jeden gelesenen Eintrag aufgerufen, mit true bei
// einem Fotoordner – für Fortschrittsanzeige und Stillstand-Erkennung.
func ReadTree(ctx context.Context, root string, cfg config.Config, top func(string) bool, seen func(photoFolder bool)) (Tree, error) {
	if seen == nil {
		seen = func(bool) {}
	}
	var t Tree
	depth := photoDepth(cfg)
	yearLevel := 2 // Kamera\Jahr
	if byYear(cfg) {
		yearLevel = 1
	}
	byMonth := cfg.Layout == config.LayoutYearMonth
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			return err // root selbst nicht lesbar: das ist ein echter Fehler
		}
		if isSystemName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err != nil {
			return err // ein Ordner mitten im Baum nicht lesbar: lieber abbrechen als unvollständig vergleichen
		}
		rel, _ := filepath.Rel(root, path)
		parts := strings.Split(rel, string(filepath.Separator))
		level := len(parts)
		seen(level == depth && d.IsDir())
		switch {
		case level < depth: // Kamera- oder Jahresebene
			if !d.IsDir() || level == yearLevel && !isYear(d.Name()) || level == 1 && top != nil && !top(d.Name()) ||
				byMonth && level == 2 && !isMonthOf(parts[0], d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil // lose Datei – nicht unsere
			}
		case level == depth:
			if !d.IsDir() {
				return nil // lose Datei im Jahresordner
			}
			t.Folders = append(t.Folders, rel)
		default:
			if d.IsDir() {
				return nil // Unterordner (RAW\, Video\, Export\) durchlaufen
			}
			if !d.Type().IsRegular() {
				return nil // Verknüpfungen, Junctions u. Ä. nie
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			f := FileInfo{
				Path:    rel,
				Folder:  filepath.Join(parts[:depth]...),
				Size:    info.Size(),
				ModTime: info.ModTime(),
			}
			if strings.HasSuffix(strings.ToLower(d.Name()), partSuffix) {
				t.Partial = append(t.Partial, f)
			} else {
				t.Files = append(t.Files, f)
			}
		}
		return nil
	})
	return t, err
}
