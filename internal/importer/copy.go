package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/i18n"
)

// Progress ist der Zustand eines laufenden Imports, den die UI abfragt.
type Progress struct {
	Running    bool     `json:"running"`
	Total      int      `json:"total"`
	Done       int      `json:"done"`    // bearbeitete Dateien (von Total)
	Copied     int      `json:"copied"`  // erfolgreich kopiert und geprüft
	Skipped    int      `json:"skipped"` // schon vorhanden, nicht angefasst
	Bytes      int64    `json:"bytes"`
	TotalBytes int64    `json:"totalBytes"`
	Current    string   `json:"current"`
	Errors     []string `json:"errors"`
	Finished   bool     `json:"finished"`
	Cancelled  bool     `json:"cancelled"`
	Seconds    float64  `json:"seconds"` // Laufzeit bisher, nach dem Ende die Dauer
}

// Job führt einen Import im Hintergrund aus. Der Mutex schützt Progress,
// weil die Kopier-Goroutine schreibt, während HTTP-Handler lesen.
type Job struct {
	mu     sync.Mutex
	p      Progress
	cancel context.CancelFunc
	start  time.Time // für Progress.Seconds
	end    time.Time // null, solange der Import läuft
}

// Snapshot liefert eine Kopie des Fortschritts (thread-safe).
func (j *Job) Snapshot() Progress {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.p
	p.Errors = append([]string(nil), j.p.Errors...)
	p.Seconds = Elapsed(j.start, j.end)
	return p
}

// Cancel bricht den Import nach der aktuellen Datei ab.
func (j *Job) Cancel() {
	if j.cancel != nil {
		j.cancel()
	}
}

// Start startet den Import in einer eigenen Goroutine und kehrt sofort zurück.
// "go f()" startet f nebenläufig – das ist Gos leichtgewichtige Thread-Variante.
// Jede erfolgreich kopierte Datei kommt in die Historie h (nil = keine), card ist
// die Karte, von der importiert wird.
func Start(plan Plan, h *History, card string) *Job {
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{cancel: cancel, start: time.Now()}
	// Schon importierte Dateien zählen gar nicht erst mit – sie werden nicht angefasst.
	// Nur die, bei denen bloß Name + Größe passen, prüft der Import per Hash nach;
	// ihr Lesen zählt für den Fortschritt wie eine Kopie.
	total, skipped, totalBytes := 0, 0, plan.Bytes
	for _, it := range plan.Items {
		if !it.Status.copied() {
			continue // übersprungen oder gelöscht: zählt weder als kopiert noch als vorhanden
		}
		switch {
		case it.Status == StatusDuplicate && !it.Verify:
			skipped++
		case it.Status == StatusDuplicate:
			total++
			totalBytes += it.Size
		default:
			total++
		}
	}
	j.p = Progress{Running: true, Total: total, Skipped: skipped, TotalBytes: totalBytes}
	go j.run(ctx, plan, h, card)
	return j
}

// Elapsed ist die Laufzeit eines Jobs in Sekunden: bis jetzt, oder bis end, wenn er fertig ist.
func Elapsed(start, end time.Time) float64 {
	if end.IsZero() {
		end = time.Now()
	}
	return end.Sub(start).Seconds()
}

func (j *Job) update(f func(p *Progress)) {
	j.mu.Lock()
	f(&j.p)
	j.mu.Unlock()
}

