// Package web stellt die HTTP-API und die eingebettete Oberfläche bereit.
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

// //go:embed packt den Ordner static zur Compile-Zeit in die Binärdatei.
// Deshalb ist rawflow eine einzige .exe ohne Zusatzdateien.
//
//go:embed static
var staticFS embed.FS

// Options: was die Desktop-App zusätzlich mitbringt. Im Browser bleibt alles leer.
type Options struct {
	// PickFolder öffnet den Ordner-Dialog des Systems; nil = gibt es nicht (Browser).
	// Rückgabe "" ohne Fehler: abgebrochen.
	PickFolder func(title, start string) (string, error)
	// AllowHost: ein Host, den guard außer localhost zulässt (Desktop: "wails.localhost", auf dem Mac "wails").
	AllowHost string
	// SetTheme stellt Titelleiste und Fensterfarbe um ("light", "dark", "" =
	// wie das System) – nach jedem Speichern, das ist billig und vermeidet
	// Wettläufe zwischen zwei Speichervorgängen. nil = Browser.
	SetTheme func(theme string)
}

// Server hält den Zustand zwischen den Requests: letzter Scan und laufender Job.
type Server struct {
	opts    Options
	handler http.Handler // alle Routen hinter guard

	cfg   *config.Store
	hist  *importer.History  // was schon einmal importiert wurde (nil = keine Historie)
	proto *archive.Protocol  // was der Sync aufs NAS gebracht hat (nil = keins)
	exif  importer.MetaCache // Aufnahmezeiten im Arbeitsordner, damit Neuplanen schnell bleibt

	mu     sync.Mutex
	items  []importer.Item // Ergebnis des letzten Scans
	plan   importer.Plan   // zuletzt berechneter Plan (für Vorschaubilder)
	scanID int             // zählt Scans hoch, damit der Browser Vorschaubilder cachen kann
	card   string          // Karte des letzten Scans (siehe cardID)
	job    *importer.Job
	sync   *archive.SyncJob // Sync oder Löschen; läuft nie gleichzeitig mit job
	view   previewView      // Dateilisten der letzten Vorschau (für die Vorschaubilder)
	prev   *previewJob      // laufende oder letzte Sync-Vorschau

	pickMu sync.Mutex // ein Ordner-Dialog zur Zeit (Doppelklick öffnete sonst zwei)

	nasMu sync.Mutex // eigenes Schloss: Das NAS zu lesen kann dauern, s.mu soll frei bleiben
	nas   nasEvents
}

// nasEvents merkt sich die zuletzt vom NAS gelesenen Event-Ordner.
type nasEvents struct {
	key    string // NAS-Ordner + Elternordner, für die gelesen wurde
	events []importer.ExistingEvent
	err    error
}

// nasEventsFor liefert die Event-Ordner im NAS-Ordner, in die diese Items passen.
// Gelesen wird beim Einlesen der Karte (fresh) und wenn sich NAS-Ordner oder
// Elternordner geändert haben (z. B. Kamera hinzugefügt) – nicht bei jedem Ziehen
// in der Oberfläche. Auch ein Fehler wird gemerkt: Ist das NAS aus, soll nicht
// jedes Neuplanen wieder auf den Timeout warten.
func (s *Server) nasEventsFor(ctx context.Context, cfg config.Config, items []importer.Item, fresh bool) ([]importer.ExistingEvent, error) {
	if !cfg.NASSync || cfg.ArchiveDir == "" || len(items) == 0 {
		// Merker leeren, damit nach dem Wiedereinschalten frisch gelesen wird.
		// TryLock: Läuft gerade ein Lesen, wartet Neuplanen nicht darauf – das
		// Ergebnis gehört dann ohnehin zu den aktuellen Einstellungen.
		if s.nasMu.TryLock() {
			s.nas = nasEvents{}
			s.nasMu.Unlock()
		}
		// Ohne NAS-Ordner kein Hinweis beim Import: Das ist kein Fehler, sondern
		// noch nicht eingerichtet – die NAS-Seite sagt es.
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
		// Der Browser hat abgebrochen – das sagt nichts übers NAS, also nicht merken.
		s.nas = nasEvents{}
		return events, err
	}
	s.nas = nasEvents{key: key, events: events, err: err}
	return events, err
}

