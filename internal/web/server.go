// Package web stellt die HTTP-API und die eingebettete Oberfläche bereit.
package web

import (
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
	"github.com/quendo05/rawflow/internal/importer"
	"github.com/quendo05/rawflow/internal/meta"
)

// //go:embed packt den Ordner static zur Compile-Zeit in die Binärdatei.
// Deshalb ist rawflow eine einzige .exe ohne Zusatzdateien.
//
//go:embed static
var staticFS embed.FS

// Server hält den Zustand zwischen den Requests: letzter Scan und laufender Job.
type Server struct {
	cfg  *config.Store
	hist *importer.History  // was schon einmal importiert wurde (nil = keine Historie)
	exif importer.MetaCache // Aufnahmezeiten im Arbeitsordner, damit Neuplanen schnell bleibt

	mu     sync.Mutex
	items  []importer.Item // Ergebnis des letzten Scans
	plan   importer.Plan   // zuletzt berechneter Plan (für Vorschaubilder)
	scanID int             // zählt Scans hoch, damit der Browser Vorschaubilder cachen kann
	card   string          // Karte des letzten Scans (siehe cardID)
	job    *importer.Job
}

// New baut den HTTP-Handler mit allen Routen. hist darf nil sein.
func New(cfg *config.Store, hist *importer.History) http.Handler {
	// Scan-Nummern starten bei der aktuellen Zeit, nicht bei 0: Sonst hätten nach
	// einem Neustart andere Fotos dieselbe Vorschau-Adresse wie vorher, und der
	// Browser würde alte Bilder aus seinem Cache zeigen.
	s := &Server{cfg: cfg, hist: hist, scanID: int(time.Now().Unix())}
	mux := http.NewServeMux()
	// Seit Go 1.22 kann der ServeMux Methoden + Pfade matchen ("GET /api/...").
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("POST /api/config", s.postConfig)
	mux.HandleFunc("POST /api/archive/check", s.postArchiveCheck)
	mux.HandleFunc("GET /api/cameras", s.getCameras)
	mux.HandleFunc("GET /api/drives", s.getDrives)
	mux.HandleFunc("POST /api/scan", s.postScan)
	mux.HandleFunc("POST /api/plan", s.postPlan)
	mux.HandleFunc("POST /api/import", s.postImport)
	mux.HandleFunc("GET /api/import/status", s.getStatus)
	mux.HandleFunc("POST /api/import/cancel", s.postCancel)
	mux.HandleFunc("GET /api/thumb", s.getThumb)

	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	return guard(mux)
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
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalHost(r.Host) {
			writeErr(w, http.StatusForbidden, "rawflow ist nur über localhost erreichbar")
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || !isLocalHost(u.Host) {
				writeErr(w, http.StatusForbidden, "Anfrage von fremder Seite abgelehnt")
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
				writeErr(w, http.StatusUnsupportedMediaType, "Anfrage muss JSON sein")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isLocalHost: "127.0.0.1:8080", "localhost:8080", "[::1]:8080" (Port optional).
func isLocalHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]") // ohne Port
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
		writeErr(w, http.StatusBadRequest, "Ungültige Anfrage: "+err.Error())
		return false
	}
	return true
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.cfg.Get())
}

func (s *Server) postConfig(w http.ResponseWriter, r *http.Request) {
	var c config.Config
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeErr(w, http.StatusBadRequest, "Ungültige Einstellungen: "+err.Error())
		return
	}
	if c.Cameras == nil {
		c.Cameras = map[string]string{}
	}
	if c.ArchiveDir != "" {
		c.ArchiveDir = filepath.Clean(c.ArchiveDir) // gespeichert wird genau der Ordner, den rawflow später öffnet
	}
	if err := archive.ValidatePaths(c.ArchiveDir, c.WorkDir); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.cfg.Save(c); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, c)
}

// archiveCheck ist das Ergebnis von postArchiveCheck. Ein nicht erreichbares NAS
// ist kein Fehler der Anfrage, sondern ein Zustand – darum immer 200.
type archiveCheck struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Foreign []string `json:"foreign,omitempty"` // siehe archive.Check
}

// postArchiveCheck prüft einen NAS-Ordner, auch einen noch nicht gespeicherten
// aus dem Formular. Arbeitsordner, Layout und Kameras kommen aus den gespeicherten
// Einstellungen – Ungespeichertes im Einstellungen-Tab zählt noch nicht. Er braucht höchstens archive.CheckTimeout.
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
	writeJSON(w, archiveCheck{OK: true, Foreign: foreign})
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
	src := req.Source
	if src == "" {
		src = cfg.Source
	}
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, "Quelle nicht gefunden: "+src)
		return
	}
	items, unreadable, err := importer.Scan(src, cfg)
	if err != nil && len(items) == 0 {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	plan := importer.BuildPlan(items, cfg, s.options(req))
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
	s.hist.Add(card, now, imported...)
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
	plan := importer.BuildPlan(items, s.cfg.Get(), s.options(req))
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
	b, err := meta.Thumbnail(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// Gleiche Scan-Nummer + Index = gleiche Datei, der Browser darf also cachen.
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(b)
}

func (s *Server) postImport(w http.ResponseWriter, r *http.Request) {
	var req planRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.Snapshot().Running {
		writeErr(w, http.StatusConflict, "Es läuft bereits ein Import")
		return
	}
	if len(s.items) == 0 {
		writeErr(w, http.StatusBadRequest, "Erst scannen")
		return
	}
	if err := importer.ValidateEvents(s.items, req.Events); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Plan frisch berechnen – zwischen Vorschau und Start kann sich am Ziel etwas geändert haben.
	plan := importer.BuildPlan(s.items, s.cfg.Get(), s.options(req))
	if u := plan.UnknownCameras; len(u) > 0 {
		writeErr(w, http.StatusBadRequest, "Erst die Kamera hinzufügen: "+u[0].Name)
		return
	}
	s.job = importer.Start(plan, s.hist, s.card)
	writeJSON(w, s.job.Snapshot())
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
