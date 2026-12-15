package archive

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

func runDelete(t *testing.T, cfg config.Config, proto *Protocol, files, folders []string) SyncStatus {
	t.Helper()
	j := StartDelete(cfg, proto, files, folders)
	for j.Status().Running {
		time.Sleep(10 * time.Millisecond)
	}
	return j.Status()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Gelöscht wird nur, was angehakt UND jetzt noch Vorschlag ist. Alles andere in
// der Anfrage – fremde Dateien, Pfade nach draußen, Ordner, wieder aufgetauchte
// Fotos – bleibt unangetastet.
func TestDelete(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	raw := func(name string) string { return filepath.Join(japan, "RAW", name) }
	for _, n := range []string{"A.RAF", "B.RAF", "C.RAF", "D.RAF", "E.RAF"} {
		put(t, filepath.Join(work, raw(n)), "x"+n, t0)
	}
	put(t, filepath.Join(nas, raw("Fremd.RAF")), "fremd", t0)              // nie vom Sync gebracht
	put(t, filepath.Join(nas, "Papa", "2023", "Urlaub", "P.JPG"), "p", t0) // fremder Ordner
	if st := runSync(t, cfg, proto, japan); st.Copied != 5 || len(st.Errors) > 0 {
		t.Fatalf("Sync: %+v", st)
	}
	for _, n := range []string{"B.RAF", "C.RAF", "D.RAF", "E.RAF"} { // E: Vorschlag, aber nicht angehakt
		if err := os.Remove(filepath.Join(work, raw(n))); err != nil {
			t.Fatal(err)
		}
	}
	p, err := SyncPreview(context.Background(), cfg, proto, nil)
	if err != nil || len(p.Delete) != 4 {
		t.Fatalf("Vorschläge %+v, %v", p.Delete, err)
	}
	// C taucht lokal wieder auf (z. B. aus dem Papierkorb geholt), D wurde auf
	// dem NAS von jemand anderem geändert.
	put(t, filepath.Join(work, raw("C.RAF")), "xC.RAF", t0)
	put(t, filepath.Join(nas, raw("D.RAF")), "anders!", t0.Add(time.Minute))

	st := runDelete(t, cfg, proto, []string{
		raw("B.RAF"), strings.ToLower(raw("C.RAF")), raw("D.RAF"), raw("Fremd.RAF"),
		filepath.Join("..", "x"), filepath.Join(nas, raw("A.RAF")), filepath.Join("Papa", "2023", "Urlaub", "P.JPG"),
		japan, raw("A.RAF"),
	}, []string{japan, filepath.Join("Fuji", "2024"), "Fuji", "Papa", raw("A.RAF")})
	if st.Deleted != 1 || st.FoldersRemoved != 0 || len(st.Errors) > 0 || st.Cancelled {
		t.Fatalf("Löschen: %+v", st)
	}
	if exists(filepath.Join(nas, raw("B.RAF"))) {
		t.Error("B liegt noch auf dem NAS")
	}
	for _, keep := range []string{raw("A.RAF"), raw("C.RAF"), raw("D.RAF"), raw("E.RAF"), raw("Fremd.RAF"), filepath.Join("Papa", "2023", "Urlaub", "P.JPG")} {
		if !exists(filepath.Join(nas, keep)) {
			t.Errorf("%s wurde gelöscht", keep)
		}
	}
	files := proto.Files(importer.ReadFolderID(work), nas)
	if _, ok := files[strings.ToLower(raw("B.RAF"))]; ok || len(files) != 4 {
		t.Errorf("Protokoll nach Löschen: %v", files)
	}

	// Die letzten Prüfungen direkt vor dem Löschen greifen auch einzeln.
	d := DeleteFile{Path: raw("A.RAF"), Folder: japan, NASFolder: japan}
	root, _ := os.OpenRoot(nas)
	defer root.Close()
	if err := deleteOne(root, work, files[strings.ToLower(raw("A.RAF"))], d); err != errChanged {
		t.Errorf("lokal vorhandene Datei: %v, erwartet errChanged", err)
	}
	if err := deleteOne(root, work, Synced{Size: 1, Time: t0}, DeleteFile{Path: raw("Fremd.RAF"), Folder: japan, NASFolder: japan}); err != errChanged {
		t.Errorf("NAS-Datei passt nicht zum Protokoll: %v, erwartet errChanged", err)
	}
	// Lokaler Ordner weg (Platte abgesteckt?): Windows meldet dann auch für die
	// Datei "gibt es nicht" – gelöscht wird trotzdem nichts.
	e := raw("E.RAF")
	if err := os.Rename(filepath.Join(work, japan), filepath.Join(work, "weg")); err != nil {
		t.Fatal(err)
	}
	if err := deleteOne(root, work, files[strings.ToLower(e)], DeleteFile{Path: e, Folder: japan, NASFolder: japan}); err != errChanged {
		t.Errorf("lokaler Ordner fehlt: %v, erwartet errChanged", err)
	}
	if !exists(filepath.Join(nas, raw("A.RAF"))) || !exists(filepath.Join(nas, raw("Fremd.RAF"))) || !exists(filepath.Join(nas, e)) {
		t.Error("deleteOne hat trotz Prüfung gelöscht")
	}
}

// Ohne Kennung oder mit einem anderen Arbeitsordner als beim letzten Sync (etwa
// einem alten Klon) gibt es keine Vorschläge – und Löschen löscht nichts.
func TestDeleteGuards(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	a, b := filepath.Join(japan, "RAW", "A.RAF"), filepath.Join(japan, "RAW", "B.RAF")
	put(t, filepath.Join(work, a), "a", t0)
	put(t, filepath.Join(work, b), "b", t0)
	runSync(t, cfg, proto, japan)

	// Klon: gleiche Kennung, anderer Pfad, B fehlt dort.
	clone := t.TempDir()
	put(t, filepath.Join(clone, a), "a", t0)
	data, _ := os.ReadFile(filepath.Join(work, importer.FolderIDFile))
	put(t, filepath.Join(clone, importer.FolderIDFile), string(data), t0)
	cloned := cfg
	cloned.WorkDir = clone
	p, err := SyncPreview(context.Background(), cloned, proto, nil)
	if err != nil || len(p.Delete) != 0 || p.DeleteBlocked == "" {
		t.Fatalf("Klon: Vorschläge %v, Grund %q, %v", p.Delete, p.DeleteBlocked, err)
	}
	if st := runDelete(t, cloned, proto, []string{b}, nil); st.Deleted != 0 || len(st.Errors) == 0 {
		t.Errorf("Klon hat gelöscht: %+v", st)
	}
	// Leere Ordner aufräumen geht trotzdem – da hängt kein Foto dran.
	alt := filepath.Join("Fuji", "2024", "2024-01-01 Alt")
	put(t, filepath.Join(nas, alt, "RAW", "Thumbs.db"), "t", t0)
	if st := runDelete(t, cloned, proto, nil, []string{alt}); st.FoldersRemoved != 1 || len(st.Errors) > 0 || exists(filepath.Join(nas, alt)) {
		t.Errorf("leerer Ordner trotz Sperre nicht entfernt: %+v", st)
	}

	// Ohne Kennung im Arbeitsordner: kein Protokoll, keine Vorschläge.
	if err := os.Remove(filepath.Join(work, b)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(work, importer.FolderIDFile)); err != nil {
		t.Fatal(err)
	}
	if p, _ := SyncPreview(context.Background(), cfg, proto, nil); len(p.Delete) != 0 {
		t.Errorf("ohne Kennung: %v", p.Delete)
	}
	if st := runDelete(t, cfg, proto, []string{b}, nil); st.Deleted != 0 {
		t.Errorf("ohne Kennung gelöscht: %+v", st)
	}
	if !exists(filepath.Join(nas, b)) {
		t.Error("B wurde gelöscht")
	}
}

// Leere Ordner verschwinden nach Löschen und Umbenennen – auch mit Thumbs.db
// darin. Liegt etwas anderes darin, bleiben sie; Jahresordner bleiben immer.
func TestDeleteTidiesFolders(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	year := filepath.Join("Fuji", "2024")
	japan, tokio := filepath.Join(year, "2024-07-13 Japan"), filepath.Join(year, "2024-07-13 Tokio")
	herbst, alt, versteckt := filepath.Join(year, "2024-10-03 Herbst"), filepath.Join(year, "2024-01-01 Alt"), filepath.Join(year, "2024-02-02 Versteckt")
	at := func(folder, sub, name string) string { return filepath.Join(folder, sub, name) }

	put(t, filepath.Join(work, at(japan, "RAW", "A.RAF")), "a", t0)
	put(t, filepath.Join(work, at(japan, "RAW", "B.RAF")), "b", t0)
	put(t, filepath.Join(work, at(herbst, "RAW", "H.RAF")), "h", t0)
	put(t, filepath.Join(work, at(herbst, "JPG", "H.JPG")), "hj", t0)
	runSync(t, cfg, proto, japan, herbst)

	// Herbst: H.RAF lokal gelöscht, dafür ein neues (noch nicht gesynct) – RAW\ hat lokal Dateien.
	os.Remove(filepath.Join(work, at(herbst, "RAW", "H.RAF")))
	put(t, filepath.Join(work, at(herbst, "RAW", "N.RAF")), "n", t0)
	put(t, filepath.Join(nas, at(herbst, "RAW", "Thumbs.db")), "t", t0)
	// Japan: B lokal gelöscht, dann in Tokio umbenannt.
	os.Remove(filepath.Join(work, at(japan, "RAW", "B.RAF")))
	if err := os.Rename(filepath.Join(work, japan), filepath.Join(work, tokio)); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(nas, at(japan, "RAW", "desktop.ini")), "d", t0)
	// Auf dem NAS: ein leerer alter Ordner (nur Krümel) und einer mit einer versteckten Datei.
	put(t, filepath.Join(nas, at(alt, "RAW", "Thumbs.db")), "t", t0)
	stehen := filepath.Join(year, "2024-03-03 Bleibt") // leer, aber nicht angehakt
	if err := os.MkdirAll(filepath.Join(nas, stehen, "RAW"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(nas, at(versteckt, "RAW", ".geheim")), "g", t0)

	p, err := SyncPreview(context.Background(), cfg, proto, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Delete) != 2 || len(p.EmptyFolders) != 2 || p.EmptyFolders[0] != alt || p.EmptyFolders[1] != stehen {
		t.Fatalf("Vorschläge %+v, leere Ordner %v", p.Delete, p.EmptyFolders)
	}
	var paths []string
	for _, d := range p.Delete {
		paths = append(paths, d.Path)
	}
	st := runDelete(t, cfg, proto, paths, []string{alt, versteckt})
	if st.Deleted != 2 || len(st.Errors) > 0 {
		t.Fatalf("Löschen: %+v", st)
	}
	switch {
	case exists(filepath.Join(nas, herbst, "RAW")):
		t.Error("leerer Herbst\\RAW (mit Thumbs.db) liegt noch")
	case !exists(filepath.Join(nas, at(herbst, "JPG", "H.JPG"))):
		t.Error("Herbst\\JPG wurde angefasst")
	case !exists(filepath.Join(nas, at(japan, "RAW", "A.RAF"))):
		t.Error("A wurde gelöscht")
	case exists(filepath.Join(nas, alt)):
		t.Error("leerer alter Ordner liegt noch")
	case !exists(filepath.Join(nas, stehen)):
		t.Error("nicht angehakter leerer Ordner wurde entfernt")
	case !exists(filepath.Join(nas, at(versteckt, "RAW", ".geheim"))):
		t.Error("Ordner mit versteckter Datei wurde geleert")
	}

	// Jetzt syncen: A wird nach Tokio verschoben, der alte Japan-Ordner ist leer
	// (bis auf desktop.ini) und verschwindet. Der Jahresordner bleibt.
	put(t, filepath.Join(nas, at(japan, "Export", "Fremd.JPG")), "f", t0)
	if st := runSync(t, cfg, proto, tokio, herbst); st.Moved != 1 || len(st.Errors) > 0 {
		t.Fatalf("Sync: %+v", st)
	}
	if !exists(filepath.Join(nas, japan, "Export", "Fremd.JPG")) || exists(filepath.Join(nas, japan, "RAW")) {
		t.Error("Japan: RAW\\ soll weg sein, die fremde Datei in Export\\ bleiben")
	}
	os.Remove(filepath.Join(nas, japan, "Export", "Fremd.JPG"))
	put(t, filepath.Join(work, at(tokio, "RAW", "C.RAF")), "c", t0)
	put(t, filepath.Join(nas, at(japan, "RAW", "X.RAF")), "x", t0) // fremd, nicht vom Sync
	os.Rename(filepath.Join(nas, at(tokio, "RAW", "A.RAF")), filepath.Join(nas, at(japan, "RAW", "A.RAF")))
	proto.Forget(importer.ReadFolderID(work), nas, at(tokio, "RAW", "A.RAF"))
	proto.Record(importer.ReadFolderID(work), nas, Synced{Path: at(japan, "RAW", "A.RAF"), Size: 1, Time: t0, Hash: "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"})
	if st := runSync(t, cfg, proto, tokio, herbst); st.Moved != 1 || len(st.Errors) > 0 {
		t.Fatalf("zweiter Sync: %+v", st)
	}
	if !exists(filepath.Join(nas, at(japan, "RAW", "X.RAF"))) {
		t.Error("fremde Datei im alten Ordner wurde gelöscht")
	}
	if !exists(filepath.Join(nas, year)) {
		t.Error("Jahresordner wurde entfernt")
	}
}

// Aufräumen geht nie über den Fotoordner hinaus, auch wenn darüber alles leer ist.
func TestPruneUp(t *testing.T) {
	nas := t.TempDir()
	folder := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	if err := os.MkdirAll(filepath.Join(nas, folder, "RAW"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(nas, folder, "RAW", "Thumbs.db"), "t", t0)
	root, err := os.OpenRoot(nas)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if n, err := pruneUp(root, filepath.Join(folder, "RAW"), folder); n != 2 || err != nil {
		t.Errorf("pruneUp: %d Ordner, %v – erwartet 2", n, err)
	}
	if exists(filepath.Join(nas, folder)) || !exists(filepath.Join(nas, "Fuji", "2024")) {
		t.Error("Fotoordner soll weg sein, der (leere) Jahresordner bleiben")
	}
	if _, err := pruneUp(root, filepath.Join("Fuji", "2024"), folder); err == nil {
		t.Error("pruneUp außerhalb des Fotoordners lief ohne Fehler")
	}
	if !exists(filepath.Join(nas, "Fuji", "2024")) {
		t.Error("Jahresordner wurde entfernt")
	}
}

// Mehrere Dateien aus einem Ordner: Gezählt wird der Fotoordner, und zwar einmal.
func TestDeleteCountsFolders(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	herbst := filepath.Join("Fuji", "2024", "2024-10-03 Herbst")
	var raws []string
	for _, n := range []string{"RAW/H1.RAF", "RAW/H2.RAF", "RAW/H3.RAF", "Video/H4.MOV"} {
		raws = append(raws, filepath.Join(herbst, filepath.FromSlash(n)))
		put(t, filepath.Join(work, raws[len(raws)-1]), n, t0)
	}
	runSync(t, cfg, proto, herbst)
	for _, r := range raws {
		os.Remove(filepath.Join(work, r))
	}
	if st := runDelete(t, cfg, proto, raws, nil); st.Deleted != 4 || st.FoldersRemoved != 1 || len(st.Errors) > 0 {
		t.Errorf("%+v – erwartet 4 gelöscht, 1 Ordner entfernt", st)
	}
}

// Hat der Sync eine Umbenennung schon ausgeführt, bleibt der Rest im alten
// Ordner ein Vorschlag – auch nach einem Neustart (Protokoll neu geladen).
func TestDeleteAfterRenameSync(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	protoFile := filepath.Join(t.TempDir(), ProtocolFile)
	proto, _ := LoadProtocol(protoFile)
	japan, tokio := filepath.Join("Fuji", "2024", "2024-07-13 Japan"), filepath.Join("Fuji", "2024", "2024-07-13 Tokio")
	for _, n := range []string{"A.RAF", "B.RAF", "C.RAF"} {
		put(t, filepath.Join(work, japan, "RAW", n), n, t0)
	}
	runSync(t, cfg, proto, japan)
	os.Remove(filepath.Join(work, japan, "RAW", "B.RAF"))
	if err := os.Rename(filepath.Join(work, japan), filepath.Join(work, tokio)); err != nil {
		t.Fatal(err)
	}
	if st := runSync(t, cfg, proto, tokio); st.Moved != 2 || len(st.Errors) > 0 {
		t.Fatalf("Sync: %+v", st)
	}
	proto, _ = LoadProtocol(protoFile)
	p, err := SyncPreview(context.Background(), cfg, proto, nil)
	b := filepath.Join(japan, "RAW", "B.RAF")
	if err != nil || len(p.Delete) != 1 || p.Delete[0].Path != b || p.Delete[0].Folder != tokio {
		t.Fatalf("Vorschläge %+v, %v – erwartet B unter Tokio", p.Delete, err)
	}
	if st := runDelete(t, cfg, proto, []string{b}, nil); st.Deleted != 1 || len(st.Errors) > 0 {
		t.Fatalf("Löschen: %+v", st)
	}
	if exists(filepath.Join(nas, japan)) || !exists(filepath.Join(nas, tokio, "RAW", "A.RAF")) {
		t.Error("alter Japan-Ordner soll weg sein, Tokio bleiben")
	}
}

// Lokal ausgeräumter Ordner: Die Fotos sind Vorschläge mit Warnung, auch wenn
// RAW\ lokal ganz fehlt. Ist der Fotoordner lokal ganz leer, ist er nach dem
// Löschen auf beiden Seiten weg (Krümel stören nicht). Liegt lokal noch etwas
// im Fotoordner (hier JPG\), bleibt er lokal, wie er ist.
func TestDeleteEmptiedFolder(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	test, teil := filepath.Join("Fuji", "2024", "2024-11-28 Test"), filepath.Join("Fuji", "2024", "2024-11-29 Teil")
	a, b := filepath.Join(test, "RAW", "A.RAF"), filepath.Join(test, "RAW", "B.JPG")
	c, cj := filepath.Join(teil, "RAW", "C.RAF"), filepath.Join(teil, "JPG", "C.JPG")
	for _, f := range []string{a, b, c, cj} {
		put(t, filepath.Join(work, f), f, t0)
	}
	runSync(t, cfg, proto, test, teil)
	put(t, filepath.Join(nas, test, "RAW", "Thumbs.db"), "t", t0)
	if err := os.RemoveAll(filepath.Join(work, test, "RAW")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(work, test, "desktop.ini"), "d", t0)
	if err := os.Remove(filepath.Join(work, c)); err != nil { // Teil\RAW lokal leer, JPG noch da
		t.Fatal(err)
	}
	p, err := SyncPreview(context.Background(), cfg, proto, nil)
	if err != nil || len(p.Delete) != 3 {
		t.Fatalf("Vorschläge %+v, %v", p.Delete, err)
	}
	for _, d := range p.Delete {
		if inTest := d.Folder == test; !d.Emptied || d.FolderEmpty != inTest {
			t.Errorf("%s: Emptied %v, FolderEmpty %v – erwartet true, %v", d.Path, d.Emptied, d.FolderEmpty, inTest)
		}
	}
	st := runDelete(t, cfg, proto, []string{a, b, c}, nil)
	if st.Deleted != 3 || st.FoldersRemoved != 1 || st.LocalRemoved != 1 || len(st.Errors) > 0 {
		t.Fatalf("Löschen: %+v – erwartet 3 gelöscht, 1 Ordner entfernt, 1 auch lokal", st)
	}
	switch {
	case exists(filepath.Join(nas, test)) || exists(filepath.Join(work, test)):
		t.Error("Test soll auf dem NAS und lokal ganz weg sein")
	case !exists(filepath.Join(nas, "Fuji", "2024")) || !exists(filepath.Join(work, "Fuji", "2024")):
		t.Error("Jahresordner wurde entfernt")
	case !exists(filepath.Join(work, cj)) || !exists(filepath.Join(work, teil, "RAW")):
		t.Error("Teil wurde lokal angefasst")
	case !exists(filepath.Join(nas, cj)) || exists(filepath.Join(nas, teil, "RAW")):
		t.Error("Teil auf dem NAS: JPG soll bleiben, das leere RAW weg sein")
	}
}

// RAW ist eine Verknüpfung auf eine abgesteckte Platte: Windows meldet für die
// Datei "gibt es nicht" – gelöscht wird trotzdem nichts.
func TestDeleteOneDanglingLink(t *testing.T) {
	work, nas, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	event := filepath.Join("Fuji", "2024", "2024-07-13 Japan")
	a := filepath.Join(event, "RAW", "A.RAF")
	put(t, filepath.Join(nas, a), "a", t0)
	if err := os.MkdirAll(filepath.Join(work, event), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(elsewhere, "RAW")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(work, event, "RAW")
	if err := os.Symlink(target, link); err != nil {
		// Windows ohne Admin-Rechte: Junction statt Symlink – gleiches Problem.
		if runtime.GOOS != "windows" || exec.Command("cmd", "/c", "mklink", "/J", link, target).Run() != nil {
			t.Skipf("Verknüpfung anlegen geht hier nicht: %v", err)
		}
	}
	if err := os.Remove(target); err != nil { // Platte ab
		t.Fatal(err)
	}
	root, _ := os.OpenRoot(nas)
	defer root.Close()
	d := DeleteFile{Path: a, Folder: event, NASFolder: event, Emptied: true}
	if err := deleteOne(root, work, Synced{Path: a, Size: 1, Time: t0}, d); err != errChanged {
		t.Errorf("deleteOne: %v, erwartet errChanged", err)
	}
	if !exists(filepath.Join(nas, a)) {
		t.Error("NAS-Datei wurde gelöscht")
	}
	// Ohne Verknüpfung (RAW lokal ganz weg) wird gelöscht.
	if err := os.Remove(filepath.Join(work, event, "RAW")); err != nil {
		t.Fatal(err)
	}
	if err := deleteOne(root, work, Synced{Path: a, Size: 1, Time: t0}, d); err != nil || exists(filepath.Join(nas, a)) {
		t.Errorf("RAW lokal weg: %v, Datei noch da: %v", err, exists(filepath.Join(nas, a)))
	}
}

// Bleibt das Event auf dem NAS (fremde Datei darin), bleibt auch der lokal
// leere Ordner – er ist dann der Anker für einen späteren Abgleich.
func TestDeleteKeepsLocalWhileNASStays(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	test := filepath.Join("Fuji", "2024", "2024-11-28 Test")
	a := filepath.Join(test, "RAW", "A.RAF")
	put(t, filepath.Join(work, a), "a", t0)
	runSync(t, cfg, proto, test)
	put(t, filepath.Join(nas, test, "Export", "Fremd.JPG"), "f", t0)
	if err := os.Remove(filepath.Join(work, a)); err != nil {
		t.Fatal(err)
	}
	st := runDelete(t, cfg, proto, []string{a}, nil)
	if st.Deleted != 1 || st.FoldersRemoved != 0 || st.LocalRemoved != 0 || len(st.Errors) > 0 {
		t.Fatalf("Löschen: %+v", st)
	}
	if !exists(filepath.Join(work, test)) || !exists(filepath.Join(nas, test, "Export", "Fremd.JPG")) {
		t.Error("lokaler Ordner oder fremde NAS-Datei ist weg")
	}
}

// Zwei NAS-Ordner gehören zu einem lokalen (Japan nach Tokio umbenannt, Rest
// noch in Japan): Lokal verschwindet Tokio erst, wenn beide auf dem NAS weg
// sind – und zählt dann einmal.
func TestDeleteTidyWaitsForAllNASFolders(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	japan, tokio := filepath.Join("Fuji", "2024", "2024-07-13 Japan"), filepath.Join("Fuji", "2024", "2024-07-13 Tokio")
	for _, n := range []string{"A.RAF", "B.RAF", "C.RAF"} {
		put(t, filepath.Join(work, japan, "RAW", n), n, t0)
	}
	runSync(t, cfg, proto, japan)
	os.Remove(filepath.Join(work, japan, "RAW", "B.RAF"))
	if err := os.Rename(filepath.Join(work, japan), filepath.Join(work, tokio)); err != nil {
		t.Fatal(err)
	}
	runSync(t, cfg, proto, tokio) // A, C nach Tokio; B bleibt in Japan
	os.Remove(filepath.Join(work, tokio, "RAW", "A.RAF"))
	os.Remove(filepath.Join(work, tokio, "RAW", "C.RAF"))
	b := filepath.Join(japan, "RAW", "B.RAF")
	a, c := filepath.Join(tokio, "RAW", "A.RAF"), filepath.Join(tokio, "RAW", "C.RAF")

	// Nur B: Japan ist auf dem NAS weg, Tokio nicht – lokal bleibt Tokio.
	if st := runDelete(t, cfg, proto, []string{b}, nil); st.Deleted != 1 || st.LocalRemoved != 0 || len(st.Errors) > 0 {
		t.Fatalf("nur B: %+v", st)
	}
	if !exists(filepath.Join(work, tokio)) {
		t.Fatal("lokales Tokio ist weg, obwohl auf dem NAS noch A und C liegen")
	}
	p, _ := SyncPreview(context.Background(), cfg, proto, nil)
	if len(p.Delete) != 2 {
		t.Fatalf("A und C sollen weiter Vorschlag sein: %+v", p.Delete)
	}
	// Rest: jetzt ist alles weg, lokal genau einmal gezählt.
	if st := runDelete(t, cfg, proto, []string{a, c}, nil); st.Deleted != 2 || st.LocalRemoved != 1 || len(st.Errors) > 0 {
		t.Fatalf("A und C: %+v", st)
	}
	if exists(filepath.Join(work, tokio)) || exists(filepath.Join(nas, tokio)) {
		t.Error("Tokio soll auf beiden Seiten weg sein")
	}
}

// Was rawflow lokal nicht sieht (versteckte Ordner, halbe Kopien), hält den
// lokalen Ordner – auf dem NAS ist er trotzdem weg.
func TestDeleteTidyKeepsHiddenLocalContent(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.WorkDir, cfg.ArchiveDir = work, nas
	proto, _ := LoadProtocol(filepath.Join(t.TempDir(), ProtocolFile))
	test := filepath.Join("Fuji", "2024", "2024-11-28 Test")
	a := filepath.Join(test, "RAW", "A.RAF")
	put(t, filepath.Join(work, a), "a", t0)
	runSync(t, cfg, proto, test)
	os.Remove(filepath.Join(work, a))
	put(t, filepath.Join(work, test, "#Auswahl", "X.JPG"), "x", t0)
	p, _ := SyncPreview(context.Background(), cfg, proto, nil)
	if len(p.Delete) != 1 || !p.Delete[0].FolderEmpty {
		t.Fatalf("Vorschläge %+v – erwartet A, Ordner für rawflow leer", p.Delete)
	}
	st := runDelete(t, cfg, proto, []string{a}, nil)
	if st.Deleted != 1 || st.FoldersRemoved != 1 || st.LocalRemoved != 0 || len(st.Errors) > 0 {
		t.Fatalf("Löschen: %+v", st)
	}
	if !exists(filepath.Join(work, test, "#Auswahl", "X.JPG")) {
		t.Error("versteckter lokaler Inhalt wurde gelöscht")
	}
}