// planWithNAS rechnet den Plan mit den Event-Ordnern vom NAS. Ist das NAS nicht
// erreichbar, geht es ohne weiter – die Oberfläche sagt es dazu (NASError). Hat
// das Lesen geklappt, steht der Ordner in NASDir.
func (s *Server) planWithNAS(ctx context.Context, items []importer.Item, cfg config.Config, req planRequest, fresh bool) importer.Plan {
	opt := s.options(req)
	events, err := s.nasEventsFor(ctx, cfg, items, fresh)
	opt.NASEvents = events
	plan := importer.BuildPlan(items, cfg, opt)
	switch {
	case err != nil:
		plan.NASError = err.Error()
	case cfg.NASSync && cfg.ArchiveDir != "" && len(items) > 0:
		plan.NASDir = filepath.Clean(cfg.ArchiveDir) // gelesen hat nasEventsFor genau diesen Ordner
	}
	return plan
}

// New baut den Server mit allen Routen. hist und proto dürfen nil sein.
func New(cfg *config.Store, hist *importer.History, proto *archive.Protocol, opts Options) *Server {
	// Scan- und Vorschau-Nummern starten bei der aktuellen Zeit, nicht bei 0:
	// Sonst hätten nach einem Neustart andere Fotos dieselbe Vorschaubild-Adresse
	// wie vorher, und der Browser würde alte Bilder aus seinem Cache zeigen.
	now := int(time.Now().UnixMilli()) // Millisekunden: auch viele Vorschauen holen die Zeit nicht ein
	s := &Server{opts: opts, cfg: cfg, hist: hist, proto: proto, scanID: now, view: previewView{id: now}}
	mux := http.NewServeMux()
	// Seit Go 1.22 kann der ServeMux Methoden + Pfade matchen ("GET /api/...").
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
	s.handler = guard(s.withLang(mux), opts.AllowHost) // Sprache erst nach der Prüfung: fremde Anfragen stellen nichts um
	return s
}

// uiZoom: Zoomfaktoren der Größen-Einstellung – dieselben wie UI_SCALE in app.js.
var uiZoom = map[string]string{"small": "0.9", "large": "1.15"}

// withLang stellt vor jeder Anfrage die Sprache ein: die Einstellung, bei
// "wie das System" die des Browsers. Sie gilt auch für Meldungen der Jobs, die
// eine Anfrage startet – rawflow hat ja nur einen Nutzer.
func (s *Server) withLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i18n.Set(i18n.Resolve(s.cfg.Get().Language, r.Header.Get("Accept-Language")))
		next.ServeHTTP(w, r)
	})
}

// getIndex liefert die Seite mit Größe, Farben und Sprache schon im <html>-Tag. Sonst
// stünde sie beim Start kurz in den Standardwerten da, bis app.js die
// Einstellungen geladen hat – sichtbar als Aufblitzen. Nur bekannte Werte
// landen im HTML. Auf Englisch ist auch der Text der Seite schon übersetzt, und
// app.js bekommt die Übersetzungen für alles, was es selbst schreibt.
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
	// Wie withLang, aber nur für diese Anfrage: Lädt gleichzeitig ein Fenster mit
	// anderer Sprache, bekommt trotzdem jedes seine eigene Seite.
	lang := i18n.Resolve(c.Language, r.Header.Get("Accept-Language"))
	page = bytes.Replace(page, []byte(`<html lang="de">`), []byte(`<html lang="`+lang+`"`+attrs+`>`), 1)
	if lang == i18n.English {
		page = translatePage(page)
		catalog, _ := json.Marshal(i18n.Catalog()) // escapt < und >: kein </script> im Text
		page = bytes.Replace(page, []byte(`<script src="app.js">`), []byte(`<script>window.EN = `+string(catalog)+`;</script><script src="app.js">`), 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache") // Einstellungen können sich geändert haben
	w.Write(page)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Busy sagt, was gerade läuft ("" = nichts), z. B. für die Nachfrage beim Schließen.
func (s *Server) Busy() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy()
}

// CancelAll bricht alle laufenden Vorgänge ab. Sie enden kurz danach, nicht sofort.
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

// guard schützt den lokalen Server vor fremden Webseiten, die im selben Browser offen sind.
// Ohne ihn könnte jede Seite per Formular oder fetch Anfragen an 127.0.0.1 schicken –
// etwa Einstellungen ändern oder einen Import starten. Drei Regeln:
//
//  1. Host muss localhost/127.0.0.1 sein. Das verhindert "DNS-Rebinding": Eine fremde
//     Domain zeigt plötzlich auf 127.0.0.1, der Browser hielte sie dann für dieselbe Seite.
//  2. Kommt die Anfrage von einer Webseite (Origin-Header), muss die auch lokal sein.
//  3. POST nur mit Content-Type application/json. Fremde Seiten dürfen so etwas nicht
//     einfach schicken – der Browser fragt erst nach (CORS), und darauf antworten wir nie.
//
// allowHost ist ein weiterer erlaubter Host (Desktop-App: "wails.localhost" bzw. "wails"; die
// Seite läuft dort nicht über das Netz, sondern direkt im Fenster).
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
		host = strings.Trim(hostport, "[]") // ohne Port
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

// readJSON liest den Request-Body in v. Ein leerer Body ist erlaubt (v bleibt dann
// leer), kaputtes JSON nicht: Das ist die Grenze, an der fremde Daten hereinkommen.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, i18n.T("Ungültige Anfrage: ")+err.Error())
		return false
	}
	return true
}

