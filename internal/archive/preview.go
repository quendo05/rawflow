package archive

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

// PreviewTimeout begrenzt das Durchlaufen beider Ordner. Übers Netz kostet
// jeder Ordner eine Anfrage; bei tausenden Fotoordnern darf das dauern.
const PreviewTimeout = 2 * time.Minute

// ErrNoPhotos: Im Arbeitsordner gibt es keinen einzigen Fotoordner. Dann ist
// eher der Arbeitsordner falsch (oder die Platte nicht da) als alles gelöscht –
// der Abgleich bricht ab, statt so zu tun, als läge alles nur noch auf dem NAS.
var ErrNoPhotos = errors.New("im Arbeitsordner gibt es keine Fotoordner – stimmt der Arbeitsordner in den Einstellungen?")

// SyncPreview vergleicht Arbeitsordner und NAS-Ordner und sagt, was ein Sync
// täte (siehe Diff). Es liest nur Namen, Größen und Zeiten – auf dem NAS wird
// nichts geschrieben, auch keine Testdatei.
func SyncPreview(ctx context.Context, cfg config.Config) (Preview, error) {
	if cfg.ArchiveDir == "" {
		return Preview{}, ErrNotSet
	}
	dir := filepath.Clean(cfg.ArchiveDir)
	if err := ValidatePaths(dir, cfg.WorkDir); err != nil {
		return Preview{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, PreviewTimeout)
	defer cancel()

	local, err := ReadTree(ctx, cfg.WorkDir, cfg, nil) // lokale Platte: ctx reicht, sie hängt nicht wie ein Netzlaufwerk
	if errors.Is(err, context.DeadlineExceeded) {
		return Preview{}, fmt.Errorf("Arbeitsordner nach %s noch nicht gelesen – abgebrochen", PreviewTimeout)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return Preview{}, fmt.Errorf("Arbeitsordner %s nicht gefunden – ist die Platte angeschlossen?", cfg.WorkDir)
	}
	if err != nil {
		return Preview{}, fmt.Errorf("Arbeitsordner lesen: %w", err)
	}
	if len(local.Folders) == 0 {
		return Preview{}, ErrNoPhotos
	}

	if err := reachable(ctx, dir); err != nil {
		return Preview{}, err
	}
	top := ExpectedTop(cfg)
	nas, err := withTimeout(ctx, PreviewTimeout, treeSlow, func() (Tree, error) { return ReadTree(ctx, dir, cfg, top) })
	if err != nil {
		if errors.Is(err, ErrUnreachable) {
			return Preview{}, err
		}
		return Preview{}, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	// Verschieben braucht das Sync-Protokoll (welche NAS-Dateien der Sync von lokal
	// gebracht hat) – das kommt mit dem Sync. Bis dahin: nie verschieben.
	return Diff(local, nas, nil), nil
}
