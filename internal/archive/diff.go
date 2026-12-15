package archive

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FileInfo ist, was der Abgleich über eine Datei weiß: Pfad relativ zum
// Arbeits- bzw. NAS-Ordner, Größe und Änderungszeit. Inhalte liest er nicht.
type FileInfo struct {
	Path    string // z. B. Fujifilm X-T2\2024\2024-07-13 Japan\RAW\DSCF0001.RAF
	Folder  string // Fotoordner, zu dem die Datei gehört (Event- oder Monatsordner)
	Size    int64
	ModTime time.Time
}

// Tree sind alle Dateien in den Fotoordnern eines Ordners (lokal oder NAS).
type Tree struct {
	Files   []FileInfo
	Folders []string // alle Fotoordner, auch leere
	// Partial: halbe Kopien (*.part), die ein abgebrochener Sync oder Import
	// liegen gelassen hat. Sie zählen nicht als Dateien; der Sync räumt sie weg.
	Partial []FileInfo
}

// Action sagt, was der Sync mit einer Datei tun würde.
type Action string

const (
	ActionCopy      Action = "kopieren"    // fehlt auf dem NAS
	ActionReplace   Action = "ersetzen"    // lokal geändert (lokal gewinnt)
	ActionMove      Action = "verschieben" // liegt auf dem NAS an anderer Stelle, lokal nicht mehr dort
	ActionDuplicate Action = "doppelt"     // liegt auf dem NAS schon woanders – wird nicht nochmal kopiert
)

// Change ist eine Datei, die der Sync anfassen würde.
type Change struct {
	Path   string `json:"path"`
	Action Action `json:"action"`
	From   string `json:"from,omitempty"` // verschieben: alter Pfad; doppelt: wo sie schon liegt
	Size   int64  `json:"size"`
}

// Zustände eines Fotoordners in der Vorschau.
const (
	FolderNew       = "neu"      // gibt es auf dem NAS noch nicht
	FolderChanged   = "geändert" // es gibt etwas zu tun
	FolderUnchanged = "gleich"   // alles schon auf dem NAS
	FolderOnlyNAS   = "nur-nas"  // nur auf dem NAS – bleibt, wie er ist
)

// FolderDiff ist die Vorschau für einen Fotoordner.
type FolderDiff struct {
	Folder    string   `json:"folder"`
	State     string   `json:"state"`
	Changes   []Change `json:"changes,omitempty"`
	Unchanged int      `json:"unchanged"` // Dateien, die schon gleich auf dem NAS liegen
	OnlyNAS   int      `json:"onlyNas"`   // Dateien, die nur auf dem NAS liegen – bleiben
	Bytes     int64    `json:"bytes"`     // zu übertragen (kopieren + ersetzen)
}

// Preview ist das Ergebnis von Diff: was ein Sync tun würde.
type Preview struct {
	Folders   []FolderDiff `json:"folders"`
	Copy      int          `json:"copy"`
	Replace   int          `json:"replace"`
	Move      int          `json:"move"`
	Duplicate int          `json:"duplicate"`
	Bytes     int64        `json:"bytes"`
}

