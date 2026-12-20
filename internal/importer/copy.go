package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/i18n"
)

// Progress is the state of a running import, polled by the UI.
type Progress struct {
	Running    bool     `json:"running"`
	Total      int      `json:"total"`
	Done       int      `json:"done"`    // processed files (out of Total)
	Copied     int      `json:"copied"`  // copied and verified successfully
	Skipped    int      `json:"skipped"` // already present, left untouched
	Bytes      int64    `json:"bytes"`
	TotalBytes int64    `json:"totalBytes"`
	Current    string   `json:"current"`
	Errors     []string `json:"errors"`
	Finished   bool     `json:"finished"`
	Cancelled  bool     `json:"cancelled"`
	Seconds    float64  `json:"seconds"` // runtime so far; after the end, the duration
}

// Job runs an import in the background. The mutex protects Progress,
// because the copy goroutine writes while HTTP handlers read.
type Job struct {
	mu     sync.Mutex
	p      Progress
	cancel context.CancelFunc
	start  time.Time // for Progress.Seconds
	end    time.Time // zero while the import is running
}

// Snapshot returns a copy of the progress (thread-safe).
func (j *Job) Snapshot() Progress {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.p
	p.Errors = append([]string(nil), j.p.Errors...)
	p.Seconds = Elapsed(j.start, j.end)
	return p
}

// Cancel aborts the import after the current file.
func (j *Job) Cancel() {
	if j.cancel != nil {
		j.cancel()
	}
}

// Start starts the import in its own goroutine and returns immediately.
// "go f()" runs f concurrently – that is Go's lightweight thread variant.
// Every successfully copied file goes into the history h (nil = none); card is
// the card being imported from.
func Start(plan Plan, h *History, card string) *Job {
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{cancel: cancel, start: time.Now()}
	// Already imported files are not counted at all – they are not touched.
	// Only those where merely name + size match are checked by the import via hash;
	// reading them counts toward progress like a copy.
	total, skipped, totalBytes := 0, 0, plan.Bytes
	for _, it := range plan.Items {
		if !it.Status.copied() {
			continue // skipped or deleted: counts neither as copied nor as present
		}
		switch {
		case it.Status == StatusDuplicate && !it.Verify:
			skipped++
		case it.Status == StatusDuplicate:
			total++
			totalBytes += it.Size
		default:
			total++
		}
	}
	j.p = Progress{Running: true, Total: total, Skipped: skipped, TotalBytes: totalBytes}
	go j.run(ctx, plan, h, card)
	return j
}

// Elapsed is a job's runtime in seconds: until now, or until end if it has finished.
func Elapsed(start, end time.Time) float64 {
	if end.IsZero() {
		end = time.Now()
	}
	return end.Sub(start).Seconds()
}

func (j *Job) update(f func(p *Progress)) {
	j.mu.Lock()
	f(&j.p)
	j.mu.Unlock()
}

func (j *Job) run(ctx context.Context, plan Plan, h *History, card string) {
	defer j.update(func(p *Progress) { p.Running = false; p.Finished = true; p.Current = ""; j.end = time.Now() })
	// Save the history at the end – even after a cancel. defer runs in reverse
	// order, so before the "Finished" above: the UI only sees "done" afterwards.
	defer func() {
		if err := h.Save(); err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, i18n.Sprintf("Import-Historie: %v", err)) })
		}
	}()
	// ID of the working folder: the history remembers where files were imported to.
	// On the first import EnsureFolderID creates it (and the folder too). If that
	// fails (drive gone), better not to start at all.
	var workDir string
	if h != nil && j.Snapshot().Total > 0 {
		id, err := EnsureFolderID(plan.Root)
		if err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, err.Error()) })
			return
		}
		workDir = id
	}
	for _, it := range plan.Items {
		if !it.Status.copied() || (it.Status == StatusDuplicate && !it.Verify) {
			continue
		}
		// select with default: checks without blocking whether it was cancelled.
		select {
		case <-ctx.Done():
			j.update(func(p *Progress) { p.Cancelled = true })
			return
		default:
		}
		j.update(func(p *Progress) { p.Current = it.Name })

		countBytes := func(n int64) { j.update(func(p *Progress) { p.Bytes += n }) }
		if it.Status == StatusDuplicate {
			// Name + size match, the date doesn't – settle it via hash.
			same, err := sameContent(it.Src, it.Dest, countBytes)
			if err == nil && same {
				h.Add(workDir, card, time.Now(), it)
				j.update(func(p *Progress) { p.Done++; p.Skipped++ })
				continue
			}
			// different photo that happens to have the same name (e.g. counter rolled over)
			it.Dest = uniqueName(it.Fallback, nil)                  // reading a nil map is allowed and returns false
			j.update(func(p *Progress) { p.TotalBytes += it.Size }) // will be copied after all
		}

		_, err := CopyVerified(Local, it.Src, it.Dest, false, countBytes)
		if err == nil {
			h.Add(workDir, card, time.Now(), it)
		}
		j.update(func(p *Progress) {
			p.Done++
			if err == nil {
				p.Copied++
			} else {
				p.Errors = append(p.Errors, fmt.Sprintf("%s: %v", it.Name, err))
			}
		})
	}
	// Create empty export folders for Lightroom (MkdirAll is fine if they already exist).
	for _, d := range plan.ExportDirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			j.update(func(p *Progress) { p.Errors = append(p.Errors, fmt.Sprintf("%s: %v", d, err)) })
		}
	}
}

