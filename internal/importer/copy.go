package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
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
}

// Job führt einen Import im Hintergrund aus. Der Mutex schützt Progress,
// weil die Kopier-Goroutine schreibt, während HTTP-Handler lesen.
type Job struct {
	mu     sync.Mutex
	p      Progress
	cancel context.CancelFunc
}

// Snapshot liefert eine Kopie des Fortschritts (thread-safe).
func (j *Job) Snapshot() Progress {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.p
	p.Errors = append([]string(nil), j.p.Errors...)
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
	j := &Job{cancel: cancel}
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

func (j *Job) update(f func(p *Progress)) {
	j.mu.Lock()
	f(&j.p)
	j.mu.Unlock()
}

func (j *Job) run(ctx context.Context, plan Plan, h *History, card string) {
	defer j.update(func(p *Progress) { p.Running = false; p.Finished = true; p.Current = "" })
	// Die Historie am Ende speichern – auch nach Abbruch. defer läuft in umgekehrter
	// Reihenfolge, also vor dem "Finished" oben: Die UI sieht erst danach "fertig".
	defer func() {
		if err := h.Save(); err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, "Import-Historie: "+err.Error()) })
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

		err := copyVerified(it.Src, it.Dest, countBytes)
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
var errChecksum = errors.New("Prüfsumme stimmt nicht – Kopie verworfen")

// errExists: Am Ziel liegt schon eine Datei. Sie wird nie überschrieben.
var errExists = errors.New("Ziel existiert schon – nichts überschrieben")

// copyVerified kopiert src nach dst und prüft danach per SHA-256, dass die
// Kopie auf der Platte identisch ist. Ablauf:
//  1. Quelle lesen, gleichzeitig hashen (io.TeeReader) und in dst.part schreiben
//  2. dst.part auf die Platte zwingen (Sync) und schließen
//  3. dst.part komplett neu einlesen und hashen
//  4. nur wenn beide Hashes gleich sind: umbenennen in dst
//
// Dieselbe Funktion wird in v2 für "Archivieren" (Kopie aufs NAS) wiederverwendet.
func copyVerified(src, dst string, onBytes func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}

	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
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
		os.Remove(tmp)
		return err
	}
	srcSum := h.Sum(nil)

	dstSum, err := hashFile(tmp, nil)
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if !bytes.Equal(srcSum, dstSum) {
		os.Remove(tmp)
		return errChecksum
	}
	// Nie eine vorhandene Datei ersetzen – os.Rename täte das unter Windows still,
	// etwa mit einem in Lightroom bearbeiteten Foto. yagni: Zwischen Prüfung und
	// Rename bleibt ein kleines Zeitfenster; bei einem Import zur Zeit egal.
	if _, err := os.Lstat(dst); err == nil {
		os.Remove(tmp)
		return errExists
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	// Änderungsdatum übernehmen, damit Lightroom & Co. das Original-Datum sehen.
	_ = os.Chtimes(dst, time.Now(), st.ModTime())
	return nil
}

// hashFile liefert die SHA-256 einer Datei; onBytes (darf nil sein) meldet den Lesefortschritt.
func hashFile(path string, onBytes func(int64)) ([]byte, error) {
	f, err := os.Open(path)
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
	ha, err := hashFile(a, onBytes)
	if err != nil {
		return false, err
	}
	hb, err := hashFile(b, nil)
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
