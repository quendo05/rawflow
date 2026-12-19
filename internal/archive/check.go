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
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
)

// CheckTimeout begrenzt, wie lange Check auf das NAS wartet. Ein ausgeschaltetes
// NAS lässt Windows sonst 20–60 Sekunden hängen.
const CheckTimeout = 3 * time.Second

// Fehler, nach denen die Oberfläche unterscheidet.
var (
	ErrNotSet      = i18n.Error("kein NAS-Ordner eingestellt")
	ErrUnreachable = i18n.Error("NAS-Ordner nicht erreichbar")
	ErrNotWritable = i18n.Error("im NAS-Ordner darf rawflow nicht schreiben")
	ErrOverlap     = i18n.Error("NAS-Ordner und Arbeitsordner dürfen nicht ineinander liegen")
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
		return i18n.Errorf("NAS-Ordner muss ein vollständiger Pfad sein, z. B. Z:\\Fotos oder \\\\nas\\fotos: %q", archiveDir)
	}
	if workDir != "" && !filepath.IsAbs(workDir) {
		// Mit relativem Arbeitsordner ließe sich keine Überlappung erkennen.
		return i18n.Errorf("Arbeitsordner muss ein vollständiger Pfad sein: %q", workDir)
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
//
// Geprüft wird cfg.ArchiveDir gegen Arbeitsordner, Layout und Kameras aus cfg.
// foreign listet, was oben im NAS-Ordner liegt und nicht nach rawflow aussieht
// (siehe ExpectedTop und withoutCameraFolders) – ein Hinweis, dass versehentlich die ganze Freigabe
// gewählt wurde. Das ist kein Fehler: Der Sync fasst nur an, was er selbst kopiert hat.
func Check(ctx context.Context, cfg config.Config) (foreign []string, err error) {
	if cfg.ArchiveDir == "" {
		return nil, ErrNotSet
	}
	dir := filepath.Clean(cfg.ArchiveDir)
	if err := ValidatePaths(dir, cfg.WorkDir); err != nil {
		return nil, err
	}
	// Auch der Arbeitsordner wird erst in der Goroutine gelesen: Eine schlafende
	// USB-Platte soll genauso unter den Timeout fallen wie das NAS.
	return check(ctx, dir, func(dir string) ([]string, error) {
		return probe(dir, ExpectedTop(cfg), func(root *os.Root, foreign []string) []string {
			return withoutCameraFolders(cfg, root, foreign)
		})
	})
}

// check ist Check mit austauschbarer Prüfung, damit der Test den Timeout ohne echtes NAS auslösen kann.
func check(ctx context.Context, archiveDir string, run func(string) ([]string, error)) ([]string, error) {
	return withTimeout(ctx, CheckTimeout, noAnswer, func() ([]string, error) { return run(archiveDir) })
}

// Meldungen für withTimeout; %s ist die Wartezeit.
const (
	noAnswer = "keine Antwort nach %s – ist das NAS eingeschaltet und mit dem Netzwerk verbunden?"
	tooSlow  = "Event-Ordner nach %s noch nicht gelesen – das NAS antwortet, aber sehr langsam"
)

// withTimeout führt f aus, wartet aber höchstens d. Dateizugriffe lassen sich
// nicht abbrechen; darum läuft f in einer eigenen Goroutine, und nach dem
// Timeout warten wir nicht weiter. yagni: Hängt Windows wirklich, endet die
// Goroutine erst, wenn Windows aufgibt – der Puffer im Kanal sorgt dafür, dass
// sie dann nicht für immer blockiert.
// onTimeout sagt, was dann vermutlich los ist.
func withTimeout[T any](ctx context.Context, d time.Duration, onTimeout string, f func() (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()
	var zero T
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return zero, fmt.Errorf("%w: %s", ErrUnreachable, i18n.Sprintf(onTimeout, dauer(d)))
		}
		return zero, i18n.Errorf("%w: abgebrochen", ErrUnreachable)
	}
}

// probe macht die eigentlichen Zugriffe für Check. drop sortiert aus den fremden
// Namen noch aus, was sich erst am Inhalt erkennen lässt – über root, damit kein
// Zugriff den NAS-Ordner verlässt.
func probe(dir string, known func(string) bool, drop func(root *os.Root, foreign []string) []string) ([]string, error) {
	st, err := os.Stat(dir)
	if err != nil {
		return nil, explainStatErr(dir, err, func(p string) error { _, err := os.Stat(p); return err })
	}
	if !st.IsDir() {
		return nil, i18n.Errorf("%w: %s ist kein Ordner", ErrUnreachable, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer root.Close()
	name := ".rawflow-check-" + randomHex()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrPermission) {
		return nil, i18n.Errorf("%w (%s) – bist du am NAS mit dem richtigen Benutzer angemeldet?", ErrNotWritable, dir)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotWritable, err) // z. B. Datenträger voll – die Ursache zählt
	}
	f.Close()
	if err := root.Remove(name); err != nil {
		return nil, i18n.Errorf("Testdatei %s im NAS-Ordner nicht löschbar: %w", name, err)
	}
	foreign, err := foreignEntries(root, known)
	if err != nil {
		return nil, err
	}
	return drop(root, foreign), nil
}

// explainStatErr übersetzt einen Fehler beim Öffnen des NAS-Ordners in einen
// Hinweis, was zu tun ist. Ist schon das Laufwerk oder die Freigabe weg (NAS aus,
// Netzlaufwerk getrennt – Windows meldet das mit ganz verschiedenen Codes), liegt
// es an der Verbindung; sonst am Pfad. stat ist austauschbar für den Test.
func explainStatErr(dir string, err error, stat func(string) error) error {
	if vol := filepath.VolumeName(dir); vol != "" {
		if stat(vol+string(filepath.Separator)) != nil {
			return i18n.Errorf("%w: %s ist nicht verbunden – Netzlaufwerk im Explorer verbinden und prüfen, ob das NAS läuft", ErrUnreachable, vol)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		// Die rohe Windows-Meldung ("GetFileAttributesEx …") hilft hier niemandem.
		return i18n.Errorf("%w: den Ordner %s gibt es nicht – stimmt der Pfad in den Einstellungen?", ErrUnreachable, dir)
	}
	return fmt.Errorf("%w: %w", ErrUnreachable, err)
}

// foreignEntries listet die Namen oben im NAS-Ordner, die known nicht kennt.
// Systemdateien wie desktop.ini oder versteckte Ordner (.zfs, $RECYCLE.BIN) zählen nicht.
func foreignEntries(root *os.Root, known func(string) bool) ([]string, error) {
	d, err := root.Open(".")
	if err != nil {
		return nil, i18n.Errorf("NAS-Ordner nicht lesbar: %w", err)
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, i18n.Errorf("NAS-Ordner nicht lesbar: %w", err)
	}
	var foreign []string
	for _, e := range entries {
		if n := e.Name(); !isSystemName(n) && !known(n) {
			foreign = append(foreign, n)
		}
	}
	return foreign, nil
}

// isSystemName: Einträge, die Windows, das NAS oder der Papierkorb von selbst anlegen.
func isSystemName(name string) bool {
	switch strings.ToLower(name) {
	case "desktop.ini", "thumbs.db", "system volume information":
		return true
	}
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") ||
		strings.HasPrefix(name, "#") || strings.HasPrefix(name, "@")
}

func randomHex() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b) // crypto/rand.Read liefert laut Doku nie einen Fehler
	return hex.EncodeToString(b)
}
