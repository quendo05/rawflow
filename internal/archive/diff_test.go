package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
)

var t0 = time.Date(2024, 7, 13, 12, 0, 0, 0, time.UTC)

// f baut eine Datei im Fotoordner folder.
func f(folder, name string, size int64, mod time.Time) FileInfo {
	return FileInfo{Path: filepath.Join(folder, "RAW", name), Folder: folder, Size: size, ModTime: mod}
}

func TestDiff(t *testing.T) {
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	tokio := filepath.Join("Fuji", "2024", "2024-07-13 Tokio")
	july := filepath.Join("Fuji", "2024", "2024-07")
	type want struct {
		path   string
		action Action
		from   string
	}
	tests := []struct {
		name    string
		local   Tree
		nas     Tree
		synced  []string // NAS-Pfade, die der letzte Sync von lokal gebracht hat
		changes []want
		states  map[string]string // Ordner → Zustand
	}{
		{
			name:    "neuer Ordner wird kopiert",
			local:   Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			changes: []want{{f(japan, "A.RAF", 0, t0).Path, ActionCopy, ""}},
			states:  map[string]string{japan: FolderNew},
		},
		{
			name:   "gleich – nichts zu tun, auch mit 1 s Zeitversatz (exFAT)",
			local:  Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			nas:    Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "a.raf", 10, t0.Add(time.Second))}},
			states: map[string]string{japan: FolderUnchanged},
		},
		{
			name:    "lokal bearbeitet – ersetzen",
			local:   Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.JPG", 12, t0.Add(time.Hour))}},
			nas:     Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.JPG", 10, t0)}},
			changes: []want{{f(japan, "A.JPG", 0, t0).Path, ActionReplace, ""}},
			states:  map[string]string{japan: FolderChanged},
		},
		{
			name:    "Ordner umbenannt – verschieben statt kopieren",
			local:   Tree{Folders: []string{tokio}, Files: []FileInfo{f(tokio, "A.RAF", 10, t0)}},
			nas:     Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			synced:  []string{f(japan, "A.RAF", 0, t0).Path},
			changes: []want{{f(tokio, "A.RAF", 0, t0).Path, ActionMove, f(japan, "A.RAF", 0, t0).Path}},
			states:  map[string]string{tokio: FolderNew, japan: FolderOnlyNAS},
		},
		{
			name:    "nie gesynct (nur auf dem NAS archiviert) – nicht verschieben, nur nicht doppelt kopieren",
			local:   Tree{Folders: []string{tokio}, Files: []FileInfo{f(tokio, "A.RAF", 10, t0)}},
			nas:     Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			changes: []want{{f(tokio, "A.RAF", 0, t0).Path, ActionDuplicate, f(japan, "A.RAF", 0, t0).Path}},
		},
		{
			name: "Original wird ersetzt – Kopie woanders zählt nicht als schon da",
			local: Tree{Folders: []string{japan, july}, Files: []FileInfo{
				f(japan, "X.JPG", 12, t0.Add(time.Hour)), f(july, "X.JPG", 10, t0)}},
			nas: Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "X.JPG", 10, t0)}},
			changes: []want{
				{f(japan, "X.JPG", 0, t0).Path, ActionReplace, ""},
				{f(july, "X.JPG", 0, t0).Path, ActionCopy, ""},
			},
		},
		{
			name:   "nur Groß-/Kleinschreibung anders – gleich",
			local:  Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			nas:    Tree{Folders: []string{strings.ToUpper(japan)}, Files: []FileInfo{f(strings.ToUpper(japan), "a.raf", 10, t0)}},
			states: map[string]string{japan: FolderUnchanged},
		},
		{
			name: "liegt lokal doppelt – nicht nochmal kopieren",
			local: Tree{Folders: []string{japan, july}, Files: []FileInfo{
				f(japan, "A.RAF", 10, t0), f(july, "A.RAF", 10, t0)}},
			nas:     Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			changes: []want{{f(july, "A.RAF", 0, t0).Path, ActionDuplicate, f(japan, "A.RAF", 0, t0).Path}},
			states:  map[string]string{japan: FolderUnchanged, july: FolderNew},
		},
		{
			name: "zwei neue Stellen, eine alte – verschieben, dann doppelt am neuen Ziel",
			local: Tree{Folders: []string{tokio, july}, Files: []FileInfo{
				f(tokio, "A.RAF", 10, t0), f(july, "A.RAF", 10, t0)}},
			nas:    Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			synced: []string{f(japan, "A.RAF", 0, t0).Path},
			changes: []want{
				{f(tokio, "A.RAF", 0, t0).Path, ActionMove, f(japan, "A.RAF", 0, t0).Path},
				{f(july, "A.RAF", 0, t0).Path, ActionDuplicate, f(tokio, "A.RAF", 0, t0).Path},
			},
		},
		{
			name:    "gleicher Name, andere Zeit – anderes Foto (Zähler übergelaufen), kopieren",
			local:   Tree{Folders: []string{tokio}, Files: []FileInfo{f(tokio, "A.RAF", 10, t0.AddDate(1, 0, 0))}},
			nas:     Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			changes: []want{{f(tokio, "A.RAF", 0, t0).Path, ActionCopy, ""}},
		},
		{
			name:   "nur auf dem NAS – bleibt, zählt mit",
			local:  Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0)}},
			nas:    Tree{Folders: []string{japan}, Files: []FileInfo{f(japan, "A.RAF", 10, t0), f(japan, "B.RAF", 10, t0)}},
			states: map[string]string{japan: FolderUnchanged},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synced := map[string]bool{}
			for _, s := range tt.synced {
				synced[strings.ToLower(s)] = true
			}
			p := Diff(tt.local, tt.nas, synced)
			var got []want
			for _, fd := range p.Folders {
				for _, c := range fd.Changes {
					got = append(got, want{c.Path, c.Action, c.From})
				}
				if s, ok := tt.states[fd.Folder]; ok && s != fd.State {
					t.Errorf("%s: Zustand %q, erwartet %q", fd.Folder, fd.State, s)
				}
			}
			slices.SortFunc(got, func(a, b want) int { return compareStr(a.path, b.path) })
			slices.SortFunc(tt.changes, func(a, b want) int { return compareStr(a.path, b.path) })
			if !slices.Equal(got, tt.changes) {
				t.Errorf("Änderungen:\n got  %v\n want %v", got, tt.changes)
			}
		})
	}
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestDiffCounts(t *testing.T) {
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	local := Tree{Folders: []string{japan}, Files: []FileInfo{
		f(japan, "A.RAF", 10, t0), f(japan, "B.RAF", 20, t0), f(japan, "C.JPG", 5, t0.Add(time.Hour))}}
	nas := Tree{Folders: []string{japan}, Files: []FileInfo{
		f(japan, "A.RAF", 10, t0), f(japan, "C.JPG", 4, t0), f(japan, "D.RAF", 7, t0)}}
	p := Diff(local, nas, nil)
	if p.Copy != 1 || p.Replace != 1 || p.Bytes != 25 || len(p.Folders) != 1 {
		t.Fatalf("Summen: %+v", p)
	}
	// Ein leerer neuer Ordner taucht nicht auf: Der Sync legt keine leeren Ordner an.
	local.Folders = append(local.Folders, filepath.Join("Fuji", "2024", "2024-08"))
	if q := Diff(local, nas, nil); len(q.Folders) != 1 {
		t.Errorf("leerer Ordner aufgeführt: %+v", q.Folders)
	}
	if fd := p.Folders[0]; fd.Unchanged != 1 || fd.OnlyNAS != 1 || fd.Bytes != 25 || fd.State != FolderChanged {
		t.Errorf("Ordner: %+v", fd)
	}
}

