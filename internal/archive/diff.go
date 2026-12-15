package archive

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quendo05/rawflow/internal/meta"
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
	Path   string    `json:"path"`
	Action Action    `json:"action"`
	From   string    `json:"from,omitempty"` // verschieben: alter Pfad; doppelt: wo sie schon liegt
	Size   int64     `json:"size"`
	Kind   meta.Kind `json:"kind,omitempty"` // "video": ohne Vorschaubild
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
	// Was im Arbeitsordner liegt – für "Alles schon auf dem NAS – 14 Ordner, …".
	LocalFolders int   `json:"localFolders"` // Fotoordner mit mindestens einer Datei
	LocalFiles   int   `json:"localFiles"`
	LocalBytes   int64 `json:"localBytes"`
	// Delete: Dateien, die lokal gelöscht wurden und noch auf dem NAS liegen (siehe
	// Diff). Der Sync fasst sie nie an – nur das Löschen nach Bestätigung.
	Delete []DeleteFile `json:"delete,omitempty"`
	// EmptyFolders: Fotoordner, die nur auf dem NAS liegen und dort keine Datei
	// mehr haben (etwa nach einem Umbenennen). Ob wirklich nichts darin liegt,
	// prüft compare auf dem NAS selbst.
	EmptyFolders []string `json:"emptyFolders,omitempty"`
	// DeleteBlocked: Warum es keine Lösch-Vorschläge gibt, obwohl es welche geben
	// könnte (z. B. anderer Arbeitsordner als beim letzten Sync). Leer = kein Grund.
	DeleteBlocked string `json:"deleteBlocked,omitempty"`
	// Renamed: NAS-Fotoordner, die lokal umbenannt wurden (siehe isRename). Der
	// Sync merkt sie sich im Protokoll, damit Reste im alten Ordner auch nach dem
	// Verschieben noch als Lösch-Vorschlag erscheinen.
	Renamed []Rename `json:"-"`
	// Free: Fotoordner, die komplett auf dem NAS liegen und lokal gelöscht werden
	// dürfen ("Lokal Platz schaffen"), älteste zuerst. Ob darin lokal noch etwas
	// liegt, das der Abgleich nicht sieht, prüft checkFree (Blocked).
	Free []FreeFolder `json:"free,omitempty"`
	// FreeBlocked: warum es Free gerade gar nicht gibt ("" = kein Grund).
	FreeBlocked string `json:"freeBlocked,omitempty"`
}

