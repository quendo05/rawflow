// Package web provides the HTTP API and the embedded UI.
package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quendo05/rawflow/internal/archive"
	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
	"github.com/quendo05/rawflow/internal/meta"
)

// //go:embed packs the static folder into the binary at compile time.
// That's why rawflow is a single .exe without extra files.
//
//go:embed static
var staticFS embed.FS

// Options: what the desktop app brings in addition. In the browser everything stays empty.
type Options struct {
	// PickFolder opens the system's folder dialog; nil = not available (browser).
	// Returning "" without an error: canceled.
	PickFolder func(title, start string) (string, error)
	// AllowHost: a host that guard allows besides localhost (desktop: "wails.localhost", on the Mac "wails").
	AllowHost string
	// SetTheme switches the title bar and window color ("light", "dark", "" =
	// follow the system) – after every save; that's cheap and avoids races
	// between two saves. nil = browser.
	SetTheme func(theme string)
}

// Server holds the state between requests: last scan and running job.
type Server struct {
	opts    Options
	handler http.Handler // all routes behind guard

	cfg   *config.Store
	hist  *importer.History  // what has been imported before (nil = no history)
	proto *archive.Protocol  // what the sync has put on the NAS (nil = none)
	exif  importer.MetaCache // capture times in the working folder, so replanning stays fast

	mu     sync.Mutex
	items  []importer.Item // result of the last scan
	plan   importer.Plan   // last computed plan (for thumbnails)
	scanID int             // counts scans up so the browser can cache thumbnails
	card   string          // card of the last scan (see cardID)
	job    *importer.Job
	sync   *archive.SyncJob // sync or delete; never runs at the same time as job
	view   previewView      // file lists of the last preview (for the thumbnails)
	prev   *previewJob      // running or last sync preview

	pickMu sync.Mutex // one folder dialog at a time (a double click would otherwise open two)

	nasMu sync.Mutex // separate lock: reading the NAS can take a while, s.mu should stay free
	nas   nasEvents
}

// nasEvents remembers the event folders last read from the NAS.
type nasEvents struct {
	key    string // NAS folder + parent folders that were read
	events []importer.ExistingEvent
	err    error
}

// nasEventsFor returns the event folders in the NAS folder that these items fit into.
// It reads when the card is scanned (fresh) and when the NAS folder or parent
// folders have changed (e.g. camera added) – not on every drag in the UI.
// An error is remembered too: if the NAS is off, not every replan should wait
// for the timeout again.
func (s *Server) nasEventsFor(ctx context.Context, cfg config.Config, items []importer.Item, fresh bool) ([]importer.ExistingEvent, error) {
	if !cfg.NASSync || cfg.ArchiveDir == "" || len(items) == 0 {
		// Clear the cache so it is read fresh after turning sync back on.
		// TryLock: if a read is in progress, replanning doesn't wait for it – the
		// result belongs to the current settings anyway.
		if s.nasMu.TryLock() {
			s.nas = nasEvents{}
			s.nasMu.Unlock()
		}
		// No NAS folder means no notice on import: that's not an error, just
		// not set up yet – the NAS page says so.
		return nil, nil
	}
	parents := importer.Parents(items, cfg)
	key := strings.Join(append([]string{cfg.ArchiveDir, cfg.ExportFolder}, parents...), "\x00")
	s.nasMu.Lock()
	defer s.nasMu.Unlock()
	if !fresh && s.nas.key == key {
		return s.nas.events, s.nas.err
	}
	events, err := archive.Events(ctx, cfg, parents)
	if ctx.Err() != nil {
		// The browser canceled – that says nothing about the NAS, so don't remember it.
		s.nas = nasEvents{}
		return events, err
	}
	s.nas = nasEvents{key: key, events: events, err: err}
	return events, err
}

