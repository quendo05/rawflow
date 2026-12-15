package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// put legt eine winzige Datei mit Inhalt an (keine echten Fotos in Tests).
func put(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return string(b)
}

func runSync(t *testing.T, cfg config.Config, proto *Protocol, folders ...string) SyncStatus {
	t.Helper()
	sel := map[string]bool{}
	for _, f := range folders {
		sel[strings.ToLower(f)] = true
	}
	j := StartSync(cfg, proto, sel)
	for j.Status().Running {
		time.Sleep(10 * time.Millisecond)
	}
	st := j.Status()
	// Die Dauer steht nach dem Ende fest und läuft nicht weiter (20 ms: länger als
	// ein Uhr-Tick unter Windows, sonst sähe man das Weiterlaufen nicht).
	time.Sleep(20 * time.Millisecond)
	if st.Seconds < 0 || j.Status().Seconds != st.Seconds {
		t.Errorf("Dauer %v, danach %v – soll nach dem Ende stehen bleiben", st.Seconds, j.Status().Seconds)
	}
	return st
}

func TestSync(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	herbst := filepath.Join("Fuji", "2024", "2024-10-03 Herbst")
	raw := func(folder, name string) string { return filepath.Join(folder, "RAW", name) }

	put(t, filepath.Join(work, raw(japan, "A.RAF")), "aaa", t0)                           // neu
	put(t, filepath.Join(work, raw(japan, "B.RAF")), "bbb", t0)                           // liegt gleich auf dem NAS
	put(t, filepath.Join(nas, raw(japan, "B.RAF")), "bbb", t0)                            //
	put(t, filepath.Join(work, raw(japan, "C.RAF")), "neu bearbeitet", t0.Add(time.Hour)) // lokal bearbeitet
	put(t, filepath.Join(nas, raw(japan, "C.RAF")), "alt", t0)                            //
	put(t, filepath.Join(work, raw(herbst, "D.RAF")), "ddd", t0)                          // Ordner nicht angehakt
	put(t, filepath.Join(nas, raw(japan, "B.RAF.part")), "hal", t0)                       // Rest eines Abbruchs
	put(t, filepath.Join(nas, raw(japan, "Fremd.RAF.part")), "hal", t0)                   // nicht von uns
	put(t, filepath.Join(nas, raw(herbst, "Y.RAF.part")), "hal", t0)                      // Rest im nicht angehakten Ordner
	put(t, filepath.Join(nas, "Papa", "2023", "Urlaub", "P.JPG"), "papa", t0)             // fremd

	st := runSync(t, cfg, proto, japan)
	if len(st.Errors) > 0 || st.Copied != 1 || st.Replaced != 1 || st.Skipped != 1 || st.Moved != 0 || st.Done != st.Total || st.Cancelled {
		t.Fatalf("erster Sync: %+v", st)
	}
	if read(t, filepath.Join(nas, raw(japan, "A.RAF"))) != "aaa" || read(t, filepath.Join(nas, raw(japan, "C.RAF"))) != "neu bearbeitet" {
		t.Error("kopiert/ersetzt falsch")
	}
	if fi, _ := os.Stat(filepath.Join(nas, raw(japan, "C.RAF"))); !fi.ModTime().Equal(t0.Add(time.Hour)) {
		t.Errorf("Änderungszeit nicht übernommen: %v", fi.ModTime())
	}
	if _, err := os.Stat(filepath.Join(nas, herbst, "RAW", "D.RAF")); !os.IsNotExist(err) {
		t.Error("nicht angehakter Ordner wurde gesynct")
	}
	if _, err := os.Stat(filepath.Join(nas, raw(japan, "B.RAF.part"))); !os.IsNotExist(err) {
		t.Error(".part-Rest im angehakten Ordner liegt noch")
	}
	if _, err := os.Stat(filepath.Join(nas, raw(japan, "Fremd.RAF.part"))); err != nil {
		t.Error("fremde .part wurde gelöscht")
	}
	if _, err := os.Stat(filepath.Join(nas, raw(herbst, "Y.RAF.part"))); err != nil {
		t.Error(".part im nicht angehakten Ordner wurde angefasst")
	}
	if read(t, filepath.Join(nas, "Papa", "2023", "Urlaub", "P.JPG")) != "papa" {
		t.Error("fremder Ordner angefasst")
	}
	if _, err := os.Stat(filepath.Join(work, ".rawflow")); err != nil {
		t.Errorf("Arbeitsordner hat keine Kennung bekommen: %v", err)
	}
	reloaded, err := LoadProtocol(proto.path)
	if err != nil {
		t.Fatal(err)
	}
	files := reloaded.Files(importer.ReadFolderID(work), nas)
	if len(files) != 3 || files[strings.ToLower(raw(japan, "B.RAF"))].Hash == "" {
		t.Fatalf("Protokoll: %+v", files)
	}

	// Gleich nochmal: nichts mehr zu tun.
	if st := runSync(t, cfg, proto, japan); st.Total != 0 || len(st.Errors) > 0 {
		t.Errorf("zweiter Sync hat noch etwas zu tun: %+v", st)
	}

	// Lokal umbenannt: Auf dem NAS wird verschoben statt neu kopiert.
	renamed := filepath.Join("Fuji", "2024", "2024-07-13 Japan Reise")
	if err := os.Rename(filepath.Join(work, japan), filepath.Join(work, renamed)); err != nil {
		t.Fatal(err)
	}
	st = runSync(t, cfg, proto, renamed)
	if len(st.Errors) > 0 || st.Moved != 3 || st.Copied != 0 {
		t.Fatalf("nach Umbenennen: %+v", st)
	}
	if read(t, filepath.Join(nas, raw(renamed, "A.RAF"))) != "aaa" {
		t.Error("nicht verschoben")
	}
	if _, err := os.Stat(filepath.Join(nas, raw(japan, "A.RAF"))); !os.IsNotExist(err) {
		t.Error("alte Stelle liegt noch")
	}
	files = proto.Files(importer.ReadFolderID(work), nas)
	if _, old := files[strings.ToLower(raw(japan, "A.RAF"))]; old || len(files) != 3 {
		t.Errorf("Protokoll nach Verschieben: %+v", files)
	}
}

