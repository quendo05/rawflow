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

// FileInfo is what the comparison knows about a file: path relative to the
// working or NAS folder, size and modification time. It doesn't read contents.
type FileInfo struct {
	Path    string // e.g. Fujifilm X-T2\2024\2024-07-13 Japan\RAW\DSCF0001.RAF
	Folder  string // photo folder the file belongs to (event or month folder)
	Size    int64
	ModTime time.Time
}

// Tree is all files in the photo folders of a folder (local or NAS).
type Tree struct {
	Files   []FileInfo
	Folders []string // all photo folders, including empty ones
	// Partial: partial copies (*.part) that an aborted sync or import
	// left behind. They don't count as files; the sync cleans them up.
	Partial []FileInfo
}

// Action says what the sync would do with a file.
type Action string

const (
	ActionCopy      Action = "kopieren"    // missing on the NAS
	ActionReplace   Action = "ersetzen"    // changed locally (local wins)
	ActionMove      Action = "verschieben" // on the NAS at a different location, no longer there locally
	ActionDuplicate Action = "doppelt"     // already on the NAS elsewhere – not copied again
)

// Change is a file the sync would touch.
type Change struct {
	Path   string    `json:"path"`
	Action Action    `json:"action"`
	From   string    `json:"from,omitempty"` // move: old path; duplicate: where it already is
	Size   int64     `json:"size"`
	Kind   meta.Kind `json:"kind,omitempty"` // "video": no thumbnail
}

// States of a photo folder in the preview.
const (
	FolderNew       = "neu"      // doesn't exist on the NAS yet
	FolderChanged   = "geändert" // there is something to do
	FolderUnchanged = "gleich"   // everything already on the NAS
	FolderOnlyNAS   = "nur-nas"  // only on the NAS – stays as it is
)

// FolderDiff is the preview for one photo folder.
type FolderDiff struct {
	Folder    string   `json:"folder"`
	State     string   `json:"state"`
	Changes   []Change `json:"changes,omitempty"`
	Unchanged int      `json:"unchanged"` // files already identical on the NAS
	OnlyNAS   int      `json:"onlyNas"`   // files only on the NAS – they stay
	Bytes     int64    `json:"bytes"`     // to transfer (copy + replace)
}

// Preview is the result of Diff: what a sync would do.
type Preview struct {
	Folders   []FolderDiff `json:"folders"`
	Copy      int          `json:"copy"`
	Replace   int          `json:"replace"`
	Move      int          `json:"move"`
	Duplicate int          `json:"duplicate"`
	Bytes     int64        `json:"bytes"`
	// What's in the working folder – for "Alles schon auf dem NAS – 14 Ordner, …".
	LocalFolders int   `json:"localFolders"` // photo folders with at least one file
	LocalFiles   int   `json:"localFiles"`
	LocalBytes   int64 `json:"localBytes"`
	// Delete: files that were deleted locally and are still on the NAS (see
	// Diff). The sync never touches them – only deleting after confirmation does.
	Delete []DeleteFile `json:"delete,omitempty"`
	// EmptyFolders: photo folders that exist only on the NAS and no longer have
	// a file there (e.g. after a rename). Whether there's really nothing inside
	// is checked by compare on the NAS itself.
	EmptyFolders []string `json:"emptyFolders,omitempty"`
	// DeleteBlocked: why there are no deletion suggestions although there could
	// be some (e.g. a different working folder than at the last sync). Empty = no reason.
	DeleteBlocked string `json:"deleteBlocked,omitempty"`
	// Renamed: NAS photo folders that were renamed locally (see isRename). The
	// sync records them in the log so that leftovers in the old folder still
	// show up as deletion suggestions after the move.
	Renamed []Rename `json:"-"`
	// Free: photo folders that are completely on the NAS and may be deleted
	// locally ("Lokal Platz schaffen"), oldest first. Whether there's still something
	// inside locally that the comparison doesn't see is checked by checkFree (Blocked).
	Free []FreeFolder `json:"free,omitempty"`
	// FreeBlocked: why Free isn't available at all right now ("" = no reason).
	FreeBlocked string `json:"freeBlocked,omitempty"`
}

