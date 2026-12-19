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

// StallTimeout: So lange darf beim Vergleich nichts vorangehen, dann bricht er ab.
// Eine Grenze für die Gesamtdauer gibt es nicht – ein großes Archiv auf einem
// gerade aufgewachten NAS darf dauern, solange es Ordner liefert.
const StallTimeout = 30 * time.Second

// ErrNoPhotos: Im Arbeitsordner gibt es keinen einzigen Fotoordner. Dann ist
// eher der Arbeitsordner falsch (oder die Platte nicht da) als alles gelöscht –
// der Abgleich bricht ab, statt so zu tun, als läge alles nur noch auf dem NAS.
var ErrNoPhotos = i18n.Error("im Arbeitsordner gibt es keine Fotoordner – stimmt der Arbeitsordner in den Einstellungen?")

// errStalled: untilStalled hat abgebrochen, weil sich nichts mehr bewegt hat.
var errStalled = i18n.Error("keine Antwort mehr")

// Progress zählt mit, wie weit SyncPreview ist. Die lesende Goroutine zählt
// hoch, der Server liest zwischendurch für die Anzeige – darum atomar.
type Progress struct {
	LocalFolders atomic.Int64 // gelesene Fotoordner im Arbeitsordner
	NASFolders   atomic.Int64 // gelesene Fotoordner im NAS-Ordner
	entries      atomic.Int64 // jeder gelesene Eintrag – daran sieht untilStalled, dass es vorangeht
}

// counter liefert den Rückruf für ReadTree: jeder Eintrag zählt für die
// Stillstand-Erkennung, Fotoordner zusätzlich für die Anzeige.
func (p *Progress) counter(folders *atomic.Int64) func(photoFolder bool) {
	return func(photoFolder bool) {
		p.entries.Add(1)
		if photoFolder {
			folders.Add(1)
		}
	}
}

// SyncPreview vergleicht Arbeitsordner und NAS-Ordner und sagt, was ein Sync
// täte (siehe Diff). Es liest nur Namen, Größen und Zeiten – auf dem NAS wird
// nichts geschrieben, auch keine Testdatei. proto sagt, was der Sync schon
// gebracht hat (darf nil sein: dann wird nie verschoben); p (darf nil sein) zählt mit.
func SyncPreview(ctx context.Context, cfg config.Config, proto *Protocol, p *Progress) (Preview, error) {
	c, err := compare(ctx, cfg, proto, p)
	if err == nil {
		c.checkFree(filepath.Clean(cfg.WorkDir), proto)
	}
	return c.preview, err
}

// comparison ist alles, was Vorschau und Sync über beide Seiten wissen.
type comparison struct {
	dir        string // NAS-Ordner, bereinigt
	local, nas Tree
	synced     map[string]Synced // Protokoll: was der Sync gebracht hat, Pfad klein
	preview    Preview
}

// compare liest beide Seiten und rechnet den Abgleich (Diff).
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
	// Alles lokal freigegeben: Dann ist ein leerer Arbeitsordner kein Irrtum –
	// solange es derselbe Ordner ist wie beim letzten Sync.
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
		// Erreichbar war es eben noch (reachable) – also ein Lesefehler, etwa ein
		// Unterordner ohne Zugriffsrecht. Das sagen wir so, statt "nicht erreichbar".
		return comparison{}, i18n.Errorf("NAS-Ordner lesen: %w", err)
	}
	// Verschieben darf der Sync nur, was er selbst gebracht hat und was seitdem
	// unverändert auf dem NAS liegt – das sagt das Protokoll.
	c := comparison{dir: dir, local: local, nas: nas, synced: proto.Files(workID, dir)}
	ours, freed := map[string]bool{}, map[string]bool{}
	for _, n := range nas.Files {
		k := strings.ToLower(n.Path)
		if s, ok := c.synced[k]; ok && s.Size == n.Size && sameTime(s.Time, n.ModTime) {
			if s.Freed {
				freed[k] = true // nur noch auf dem NAS: nie verschieben, nie löschen
			} else {
				ours[k] = true
			}
		}
	}
	c.preview = diff(local, nas, ours, proto.Renames(workID, dir), freed)
	// Leere Ordner nur vorschlagen, wenn auf dem NAS wirklich nichts darin liegt
	// (der Abgleich übersieht Systemdateien und Verknüpfungen).
	var empty []string
	for _, f := range c.preview.EmptyFolders {
		if ok, _ := emptyish(os.DirFS(dir), filepath.ToSlash(f)); ok {
			empty = append(empty, f)
		}
	}
	c.preview.EmptyFolders = empty
	// Ein kopierter Arbeitsordner (gleiche Kennung) sähe alles Neuere als "lokal
	// gelöscht" – und lokal freigeben sollte nur der Ordner, mit dem gesynct wurde.
	if wp := proto.WorkPath(workID, dir); wp != "" && !strings.EqualFold(wp, filepath.Clean(cfg.WorkDir)) && len(c.preview.Delete)+len(c.preview.Free) > 0 {
		c.preview.Delete, c.preview.Free = nil, nil
		c.preview.DeleteBlocked = i18n.Sprintf("Der letzte Sync lief mit dem Arbeitsordner %s. Löschen schlägt rawflow erst nach einem Sync mit dem jetzigen Arbeitsordner vor.", wp)
	}
	return c, nil
}

// untilStalled führt f in einer eigenen Goroutine aus und wartet, solange seen
// sich bewegt. Steht seen länger als stall still, gibt es errStalled zurück und
// bricht den ctx von f ab. Die eigene Goroutine braucht es, weil ein Zugriff auf
// ein hängendes Netzlaufwerk im Betriebssystem stecken kann, wo ctx nicht
// hinkommt: Dann endet sie erst, wenn Windows aufgibt – f schaut danach auf ctx
// und hört auf; done ist gepuffert, damit sie nie auf einen Empfänger wartet.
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

// dauer schreibt d für Meldungen auf Deutsch: "3 Sekunden", "1 Minute".
// (time.Duration schriebe "3s" und "2m0s".)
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