// Diff vergleicht Arbeitsordner und NAS-Ordner und sagt pro Datei, was ein Sync
// täte. Es liest nichts und schreibt nichts – reine Logik, deshalb tabellengetestet.
//
// Pro lokaler Datei:
//  1. Gleicher Pfad auf dem NAS: gleich groß und gleich alt → nichts zu tun,
//     sonst ersetzen (lokal gewinnt; ein Snapshot auf dem NAS hält die alte Version).
//  2. Sonst eine NAS-Datei mit gleichem Namen, gleicher Größe und Zeit an anderer
//     Stelle: Hat der letzte Sync sie von lokal dorthin gebracht (synced) und liegt
//     sie lokal nicht mehr dort, wurde sie verschoben oder ihr Ordner umbenannt →
//     auf dem NAS verschieben statt neu kopieren. Sonst ist es ein Doppel → nicht
//     nochmal kopieren, nichts anfassen. Ohne synced (noch kein Sync-Protokoll)
//     verschiebt Diff nie: Was nur auf dem NAS liegt, kann bewusst archiviert sein.
//  3. Sonst kopieren.
//
// Was nur auf dem NAS liegt, bleibt (Löschen kommt erst mit Bestätigung).
// Ob verschobene oder doppelte Dateien wirklich gleich sind, prüft der Sync
// selbst per Hash, bevor er etwas tut – die Vorschau liest keine Inhalte.
func Diff(local, nas Tree, synced map[string]bool) Preview {
	nasAt := map[string]FileInfo{} // Pfad (klein) → NAS-Datei
	byKey := map[string][]FileInfo{}
	for _, f := range nas.Files {
		nasAt[strings.ToLower(f.Path)] = f
		byKey[sameKey(f)] = append(byKey[sameKey(f)], f)
	}
	folders := map[string]*FolderDiff{}
	folder := func(name string) *FolderDiff {
		k := strings.ToLower(name)
		if folders[k] == nil {
			folders[k] = &FolderDiff{Folder: name}
		}
		return folders[k]
	}
	var p Preview
	used := map[string]bool{}      // NAS-Dateien, die schon zugeordnet sind (gleich, ersetzen, Quelle einer Verschiebung)
	movedTo := map[string]string{} // NAS-Pfad (klein) → wohin der Sync ihn verschiebt
	replaced := map[string]bool{}  // NAS-Dateien, die der Sync überschreibt – kein Beleg für "liegt schon da"
	// Erst die Dateien am selben Pfad, dann die übrigen: So nimmt eine Verschiebung
	// nie eine Datei weg, die an ihrem Platz schon als "gleich" zählt.
	var rest []FileInfo
	for _, f := range local.Files {
		fd := folder(f.Folder)
		n, ok := nasAt[strings.ToLower(f.Path)]
		if !ok {
			rest = append(rest, f)
			continue
		}
		used[strings.ToLower(n.Path)] = true
		if n.Size == f.Size && sameTime(n.ModTime, f.ModTime) {
			fd.Unchanged++
			continue
		}
		replaced[strings.ToLower(n.Path)] = true
		fd.Changes = append(fd.Changes, Change{Path: f.Path, Action: ActionReplace, Size: f.Size})
		fd.Bytes += f.Size
		p.Replace++
		p.Bytes += f.Size
	}
	for _, f := range rest {
		fd := folder(f.Folder)
		c := Change{Path: f.Path, Action: ActionCopy, Size: f.Size}
		for _, n := range byKey[sameKey(f)] {
			k := strings.ToLower(n.Path)
			if !sameTime(n.ModTime, f.ModTime) || replaced[k] {
				continue
			}
			// used fasst auch alles, was lokal noch am selben Pfad liegt (erste Schleife).
			if !used[k] && synced[k] {
				used[k], movedTo[k] = true, f.Path
				c.Action, c.From = ActionMove, n.Path
				break
			}
			if c.From == "" {
				// Liegt schon woanders – nach einer Verschiebung an deren Ziel.
				c.Action, c.From = ActionDuplicate, cmp.Or(movedTo[k], n.Path)
			}
		}
		fd.Changes = append(fd.Changes, c)
		switch c.Action {
		case ActionMove:
			p.Move++
		case ActionDuplicate:
			p.Duplicate++
		default:
			fd.Bytes += f.Size
			p.Copy++
			p.Bytes += f.Size
		}
	}
	for _, n := range nas.Files {
		if !used[strings.ToLower(n.Path)] {
			folder(n.Folder).OnlyNAS++
		}
	}
	nasFolder := map[string]bool{}
	for _, name := range nas.Folders {
		nasFolder[strings.ToLower(name)] = true
		folder(name)
	}
	localFolder := map[string]bool{}
	for _, name := range local.Folders {
		localFolder[strings.ToLower(name)] = true
		folder(name)
	}

	for k, fd := range folders {
		if localFolder[k] && !nasFolder[k] && len(fd.Changes) == 0 {
			continue // leerer neuer Ordner: Der Sync legt keine leeren Ordner an
		}
		switch {
		case !localFolder[k]:
			fd.State = FolderOnlyNAS
		case !nasFolder[k]:
			fd.State = FolderNew
		case len(fd.Changes) > 0:
			fd.State = FolderChanged
		default:
			fd.State = FolderUnchanged
		}
		slices.SortFunc(fd.Changes, func(a, b Change) int { return cmp.Compare(a.Path, b.Path) })
		p.Folders = append(p.Folders, *fd)
	}
	slices.SortFunc(p.Folders, func(a, b FolderDiff) int { return cmp.Compare(a.Folder, b.Folder) })
	return p
}

// sameKey: Name (ohne Groß/Klein) + Größe. Zusammen mit gleicher Zeit (sameTime)
// sieht so dieselbe Datei an anderer Stelle aus; die Zeit setzt rawflow beim
// Kopieren aufs Original.
func sameKey(f FileInfo) string {
	return strings.ToLower(filepath.Base(f.Path)) + "|" + strconv.FormatInt(f.Size, 10)
}

// sameTime vergleicht Änderungszeiten auf 2 s genau (FAT/exFAT speichern nur gerade Sekunden).
func sameTime(a, b time.Time) bool { return a.Sub(b).Abs() < 2*time.Second }
