package archive

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/quendo05/rawflow/internal/config"
)

// photoDepth: the level at which the photo folders (event and month folders) are.
// Camera\Year\Folder, Year\Camera\Folder and Year\Month\Folder: 3; Year\Folder: 2.
func photoDepth(cfg config.Config) int {
	if cfg.Layout == config.LayoutYear {
		return 2
	}
	return 3
}

// partSuffix: the name suffix of partial copies from importer.CopyVerified.
const partSuffix = ".part"

// ReadTree reads all files in the photo folders under root: only names, sizes
// and modification times, no contents. Loose files in camera and year folders
// don't count – the sync only touches photo folders. Neither do system files
// (desktop.ini, Thumbs.db, .rawflow-check-…, @eaDir, #recycle).
//
// The year level must look like a year ("2024"): this way a foreign
// folder at the top (e.g. "Papa\Urlaub\…") doesn't end up in the comparison. ReadTree checks ctx
// between entries – walking over the network can take a while.
//
// top (nil = all) selects the folders at the very top: on the NAS only those that are
// also expected locally or as camera/year (ExpectedTop) – a foreign folder
// like "Papa\2023\…" then doesn't count and can't disturb the comparison.
//
// seen (may be nil) is called for every entry read, with true for
// a photo folder – for the progress display and stall detection.
func ReadTree(ctx context.Context, root string, cfg config.Config, top func(string) bool, seen func(photoFolder bool)) (Tree, error) {
	if seen == nil {
		seen = func(bool) {}
	}
	var t Tree
	depth := photoDepth(cfg)
	yearLevel := 2 // Camera\Year
	if byYear(cfg) {
		yearLevel = 1
	}
	byMonth := cfg.Layout == config.LayoutYearMonth
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			return err // root itself not readable: that's a real error
		}
		if isSystemName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err != nil {
			return err // a folder in the middle of the tree not readable: better abort than compare incompletely
		}
		rel, _ := filepath.Rel(root, path)
		parts := strings.Split(rel, string(filepath.Separator))
		level := len(parts)
		seen(level == depth && d.IsDir())
		switch {
		case level < depth: // camera or year level
			if !d.IsDir() || level == yearLevel && !isYear(d.Name()) || level == 1 && top != nil && !top(d.Name()) ||
				byMonth && level == 2 && !isMonthOf(parts[0], d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil // loose file – not ours
			}
		case level == depth:
			if !d.IsDir() {
				return nil // loose file in the year folder
			}
			t.Folders = append(t.Folders, rel)
		default:
			if d.IsDir() {
				return nil // walk subfolders (RAW\, Video\, Export\)
			}
			if !d.Type().IsRegular() {
				return nil // never links, junctions and the like
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			f := FileInfo{
				Path:    rel,
				Folder:  filepath.Join(parts[:depth]...),
				Size:    info.Size(),
				ModTime: info.ModTime(),
			}
			if strings.HasSuffix(strings.ToLower(d.Name()), partSuffix) {
				t.Partial = append(t.Partial, f)
			} else {
				t.Files = append(t.Files, f)
			}
		}
		return nil
	})
	return t, err
}