// planWithNAS computes the plan with the event folders from the NAS. If the NAS
// is unreachable, it continues without them – the UI mentions it (NASError). If
// reading succeeded, the folder is in NASDir.
func (s *Server) planWithNAS(ctx context.Context, items []importer.Item, cfg config.Config, req planRequest, fresh bool) importer.Plan {
	opt := s.options(req)
	events, err := s.nasEventsFor(ctx, cfg, items, fresh)
	opt.NASEvents = events
	plan := importer.BuildPlan(items, cfg, opt)
	switch {
	case err != nil:
		plan.NASError = err.Error()
	case cfg.NASSync && cfg.ArchiveDir != "" && len(items) > 0:
		plan.NASDir = filepath.Clean(cfg.ArchiveDir) // nasEventsFor read exactly this folder
	}
	return plan
}

// New builds the server with all routes. hist and proto may be nil.
func New(cfg *config.Store, hist *importer.History, proto *archive.Protocol, opts Options) *Server {
	// Scan and preview numbers start at the current time, not at 0:
	// otherwise, after a restart, other photos would get the same thumbnail URL
	// as before, and the browser would show old images from its cache.
	now := int(time.Now().UnixMilli()) // milliseconds: even many previews won't catch up with the clock
	s := &Server{opts: opts, cfg: cfg, hist: hist, proto: proto, scanID: now, view: previewView{id: now}}
	mux := http.NewServeMux()
	// Since Go 1.22 the ServeMux can match methods + paths ("GET /api/...").
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("POST /api/pick-folder", s.postPickFolder)
	mux.HandleFunc("POST /api/config", s.postConfig)
	mux.HandleFunc("POST /api/archive/check", s.postArchiveCheck)
	mux.HandleFunc("POST /api/archive/preview", s.postSyncPreview)
	mux.HandleFunc("GET /api/archive/preview/status", s.getPreviewStatus)
	mux.HandleFunc("POST /api/archive/sync", s.postSync)
	mux.HandleFunc("GET /api/archive/sync/status", s.getSyncStatus)
	mux.HandleFunc("POST /api/archive/sync/cancel", s.postSyncCancel)
	mux.HandleFunc("POST /api/archive/delete", s.postDelete)
	mux.HandleFunc("POST /api/archive/free", s.postFree)
	mux.HandleFunc("GET /api/archive/thumb", s.getArchiveThumb)
	mux.HandleFunc("GET /api/cameras", s.getCameras)
	mux.HandleFunc("GET /api/drives", s.getDrives)
	mux.HandleFunc("POST /api/scan", s.postScan)
	mux.HandleFunc("POST /api/plan", s.postPlan)
	mux.HandleFunc("POST /api/import", s.postImport)
	mux.HandleFunc("GET /api/import/status", s.getStatus)
	mux.HandleFunc("POST /api/import/cancel", s.postCancel)
	mux.HandleFunc("GET /api/thumb", s.getThumb)

	mux.HandleFunc("GET /{$}", s.getIndex)
	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	s.handler = guard(s.withLang(mux), opts.AllowHost) // language only after the check: requests from other sites don't switch anything
	return s
}

// uiZoom: zoom factors of the size setting – the same as UI_SCALE in app.js.
var uiZoom = map[string]string{"small": "0.9", "large": "1.15"}

// withLang sets the language before each request: the setting, or the browser's
// language for "follow the system". It also applies to messages from jobs that
// a request starts – rawflow has only one user, after all.
func (s *Server) withLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i18n.Set(i18n.Resolve(s.cfg.Get().Language, r.Header.Get("Accept-Language")))
		next.ServeHTTP(w, r)
	})
}