// Verschieben nur, wenn der Inhalt zu dem passt, was damals aufs NAS kam; und
// "doppelt" nur bei gleichem Inhalt – sonst wird kopiert.
func TestSyncChecksContent(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol("")
	a := filepath.Join("Fuji", "2024", "2024-07-13 A")
	b := filepath.Join("Fuji", "2024", "2024-07-14 B")
	put(t, filepath.Join(work, a, "RAW", "M.RAF"), "111", t0)
	if st := runSync(t, cfg, proto, a); st.Copied != 1 {
		t.Fatalf("Vorbereitung: %+v", st)
	}
	// Gleiche Größe und Zeit, anderer Inhalt – und in einen anderen Ordner verschoben.
	if err := os.MkdirAll(filepath.Join(work, b, "RAW"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(work, a, "RAW", "M.RAF"), filepath.Join(work, b, "RAW", "M.RAF")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(work, b, "RAW", "M.RAF"), "222", t0)
	st := runSync(t, cfg, proto, a, b)
	if st.Moved != 0 || st.Copied != 1 || len(st.Errors) > 0 {
		t.Fatalf("anderer Inhalt: %+v", st)
	}
	if read(t, filepath.Join(nas, a, "RAW", "M.RAF")) != "111" || read(t, filepath.Join(nas, b, "RAW", "M.RAF")) != "222" {
		t.Error("altes NAS-Foto verschoben oder neues falsch kopiert")
	}
	// Die alte NAS-Datei liegt noch da – also bleibt sie auch im Protokoll.
	if _, ok := proto.Files(importer.ReadFolderID(work), nas)[strings.ToLower(filepath.Join(a, "RAW", "M.RAF"))]; !ok {
		t.Error("nicht verschobene NAS-Datei aus dem Protokoll gestrichen")
	}

	// Doppelt: liegt (nicht vom Sync) schon woanders auf dem NAS.
	c := filepath.Join("Fuji", "2024", "2024-07-15 C")
	d := filepath.Join("Fuji", "2024", "2024-07-16 D")
	put(t, filepath.Join(nas, "Fuji", "2024", "Archiv", "RAW", "S.RAF"), "sss", t0)
	put(t, filepath.Join(work, c, "RAW", "S.RAF"), "sss", t0)
	put(t, filepath.Join(nas, "Fuji", "2024", "Archiv", "RAW", "T.RAF"), "ttt", t0)
	put(t, filepath.Join(work, d, "RAW", "T.RAF"), "TTT", t0) // gleich groß, anderer Inhalt
	st = runSync(t, cfg, proto, c, d)
	if st.Skipped != 1 || st.Copied != 1 || len(st.Errors) > 0 {
		t.Fatalf("doppelt: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(nas, c, "RAW", "S.RAF")); !os.IsNotExist(err) {
		t.Error("gleiches Doppel wurde trotzdem kopiert")
	}
	if read(t, filepath.Join(nas, d, "RAW", "T.RAF")) != "TTT" {
		t.Error("anderer Inhalt wurde nicht kopiert")
	}
}

// Ist das NAS nicht da, bricht der Sync vor dem ersten Schreiben ab.
func TestSyncUnreachable(t *testing.T) {
	work := t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, filepath.Join(t.TempDir(), "fehlt")
	put(t, filepath.Join(work, "Fuji", "2024", "2024-07-13 A", "RAW", "A.RAF"), "a", t0)
	st := runSync(t, cfg, nil, filepath.Join("Fuji", "2024", "2024-07-13 A"))
	if len(st.Errors) == 0 || st.Total != 0 || !st.Finished {
		t.Errorf("%+v", st)
	}
	if _, err := os.Stat(filepath.Join(work, ".rawflow")); !os.IsNotExist(err) {
		t.Error("Kennung angelegt, obwohl nichts gesynct wurde")
	}
}
