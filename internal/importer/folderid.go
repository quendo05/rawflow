package importer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/quendo05/rawflow/internal/i18n"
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
	id, _ := readFolderID(workDir)
	return id
}

func readFolderID(workDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(workDir, FolderIDFile))
	if err != nil {
		return "", err
	}
	var d folderIDData
	if err := json.Unmarshal(data, &d); err != nil || d.ID == "" {
		return "", errBadFolderID
	}
	return d.ID, nil
}

// EnsureFolderID liefert die Kennung des Arbeitsordners und legt sie beim ersten
// Mal an (der Import legt den Ordner ohnehin an). Ist die Datei kaputt, wird sie
// durch eine neue ersetzt – mit ihr war der Ordner sowieso nicht wiederzuerkennen.
func EnsureFolderID(workDir string) (string, error) {
	// Import und Einlesen können gleichzeitig hier landen – ohne Sperre legten
	// beide eine eigene Kennung an, und die zweite überschriebe die erste.
	folderIDMu.Lock()
	defer folderIDMu.Unlock()
	id, err := readFolderID(workDir)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errBadFolderID) {
		return "", i18n.Errorf("Kennung des Arbeitsordners lesen: %w", err) // z. B. kein Zugriff: nicht überschreiben
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", i18n.Errorf("Arbeitsordner anlegen: %w", err)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read liefert laut Doku nie einen Fehler
	d := folderIDData{
		App: "rawflow", Version: 1, ID: hex.EncodeToString(b),
		Note: i18n.T("Erkennt diesen Arbeitsordner wieder, auch nach dem Verschieben. Bitte nicht löschen."),
	}
	data, _ := json.MarshalIndent(d, "", "  ")
	path := filepath.Join(workDir, FolderIDFile)
	if err := WriteFileAtomic(path, data); err != nil {
		return "", i18n.Errorf("Kennung des Arbeitsordners anlegen: %w", err)
	}
	hide(path)
	return d.ID, nil
}

// errBadFolderID: Die Kennungsdatei ist da, aber kaputt – EnsureFolderID ersetzt sie.
var errBadFolderID = i18n.Error("Kennungsdatei unbrauchbar")

var folderIDMu sync.Mutex