// getIndex serves the page with size, colors and language already in the <html> tag.
// Otherwise it would briefly show the defaults on startup until app.js has
// loaded the settings – visible as a flash. Only known values end up in the
// HTML. In English the page's text is already translated too, and app.js gets
// the translations for everything it writes itself.
func (s *Server) getIndex(w http.ResponseWriter, r *http.Request) {
	page, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	c := s.cfg.Get()
	attrs := ""
	if c.Theme == "light" || c.Theme == "dark" {
		attrs += ` data-theme="` + c.Theme + `"`
	}
	if z := uiZoom[c.UIScale]; z != "" {
		attrs += ` style="zoom: ` + z + `"`
	}
	// Like withLang, but only for this request: if a window with another language
	// loads at the same time, each still gets its own page.
	lang := i18n.Resolve(c.Language, r.Header.Get("Accept-Language"))
	page = bytes.Replace(page, []byte(`<html lang="de">`), []byte(`<html lang="`+lang+`"`+attrs+`>`), 1)
	if lang == i18n.English {
		page = translatePage(page)
		catalog, _ := json.Marshal(i18n.Catalog()) // escapes < and >: no </script> in the text
		page = bytes.Replace(page, []byte(`<script src="app.js">`), []byte(`<script>window.EN = `+string(catalog)+`;</script><script src="app.js">`), 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache") // settings may have changed
	w.Write(page)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Busy says what is currently running ("" = nothing), e.g. for the prompt on close.
func (s *Server) Busy() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy()
}

// CancelAll cancels all running operations. They end shortly after, not immediately.
func (s *Server) CancelAll() {
	s.mu.Lock()
	job, sync, prev := s.job, s.sync, s.prev
	s.mu.Unlock()
	if prev != nil {
		prev.cancel()
	}
	if job != nil {
		job.Cancel()
	}
	if sync != nil {
		sync.Cancel()
	}
}

// guard protects the local server from other websites open in the same browser.
// Without it, any page could send requests to 127.0.0.1 via a form or fetch –
// for example to change settings or start an import. Three rules:
//
//  1. Host must be localhost/127.0.0.1. This prevents "DNS rebinding": a foreign
//     domain suddenly points to 127.0.0.1, and the browser would treat it as the same site.
//  2. If the request comes from a web page (Origin header), that page must be local too.
//  3. POST only with Content-Type application/json. Foreign pages can't simply send
//     that – the browser asks first (CORS), and we never answer that.
//
// allowHost is an additional allowed host (desktop app: "wails.localhost" or "wails"; the
// page there doesn't run over the network but directly in the window).
func guard(next http.Handler, allowHost string) http.Handler {
	ok := func(hostport string) bool {
		return isLocalHost(hostport) || (allowHost != "" && strings.EqualFold(hostOnly(hostport), allowHost))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok(r.Host) {
			writeErr(w, http.StatusForbidden, i18n.T("rawflow ist nur über localhost erreichbar"))
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || !ok(u.Host) {
				writeErr(w, http.StatusForbidden, i18n.T("Anfrage von fremder Seite abgelehnt"))
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
				writeErr(w, http.StatusUnsupportedMediaType, i18n.T("Anfrage muss JSON sein"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isLocalHost: "127.0.0.1:8080", "localhost:8080", "[::1]:8080" (Port optional).
func isLocalHost(hostport string) bool {
	host := hostOnly(hostport)
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// hostOnly: "wails.localhost:80" → "wails.localhost", "[::1]" → "::1".
func hostOnly(hostport string) string {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]") // without port
	}
	return host
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// readJSON reads the request body into v. An empty body is allowed (v then stays
// empty), broken JSON is not: this is the boundary where untrusted data comes in.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, i18n.T("Ungültige Anfrage: ")+err.Error())
		return false
	}
	return true
}

// configResponse: the settings plus whether the UI is running in the desktop app.
type configResponse struct {
	config.Config
	Desktop bool `json:"desktop"`
	// Imported: something has already been imported – then the UI warns
	// before the folder structure changes.
	Imported bool `json:"imported"`
}

func (s *Server) configResponse(c config.Config) configResponse {
	return configResponse{c, s.opts.PickFolder != nil, s.hist.Len() > 0}
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.configResponse(s.cfg.Get()))
}

func (s *Server) postConfig(w http.ResponseWriter, r *http.Request) {
	// Start from the defaults like Load: if a field is missing (e.g. "nasSync"
	// from an older UI), its default applies instead of the zero value.
	c := config.Default()
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeErr(w, http.StatusBadRequest, i18n.T("Ungültige Einstellungen: ")+err.Error())
		return
	}
	if c.Cameras == nil {
		c.Cameras = map[string]string{}
	}
	if c.Language != i18n.German && c.Language != i18n.English {
		c.Language = "" // follow the system
	}
	c.Source, c.WorkDir = config.ExpandHome(c.Source), config.ExpandHome(c.WorkDir)
	if c.ArchiveDir != "" {
		c.ArchiveDir = filepath.Clean(config.ExpandHome(c.ArchiveDir)) // save exactly the folder rawflow will open later
	}
	if err := archive.ValidatePaths(c.ArchiveDir, c.WorkDir); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.cfg.Save(c); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.opts.SetTheme != nil {
		s.opts.SetTheme(c.Theme)
	}
	writeJSON(w, s.configResponse(c))
}

// pickTitles: the fields that have a folder dialog, with its title.
var pickTitles = map[string]string{
	"workDir":    "Arbeitsordner wählen",
	"source":     "Standard-Quelle (SD-Karte) wählen",
	"archiveDir": "NAS-Ordner wählen",
}

// postPickFolder opens the folder dialog for a settings field in the desktop app
// and returns the chosen path ({"path": ""} = canceled).
// Nothing is saved here: the UI puts the path into the field, and saving
// checks it like typed text. The dialog starts at start (whatever is currently
// in the field), otherwise at the saved value – start is only used as the
// dialog's start folder.
func (s *Server) postPickFolder(w http.ResponseWriter, r *http.Request) {
	if s.opts.PickFolder == nil {
		writeErr(w, http.StatusBadRequest, i18n.T("Ordner wählen gibt es nur in der Desktop-App"))
		return
	}
	var req struct {
		Field string `json:"field"`
		Start string `json:"start"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	title, ok := pickTitles[req.Field]
	if !ok {
		writeErr(w, http.StatusBadRequest, i18n.T("Unbekanntes Feld: ")+req.Field)
		return
	}
	if !s.pickMu.TryLock() {
		writeErr(w, http.StatusConflict, i18n.T("Es ist schon ein Ordner-Dialog offen"))
		return
	}
	defer s.pickMu.Unlock()
	start := config.ExpandHome(req.Start)
	if start == "" {
		cfg := s.cfg.Get()
		start = map[string]string{"workDir": cfg.WorkDir, "source": cfg.Source, "archiveDir": cfg.ArchiveDir}[req.Field]
	}
	path, err := s.opts.PickFolder(i18n.T(title), existingDir(start))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, i18n.T("Ordner-Dialog: ")+err.Error())
		return
	}
	writeJSON(w, map[string]string{"path": path})
}

// existingDir returns dir if it exists, otherwise "" – after at most
// archive.CheckTimeout: a NAS that is turned off shouldn't hold up the dialog for
// minutes. (With a missing start folder the dialog doesn't open at all.)
func existingDir(dir string) string {
	if dir == "" {
		return ""
	}
	found := make(chan bool, 1) // buffered: the goroutine ends even after the timeout
	go func() {
		st, err := os.Stat(dir)
		found <- err == nil && st.IsDir()
	}()
	select {
	case ok := <-found:
		if ok {
			return dir
		}
	case <-time.After(archive.CheckTimeout):
	}
	return ""
}

// archiveCheck is the result of postArchiveCheck. An unreachable NAS is not
// an error of the request but a state – hence always 200.
type archiveCheck struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Foreign []string `json:"foreign,omitempty"` // see archive.Check
	// Lookalike: foreign names that are almost named like a camera folder → that camera folder.
	Lookalike map[string]string `json:"lookalike,omitempty"`
}

// postArchiveCheck checks the given NAS folder (the NAS page sends the saved
// one). Working folder, layout and cameras come from the saved settings.
// It takes at most archive.CheckTimeout.
func (s *Server) postArchiveCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ArchiveDir string `json:"archiveDir"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	cfg := s.cfg.Get()
	cfg.ArchiveDir = req.ArchiveDir
	foreign, err := archive.Check(r.Context(), cfg)
	if err != nil {
		writeJSON(w, archiveCheck{Error: err.Error()})
		return
	}
	writeJSON(w, archiveCheck{OK: true, Foreign: foreign, Lookalike: archive.Lookalikes(cfg, foreign)})
}

// syncPreview is the result of a preview (see postSyncPreview). As with
// archiveCheck, an unreachable NAS is a state, not an error of the
// request – hence always 200.
type syncPreview struct {
	archive.Preview
	PreviewID int    `json:"previewId,omitempty"` // for the thumbnails (delete list and sync)
	Error     string `json:"error,omitempty"`
	Done      bool   `json:"done"`
}

// previewView remembers the file lists of the last preview – only for the
// thumbnails (/api/archive/thumb), which go by number instead of by path:
// the delete list (on the NAS) and the files the sync touches (local,
// in order from Folders[].Changes[]).
type previewView struct {
	id    int
	dir   string // NAS folder the lists come from
	work  string // working folder
	del   []archive.DeleteFile
	local []string
}

// previewJob is a running or finished sync preview.
type previewJob struct {
	id     int
	cancel context.CancelFunc
	prog   archive.Progress

	mu  sync.Mutex
	res *syncPreview // nil = still running
}

// previewStatus: response of start and status. While the comparison is running,
// it contains only the interim progress, afterwards the result (with done).
type previewStatus struct {
	Job int `json:"job"`
	*syncPreview
	Progress *previewProgress `json:"progress,omitempty"`
}

type previewProgress struct {
	Local int64 `json:"local"`
	NAS   int64 `json:"nas"`
}

func (j *previewJob) status() previewStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := previewStatus{Job: j.id, syncPreview: j.res}
	if j.res == nil {
		st.Progress = &previewProgress{j.prog.LocalFolders.Load(), j.prog.NASFolders.Load()}
	}
	return st
}

func (j *previewJob) finish(res syncPreview) {
	j.mu.Lock()
	j.res = &res
	j.mu.Unlock()
}

// postSyncPreview starts the comparison of working folder and NAS folder from the
// saved settings: what a sync would do. Only names, sizes and times are read;
// nothing is written to the NAS.
//
// It runs as a job like the sync: the UI polls via GET
// /api/archive/preview/status until done arrives, and so shows progress for a
// large archive. (A chunked response wouldn't work in the desktop app – Wails
// sends every response only at the very end.) A new start cancels the old one.
// There is no overall limit, only archive.StallTimeout.
func (s *Server) postSyncPreview(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.prev != nil {
		s.prev.cancel()
	}
	j := &previewJob{cancel: cancel}
	if s.prev != nil {
		j.id = s.prev.id + 1
	} else {
		j.id = s.view.id // start value from the clock (see New): unique even across restarts
	}
	s.prev = j
	s.mu.Unlock()

	if cfg.NASSync {
		go s.runPreview(ctx, cfg, j)
	} else {
		cancel()
		j.finish(syncPreview{Error: i18n.T("Der NAS-Abgleich ist in den Einstellungen ausgeschaltet."), Done: true})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, j.status())
}

// syncPreview: the actual comparison (a variable so tests can pause it).
var syncPreviewFunc = archive.SyncPreview

func (s *Server) runPreview(ctx context.Context, cfg config.Config, j *previewJob) {
	defer j.cancel()
	p, err := syncPreviewFunc(ctx, cfg, s.proto, &j.prog)
	if errors.Is(err, context.Canceled) {
		j.finish(syncPreview{Error: i18n.T("Abgebrochen."), Done: true})
		return
	}
	if err != nil {
		j.finish(syncPreview{Error: err.Error(), Done: true})
		return
	}
	res := syncPreview{Preview: p, Done: true}
	s.mu.Lock()
	if s.prev == j { // a newer preview wins – its file lists apply
		var local []string
		for _, f := range p.Folders {
			for _, c := range f.Changes {
				local = append(local, c.Path)
			}
		}
		s.view = previewView{id: s.view.id + 1, dir: filepath.Clean(cfg.ArchiveDir), work: filepath.Clean(cfg.WorkDir), del: p.Delete, local: local}
		res.PreviewID = s.view.id
	}
	s.mu.Unlock()
	j.finish(res)
}

// getPreviewStatus returns the interim progress or result of the last preview.
func (s *Server) getPreviewStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	j := s.prev
	s.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	if j == nil {
		writeJSON(w, previewStatus{})
		return
	}
	writeJSON(w, j.status())
}

// getCameras returns the built-in camera list for the search in the settings.
func (s *Server) getCameras(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, config.KnownCameras)
}

// getDrives suggests possible sources: cards with a DCIM folder, with a short summary.
func (s *Server) getDrives(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, findDrives(s.cfg.Get()))
}

type planRequest struct {
	Source  string            `json:"source"`
	Events  map[string]string `json:"events"`
	Skip    []string          `json:"skip"`    // days that are not imported this time
	Restore []string          `json:"restore"` // days whose deleted photos are imported anyway
	// RestoreFiles: individual deleted files (path on the card) that are imported anyway.
	RestoreFiles []string `json:"restoreFiles"`
}

// options translates the request into the importer's plan options.
func (s *Server) options(r planRequest) importer.Options {
	return importer.Options{Events: r.Events, Skip: toSet(r.Skip), Restore: toSet(r.Restore), RestoreFiles: toSet(r.RestoreFiles), History: s.hist, Meta: &s.exif}
}

// toSet turns the list into a set (map[string]bool) for fast lookup.
func toSet(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, d := range list {
		m[d] = true
	}
	return m
}

func (s *Server) postScan(w http.ResponseWriter, r *http.Request) {
	var req planRequest
	if !readJSON(w, r, &req) {
		return
	}
	cfg := s.cfg.Get()
	src := config.ExpandHome(req.Source)
	if src == "" {
		src = cfg.Source
	}
	st, err := os.Stat(src)
	if errors.Is(err, fs.ErrPermission) { // macOS often blocks even checking
		writeErr(w, http.StatusForbidden, noAccess(src))
		return
	}
	if err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, i18n.T("Quelle nicht gefunden: ")+src)
		return
	}
	items, unreadable, err := importer.Scan(src, cfg)
	if len(items) == 0 && unreadable > 0 {
		// Nothing readable at all: is the system blocking the folder? Then say so instead of "0 Fotos".
		if _, err := os.ReadDir(src); errors.Is(err, fs.ErrPermission) {
			writeErr(w, http.StatusForbidden, noAccess(src))
			return
		}
	}
	if err != nil && len(items) == 0 {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	plan := s.planWithNAS(r.Context(), items, cfg, req, true)
	card := cardID(src)
	s.rememberCard(card, items, plan, unreadable == 0)
	plan.Unreadable = unreadable
	s.mu.Lock()
	s.card = card
	s.items = items
	s.scanID++
	plan.ScanID = s.scanID
	s.plan = plan
	s.mu.Unlock()
	writeJSON(w, plan)
}