func (j *Job) run(ctx context.Context, plan Plan, h *History, card string) {
	defer j.update(func(p *Progress) { p.Running = false; p.Finished = true; p.Current = ""; j.end = time.Now() })
	// Die Historie am Ende speichern – auch nach Abbruch. defer läuft in umgekehrter
	// Reihenfolge, also vor dem "Finished" oben: Die UI sieht erst danach "fertig".
	defer func() {
		if err := h.Save(); err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, i18n.Sprintf("Import-Historie: %v", err)) })
		}
	}()
	// Kennung des Arbeitsordners: Die Historie merkt sich, wohin importiert wurde.
	// Beim ersten Import legt EnsureFolderID sie an (und den Ordner dazu). Klappt
	// das nicht (Platte weg), lieber gar nicht erst anfangen.
	var workDir string
	if h != nil && j.Snapshot().Total > 0 {
		id, err := EnsureFolderID(plan.Root)
		if err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, err.Error()) })
			return
		}
		workDir = id
	}
	for _, it := range plan.Items {
		if !it.Status.copied() || (it.Status == StatusDuplicate && !it.Verify) {
			continue
		}
		// select mit default: prüft nicht-blockierend, ob abgebrochen wurde.
		select {
		case <-ctx.Done():
			j.update(func(p *Progress) { p.Cancelled = true })
			return
		default:
		}
		j.update(func(p *Progress) { p.Current = it.Name })

		countBytes := func(n int64) { j.update(func(p *Progress) { p.Bytes += n }) }
		if it.Status == StatusDuplicate {
			// Name + Größe passen, das Datum nicht – per Hash klären.
			same, err := sameContent(it.Src, it.Dest, countBytes)
			if err == nil && same {
				h.Add(workDir, card, time.Now(), it)
				j.update(func(p *Progress) { p.Done++; p.Skipped++ })
				continue
			}
			// anderes Foto mit zufällig gleichem Namen (z. B. Zähler übergelaufen)
			it.Dest = uniqueName(it.Fallback, nil)                  // eine nil-Map zu lesen ist erlaubt und liefert false
			j.update(func(p *Progress) { p.TotalBytes += it.Size }) // wird nun doch kopiert
		}

		_, err := CopyVerified(Local, it.Src, it.Dest, false, countBytes)
		if err == nil {
			h.Add(workDir, card, time.Now(), it)
		}
		j.update(func(p *Progress) {
			p.Done++
			if err == nil {
				p.Copied++
			} else {
				p.Errors = append(p.Errors, fmt.Sprintf("%s: %v", it.Name, err))
			}
		})
	}
	// Leere Export-Ordner für Lightroom anlegen (MkdirAll ist ok, wenn es sie schon gibt).
	for _, d := range plan.ExportDirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, fmt.Sprintf("%s: %v", d, err)) })
		}
	}
}

// errChecksum: Die Kopie auf der Platte weicht vom Original ab. Der Text steht so
// in der Oberfläche, deshalb (gegen die Go-Konvention) deutsch und großgeschrieben.
var errChecksum = i18n.Error("Prüfsumme stimmt nicht – Kopie verworfen")

// errExists: Am Ziel liegt schon eine Datei. Sie wird nie überschrieben.
var errExists = i18n.Error("Ziel existiert schon – nichts überschrieben")

// Dest ist, wohin CopyVerified schreibt. Ein *os.Root erfüllt es (die Methoden
// MkdirAll, Rename und Chtimes hat es ab Go 1.25): Dann sind alle Pfade relativ
// zum Root, und das Betriebssystem lässt nichts aus ihm heraus – auch nicht über
// Verknüpfungen. So schreibt der NAS-Sync. Der Import schreibt über Local.
type Dest interface {
	MkdirAll(name string, perm os.FileMode) error
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
	Open(name string) (*os.File, error)
	Lstat(name string) (os.FileInfo, error)
	Rename(oldname, newname string) error
	Remove(name string) error
	Chtimes(name string, atime, mtime time.Time) error
}

// Der Compiler prüft hier, dass *os.Root wirklich ein Dest ist.
var _ Dest = (*os.Root)(nil)

// Local schreibt direkt ins Dateisystem, mit absoluten Pfaden.
var Local Dest = localDest{}

type localDest struct{}