// FreeFolder ist ein Fotoordner, der lokal gelöscht werden darf.
type FreeFolder struct {
	Folder  string `json:"folder"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	Blocked string `json:"blocked,omitempty"` // warum doch nicht (z. B. ein versteckter Ordner liegt nicht auf dem NAS)
}

// Rename: Fotoordner From (NAS) heißt lokal jetzt To.
type Rename struct{ From, To string }

// DeleteFile ist eine Datei auf dem NAS, die lokal nicht mehr da ist.
type DeleteFile struct {
	Path   string    `json:"path"`   // auf dem NAS
	Folder string    `json:"folder"` // Fotoordner, wie er lokal heißt (nach einem Umbenennen der neue)
	Size   int64     `json:"size"`
	Time   time.Time `json:"time"`
	Kind   meta.Kind `json:"kind"` // "video": ohne Vorschaubild
	// Elsewhere: Im selben Fotoordner liegt lokal noch eine Datei mit gleichem
	// Namen (z. B. in einen Unterordner verschoben und bearbeitet). Dann lieber
	// genau hinsehen. Nur im selben Ordner – die Kamera zählt Namen immer wieder hoch.
	Elsewhere string `json:"elsewhere,omitempty"`
	// Emptied: Ihr Unterordner (RAW\, Video\ …) ist lokal leer oder fehlt, der
	// Fotoordner selbst ist aber da. Meist bewusst ausgeräumt – vielleicht aber
	// auch nur woandershin verschoben. Deshalb nie vorab angehakt.
	Emptied bool `json:"emptied,omitempty"`
	// FolderEmpty: Im ganzen Fotoordner sieht rawflow lokal keine Datei mehr. Ist
	// er nach dem Löschen auch auf dem NAS weg, räumt rawflow ihn lokal weg – aber
	// nur, wenn wirklich nichts außer leeren Ordnern und Krümeln darin liegt
	// (pruneDir); versteckte Ordner oder Verknüpfungen halten ihn.
	FolderEmpty bool   `json:"folderEmpty,omitempty"`
	NASFolder   string `json:"nasFolder"` // Fotoordner auf dem NAS (anders als Folder nach einem Umbenennen); bis hierhin räumt das Löschen leere Ordner weg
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
// Was nur auf dem NAS liegt, bleibt. Lösch-Vorschlag (Preview.Delete) wird eine
// NAS-Datei nur, wenn alles davon gilt:
//   - Der Sync hat sie gebracht und sie liegt seitdem unverändert da (synced).
//   - Keine lokale Datei gehört zu ihr (nicht gleich, ersetzt oder verschoben).
//   - Ihr Fotoordner ist lokal da. Ein lokal ganz fehlender Fotoordner löst nie
//     Löschungen aus – das kann auch eine abgesteckte Platte sein. Wurde er
//     umbenannt (siehe renames), zählt der neue.
//
// Ist ihr Unterordner (z. B. RAW\) lokal leer oder fehlt, bleibt sie Vorschlag,
// aber mit Emptied: eigene Warnung, nie vorab angehakt.
//
// Ob verschobene oder doppelte Dateien wirklich gleich sind, prüft der Sync
// selbst per Hash, bevor er etwas tut – die Vorschau liest keine Inhalte.
func Diff(local, nas Tree, synced map[string]bool) Preview {
	return diff(local, nas, synced, nil, nil)
}

// diff ist Diff mit den Umbenennungen, die ein früherer Sync schon ausgeführt
// hat (renamed: alter NAS-Ordner klein → neuer Name, aus dem Protokoll), und
// den lokal freigegebenen NAS-Dateien (freed, Pfad klein; siehe Synced.Freed).
// Freigegebene stehen nicht in synced: Sie werden nie verschoben und nie zum
// Löschen vorgeschlagen. Sie zählen nur dafür, ob ein Ordner (wieder) komplett
// auf dem NAS liegt (Preview.Free).
//
// Free: Ein Fotoordner darf lokal gelöscht werden, wenn er lokal Dateien hat und
// jede davon am selben Pfad gleich (Größe + Zeit) auf dem NAS liegt, wie der
// Sync sie gebracht hat (synced oder freed); außerdem gibt es in ihm nichts zu
// tun, keinen Lösch-Vorschlag und keine halbe Kopie (.part).
func diff(local, nas Tree, synced map[string]bool, renamed map[string]string, freed map[string]bool) Preview {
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
	used := map[string]bool{}          // NAS-Dateien, die schon zugeordnet sind (gleich, ersetzen, Quelle einer Verschiebung)
	movedTo := map[string]string{}     // NAS-Pfad (klein) → wohin der Sync ihn verschiebt
	replaced := map[string]bool{}      // NAS-Dateien, die der Sync überschreibt – kein Beleg für "liegt schon da"
	movedInto := map[string][]string{} // NAS-Fotoordner (klein) → lokale Fotoordner, in die aus ihm verschoben wird
	movedFrom := map[string][]string{} // lokaler Fotoordner (klein) → NAS-Fotoordner, aus denen hinein verschoben wird
	// Erst die Dateien am selben Pfad, dann die übrigen: So nimmt eine Verschiebung
	// nie eine Datei weg, die an ihrem Platz schon als "gleich" zählt.
	var rest []FileInfo
	withFiles := map[string]bool{}
	for _, f := range local.Files {
		withFiles[strings.ToLower(f.Folder)] = true
		p.LocalFiles++
		p.LocalBytes += f.Size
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
		fd.Changes = append(fd.Changes, Change{Path: f.Path, Action: ActionReplace, Size: f.Size, Kind: meta.KindOf(f.Path)})
		fd.Bytes += f.Size
		p.Replace++
		p.Bytes += f.Size
	}
	for _, f := range rest {
		fd := folder(f.Folder)
		c := Change{Path: f.Path, Action: ActionCopy, Size: f.Size, Kind: meta.KindOf(f.Path)}
		for _, n := range byKey[sameKey(f)] {
			k := strings.ToLower(n.Path)
			if !sameTime(n.ModTime, f.ModTime) || replaced[k] {
				continue
			}
			// used fasst auch alles, was lokal noch am selben Pfad liegt (erste Schleife).
			if !used[k] && synced[k] {
				used[k], movedTo[k] = true, f.Path
				movedInto[strings.ToLower(n.Folder)] = append(movedInto[strings.ToLower(n.Folder)], f.Folder)
				movedFrom[strings.ToLower(f.Folder)] = append(movedFrom[strings.ToLower(f.Folder)], n.Folder)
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
	p.LocalFolders = len(withFiles)
	nasFolder := map[string]bool{}
	for _, name := range nas.Folders {
		nasFolder[strings.ToLower(name)] = true
		folder(name)
	}
	localFolder := map[string]string{} // klein → wie lokal geschrieben
	for _, name := range local.Folders {
		localFolder[strings.ToLower(name)] = name
		folder(name)
	}
	p.Renamed = renames(nas, synced, used, localFolder, movedInto, movedFrom)
	p.Delete = deletable(local, nas, synced, used, localFolder, p.Renamed, renamed)
	candidate := map[string]bool{}
	for _, d := range p.Delete {
		candidate[strings.ToLower(d.Path)] = true
	}
	nasFiles := map[string]bool{} // NAS-Fotoordner (klein) mit mindestens einer Datei, auch halben
	for _, n := range slices.Concat(nas.Files, nas.Partial) {
		nasFiles[strings.ToLower(n.Folder)] = true
		if k := strings.ToLower(n.Path); !used[k] && !candidate[k] && !strings.HasSuffix(k, partSuffix) {
			folder(n.Folder).OnlyNAS++
		}
	}
	for _, name := range nas.Folders {
		if k := strings.ToLower(name); localFolder[k] == "" && !nasFiles[k] {
			p.EmptyFolders = append(p.EmptyFolders, name)
		}
	}
	slices.Sort(p.EmptyFolders)

	for k, fd := range folders {
		if localFolder[k] != "" && !nasFolder[k] && len(fd.Changes) == 0 {
			continue // leerer neuer Ordner: Der Sync legt keine leeren Ordner an
		}
		switch {
		case localFolder[k] == "":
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
	p.Free = freeable(local, nasAt, synced, freed, p)
	return p
}

// freeable sucht die Fotoordner, die lokal gelöscht werden dürfen (Regel siehe diff).
func freeable(local Tree, nasAt map[string]FileInfo, synced, freed map[string]bool, p Preview) []FreeFolder {
	busy := map[string]bool{} // Fotoordner (klein), in denen es etwas zu tun gibt
	for _, fd := range p.Folders {
		if len(fd.Changes) > 0 {
			busy[strings.ToLower(fd.Folder)] = true
		}
	}
	for _, d := range p.Delete {
		busy[strings.ToLower(d.Folder)] = true
	}
	for _, f := range local.Partial {
		busy[strings.ToLower(f.Folder)] = true
	}
	free := map[string]*FreeFolder{}
	var order []string
	for _, f := range local.Files {
		k := strings.ToLower(f.Folder)
		if free[k] == nil {
			free[k] = &FreeFolder{Folder: f.Folder}
			order = append(order, k)
		}
		ff := free[k]
		ff.Files++
		ff.Bytes += f.Size
		pk := strings.ToLower(f.Path)
		if n, ok := nasAt[pk]; !ok || n.Size != f.Size || !sameTime(n.ModTime, f.ModTime) || !synced[pk] && !freed[pk] {
			busy[k] = true
		}
	}
	var out []FreeFolder
	for _, k := range order {
		if !busy[k] {
			out = append(out, *free[k])
		}
	}
	// Älteste zuerst: Event- und Monatsordner beginnen mit dem Datum.
	slices.SortFunc(out, func(a, b FreeFolder) int {
		return cmp.Or(cmp.Compare(filepath.Base(a.Folder), filepath.Base(b.Folder)), cmp.Compare(a.Folder, b.Folder))
	})
	return out
}

// deletable sucht die Lösch-Vorschläge (Regeln siehe Diff).
// renames erkennt umbenannte Fotoordner. Ein NAS-Ordner N gilt nur dann als
// lokal in L umbenannt, wenn alles davon gilt – sonst könnte ein einzelnes in
// einen anderen Ordner kopiertes Foto einen lokal gelöschten Ordner zum
// "Umbenannten" machen und all seine Fotos zu Lösch-Vorschlägen:
//   - N gibt es lokal nicht mehr, L auf dem NAS noch nicht. (Bricht der Sync
//     mitten im Umbenennen ab, hat er sich die Umbenennung schon gemerkt.)
//   - Alle Verschiebungen aus N gehen nach L, und alles, was nach L verschoben
//     wird, kommt aus N.
//   - Es wird mindestens so viel verschoben, wie in N übrig bliebe.
func renames(nas Tree, synced, used map[string]bool, localFolder map[string]string, movedInto, movedFrom map[string][]string) []Rename {
	distinct := func(names []string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[strings.ToLower(n)] = true
		}
		return m
	}
	left := map[string]int{} // NAS-Ordner (klein) → vom Sync gebrachte Dateien ohne lokales Gegenstück
	name := map[string]string{}
	onNAS := map[string]bool{}
	for _, f := range nas.Folders {
		onNAS[strings.ToLower(f)] = true
	}
	for _, n := range nas.Files {
		if k := strings.ToLower(n.Path); synced[k] && !used[k] {
			left[strings.ToLower(n.Folder)]++
		}
		name[strings.ToLower(n.Folder)] = n.Folder
	}
	var out []Rename
	for from, to := range movedInto {
		targets := distinct(to)
		if localFolder[from] != "" || len(targets) != 1 || len(to) < left[from] {
			continue
		}
		for l := range targets {
			if src := distinct(movedFrom[l]); len(src) == 1 && src[from] && !onNAS[l] {
				out = append(out, Rename{From: name[from], To: localFolder[l]})
			}
		}
	}
	slices.SortFunc(out, func(a, b Rename) int { return cmp.Compare(a.From, b.From) })
	return out
}

func deletable(local, nas Tree, synced, used map[string]bool, localFolder map[string]string, now []Rename, before map[string]string) []DeleteFile {
	renamedTo := map[string]string{} // alter NAS-Ordner (klein) → lokaler Ordner
	for _, r := range now {
		renamedTo[strings.ToLower(r.From)] = r.To
	}
	filesIn := map[string]bool{}  // lokale Ordner (klein, z. B. …\Japan\RAW) mit mindestens einer Datei, auch tiefer
	byName := map[string]string{} // Fotoordner + Dateiname (klein) → wo er lokal liegt
	for _, f := range local.Files {
		for d := filepath.Dir(f.Path); len(d) >= len(f.Folder) && !filesIn[strings.ToLower(d)]; d = filepath.Dir(d) {
			filesIn[strings.ToLower(d)] = true
		}
		byName[strings.ToLower(f.Folder+"|"+filepath.Base(f.Path))] = f.Path
	}
	var out []DeleteFile
	for _, n := range nas.Files {
		k := strings.ToLower(n.Path)
		if used[k] || !synced[k] {
			continue
		}
		// Zu welchem lokalen Fotoordner gehört sie? Zum gleichnamigen – oder, wenn
		// er umbenannt wurde (jetzt oder bei einem früheren Sync), zum neuen.
		target := cmp.Or(localFolder[strings.ToLower(n.Folder)], renamedTo[strings.ToLower(n.Folder)])
		for k, hops := strings.ToLower(n.Folder), 0; target == "" && before[k] != "" && hops < 10; hops++ {
			k = strings.ToLower(before[k]) // auch mehrfach umbenannt: Japan → Tokio → Tokio Reise
			target = localFolder[k]
		}
		if target == "" {
			continue // Fotoordner lokal weg (Platte ab? aufgeteilt?): bleibt
		}
		// Hat ihr Unterordner (RAW\, Video\ …) lokal keine Datei mehr, ist sie ein
		// Vorschlag mit Warnung. Eine abgesteckte Platte lässt den ganzen Fotoordner
		// fehlen, nicht nur den Inhalt – deshalb reicht hier, dass er da ist.
		sub, err := filepath.Rel(n.Folder, filepath.Dir(n.Path))
		if err != nil {
			continue
		}
		out = append(out, DeleteFile{Path: n.Path, Folder: target, Size: n.Size, Time: n.ModTime, Kind: meta.KindOf(n.Path),
			Elsewhere: byName[strings.ToLower(target+"|"+filepath.Base(n.Path))], NASFolder: n.Folder,
			Emptied: !filesIn[strings.ToLower(filepath.Join(target, sub))], FolderEmpty: !filesIn[strings.ToLower(target)]})
	}
	slices.SortFunc(out, func(a, b DeleteFile) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

// sameKey: Name (ohne Groß/Klein) + Größe. Zusammen mit gleicher Zeit (sameTime)
// sieht so dieselbe Datei an anderer Stelle aus; die Zeit setzt rawflow beim
// Kopieren aufs Original.
func sameKey(f FileInfo) string {
	return strings.ToLower(filepath.Base(f.Path)) + "|" + strconv.FormatInt(f.Size, 10)
}

// sameTime vergleicht Änderungszeiten auf 2 s genau (FAT/exFAT speichern nur gerade Sekunden).
func sameTime(a, b time.Time) bool { return a.Sub(b).Abs() < 2*time.Second }