// configResponse: die Einstellungen plus, ob die Oberfläche in der Desktop-App läuft.
type configResponse struct {
	config.Config
	Desktop bool `json:"desktop"`
	// Imported: Es wurde schon etwas importiert – dann warnt die Oberfläche,
	// bevor sich die Ordnerstruktur ändert.
	Imported bool `json:"imported"`
}

func (s *Server) configResponse(c config.Config) configResponse {
	return configResponse{c, s.opts.PickFolder != nil, s.hist.Len() > 0}
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.configResponse(s.cfg.Get()))
}

func (s *Server) postConfig(w http.ResponseWriter, r *http.Request) {
	// Auf den Standardwerten aufsetzen wie Load: Fehlt ein Feld (z. B. "nasSync"
	// von einer älteren Oberfläche), gilt sein Standard statt des Nullwerts.
	c := config.Default()
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeErr(w, http.StatusBadRequest, i18n.T("Ungültige Einstellungen: ")+err.Error())
		return
	}
	if c.Cameras == nil {
		c.Cameras = map[string]string{}
	}
	if c.Language != i18n.German && c.Language != i18n.English {
		c.Language = "" // wie das System
	}
	c.Source, c.WorkDir = config.ExpandHome(c.Source), config.ExpandHome(c.WorkDir)
	if c.ArchiveDir != "" {
		c.ArchiveDir = filepath.Clean(config.ExpandHome(c.ArchiveDir)) // gespeichert wird genau der Ordner, den rawflow später öffnet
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

// pickTitles: die Felder, für die es einen Ordner-Dialog gibt, mit seinem Titel.
var pickTitles = map[string]string{
	"workDir":    "Arbeitsordner wählen",
	"source":     "Standard-Quelle (SD-Karte) wählen",
	"archiveDir": "NAS-Ordner wählen",
}

// postPickFolder öffnet in der Desktop-App den Ordner-Dialog für ein Feld der
// Einstellungen und liefert den gewählten Pfad ({"path": ""} = abgebrochen).
// Gespeichert wird hier nichts: Die Oberfläche trägt den Pfad ins Feld ein, und
// Speichern prüft ihn wie getippten Text. Der Dialog beginnt bei start (was
// gerade im Feld steht), sonst beim gespeicherten Wert – start dient nur als
// Startordner des Dialogs.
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

// existingDir gibt dir zurück, wenn es ihn gibt, sonst "" – höchstens nach
// archive.CheckTimeout: Ein ausgeschaltetes NAS soll den Dialog nicht minutenlang
// aufhalten. (Mit einem fehlenden Startordner öffnet der Dialog gar nicht.)
func existingDir(dir string) string {
	if dir == "" {
		return ""
	}
	found := make(chan bool, 1) // gepuffert: die Goroutine endet auch nach dem Timeout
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

// archiveCheck ist das Ergebnis von postArchiveCheck. Ein nicht erreichbares NAS
// ist kein Fehler der Anfrage, sondern ein Zustand – darum immer 200.
type archiveCheck struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Foreign []string `json:"foreign,omitempty"` // siehe archive.Check
	// Lookalike: fremde Namen, die fast wie ein Kameraordner heißen → dieser Kameraordner.
	Lookalike map[string]string `json:"lookalike,omitempty"`
}

// postArchiveCheck prüft den übergebenen NAS-Ordner (die NAS-Seite schickt den
// gespeicherten). Arbeitsordner, Layout und Kameras kommen aus den gespeicherten
// Einstellungen. Er braucht höchstens archive.CheckTimeout.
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

// syncPreview ist das Ergebnis einer Vorschau (siehe postSyncPreview). Wie bei
// archiveCheck ist ein nicht erreichbares NAS ein Zustand, kein Fehler der
// Anfrage – darum immer 200.
type syncPreview struct {
	archive.Preview
	PreviewID int    `json:"previewId,omitempty"` // für die Vorschaubilder (Lösch-Liste und Sync)
	Error     string `json:"error,omitempty"`
	Done      bool   `json:"done"`
}

// previewView merkt sich die Dateilisten der letzten Vorschau – nur für die
// Vorschaubilder (/api/archive/thumb), die per Nummer statt per Pfad gehen:
// die Lösch-Liste (auf dem NAS) und die Dateien, die der Sync anfasst (lokal,
// der Reihe nach aus Folders[].Changes[]).
type previewView struct {
	id    int
	dir   string // NAS-Ordner, aus dem die Listen stammen
	work  string // Arbeitsordner
	del   []archive.DeleteFile
	local []string
}

// previewJob ist eine laufende oder fertige Sync-Vorschau.
type previewJob struct {
	id     int
	cancel context.CancelFunc
	prog   archive.Progress

	mu  sync.Mutex
	res *syncPreview // nil = läuft noch
}

// previewStatus: Antwort von Start und Status. Solange der Vergleich läuft, steht
// darin nur der Zwischenstand, danach das Ergebnis (mit done).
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

// postSyncPreview startet den Vergleich von Arbeitsordner und NAS-Ordner aus den
// gespeicherten Einstellungen: was ein Sync täte. Gelesen werden nur Namen, Größen
// und Zeiten; auf dem NAS wird nichts geschrieben.
//
// Er läuft als Job wie der Sync: Die Oberfläche fragt per GET
// /api/archive/preview/status nach, bis done kommt, und zeigt so bei einem großen
// Archiv, dass es vorangeht. (Eine stückweise Antwort ginge in der Desktop-App
// nicht – Wails schickt jede Antwort erst ganz am Ende.) Ein neuer Start bricht
// den alten ab. Eine Gesamtgrenze gibt es nicht, nur archive.StallTimeout.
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
		j.id = s.view.id // Startwert aus der Uhrzeit (siehe New): eindeutig auch über Neustarts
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

// syncPreview: der eigentliche Vergleich (Variable, damit Tests ihn anhalten können).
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
	if s.prev == j { // eine neuere Vorschau gewinnt – ihre Dateilisten gelten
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

// getPreviewStatus liefert Zwischenstand oder Ergebnis der letzten Vorschau.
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

// getCameras liefert die eingebaute Kameraliste für die Suche in den Einstellungen.
func (s *Server) getCameras(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, config.KnownCameras)
}

// getDrives schlägt mögliche Quellen vor: Karten mit DCIM-Ordner, samt Kurzinfo.
func (s *Server) getDrives(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, findDrives(s.cfg.Get()))
}