// FreeFolder is a photo folder that may be deleted locally.
type FreeFolder struct {
	Folder  string `json:"folder"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	Blocked string `json:"blocked,omitempty"` // why not after all (e.g. a hidden folder is not on the NAS)
}

// Rename: photo folder From (NAS) is now called To locally.
type Rename struct{ From, To string }

// DeleteFile is a file on the NAS that no longer exists locally.
type DeleteFile struct {
	Path   string    `json:"path"`   // on the NAS
	Folder string    `json:"folder"` // photo folder as named locally (after a rename, the new name)
	Size   int64     `json:"size"`
	Time   time.Time `json:"time"`
	Kind   meta.Kind `json:"kind"` // "video": no thumbnail
	// Elsewhere: in the same photo folder there is still a local file with the same
	// name (e.g. moved into a subfolder and edited). Better take a close
	// look then. Only in the same folder – the camera keeps reusing names.
	Elsewhere string `json:"elsewhere,omitempty"`
	// Emptied: its subfolder (RAW\, Video\ …) is empty or missing locally, but the
	// photo folder itself is there. Usually cleared out on purpose – but maybe
	// just moved somewhere else. Therefore never pre-checked.
	Emptied bool `json:"emptied,omitempty"`
	// FolderEmpty: rawflow no longer sees any local file in the whole photo folder. If
	// it is also gone on the NAS after deleting, rawflow removes it locally – but
	// only if there's really nothing inside except empty folders and junk files
	// (pruneDir); hidden folders or links keep it.
	FolderEmpty bool   `json:"folderEmpty,omitempty"`
	NASFolder   string `json:"nasFolder"` // photo folder on the NAS (differs from Folder after a rename); deleting removes empty folders up to here
}

// Diff compares the working folder and the NAS folder and says per file what a sync
// would do. It reads nothing and writes nothing – pure logic, hence table-tested.
//
// Per local file:
//  1. Same path on the NAS: same size and modification time → nothing to do,
//     otherwise replace (local wins; a snapshot on the NAS keeps the old version).
//  2. Otherwise a NAS file with the same name, size and time at a different
//     location: if the last sync put it there from local (synced) and it's
//     no longer there locally, it was moved or its folder renamed →
//     move on the NAS instead of copying anew. Otherwise it's a duplicate → don't
//     copy again, touch nothing. Without synced (no sync log yet)
//     Diff never moves: what's only on the NAS may be archived on purpose.
//  3. Otherwise copy.
//
// What's only on the NAS stays. A NAS file becomes a deletion suggestion
// (Preview.Delete) only if all of these hold:
//   - The sync put it there and it has been unchanged since (synced).
//   - No local file belongs to it (not identical, replaced or moved).
//   - Its photo folder exists locally. A photo folder missing entirely locally never
//     triggers deletions – that could also be an unplugged drive. If it was
//     renamed (see renames), the new one counts.
//
// If its subfolder (e.g. RAW\) is empty or missing locally, it stays a suggestion,
// but with Emptied: its own warning, never pre-checked.
//
// Whether moved or duplicate files are really identical is checked by the sync
// itself via hash before it does anything – the preview reads no contents.
func Diff(local, nas Tree, synced map[string]bool) Preview {
	return diff(local, nas, synced, nil, nil)
}

// diff is Diff with the renames an earlier sync already carried out
// (renamed: old NAS folder lowercase → new name, from the log), and
// the NAS files freed locally (freed, path lowercase; see Synced.Freed).
// Freed files are not in synced: they are never moved and never suggested
// for deletion. They only count towards whether a folder is (again) completely
// on the NAS (Preview.Free).
//
// Free: a photo folder may be deleted locally if it has local files and
// each of them is identical (size + time) at the same path on the NAS, as the
// sync put it there (synced or freed); in addition there's nothing to do
// in it, no deletion suggestion and no partial copy (.part).
func diff(local, nas Tree, synced map[string]bool, renamed map[string]string, freed map[string]bool) Preview {
	nasAt := map[string]FileInfo{} // path (lowercase) → NAS file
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
	used := map[string]bool{}          // NAS files already matched (identical, replace, source of a move)
	movedTo := map[string]string{}     // NAS path (lowercase) → where the sync moves it
	replaced := map[string]bool{}      // NAS files the sync overwrites – no proof of "already there"
	movedInto := map[string][]string{} // NAS photo folder (lowercase) → local photo folders it is moved into
	movedFrom := map[string][]string{} // local photo folder (lowercase) → NAS photo folders moved into it
	// First the files at the same path, then the rest: this way a move never
	// takes away a file that already counts as "identical" at its place.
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
			// used also covers everything still at the same path locally (first loop).
			if !used[k] && synced[k] {
				used[k], movedTo[k] = true, f.Path
				movedInto[strings.ToLower(n.Folder)] = append(movedInto[strings.ToLower(n.Folder)], f.Folder)
				movedFrom[strings.ToLower(f.Folder)] = append(movedFrom[strings.ToLower(f.Folder)], n.Folder)
				c.Action, c.From = ActionMove, n.Path
				break
			}
			if c.From == "" {
				// Already elsewhere – after a move, at its destination.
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
	localFolder := map[string]string{} // lowercase → as spelled locally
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
	nasFiles := map[string]bool{} // NAS photo folders (lowercase) with at least one file, partial ones included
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
			continue // empty new folder: the sync doesn't create empty folders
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

// freeable finds the photo folders that may be deleted locally (rule: see diff).
func freeable(local Tree, nasAt map[string]FileInfo, synced, freed map[string]bool, p Preview) []FreeFolder {
	busy := map[string]bool{} // photo folders (lowercase) with something to do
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
	// Oldest first: event and month folders start with the date.
	slices.SortFunc(out, func(a, b FreeFolder) int {
		return cmp.Or(cmp.Compare(filepath.Base(a.Folder), filepath.Base(b.Folder)), cmp.Compare(a.Folder, b.Folder))
	})
	return out
}

// deletable finds the deletion suggestions (rules: see Diff).
// renames detects renamed photo folders. A NAS folder N only counts as
// renamed to L locally if all of these hold – otherwise a single photo copied
// into another folder could turn a locally deleted folder into a
// "renamed" one and all its photos into deletion suggestions:
//   - N no longer exists locally, L doesn't exist on the NAS yet. (If the sync
//     aborts in the middle of renaming, it has already recorded the rename.)
//   - All moves out of N go to L, and everything moved to L
//     comes from N.
//   - At least as much is moved as would remain in N.
func renames(nas Tree, synced, used map[string]bool, localFolder map[string]string, movedInto, movedFrom map[string][]string) []Rename {
	distinct := func(names []string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[strings.ToLower(n)] = true
		}
		return m
	}
	left := map[string]int{} // NAS folder (lowercase) → files put there by the sync with no local counterpart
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
	renamedTo := map[string]string{} // old NAS folder (lowercase) → local folder
	for _, r := range now {
		renamedTo[strings.ToLower(r.From)] = r.To
	}
	filesIn := map[string]bool{}  // local folders (lowercase, e.g. …\Japan\RAW) with at least one file, also deeper down
	byName := map[string]string{} // photo folder + file name (lowercase) → where it is locally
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
		// Which local photo folder does it belong to? The one with the same name – or, if
		// it was renamed (now or in an earlier sync), the new one.
		target := cmp.Or(localFolder[strings.ToLower(n.Folder)], renamedTo[strings.ToLower(n.Folder)])
		for k, hops := strings.ToLower(n.Folder), 0; target == "" && before[k] != "" && hops < 10; hops++ {
			k = strings.ToLower(before[k]) // also renamed several times: Japan → Tokio → Tokio Reise
			target = localFolder[k]
		}
		if target == "" {
			continue // photo folder gone locally (drive unplugged? split up?): stays
		}
		// If its subfolder (RAW\, Video\ …) has no local file anymore, it's a
		// suggestion with a warning. An unplugged drive makes the whole photo folder
		// go missing, not just its content – so here it's enough that it exists.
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

// sameKey: name (case-insensitive) + size. Together with the same time (sameTime),
// this is what the same file at a different location looks like; rawflow sets the
// time to the original's when copying.
func sameKey(f FileInfo) string {
	return strings.ToLower(filepath.Base(f.Path)) + "|" + strconv.FormatInt(f.Size, 10)
}

// sameTime compares modification times to within 2 s (FAT/exFAT only store even seconds).
func sameTime(a, b time.Time) bool { return a.Sub(b).Abs() < 2*time.Second }
