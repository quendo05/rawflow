package archive

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// StallTimeout: how long the comparison may make no progress before it aborts.
// There is no limit on the total duration – a large archive on a
// NAS that just woke up may take its time, as long as it delivers folders.
const StallTimeout = 30 * time.Second

// ErrNoPhotos: there isn't a single photo folder in the working folder. Then it's
// more likely the working folder is wrong (or the drive isn't there) than that everything was deleted –
// the comparison aborts instead of pretending everything is only on the NAS now.
var ErrNoPhotos = i18n.Error("im Arbeitsordner gibt es keine Fotoordner – stimmt der Arbeitsordner in den Einstellungen?")

// errStalled: untilStalled aborted because nothing was moving anymore.
var errStalled = i18n.Error("keine Antwort mehr")

// Progress tracks how far SyncPreview has got. The reading goroutine counts
// up, the server reads in between for the display – hence atomic.
type Progress struct {
	LocalFolders atomic.Int64 // photo folders read in the working folder
	NASFolders   atomic.Int64 // photo folders read in the NAS folder
	entries      atomic.Int64 // every entry read – this is how untilStalled sees progress
}

// counter returns the callback for ReadTree: every entry counts for
// stall detection, photo folders additionally for the display.
func (p *Progress) counter(folders *atomic.Int64) func(photoFolder bool) {
	return func(photoFolder bool) {
		p.entries.Add(1)
		if photoFolder {
			folders.Add(1)
		}
	}
}

// SyncPreview compares the working folder and the NAS folder and says what a sync
// would do (see Diff). It only reads names, sizes and times – nothing is written
// on the NAS, not even a test file. proto says what the sync has already
// put there (may be nil: then nothing is ever moved); p (may be nil) tracks progress.
func SyncPreview(ctx context.Context, cfg config.Config, proto *Protocol, p *Progress) (Preview, error) {
	c, err := compare(ctx, cfg, proto, p)
	if err == nil {
		c.checkFree(filepath.Clean(cfg.WorkDir), proto)
	}
	return c.preview, err
}

// comparison is everything preview and sync know about both sides.
type comparison struct {
	dir        string // NAS folder, cleaned
	local, nas Tree
	synced     map[string]Synced // log: what the sync put there, path lowercase
	preview    Preview
}