type planRequest struct {
	Source  string            `json:"source"`
	Events  map[string]string `json:"events"`
	Skip    []string          `json:"skip"`    // Tage, die diesmal nicht importiert werden
	Restore []string          `json:"restore"` // Tage, deren gelöschte Fotos trotzdem kommen
	// RestoreFiles: einzelne gelöschte Dateien (Pfad auf der Karte), die trotzdem kommen.
	RestoreFiles []string `json:"restoreFiles"`
}

// options übersetzt die Anfrage in die Plan-Optionen des Importers.
func (s *Server) options(r planRequest) importer.Options {
	return importer.Options{Events: r.Events, Skip: toSet(r.Skip), Restore: toSet(r.Restore), RestoreFiles: toSet(r.RestoreFiles), History: s.hist, Meta: &s.exif}
}

// toSet macht aus der Liste eine Menge (map[string]bool) zum schnellen Nachschlagen.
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
	if errors.Is(err, fs.ErrPermission) { // macOS sperrt oft schon das Nachsehen
		writeErr(w, http.StatusForbidden, noAccess(src))
		return
	}
	if err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, i18n.T("Quelle nicht gefunden: ")+src)
		return
	}
	items, unreadable, err := importer.Scan(src, cfg)
	if len(items) == 0 && unreadable > 0 {
		// Gar nichts lesbar: Sperrt das System den Ordner? Dann das sagen statt "0 Fotos".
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

// rememberCard gleicht die Historie mit der eingelesenen Karte ab: Was schon im
// Arbeitsordner liegt, wird nachgetragen (so ist auch alles drin, was vor der
// Historie importiert wurde), und Einträge, die von dieser Karte verschwunden
// sind, fliegen raus – aber nur, wenn die Karte vollständig lesbar war (complete).
// Sonst sähen nicht gelesene Fotos aus wie verschwundene.
func (s *Server) rememberCard(card string, items []importer.Item, plan importer.Plan, complete bool) {
	if s.hist == nil {
		return
	}
	now := time.Now()
	var imported []importer.Item
	for _, it := range plan.Items {
		// Nur sichere Treffer – bei bloß gleichem Namen + Größe ist unklar, ob es dasselbe Foto ist.
		if it.Status == importer.StatusDuplicate && !it.Verify {
			imported = append(imported, it)
		}
	}
	// Was im Arbeitsordner gefunden wurde, gehört zu ihm: Kennung anlegen, falls
	// es noch keine gibt (z. B. Ordner von vor der Kennung oder Datei gelöscht).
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

// getThumb liefert das eingebettete Vorschaubild einer Datei aus dem letzten Scan.
// Absichtlich nur per Nummer (?scan=…&i=…) und nie per Pfad: Sonst könnte jede
// Webseite über diesen lokalen Server beliebige Dateien vom PC lesen.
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
	// Schon importiert? Dann von der Platte lesen – schneller als von der Karte.
	path := it.Src
	if it.Status == importer.StatusDuplicate {
		if _, err := os.Stat(it.Dest); err == nil {
			path = it.Dest
		}
	}
	serveThumb(w, r, path, it.Orientation)
}

// serveThumb schickt das eingebettete Vorschaubild von path, aufrecht gedreht.
// Die Adressen enthalten immer eine Scan- bzw. Vorschau-Nummer: gleiche Adresse
// = gleiche Datei, der Browser darf also cachen.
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
	// Ohne NAS-Events: Sie sind nur Ziele und Vorschläge in der Vorschau. Wohin
	// ein Tag kommt, steht schon in req.Events.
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
	// Plan frisch berechnen – zwischen Vorschau und Start kann sich am Ziel etwas geändert haben.
	plan := importer.BuildPlan(s.items, cfg, opt)
	if u := plan.UnknownCameras; len(u) > 0 {
		writeErr(w, http.StatusBadRequest, i18n.T("Erst die Kamera hinzufügen: ")+u[0].Name)
		return
	}
	s.job = importer.Start(plan, s.hist, s.card)
	writeJSON(w, s.job.Snapshot())
}

