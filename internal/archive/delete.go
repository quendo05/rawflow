package archive

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// isJunk: junk files that Windows or macOS put into folders on their own. They don't
// keep an otherwise empty folder alive – anything else does.
func isJunk(name string) bool {
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", ".ds_store":
		return true
	}
	return strings.HasPrefix(name, "._") // macOS companion files
}

// emptyish reports whether dir (fs path with /) contains nothing but empty
// subfolders and junk files (isJunk). Links and anything unknown count
// as content.
func emptyish(fsys fs.FS, dir string) (bool, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		switch {
		case e.Type().IsDir():
			if ok, err := emptyish(fsys, dir+"/"+e.Name()); !ok || err != nil {
				return false, err
			}
		case e.Type().IsRegular() && isJunk(e.Name()):
		default:
			return false, nil
		}
	}
	return true, nil
}

// errNotEmpty: during cleanup, the folder did contain something after all.
var errNotEmpty = i18n.Error("nicht leer")

// pruneDir removes dir along with empty subfolders and junk files – but only if
// nothing else is in it (emptyish). Returns true if dir is gone afterwards.
// It never deletes a file other than junk files; Remove on a folder that
// has meanwhile received something fails and leaves it in place.
func pruneDir(root *os.Root, dir string) (bool, error) {
	info, err := root.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil || !info.IsDir() {
		return false, err // no link, no file
	}
	if ok, err := emptyish(root.FS(), filepath.ToSlash(dir)); !ok || err != nil {
		return false, err
	}
	return true, removeEmpty(root, dir)
}

// removeEmpty removes a folder checked by emptyish from the bottom up.
func removeEmpty(root *os.Root, dir string) error {
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.Type().IsDir():
			err = removeEmpty(root, p)
		case e.Type().IsRegular() && isJunk(e.Name()):
			err = root.Remove(p)
		default:
			err = errNotEmpty // something was added since emptyish ran
		}
		if err != nil {
			return err
		}
	}
	return root.Remove(dir)
}

// pruneUp removes empty folders upwards from dir, at most up to the
// photo folder stop (inclusive) – year and camera folders always stay.
// Returns how many folders are gone. dir must lie inside stop.
func pruneUp(root *os.Root, dir, stop string) (int, error) {
	rel, err := filepath.Rel(stop, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return 0, i18n.Errorf("%s liegt nicht in %s", dir, stop)
	}
	n := 0
	for dir != "." && dir != "" {
		_, err := root.Lstat(dir)
		existed := err == nil // already gone (removed by an earlier file): don't count again
		gone, err := pruneDir(root, dir)
		if err != nil || !gone {
			return n, err
		}
		if existed {
			n++
		}
		if strings.EqualFold(dir, stop) {
			break
		}
		dir = filepath.Dir(dir)
	}
	return n, nil
}

// StartDelete deletes on the NAS the checked deletion suggestions (files, NAS
// paths) and empty folders (folders). It recomputes the comparison itself and
// takes only what is STILL a suggestion NOW – paths from the request never go
// directly to the file system. Progress, cancelling and "something is already running"
// work as in the sync (same job type).
func StartDelete(cfg config.Config, proto *Protocol, files, folders []string) *SyncJob {
	return startJob(SyncStatus{Deleting: true}, func(ctx context.Context, j *SyncJob) {
		j.runDelete(ctx, cfg, proto, files, folders)
	})
}