// rememberCard reconciles the history with the scanned card: whatever is already
// in the working folder is added (so everything imported before the history
// existed is included too), and entries that have disappeared from this card
// are removed – but only if the card was fully readable (complete).
// Otherwise unread photos would look like disappeared ones.
func (s *Server) rememberCard(card string, items []importer.Item, plan importer.Plan, complete bool) {
	if s.hist == nil {
		return
	}
	now := time.Now()
	var imported []importer.Item
	for _, it := range plan.Items {
		// Only certain matches – with merely the same name + size it's unclear whether it's the same photo.
		if it.Status == importer.StatusDuplicate && !it.Verify {
			imported = append(imported, it)
		}
	}
	// What was found in the working folder belongs to it: create an ID if there
	// is none yet (e.g. folder from before the ID existed, or file deleted).
	if len(imported) > 0 {
		id, err := importer.EnsureFolderID(plan.Root)
		if err != nil {
			log.Printf("Kennung des Arbeitsordners: %v", err)
		} else {
			s.hist.Add(id, card, now, imported...)
		}
	}
	if complete {
		s.hist.Sync(card, items, now)
	}
	if err := s.hist.Save(); err != nil {
		log.Printf("Import-Historie speichern: %v", err)
	}
}

func (s *Server) postPlan(w http.ResponseWriter, r *http.Request) {
	var req planRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	items := s.items
	s.mu.Unlock()
	if err := importer.ValidateEvents(items, req.Events); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	plan := s.planWithNAS(r.Context(), items, s.cfg.Get(), req, false)
	s.mu.Lock()
	plan.ScanID = s.scanID
	s.plan = plan
	s.mu.Unlock()
	writeJSON(w, plan)
}

