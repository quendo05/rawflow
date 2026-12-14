// Package archive gleicht den Arbeitsordner mit dem NAS-Ordner ab.
//
// Schreibt, verschiebt oder löscht rawflow auf dem NAS, dann nur über ein
// *os.Root, das am NAS-Ordner geöffnet ist: Windows selbst verhindert dann,
// dass ein Pfad mit ".." oder eine Verknüpfung aus dem Ordner hinausführt –
// etwa in den Ordner eines anderen Familienmitglieds daneben.
package archive

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// CheckTimeout begrenzt, wie lange Check auf das NAS wartet. Ein ausgeschaltetes
// NAS lässt Windows sonst 20–60 Sekunden hängen.
const CheckTimeout = 3 * time.Second

// Fehler, nach denen die Oberfläche unterscheidet.
var (
	ErrNotSet      = errors.New("kein NAS-Ordner eingestellt")
	ErrUnreachable = errors.New("NAS-Ordner nicht erreichbar")
	ErrNotWritable = errors.New("im NAS-Ordner darf rawflow nicht schreiben")
	ErrOverlap     = errors.New("NAS-Ordner und Arbeitsordner dürfen nicht ineinander liegen")
)

// ValidatePaths prüft ohne Zugriff aufs Laufwerk, ob der NAS-Ordner als
// Einstellung taugt: absolut und nicht im Arbeitsordner oder umgekehrt.
// Leer ist erlaubt (kein NAS). Die Pfade sollten mit filepath.Clean bereinigt
// sein, sonst führt etwa "\\nas\fotos\ich\..\papa" in einen anderen Ordner, als er aussieht.
func ValidatePaths(archiveDir, workDir string) error {
	if archiveDir == "" {
		return nil
	}
	if !filepath.IsAbs(archiveDir) {
		return fmt.Errorf("NAS-Ordner muss ein vollständiger Pfad sein, z. B. N:\\Fotos oder \\\\nas\\fotos: %q", archiveDir)
	}
	if workDir != "" && !filepath.IsAbs(workDir) {
		// Mit relativem Arbeitsordner ließe sich keine Überlappung erkennen.
		return fmt.Errorf("Arbeitsordner muss ein vollständiger Pfad sein: %q", workDir)
	}
	if workDir != "" && (within(archiveDir, workDir) || within(workDir, archiveDir)) {
		return ErrOverlap
	}
	return nil
}

// within meldet, ob path gleich dir ist oder darin liegt. filepath.Rel
// vergleicht unter Windows ohne Groß-/Kleinschreibung, wie das Dateisystem.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel) // "." (gleicher Ordner) zählt auch als lokal
}

// Check prüft, ob rawflow den NAS-Ordner benutzen kann: eingestellt, erreichbar,
// ein Ordner und beschreibbar. Zum Schreibtest legt Check eine leere Datei an und
// löscht sie sofort wieder. Spätestens nach CheckTimeout kommt ErrUnreachable.
func Check(ctx context.Context, archiveDir, workDir string) error {
	if archiveDir == "" {
		return ErrNotSet
	}
	archiveDir = filepath.Clean(archiveDir)
	if err := ValidatePaths(archiveDir, workDir); err != nil {
		return err
	}
	return check(ctx, archiveDir, probe)
}

// check ist Check mit austauschbarer Prüfung, damit der Test den Timeout ohne echtes NAS auslösen kann.
func check(ctx context.Context, archiveDir string, run func(string) error) error {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	// Dateizugriffe lassen sich nicht abbrechen. Darum läuft die Prüfung in einer
	// eigenen Goroutine; nach dem Timeout warten wir nicht weiter. yagni: Hängt
	// Windows wirklich, endet die Goroutine erst, wenn Windows aufgibt – der
	// Puffer im Kanal sorgt dafür, dass sie dann nicht für immer blockiert.
	done := make(chan error, 1)
	go func() { done <- run(archiveDir) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%w: keine Antwort nach %s – NAS eingeschaltet und verbunden?", ErrUnreachable, CheckTimeout)
		}
		return fmt.Errorf("%w: Prüfung abgebrochen", ErrUnreachable)
	}
}

// probe macht die eigentlichen Zugriffe für Check.
func probe(dir string) error {
	st, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		// Die rohe Windows-Meldung ("GetFileAttributesEx …") hilft hier niemandem.
		return fmt.Errorf("%w: %s gibt es nicht – NAS verbunden, Pfad richtig?", ErrUnreachable, dir)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("%w: %s ist kein Ordner", ErrUnreachable, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer root.Close()
	name := ".rawflow-check-" + randomHex()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotWritable, err)
	}
	f.Close()
	if err := root.Remove(name); err != nil {
		return fmt.Errorf("Testdatei %s im NAS-Ordner nicht löschbar: %w", name, err)
	}
	return nil
}

func randomHex() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b) // crypto/rand.Read liefert laut Doku nie einen Fehler
	return hex.EncodeToString(b)
}
