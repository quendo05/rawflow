// Package archive reconciles the working folder with the NAS folder.
//
// Whenever rawflow writes, moves or deletes on the NAS, it does so only through
// an *os.Root opened at the NAS folder: Windows itself then prevents a path
// with ".." or a link from leading out of the folder –
// for instance into the folder of another family member next to it.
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

// CheckTimeout limits how long Check waits for the NAS. Otherwise a switched-off
// NAS leaves Windows hanging for 20–60 seconds.
const CheckTimeout = 3 * time.Second

// Errors the UI distinguishes between.
var (
	ErrNotSet      = i18n.Error("kein NAS-Ordner eingestellt")
	ErrUnreachable = i18n.Error("NAS-Ordner nicht erreichbar")
	ErrNotWritable = i18n.Error("im NAS-Ordner darf rawflow nicht schreiben")
	ErrOverlap     = i18n.Error("NAS-Ordner und Arbeitsordner dürfen nicht ineinander liegen")
)

// ValidatePaths checks, without touching the drive, whether the NAS folder is
// usable as a setting: absolute and not inside the working folder or vice versa.
// Empty is allowed (no NAS). The paths should be cleaned with filepath.Clean,
// otherwise e.g. "\\nas\fotos\ich\..\papa" leads to a different folder than it appears to.
func ValidatePaths(archiveDir, workDir string) error {
	if archiveDir == "" {
		return nil
	}
	if !filepath.IsAbs(archiveDir) {
		return i18n.Errorf("NAS-Ordner muss ein vollständiger Pfad sein, z. B. Z:\\Fotos oder \\\\nas\\fotos: %q", archiveDir)
	}
	if workDir != "" && !filepath.IsAbs(workDir) {
		// With a relative working folder, overlap could not be detected.
		return i18n.Errorf("Arbeitsordner muss ein vollständiger Pfad sein: %q", workDir)
	}
	if workDir != "" && (within(archiveDir, workDir) || within(workDir, archiveDir)) {
		return ErrOverlap
	}
	return nil
}

// within reports whether path equals dir or lies inside it. On Windows,
// filepath.Rel compares case-insensitively, like the file system.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel) // "." (same folder) also counts as local
}

// Check checks whether rawflow can use the NAS folder: configured, reachable,
// a folder and writable. For the write test, Check creates an empty file and
// deletes it right away. After CheckTimeout at the latest, ErrUnreachable is returned.
//
// cfg.ArchiveDir is checked against the working folder, layout and cameras from cfg.
// foreign lists what sits at the top of the NAS folder and doesn't look like rawflow's
// (see ExpectedTop and withoutCameraFolders) – a hint that the whole share was selected
// by mistake. This is not an error: the sync only touches what it copied itself.
func Check(ctx context.Context, cfg config.Config) (foreign []string, err error) {
	if cfg.ArchiveDir == "" {
		return nil, ErrNotSet
	}
	dir := filepath.Clean(cfg.ArchiveDir)
	if err := ValidatePaths(dir, cfg.WorkDir); err != nil {
		return nil, err
	}
	// The working folder is also read only inside the goroutine: a sleeping
	// USB drive should fall under the timeout just like the NAS.
	return check(ctx, dir, func(dir string) ([]string, error) {
		return probe(dir, ExpectedTop(cfg), func(root *os.Root, foreign []string) []string {
			return withoutCameraFolders(cfg, root, foreign)
		})
	})
}

// check is Check with a replaceable probe, so the test can trigger the timeout without a real NAS.
func check(ctx context.Context, archiveDir string, run func(string) ([]string, error)) ([]string, error) {
	return withTimeout(ctx, CheckTimeout, noAnswer, func() ([]string, error) { return run(archiveDir) })
}

// Messages for withTimeout; %s is the wait time.
const (
	noAnswer = "keine Antwort nach %s – ist das NAS eingeschaltet und mit dem Netzwerk verbunden?"
	tooSlow  = "Event-Ordner nach %s noch nicht gelesen – das NAS antwortet, aber sehr langsam"
)

// withTimeout runs f but waits at most d. File accesses can't be
// cancelled; that's why f runs in its own goroutine, and after the
// timeout we stop waiting. yagni: if Windows really hangs, the goroutine
// only ends once Windows gives up – the channel buffer ensures that
// it doesn't block forever then.
// onTimeout says what is probably wrong in that case.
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

// probe does the actual accesses for Check. drop additionally removes from the
// foreign names what can only be recognized by content – via root, so that no
// access leaves the NAS folder.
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
		return nil, fmt.Errorf("%w: %w", ErrNotWritable, err) // e.g. disk full – the cause matters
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

// explainStatErr turns an error opening the NAS folder into a hint
// about what to do. If the drive or share itself is gone (NAS off,
// network drive disconnected – Windows reports this with very different codes),
// it's the connection; otherwise the path. stat is replaceable for the test.
func explainStatErr(dir string, err error, stat func(string) error) error {
	if vol := filepath.VolumeName(dir); vol != "" {
		if stat(vol+string(filepath.Separator)) != nil {
			return i18n.Errorf("%w: %s ist nicht verbunden – Netzlaufwerk im Explorer verbinden und prüfen, ob das NAS läuft", ErrUnreachable, vol)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		// The raw Windows message ("GetFileAttributesEx …") helps nobody here.
		return i18n.Errorf("%w: den Ordner %s gibt es nicht – stimmt der Pfad in den Einstellungen?", ErrUnreachable, dir)
	}
	return fmt.Errorf("%w: %w", ErrUnreachable, err)
}

// foreignEntries lists the names at the top of the NAS folder that known doesn't recognize.
// System files like desktop.ini or hidden folders (.zfs, $RECYCLE.BIN) don't count.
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

// isSystemName: entries that Windows, the NAS or the recycle bin create on their own.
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
	_, _ = rand.Read(b) // per the docs, crypto/rand.Read never returns an error
	return hex.EncodeToString(b)
}
