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

// EventsTimeout limits reading the event folders. They're only directory
// listings, but one network request per folder – that may take a while.
const EventsTimeout = 20 * time.Second

// reachable checks within CheckTimeout whether the NAS folder exists and is a folder.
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

// Events reads the event folders under parents (e.g. "Fujifilm X-T2\2024") in the
// NAS folder so the import can offer them as targets. It only reads.
// First Events checks within CheckTimeout whether the folder exists at all: if the NAS
// is off, reading the card shouldn't hang for 20 seconds.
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