func (localDest) MkdirAll(name string, perm os.FileMode) error { return os.MkdirAll(name, perm) }
func (localDest) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}
func (localDest) Open(name string) (*os.File, error)     { return os.Open(name) }
func (localDest) Lstat(name string) (os.FileInfo, error) { return os.Lstat(name) }
func (localDest) Rename(oldname, newname string) error   { return os.Rename(oldname, newname) }
func (localDest) Remove(name string) error               { return os.Remove(name) }
func (localDest) Chtimes(name string, atime, mtime time.Time) error {
	return os.Chtimes(name, atime, mtime)
}

// CopyVerified kopiert src nach dst (in d) und prüft danach per SHA-256, dass die
// Kopie auf der Platte identisch ist. Ablauf:
//  1. Quelle lesen, gleichzeitig hashen (io.TeeReader) und in dst.part schreiben
//  2. dst.part auf die Platte zwingen (Sync) und schließen
//  3. dst.part komplett neu einlesen und hashen
//  4. nur wenn beide Hashes gleich sind: umbenennen in dst
//
// Ohne replace wird eine vorhandene Datei nie ersetzt (errExists); mit replace
// ersetzt die geprüfte Kopie sie – erst ganz am Ende, die alte bleibt bis dahin heil.
// Zurück kommt die SHA-256 der Kopie (fürs Sync-Protokoll).
func CopyVerified(d Dest, src, dst string, replace bool, onBytes func(int64)) ([]byte, error) {
	if err := d.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	in, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return nil, err
	}

	tmp := dst + ".part"
	out, err := d.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	// TeeReader: alles, was aus "in" gelesen wird, landet zusätzlich im Hasher.
	_, err = io.Copy(out, io.TeeReader(in, &countingWriter{w: h, on: onBytes}))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		d.Remove(tmp)
		return nil, err
	}
	srcSum := h.Sum(nil)

	dstSum, err := HashFile(d, tmp, nil)
	if err != nil {
		d.Remove(tmp)
		return nil, err
	}
	if !bytes.Equal(srcSum, dstSum) {
		d.Remove(tmp)
		return nil, errChecksum
	}
	// Ohne replace nie eine vorhandene Datei ersetzen – Rename täte das unter
	// Windows still, etwa mit einem in Lightroom bearbeiteten Foto. yagni: Zwischen
	// Prüfung und Rename bleibt ein kleines Zeitfenster; bei einem Import egal.
	if _, err := d.Lstat(dst); err == nil && !replace {
		d.Remove(tmp)
		return nil, errExists
	}
	if err := d.Rename(tmp, dst); err != nil {
		d.Remove(tmp)
		return nil, err
	}
	// Änderungsdatum übernehmen, damit Lightroom & Co. das Original-Datum sehen
	// und der NAS-Abgleich die Kopie als gleich erkennt.
	_ = d.Chtimes(dst, time.Now(), st.ModTime())
	return srcSum, nil
}

// HashFile liefert die SHA-256 einer Datei in d; onBytes (darf nil sein) meldet den Lesefortschritt.
func HashFile(d Dest, path string, onBytes func(int64)) ([]byte, error) {
	f, err := d.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(&countingWriter{w: h, on: onBytes}, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// sameContent vergleicht zwei Dateien per Hash; onBytes zählt das Lesen von a.
func sameContent(a, b string, onBytes func(int64)) (bool, error) {
	ha, err := HashFile(Local, a, onBytes)
	if err != nil {
		return false, err
	}
	hb, err := HashFile(Local, b, nil)
	if err != nil {
		return false, err
	}
	return bytes.Equal(ha, hb), nil
}

// countingWriter leitet an w weiter und meldet die Byte-Anzahl (für den Fortschrittsbalken).
// Ein Beispiel für Gos Interfaces: alles mit einer Write-Methode ist ein io.Writer.
type countingWriter struct {
	w  io.Writer
	on func(int64)
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if c.on != nil {
		c.on(int64(n))
	}
	return n, err
}