// compare reads both sides and computes the comparison (Diff).
func compare(ctx context.Context, cfg config.Config, proto *Protocol, p *Progress) (comparison, error) {
	if p == nil {
		p = new(Progress)
	}
	if cfg.ArchiveDir == "" {
		return comparison{}, ErrNotSet
	}
	dir := filepath.Clean(cfg.ArchiveDir)
	if err := ValidatePaths(dir, cfg.WorkDir); err != nil {
		return comparison{}, err
	}

	local, err := untilStalled(ctx, &p.entries, StallTimeout, func(ctx context.Context) (Tree, error) {
		return ReadTree(ctx, cfg.WorkDir, cfg, nil, p.counter(&p.LocalFolders))
	})
	switch {
	case errors.Is(err, errStalled):
		return comparison{}, i18n.Errorf("Arbeitsordner: seit %s keine Antwort mehr – ist die Platte noch angeschlossen?", dauer(StallTimeout))
	case errors.Is(err, fs.ErrNotExist):
		return comparison{}, i18n.Errorf("Arbeitsordner %s nicht gefunden – ist die Platte angeschlossen?", cfg.WorkDir)
	case err != nil:
		return comparison{}, i18n.Errorf("Arbeitsordner lesen: %w", err)
	}
	workID := importer.ReadFolderID(cfg.WorkDir)
	// Everything freed locally: then an empty working folder is not a mistake –
	// as long as it's the same folder as at the last sync.
	if len(local.Folders) == 0 && !(proto.anyFreed(workID, dir) && strings.EqualFold(proto.WorkPath(workID, dir), filepath.Clean(cfg.WorkDir))) {
		return comparison{}, ErrNoPhotos
	}

	if err := reachable(ctx, dir); err != nil {
		return comparison{}, err
	}
	top := ExpectedTop(cfg)
	nas, err := untilStalled(ctx, &p.entries, StallTimeout, func(ctx context.Context) (Tree, error) {
		return ReadTree(ctx, dir, cfg, top, p.counter(&p.NASFolders))
	})
	switch {
	case errors.Is(err, errStalled):
		return comparison{}, i18n.Errorf("%w: seit %s keine Antwort mehr vom NAS – ist es eingeschlafen oder die Verbindung weg?", ErrUnreachable, dauer(StallTimeout))
	case err != nil:
		// It was reachable just now (reachable) – so it's a read error, e.g. a
		// subfolder without access rights. We say so instead of "not reachable".
		return comparison{}, i18n.Errorf("NAS-Ordner lesen: %w", err)
	}
	// The sync may only move what it put there itself and what has stayed
	// unchanged on the NAS since – the log says so.
	c := comparison{dir: dir, local: local, nas: nas, synced: proto.Files(workID, dir)}
	ours, freed := map[string]bool{}, map[string]bool{}
	for _, n := range nas.Files {
		k := strings.ToLower(n.Path)
		if s, ok := c.synced[k]; ok && s.Size == n.Size && sameTime(s.Time, n.ModTime) {
			if s.Freed {
				freed[k] = true // only on the NAS now: never move, never delete
			} else {
				ours[k] = true
			}
		}
	}
	c.preview = diff(local, nas, ours, proto.Renames(workID, dir), freed)
	// Only suggest empty folders if there's really nothing inside them on the NAS
	// (the comparison overlooks system files and links).
	var empty []string
	for _, f := range c.preview.EmptyFolders {
		if ok, _ := emptyish(os.DirFS(dir), filepath.ToSlash(f)); ok {
			empty = append(empty, f)
		}
	}
	c.preview.EmptyFolders = empty
	// A copied working folder (same ID) would see everything newer as "deleted
	// locally" – and only the folder that was synced should free up locally.
	if wp := proto.WorkPath(workID, dir); wp != "" && !strings.EqualFold(wp, filepath.Clean(cfg.WorkDir)) && len(c.preview.Delete)+len(c.preview.Free) > 0 {
		c.preview.Delete, c.preview.Free = nil, nil
		c.preview.DeleteBlocked = i18n.Sprintf("Der letzte Sync lief mit dem Arbeitsordner %s. Löschen schlägt rawflow erst nach einem Sync mit dem jetzigen Arbeitsordner vor.", wp)
	}
	return c, nil
}

// untilStalled runs f in its own goroutine and waits as long as seen
// keeps moving. If seen stands still for longer than stall, it returns errStalled and
// cancels f's ctx. The separate goroutine is needed because an access to
// a hanging network drive can get stuck in the operating system, where ctx can't
// reach: then it only ends once Windows gives up – f checks ctx afterwards
// and stops; done is buffered so it never waits for a receiver.
func untilStalled[T any](ctx context.Context, seen *atomic.Int64, stall time.Duration, f func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f(ctx)
		done <- result{v, err}
	}()
	tick := time.NewTicker(stall / 10)
	defer tick.Stop()
	var zero T
	last, since := seen.Load(), time.Now()
	for {
		select {
		case r := <-done:
			return r.v, r.err
		case <-ctx.Done():
			return zero, ctx.Err()
		case now := <-tick.C:
			if n := seen.Load(); n != last {
				last, since = n, now
			} else if now.Sub(since) >= stall {
				return zero, errStalled
			}
		}
	}
}

// dauer formats d for German messages: "3 Sekunden", "1 Minute".
// (time.Duration would write "3s" and "2m0s".)
func dauer(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		if n := int(d / time.Minute); n != 1 {
			return i18n.Sprintf("%d Minuten", n)
		}
		return i18n.T("1 Minute")
	}
	if n := int(d.Round(time.Second) / time.Second); n != 1 {
		return i18n.Sprintf("%d Sekunden", n)
	}
	return i18n.T("1 Sekunde")
}