// getThumb serves the embedded thumbnail of a file from the last scan.
// Deliberately only by number (?scan=…&i=…) and never by path: otherwise any
// website could read arbitrary files from the PC through this local server.
func (s *Server) getThumb(w http.ResponseWriter, r *http.Request) {
	scan, err1 := strconv.Atoi(r.URL.Query().Get("scan"))
	i, err2 := strconv.Atoi(r.URL.Query().Get("i"))
	s.mu.Lock()
	ok := err1 == nil && err2 == nil && scan == s.scanID && i >= 0 && i < len(s.plan.Items)
	var it importer.Item
	if ok {
		it = s.plan.Items[i]
	}
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	// Already imported? Then read from the disk – faster than from the card.
	path := it.Src
	if it.Status == importer.StatusDuplicate {
		if _, err := os.Stat(it.Dest); err == nil {
			path = it.Dest
		}
	}
	serveThumb(w, r, path, it.Orientation)
}

// serveThumb sends the embedded thumbnail of path, rotated upright.
// The URLs always contain a scan or preview number: same URL
// = same file, so the browser may cache it.
func serveThumb(w http.ResponseWriter, r *http.Request, path string, orientation int) {
	b, err := meta.Thumbnail(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if up, err := meta.Upright(b, orientation); err == nil {
		b = up
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(b)
}

func (s *Server) postImport(w http.ResponseWriter, r *http.Request) {
	var req planRequest
	if !readJSON(w, r, &req) {
		return
	}
	// Without NAS events: they are only targets and suggestions in the preview. Where
	// a day goes is already in req.Events.
	cfg, opt := s.cfg.Get(), s.options(req)
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg := s.busy(); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	if len(s.items) == 0 {
		writeErr(w, http.StatusBadRequest, i18n.T("Erst scannen"))
		return
	}
	if err := importer.ValidateEvents(s.items, req.Events); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Recompute the plan – something at the destination may have changed between preview and start.
	plan := importer.BuildPlan(s.items, cfg, opt)
	if u := plan.UnknownCameras; len(u) > 0 {
		writeErr(w, http.StatusBadRequest, i18n.T("Erst die Kamera hinzufügen: ")+u[0].Name)
		return
	}
	s.job = importer.Start(plan, s.hist, s.card)
	writeJSON(w, s.job.Snapshot())
}

// busy says whether an import or sync is already running (s.mu must be locked).
// Both at once would go wrong: the sync would read half-copied imports.
func (s *Server) busy() string {
	switch {
	case s.job != nil && s.job.Snapshot().Running:
		return i18n.T("Es läuft bereits ein Import")
	case s.sync != nil && s.sync.Status().Running && s.sync.Status().Deleting:
		return i18n.T("Auf dem NAS wird gerade gelöscht")
	case s.sync != nil && s.sync.Status().Running && s.sync.Status().Freeing:
		return i18n.T("Es wird gerade lokal Platz geschaffen")
	case s.sync != nil && s.sync.Status().Running:
		return i18n.T("Es läuft bereits ein Sync")
	}
	return ""
}

type syncRequest struct {
	Folders []string `json:"folders"` // checked photo folders, as in the preview
}

// postSync starts the sync for the checked folders. It recomputes the comparison
// itself – the preview in the browser may be outdated.
func (s *Server) postSync(w http.ResponseWriter, r *http.Request) {
	var req syncRequest
	if !readJSON(w, r, &req) {
		return
	}
	cfg := s.cfg.Get()
	if !cfg.NASSync {
		writeErr(w, http.StatusBadRequest, i18n.T("Der NAS-Abgleich ist in den Einstellungen ausgeschaltet."))
		return
	}
	if len(req.Folders) == 0 {
		writeErr(w, http.StatusBadRequest, i18n.T("Kein Ordner ausgewählt"))
		return
	}
	folders := map[string]bool{}
	for _, f := range req.Folders {
		folders[strings.ToLower(f)] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg := s.busy(); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	s.sync = archive.StartSync(cfg, s.proto, folders)
	writeJSON(w, s.sync.Status())
}

type deleteRequest struct {
	Files   []string `json:"files"`   // NAS paths from the delete list
	Folders []string `json:"folders"` // empty folders from the preview
}

// postDelete deletes the checked files and empty folders on the NAS. Like
// the sync, it's a job (progress via /api/archive/sync/status, cancel via
// …/cancel). It recomputes the comparison itself and deletes only what is
// still suggested then (archive.StartDelete).
func (s *Server) postDelete(w http.ResponseWriter, r *http.Request) {
	var req deleteRequest
	if !readJSON(w, r, &req) {
		return
	}
	cfg := s.cfg.Get()
	if !cfg.NASSync {
		writeErr(w, http.StatusBadRequest, i18n.T("Der NAS-Abgleich ist in den Einstellungen ausgeschaltet."))
		return
	}
	if len(req.Files) == 0 && len(req.Folders) == 0 {
		writeErr(w, http.StatusBadRequest, i18n.T("Nichts ausgewählt"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg := s.busy(); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	s.sync = archive.StartDelete(cfg, s.proto, req.Files, req.Folders)
	writeJSON(w, s.sync.Status())
}

// postFree deletes local photo folders that are completely on the NAS (a job like
// the sync). Which folders qualify is decided by a fresh comparison in the
// job – the list from the request only selects.
func (s *Server) postFree(w http.ResponseWriter, r *http.Request) {
	var req syncRequest
	if !readJSON(w, r, &req) {
		return
	}
	cfg := s.cfg.Get()
	if !cfg.NASSync {
		writeErr(w, http.StatusBadRequest, i18n.T("Der NAS-Abgleich ist in den Einstellungen ausgeschaltet."))
		return
	}
	if len(req.Folders) == 0 {
		writeErr(w, http.StatusBadRequest, i18n.T("Nichts ausgewählt"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg := s.busy(); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	s.sync = archive.StartFree(cfg, s.proto, req.Folders)
	writeJSON(w, s.sync.Status())
}

// getArchiveThumb serves the thumbnail of a file from the last preview:
// from the delete list (on the NAS) or, with side=local, one the sync
// touches (in the working folder). Only by number (?p=…&i=…), never by path – like
// getThumb. It only reads.
func (s *Server) getArchiveThumb(w http.ResponseWriter, r *http.Request) {
	id, err1 := strconv.Atoi(r.URL.Query().Get("p"))
	i, err2 := strconv.Atoi(r.URL.Query().Get("i"))
	s.mu.Lock()
	v := s.view
	s.mu.Unlock()
	cfg := s.cfg.Get()
	// side=local: a file the sync touches (in the working folder); otherwise
	// one from the delete list (on the NAS).
	base, paths := v.work, v.local
	if r.URL.Query().Get("side") != "local" {
		base, paths = v.dir, make([]string, len(v.del))
		for k, d := range v.del {
			paths[k] = d.Path
		}
	}
	if err1 != nil || err2 != nil || id != v.id || i < 0 || i >= len(paths) ||
		!strings.EqualFold(v.dir, filepath.Clean(cfg.ArchiveDir)) || !strings.EqualFold(v.work, filepath.Clean(cfg.WorkDir)) {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(base, paths[i])
	info, _ := meta.Read(path) // only the rotation; without EXIF the image stays as it is
	serveThumb(w, r, path, info.Orientation)
}

func (s *Server) getSyncStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	job := s.sync
	s.mu.Unlock()
	if job == nil {
		writeJSON(w, archive.SyncStatus{})
		return
	}
	writeJSON(w, job.Status())
}

func (s *Server) postSyncCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	job := s.sync
	s.mu.Unlock()
	if job != nil {
		job.Cancel()
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	job := s.job
	s.mu.Unlock()
	if job == nil {
		writeJSON(w, importer.Progress{})
		return
	}
	writeJSON(w, job.Snapshot())
}

func (s *Server) postCancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	job := s.job
	s.mu.Unlock()
	if job != nil {
		job.Cancel()
	}
	writeJSON(w, map[string]bool{"ok": true})
}