func (j *SyncJob) runDelete(ctx context.Context, cfg config.Config, proto *Protocol, files, folders []string) {
	c, err := compare(ctx, cfg, proto, nil)
	if err != nil {
		j.fail("%v", err)
		return
	}
	if c.preview.DeleteBlocked != "" && len(files) > 0 {
		j.fail("%s", c.preview.DeleteBlocked)
		return
	}
	if _, err := Check(ctx, cfg); err != nil {
		j.fail("%v", err)
		return
	}
	workID := importer.ReadFolderID(cfg.WorkDir)
	want := map[string]bool{}
	for _, p := range files {
		want[strings.ToLower(filepath.Clean(p))] = true
	}
	var tasks []DeleteFile
	for _, d := range c.preview.Delete {
		if want[strings.ToLower(d.Path)] {
			tasks = append(tasks, d)
		}
	}
	wantDir := map[string]bool{}
	for _, f := range folders {
		wantDir[strings.ToLower(filepath.Clean(f))] = true
	}
	var empties []string
	for _, f := range c.preview.EmptyFolders {
		if wantDir[strings.ToLower(f)] {
			empties = append(empties, f)
		}
	}
	if workID == "" && len(tasks) > 0 {
		j.fail("Der Arbeitsordner hat keine Kennung – gelöscht wird nichts")
		return
	}
	j.update(func(s *SyncStatus) { s.Comparing, s.Total = false, len(tasks)+len(empties) })

	root, err := os.OpenRoot(c.dir)
	if err != nil {
		j.fail("NAS-Ordner öffnen: %v", err)
		return
	}
	defer root.Close()
	defer func() {
		if err := proto.Save(); err != nil {
			j.fail("Sync-Protokoll speichern: %v", err)
		}
	}()

	// Remove empty folders after the files – even after cancelling.
	type up struct{ dir, stop string }
	var prune []up
	pruned := map[string]bool{}       // each folder only once
	emptyLocal := map[string]string{} // local photo folder (lowercase) that is already completely empty locally → name
	// Several NAS folders can belong to one local photo folder (the one
	// with the same name and, after renames, old names). It may only be removed locally
	// once they are all gone – otherwise the anchor for the remaining NAS photos is missing.
	nasOf := map[string][]string{}
	for _, d := range c.preview.Delete {
		k := strings.ToLower(d.Folder)
		if nasOf[k] == nil {
			nasOf[k] = []string{d.Folder}
		}
		nasOf[k] = append(nasOf[k], d.NASFolder)
	}
	defer func() {
		gone := map[string]bool{} // whole photo folders are counted, not RAW\ & co.
		for _, p := range prune {
			if _, err := pruneUp(root, p.dir, p.stop); err != nil {
				j.fail("%s aufräumen: %v", p.dir, err)
			}
			if nasGone(root, p.stop) && !gone[strings.ToLower(p.stop)] {
				gone[strings.ToLower(p.stop)] = true
				j.update(func(s *SyncStatus) { s.FoldersRemoved++ })
			}
		}
		for k, local := range emptyLocal {
			if !slices.ContainsFunc(nasOf[k], func(n string) bool { return !nasGone(root, n) }) {
				j.tidyLocal(cfg.WorkDir, local)
			}
		}
	}()

	for _, d := range tasks {
		if ctx.Err() != nil {
			return
		}
		j.update(func(s *SyncStatus) { s.Current = d.Path })
		switch err := deleteOne(root, cfg.WorkDir, c.synced[strings.ToLower(d.Path)], d); {
		case errors.Is(err, errChanged):
			j.update(func(s *SyncStatus) { s.Kept++ })
		case err != nil:
			j.fail("%s: %v", d.Path, err)
		default:
			proto.Forget(workID, c.dir, d.Path)
			if dir := filepath.Dir(d.Path); !pruned[strings.ToLower(dir)] {
				pruned[strings.ToLower(dir)] = true
				prune = append(prune, up{dir, d.NASFolder})
			}
			if d.FolderEmpty {
				emptyLocal[strings.ToLower(d.Folder)] = d.Folder
			}
			j.update(func(s *SyncStatus) { s.Deleted++ })
		}
		j.update(func(s *SyncStatus) { s.Done++ })
	}
	for _, f := range empties {
		if ctx.Err() != nil {
			return
		}
		j.update(func(s *SyncStatus) { s.Current = f })
		gone, err := pruneDir(root, f)
		switch {
		case err != nil:
			j.fail("%s: %v", f, err)
		case !gone:
			j.fail("%s: nicht leer – bleibt", f)
		default:
			j.update(func(s *SyncStatus) { s.FoldersRemoved++ })
		}
		j.update(func(s *SyncStatus) { s.Done++ })
	}
}

// tidyLocal removes a photo folder that is already empty locally once it is also
// gone on the NAS – as there, only if it contains nothing but empty folders and
// junk files (pruneDir). If something has meanwhile appeared in it again, it stays.
func (j *SyncJob) tidyLocal(workDir, folder string) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		j.fail("Arbeitsordner öffnen: %v", err)
		return
	}
	defer root.Close()
	if _, err := root.Lstat(folder); err != nil {
		return // already gone
	}
	gone, err := pruneDir(root, folder)
	if err != nil {
		j.fail("%s lokal aufräumen: %v", folder, err)
		return
	}
	if gone {
		j.update(func(s *SyncStatus) { s.LocalRemoved++ })
	}
}

// nasGone: the folder is gone on the NAS – but its parent folder (year folder,
// which cleanup never removes) is still there. If the share drops out in the middle
// of deleting, Windows would otherwise report "does not exist" for everything.
func nasGone(root *os.Root, dir string) bool {
	if _, err := root.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	_, err := root.Lstat(filepath.Dir(dir))
	return err == nil
}

// errChanged: something changed since the comparison – not deleted.
var errChanged = i18n.Error("hat sich geändert")

// deleteOne deletes a NAS file – after two final checks right before:
// locally it must not exist at its location (or in the renamed folder);
// the local file system itself is asked (it knows its own case rules
// and links, which the comparison skips). And on the NAS it must
// still be exactly as the sync put it there.
func deleteOne(root *os.Root, workDir string, s Synced, d DeleteFile) error {
	mapped := d.Path // where it would be locally – after a rename, in the new folder
	if sub, err := filepath.Rel(d.NASFolder, d.Path); err == nil {
		mapped = filepath.Join(d.Folder, sub)
	}
	// Its photo folder must still exist locally: if it's missing because the drive
	// was unplugged in the middle of deleting, Windows also reports "does not
	// exist" for the file.
	if info, err := os.Stat(filepath.Join(workDir, d.Folder)); err != nil || !info.IsDir() {
		return errChanged
	}
	// Below it, its subfolder may be missing (cleared out locally) – but if it's there,
	// it must be a real folder. A link to an unplugged
	// drive would otherwise also report "does not exist" for the file.
	if rel, err := filepath.Rel(d.Folder, filepath.Dir(mapped)); err == nil && rel != "." {
		dir := filepath.Join(workDir, d.Folder)
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			dir = filepath.Join(dir, part)
			info, err := os.Lstat(dir)
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if err != nil || info.Mode().Type() != fs.ModeDir {
				return errChanged
			}
		}
	}
	for _, p := range []string{d.Path, mapped} {
		if _, err := os.Lstat(filepath.Join(workDir, p)); !errors.Is(err, fs.ErrNotExist) {
			return errChanged // exists locally (again) – or not certain that it's missing
		}
	}
	info, err := root.Lstat(d.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errChanged
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != s.Size || !sameTime(info.ModTime(), s.Time) {
		return errChanged
	}
	return root.Remove(d.Path)
}
