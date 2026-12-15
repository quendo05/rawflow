package importer

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Der ganze Ablauf: importieren → Ausschuss lokal löschen → neu einlesen.
// Das gelöschte Foto gilt nicht als neu, außer man holt seinen Tag zurück.
func TestHistoryDeleted(t *testing.T) {
	cfg := testConfig()
	cfg.WorkDir = t.TempDir()
	card := t.TempDir()
	path := filepath.Join(t.TempDir(), HistoryFile)
	day := time.Date(2024, 7, 13, 12, 0, 0, 0, time.Local)
	writeFile(t, filepath.Join(card, "a.JPG"), "aaa", day)
	writeFile(t, filepath.Join(card, "b.JPG"), "bbb", day.Add(time.Hour))
	items, _, err := Scan(card, cfg)
	if err != nil || len(items) != 2 {
		t.Fatalf("scan: %v, %d items", err, len(items))
	}

	h, err := LoadHistory(path) // Datei fehlt noch → leere Historie, kein Fehler
	if err != nil || h.Len() != 0 {
		t.Fatalf("leere Historie: %v, %d", err, h.Len())
	}
	p := BuildPlan(items, cfg, Options{History: h})
	job := Start(p, h, "K1")
	for job.Snapshot().Running {
		time.Sleep(10 * time.Millisecond)
	}
	if pr := job.Snapshot(); pr.Copied != 2 || len(pr.Errors) > 0 {
		t.Fatalf("import: %+v", pr)
	}

	// Neu laden: Der Import hat die Historie gespeichert.
	h, err = LoadHistory(path)
	if err != nil || h.Len() != 2 {
		t.Fatalf("nach Import: %v, %d Einträge", err, h.Len())
	}

	// b.JPG als Ausschuss lokal löschen.
	if err := os.Remove(p.Items[1].Dest); err != nil {
		t.Fatal(err)
	}
	p = BuildPlan(items, cfg, Options{History: h})
	if a, b := p.Items[0], p.Items[1]; a.Status != StatusDuplicate || b.Status != StatusDeleted {
		t.Errorf("status a=%s b=%s, erwartet vorhanden + gelöscht", a.Status, b.Status)
	}
	if p.New != 0 || p.Deleted != 1 || p.Bytes != 0 || len(p.ExportDirs) != 0 {
		t.Errorf("new %d, deleted %d, bytes %d, export %v", p.New, p.Deleted, p.Bytes, p.ExportDirs)
	}
	// Der Import darf die gelöschte Datei nicht wieder anlegen.
	if pr := runJob(t, p); pr.Total != 0 || pr.Copied != 0 {
		t.Errorf("Import nach Löschen: %+v", pr)
	}
	if _, err := os.Stat(p.Items[1].Dest); !os.IsNotExist(err) {
		t.Errorf("gelöschte Datei wurde wieder angelegt: %v", err)
	}

	// Ausdrücklich zurückholen.
	p = BuildPlan(items, cfg, Options{History: h, Restore: map[string]bool{"2024-07-13": true}})
	if b := p.Items[1]; b.Status != StatusNew || !b.Reimport || p.New != 1 || p.Deleted != 0 {
		t.Errorf("restore: b=%s, new %d, deleted %d", b.Status, p.New, p.Deleted)
	}

	// Einzeln zurückholen: nur genau diese Datei.
	p = BuildPlan(items, cfg, Options{History: h, RestoreFiles: map[string]bool{items[1].Src: true}})
	if b := p.Items[1]; b.Status != StatusNew || !b.Reimport || p.New != 1 {
		t.Errorf("restore file: b=%s reimport=%v, new %d", b.Status, b.Reimport, p.New)
	}

	// Ohne Historie (nil) ist b.JPG einfach neu.
	if p = BuildPlan(items, cfg, Options{}); p.Items[1].Status != StatusNew {
		t.Errorf("ohne Historie: %s", p.Items[1].Status)
	}
}

// Sync räumt pro Karte auf: Was von dieser Karte verschwunden ist, fliegt sofort
// raus, Einträge anderer Karten erst nach ~6 Monaten ohne Kontakt.
func TestHistorySync(t *testing.T) {
	now := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	item := func(name string, mod time.Time) Item { return Item{Name: name, Size: 100, ModTime: mod} }
	t0 := time.Date(2024, 7, 13, 12, 0, 0, 0, time.UTC)
	a, b := item("DSCF0001.RAF", t0), item("DSCF0002.RAF", t0.Add(time.Minute))
	other := item("P1000001.RW2", t0)
	old := item("DSCF0003.RAF", t0.Add(2*time.Minute))

	h, _ := LoadHistory("")
	h.Add("w", "A", now.AddDate(0, 0, -1), a, b)
	h.Add("w", "B", now.AddDate(0, -2, 0), other)                                               // andere Karte, vor 2 Monaten gesehen
	h.Add("w", "ALT", now.AddDate(0, -7, 0), old)                                               // formatierte Karte, 7 Monate her
	h.Sync("A", []Item{{Name: a.Name, Size: a.Size, ModTime: a.ModTime.Add(time.Second)}}, now) // b in der Kamera gelöscht

	if !h.Has(a, "w") || h.Has(b, "w") {
		t.Errorf("Karte A: a=%v (soll bleiben), b=%v (soll weg)", h.Has(a, "w"), h.Has(b, "w"))
	}
	if !h.Has(other, "w") {
		t.Error("Eintrag von Karte B wurde beim Einlesen von A gelöscht")
	}
	if h.Has(old, "w") {
		t.Error("7 Monate alter Eintrag wurde nicht aufgeräumt")
	}
	// a wurde gerade gesehen: Die 6 Monate laufen neu.
	h.Sync("C", nil, now.AddDate(0, 5, 0))
	if !h.Has(a, "w") || h.Has(other, "w") {
		t.Errorf("nach 5 Monaten: a=%v (soll bleiben), other=%v (7 Monate ungesehen, soll weg)", h.Has(a, "w"), h.Has(other, "w"))
	}

	// Ohne Karten-ID (macOS) wird nichts pro Karte gelöscht.
	h.Add("w", "", now, b)
	h.Sync("", nil, now)
	if !h.Has(b, "w") {
		t.Error("ohne Karten-ID darf Sync nur nach Alter aufräumen")
	}
}

// Eine leere History{} (Nullwert) muss benutzbar sein, ohne LoadHistory.
func TestHistoryZero(t *testing.T) {
	var h History
	it := Item{Name: "a.JPG", Size: 1, ModTime: time.Now()}
	h.Add("w", "", time.Now(), it)
	if !h.Has(it, "w") || h.Len() != 1 {
		t.Errorf("Nullwert: has=%v len=%d", h.Has(it, "w"), h.Len())
	}
	if h.Has(it, "anderer") || h.Has(it, "") {
		t.Error("Eintrag gilt auch für einen anderen oder unbekannten Arbeitsordner")
	}
}

// Eine kaputte Datei wird beiseitegelegt statt überschrieben.
func TestHistoryBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), HistoryFile)
	if err := os.WriteFile(path, []byte("{kaputt"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := LoadHistory(path)
	if err == nil || h == nil || h.Len() != 0 {
		t.Fatalf("erwartet Fehler + leere Historie, got %v, %v", err, h)
	}
	if _, err := os.Stat(path + ".kaputt"); err != nil {
		t.Errorf("kaputte Datei nicht beiseitegelegt: %v", err)
	}
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path + ".kaputt"); string(b) != "{kaputt" {
		t.Error("die beiseitegelegte Datei wurde verändert")
	}
}
