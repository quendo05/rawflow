package archive

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// EventsTimeout begrenzt das Lesen der Event-Ordner. Es sind nur Verzeichnis-
// listen, aber pro Ordner eine Anfrage übers Netz – das darf etwas dauern.
const EventsTimeout = 20 * time.Second

// reachable prüft in CheckTimeout, ob der NAS-Ordner da und ein Ordner ist.
func reachable(ctx context.Context, dir string) error {
	_, err := withTimeout(ctx, CheckTimeout, noAnswer, func() (struct{}, error) {
		st, err := os.Stat(dir)
		if err != nil {
			return struct{}{}, explainStatErr(dir, err, func(p string) error { _, err := os.Stat(p); return err })
		}
		if !st.IsDir() {
			return struct{}{}, i18n.Errorf("%w: %s ist kein Ordner", ErrUnreachable, dir)
		}
		return struct{}{}, nil
	})
	return err
}

// Events liest die Event-Ordner unter parents (z. B. "Fujifilm X-T2\2024") im
// NAS-Ordner, damit der Import sie als Ziel anbieten kann. Es wird nur gelesen.
// Erst prüft Events in CheckTimeout, ob der Ordner überhaupt da ist: Ist das NAS
// aus, soll das Einlesen der Karte nicht 20 Sekunden hängen.
func Events(ctx context.Context, cfg config.Config, parents []string) ([]importer.ExistingEvent, error) {
	if cfg.ArchiveDir == "" {
		return nil, ErrNotSet
	}
	dir := filepath.Clean(cfg.ArchiveDir)
	if err := reachable(ctx, dir); err != nil {
		return nil, err
	}
	return withTimeout(ctx, EventsTimeout, tooSlow, func() ([]importer.ExistingEvent, error) {
		return importer.ScanEvents(dir, parents, cfg.ExportFolder), nil
	})
}