// errChecksum: the copy on disk differs from the original. The text is shown
// as-is in the UI, hence German and capitalized (against Go convention).
var errChecksum = i18n.Error("Prüfsumme stimmt nicht – Kopie verworfen")

// errExists: a file already exists at the destination. It is never overwritten.
var errExists = i18n.Error("Ziel existiert schon – nichts überschrieben")

// Dest is where CopyVerified writes. An *os.Root satisfies it (it has the methods
// MkdirAll, Rename and Chtimes as of Go 1.25): then all paths are relative
// to the root, and the operating system lets nothing escape it – not even via
// links. This is how the NAS sync writes. The import writes via Local.
type Dest interface {
	MkdirAll(name string, perm os.FileMode) error
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
	Open(name string) (*os.File, error)
	Lstat(name string) (os.FileInfo, error)
	Rename(oldname, newname string) error
	Remove(name string) error
	Chtimes(name string, atime, mtime time.Time) error
}

// The compiler checks here that *os.Root really is a Dest.
var _ Dest = (*os.Root)(nil)

// Local writes directly to the file system, using absolute paths.
var Local Dest = localDest{}

type localDest struct{}

func (localDest) MkdirAll(name string, perm os.FileMode) error { return os.MkdirAll(name, perm) }
func (localDest) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}
func (localDest) Open(name string) (*os.File, error)     { return os.Open(name) }
func (localDest) Lstat(name string) (os.FileInfo, error) { return os.Lstat(name) }
func (localDest) Rename(oldname, newname string) error   { return os.Rename(oldname, newname) }
func (localDest) Remove(name string) error               { return os.Remove(name) }
func (localDest) Chtimes(name string, atime, mtime time.Time) error {
	return os.Chtimes(name, atime, mtime)
}

// CopyVerified copies src to dst (in d) and then verifies via SHA-256 that the
// copy on disk is identical. Steps:
//  1. Read the source, hashing it at the same time (io.TeeReader), and write it to dst.part
//  2. Force dst.part to disk (Sync) and close it
//  3. Re-read dst.part completely and hash it
//  4. Only if both hashes match: rename to dst
//
// Without replace an existing file is never replaced (errExists); with replace
// the verified copy replaces it – only at the very end, the old one stays intact until then.
// Returns the SHA-256 of the copy (for the sync log).
func CopyVerified(d Dest, src, dst string, replace bool, onBytes func(int64)) ([]byte, error) {
	if err := d.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	in, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return nil, err
	}

	tmp := dst + ".part"
	out, err := d.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	// TeeReader: everything read from "in" also goes into the hasher.
	_, err = io.Copy(out, io.TeeReader(in, &countingWriter{w: h, on: onBytes}))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		d.Remove(tmp)
		return nil, err
	}
	srcSum := h.Sum(nil)

	dstSum, err := HashFile(d, tmp, nil)
	if err != nil {
		d.Remove(tmp)
		return nil, err
	}
	if !bytes.Equal(srcSum, dstSum) {
		d.Remove(tmp)
		return nil, errChecksum
	}
	// Without replace never replace an existing file – on Windows Rename would do
	// that silently, e.g. with a photo edited in Lightroom. yagni: between the
	// check and Rename there is a small time window; irrelevant for an import.
	if _, err := d.Lstat(dst); err == nil && !replace {
		d.Remove(tmp)
		return nil, errExists
	}
	if err := d.Rename(tmp, dst); err != nil {
		d.Remove(tmp)
		return nil, err
	}
	// Keep the modification date so that Lightroom & co. see the original date
	// and the NAS comparison recognizes the copy as identical.
	_ = d.Chtimes(dst, time.Now(), st.ModTime())
	return srcSum, nil
}

// HashFile returns the SHA-256 of a file in d; onBytes (may be nil) reports read progress.
func HashFile(d Dest, path string, onBytes func(int64)) ([]byte, error) {
	f, err := d.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(&countingWriter{w: h, on: onBytes}, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// sameContent compares two files by hash; onBytes counts the reading of a.
func sameContent(a, b string, onBytes func(int64)) (bool, error) {
	ha, err := HashFile(Local, a, onBytes)
	if err != nil {
		return false, err
	}
	hb, err := HashFile(Local, b, nil)
	if err != nil {
		return false, err
	}
	return bytes.Equal(ha, hb), nil
}

// countingWriter forwards to w and reports the byte count (for the progress bar).
// An example of Go's interfaces: anything with a Write method is an io.Writer.
type countingWriter struct {
	w  io.Writer
	on func(int64)
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if c.on != nil {
		c.on(int64(n))
	}
	return n, err
}