// busy sagt, ob schon ein Import oder Sync läuft (s.mu muss gesperrt sein).
// Beide gleichzeitig ginge schief: Der Sync läse halb kopierte Importe.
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
	Folders []string `json:"folders"` // angehakte Fotoordner, wie in der Vorschau
}

// postSync startet den Sync für die angehakten Ordner. Er rechnet den Abgleich
// selbst neu – die Vorschau im Browser kann veraltet sein.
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
	Files   []string `json:"files"`   // NAS-Pfade aus der Lösch-Liste
	Folders []string `json:"folders"` // leere Ordner aus der Vorschau
}

// postDelete löscht die angehakten Dateien und leeren Ordner auf dem NAS. Wie
// der Sync ein Job (Fortschritt über /api/archive/sync/status, Abbrechen über
// …/cancel). Es rechnet den Abgleich selbst neu und löscht nur, was dann noch
// Vorschlag ist (archive.StartDelete).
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

// postFree löscht Fotoordner lokal, die komplett auf dem NAS liegen (Job wie
// der Sync). Welche Ordner das sein dürfen, entscheidet ein frischer Abgleich
// im Job – die Liste aus der Anfrage wählt nur aus.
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

// getArchiveThumb liefert das Vorschaubild einer Datei aus der letzten Vorschau:
// aus der Lösch-Liste (auf dem NAS) oder mit side=local eine, die der Sync
// anfasst (im Arbeitsordner). Nur per Nummer (?p=…&i=…), nie per Pfad – wie
// getThumb. Gelesen wird nur.
func (s *Server) getArchiveThumb(w http.ResponseWriter, r *http.Request) {
	id, err1 := strconv.Atoi(r.URL.Query().Get("p"))
	i, err2 := strconv.Atoi(r.URL.Query().Get("i"))
	s.mu.Lock()
	v := s.view
	s.mu.Unlock()
	cfg := s.cfg.Get()
	// side=local: eine Datei, die der Sync anfasst (im Arbeitsordner); sonst
	// eine aus der Lösch-Liste (auf dem NAS).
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
	info, _ := meta.Read(path) // nur die Drehung; ohne EXIF bleibt das Bild, wie es ist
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