// write legt eine winzige Datei an (keine echten Fotos in Tests).
func write(t *testing.T, path string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestReadTree(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.Layout = config.LayoutCameraYear
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	write(t, filepath.Join(root, japan, "RAW", "A.RAF"), t0)
	write(t, filepath.Join(root, japan, "Export", "A.jpg"), t0)
	write(t, filepath.Join(root, japan, "desktop.ini"), t0)                  // Systemdatei
	write(t, filepath.Join(root, "Fuji", "2024", "lose.txt"), t0)            // lose im Jahresordner
	write(t, filepath.Join(root, "Fuji", "Alben", "2024-01 X", "B.RAF"), t0) // kein Jahr
	write(t, filepath.Join(root, "#recycle", "2024", "x", "C.RAF"), t0)      // Papierkorb des NAS
	if err := os.MkdirAll(filepath.Join(root, "Fuji", "2024", "2024-08"), 0o755); err != nil {
		t.Fatal(err)
	}

	tr, err := ReadTree(context.Background(), root, cfg, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, fi := range tr.Files {
		paths = append(paths, fi.Path)
		if fi.Folder != japan || fi.Size != 1 || !fi.ModTime.Equal(t0) {
			t.Errorf("Datei %+v", fi)
		}
	}
	slices.Sort(paths)
	wantFiles := []string{filepath.Join(japan, "Export", "A.jpg"), filepath.Join(japan, "RAW", "A.RAF")}
	if !slices.Equal(paths, wantFiles) {
		t.Errorf("Dateien %v, erwartet %v", paths, wantFiles)
	}
	slices.Sort(tr.Folders)
	wantFolders := []string{filepath.Join("Fuji", "2024", "2024-07-13 Japan"), filepath.Join("Fuji", "2024", "2024-08")}
	if !slices.Equal(tr.Folders, wantFolders) {
		t.Errorf("Ordner %v, erwartet %v", tr.Folders, wantFolders)
	}

	// Ein fremder Ordner oben ("Papa\2023\…") zählt nicht, wenn top ihn nicht kennt.
	write(t, filepath.Join(root, "Papa", "2023", "2023-05 Urlaub", "D.JPG"), t0)
	onlyFuji := func(name string) bool { return name == "Fuji" }
	if tr, err := ReadTree(context.Background(), root, cfg, onlyFuji, nil); err != nil || len(tr.Files) != 2 {
		t.Errorf("fremder Ordner mitgelesen: %+v, %v", tr.Files, err)
	}

	// Jahr\Ordner: Fotoordner liegen eine Ebene höher.
	cfg.Layout = config.LayoutYear
	yr := t.TempDir()
	write(t, filepath.Join(yr, "2024", "2024-07-13 Japan", "RAW", "A.RAF"), t0)
	if tr, err := ReadTree(context.Background(), yr, cfg, nil, nil); err != nil || len(tr.Files) != 1 || tr.Files[0].Folder != filepath.Join("2024", "2024-07-13 Japan") {
		t.Errorf("Jahr-Layout: %+v, %v", tr, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadTree(ctx, root, cfg, nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("abgebrochen: %v", err)
	}
}

func TestSyncPreview(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")

	if _, err := SyncPreview(context.Background(), cfg, nil); !errors.Is(err, ErrNoPhotos) {
		t.Errorf("leerer Arbeitsordner: %v", err)
	}
	write(t, filepath.Join(work, japan, "RAW", "A.RAF"), t0)
	write(t, filepath.Join(nas, japan, "RAW", "B.RAF"), t0)
	var prog Progress
	p, err := SyncPreview(context.Background(), cfg, &prog)
	if err != nil || p.Copy != 1 {
		t.Fatalf("%+v, %v", p, err)
	}
	if prog.LocalFolders.Load() != 1 || prog.NASFolders.Load() != 1 {
		t.Errorf("Fortschritt: lokal %d, NAS %d Ordner", prog.LocalFolders.Load(), prog.NASFolders.Load())
	}
	if entries, _ := os.ReadDir(nas); len(entries) != 1 {
		t.Errorf("Vorschau hat aufs NAS geschrieben: %v", entries)
	}

	cfg.ArchiveDir = filepath.Join(nas, "fehlt")
	if _, err := SyncPreview(context.Background(), cfg, nil); !errors.Is(err, ErrUnreachable) {
		t.Errorf("fehlender NAS-Ordner: %v", err)
	}
	cfg.ArchiveDir = ""
	if _, err := SyncPreview(context.Background(), cfg, nil); !errors.Is(err, ErrNotSet) {
		t.Errorf("kein NAS-Ordner: %v", err)
	}
}

func TestUntilStalled(t *testing.T) {
	const stall = 50 * time.Millisecond
	var seen atomic.Int64

	// Hängt (wie ein eingeschlafenes NAS): Abbruch nach etwa stall, f bekommt ctx.Done.
	stopped := make(chan struct{})
	start := time.Now()
	_, err := untilStalled(context.Background(), &seen, stall, func(ctx context.Context) (int, error) {
		<-ctx.Done()
		close(stopped)
		return 0, ctx.Err()
	})
	if !errors.Is(err, errStalled) || time.Since(start) > 20*stall {
		t.Fatalf("hängend: %v nach %s", err, time.Since(start))
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Error("f wurde nach dem Abbruch nicht beendet")
	}

	// Langsam, aber es geht voran: läuft weit über stall hinaus durch.
	v, err := untilStalled(context.Background(), &seen, stall, func(ctx context.Context) (int, error) {
		for range 10 {
			time.Sleep(stall / 2)
			seen.Add(1)
		}
		return 42, nil
	})
	if err != nil || v != 42 {
		t.Errorf("langsam, aber voran: %d, %v", v, err)
	}

	// Seite geschlossen: ctx des Aufrufers abgebrochen. f ignoriert ctx (steckt
	// wie in einem hängenden Netzwerkzugriff) – untilStalled kehrt trotzdem sofort zurück.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stuck := make(chan struct{})
	defer close(stuck)
	start = time.Now()
	if _, err := untilStalled(ctx, &seen, time.Hour, func(context.Context) (int, error) {
		<-stuck
		return 0, nil
	}); !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Errorf("abgebrochen: %v nach %s", err, time.Since(start))
	}
}

func TestDauer(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Second: "1 Sekunde", 3 * time.Second: "3 Sekunden", 30 * time.Second: "30 Sekunden",
		time.Minute: "1 Minute", 2 * time.Minute: "2 Minuten", 90 * time.Second: "90 Sekunden",
	} {
		if got := dauer(d); got != want {
			t.Errorf("dauer(%s) = %q, erwartet %q", d, got, want)
		}
	}
}
