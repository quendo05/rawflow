package importer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// FolderIDFile ist die Kennungsdatei oben im Arbeitsordner. Sie macht den Ordner
// wiedererkennbar, auch wenn er umzieht (anderes Laufwerk, anderer Pfad): Die
// Import-Historie merkt sich zu jeder Datei, in welchen Arbeitsordner sie
// importiert wurde. "Gelöscht" gilt dann nur dort – ein neuer, leerer
// Arbeitsordner hat eine neue Kennung, und nichts darin gilt als gelöscht.
//
// Fehlt die Datei (gelöscht), hält rawflow den Ordner für neu: Lokal gelöschte
// Fotos tauchen beim Einlesen wieder als neu auf – sichtbar in der Vorschau,
// nichts geht verloren. Auf die Karte schreibt rawflow weiterhin nie.
const FolderIDFile = ".rawflow"

// folderIDData ist der Inhalt der Kennungsdatei. Note erklärt sie jedem, der
// sie öffnet; Version erlaubt später andere Felder.
type folderIDData struct {
	App     string `json:"app"`
	Version int    `json:"version"`
	ID      string `json:"id"`
	Note    string `json:"hinweis"`
}

// ReadFolderID liest die Kennung des Arbeitsordners. Fehlt die Datei oder ist
// sie unbrauchbar, ist sie leer – dann gilt in diesem Ordner nichts als gelöscht.
func ReadFolderID(workDir string) string {
	d, err := readFolderID(workDir)
	if err != nil {
		return ""
	}
	return d.ID
}

func readFolderID(workDir string) (folderIDData, error) {
	var d folderIDData
	data, err := os.ReadFile(filepath.Join(workDir, FolderIDFile))
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil || d.ID == "" {
		return d, errBadFolderID
	}
	return d, nil
}

// EnsureFolderID liefert die Kennung des Arbeitsordners und legt sie beim ersten
// Mal an (der Import legt den Ordner ohnehin an). Ist die Datei kaputt, wird sie
// durch eine neue ersetzt – mit ihr war der Ordner sowieso nicht wiederzuerkennen.
func EnsureFolderID(workDir string) (string, error) {
	// Import und Einlesen können gleichzeitig hier landen – ohne Sperre legten
	// beide eine eigene Kennung an, und die zweite überschriebe die erste.
	folderIDMu.Lock()
	defer folderIDMu.Unlock()
	d, err := readFolderID(workDir)
	if err == nil {
		return d.ID, nil
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errBadFolderID) {
		return "", fmt.Errorf("Kennung des Arbeitsordners lesen: %w", err) // z. B. kein Zugriff: nicht überschreiben
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", fmt.Errorf("Arbeitsordner anlegen: %w", err)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read liefert laut Doku nie einen Fehler
	d = folderIDData{
		App: "rawflow", Version: 1, ID: hex.EncodeToString(b),
		Note: "Erkennt diesen Arbeitsordner wieder, auch nach dem Verschieben. Bitte nicht löschen.",
	}
	data, _ := json.MarshalIndent(d, "", "  ")
	path := filepath.Join(workDir, FolderIDFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", fmt.Errorf("Kennung des Arbeitsordners anlegen: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("Kennung des Arbeitsordners anlegen: %w", err)
	}
	hide(path)
	return d.ID, nil
}

// errBadFolderID: Die Kennungsdatei ist da, aber kaputt – EnsureFolderID ersetzt sie.
var errBadFolderID = errors.New("Kennungsdatei unbrauchbar")

var folderIDMu sync.Mutex
