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

// FolderIDFile is the ID file at the top of the working folder. It makes the folder
// recognizable even when it moves (different drive, different path): the
// import history remembers for each file which working folder it was
// imported into. "Deleted" then only applies there – a new, empty
// working folder has a new ID, and nothing in it counts as deleted.
//
// If the file is missing (deleted), rawflow treats the folder as new: locally deleted
// photos show up as new again when scanning – visible in the preview,
// nothing is lost. rawflow still never writes to the card.
const FolderIDFile = ".rawflow"

// folderIDData is the content of the ID file. Note explains it to anyone who
// opens it; Version allows other fields later.
type folderIDData struct {
	App     string `json:"app"`
	Version int    `json:"version"`
	ID      string `json:"id"`
	Note    string `json:"hinweis"`
}

// ReadFolderID reads the ID of the working folder. If the file is missing or
// unusable, the ID is empty – then nothing counts as deleted in this folder.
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

// EnsureFolderID returns the ID of the working folder and creates it the first
// time (the import creates the folder anyway). If the file is broken, it is
// replaced by a new one – the broken file couldn't identify the folder anyway.
func EnsureFolderID(workDir string) (string, error) {
	// Import and scan can land here at the same time – without a lock both
	// would create their own ID, and the second would overwrite the first.
	folderIDMu.Lock()
	defer folderIDMu.Unlock()
	id, err := readFolderID(workDir)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errBadFolderID) {
		return "", i18n.Errorf("Kennung des Arbeitsordners lesen: %w", err) // e.g. no access: don't overwrite
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", i18n.Errorf("Arbeitsordner anlegen: %w", err)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // according to the docs, crypto/rand.Read never returns an error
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

// errBadFolderID: the ID file exists but is broken – EnsureFolderID replaces it.
var errBadFolderID = i18n.Error("Kennungsdatei unbrauchbar")

var folderIDMu sync.Mutex
