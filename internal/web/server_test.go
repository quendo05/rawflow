package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/archive"
	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	store, err := config.Load(filepath.Join(t.TempDir(), config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return New(store, nil, nil, Options{})
}

// httptest.NewRecorder spielt den Browser: kein echter Port, kein Netzwerk.
func TestRequests(t *testing.T) {
	h := newTestServer(t)
	const local = "127.0.0.1:8080"
	cases := []struct {
		name, method, url, body string
		host, origin, ctype     string // leer = Standard: lokal, kein Origin, JSON bei POST
		code                    int
		errPart                 string // erwarteter Teil der Fehlermeldung
	}{
		{name: "kaputtes JSON", method: "POST", url: "/api/scan", body: "{kaputt", code: 400, errPart: "Ungültige Anfrage"},
		{name: "leerer Body ist ok", method: "POST", url: "/api/scan", code: 400, errPart: "Quelle nicht gefunden"},
		{name: "Import ohne Scan", method: "POST", url: "/api/import", body: "{}", code: 400, errPart: "Erst scannen"},
		{name: "eigene Seite", method: "POST", url: "/api/import", body: "{}", origin: "http://" + local, code: 400, errPart: "Erst scannen"},
		{name: "localhost per Name", method: "GET", url: "/api/config", host: "localhost:8080", code: 200},
		{name: "IPv6-Loopback", method: "GET", url: "/api/config", host: "[::1]:8080", code: 200},

		// Schutz vor fremden Webseiten
		{name: "fremder Host (DNS-Rebinding)", method: "GET", url: "/api/config", host: "boese.example:8080", code: 403},
		{name: "fremde Seite", method: "POST", url: "/api/import", body: "{}", origin: "https://boese.example", code: 403},
		{name: "Sandbox-Seite", method: "POST", url: "/api/import", body: "{}", origin: "null", code: 403},
		{name: "Formular statt JSON", method: "POST", url: "/api/config", body: "{}", ctype: "text/plain", code: 415},

		// Vorschaubilder gibt es nur per Scan-Nummer, nie per Pfad.
		{name: "Vorschau ohne Scan", method: "GET", url: "/api/thumb?scan=1&i=0", code: 404},
		{name: "Vorschau per Pfad", method: "GET", url: "/api/thumb?path=C:/Windows/win.ini", code: 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.url, strings.NewReader(c.body))
			req.Host = local
			if c.host != "" {
				req.Host = c.host
			}
			if c.origin != "" {
				req.Header.Set("Origin", c.origin)
			}
			if c.method == "POST" {
				req.Header.Set("Content-Type", "application/json; charset=utf-8")
				if c.ctype != "" {
					req.Header.Set("Content-Type", c.ctype)
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.code {
				t.Fatalf("Status %d, erwartet %d (%s)", rec.Code, c.code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), c.errPart) {
				t.Errorf("Antwort %q enthält nicht %q", rec.Body, c.errPart)
			}
		})
	}
}

// Der NAS-Ordner wird beim Speichern geprüft; die Prüfung selbst antwortet immer mit 200.
func TestArchiveSettings(t *testing.T) {
	h := newTestServer(t)
	work := t.TempDir()
	nas := t.TempDir()
	post := func(url string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", url, bytes.NewReader(b))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("/api/config", map[string]string{"workDir": work, "archiveDir": filepath.Join(work, "NAS")}); rec.Code != 400 {
		t.Fatalf("NAS im Arbeitsordner gespeichert: %d %s", rec.Code, rec.Body)
	}
	if rec := post("/api/config", map[string]string{"workDir": work, "archiveDir": nas}); rec.Code != 200 {
		t.Fatalf("gültiger NAS-Ordner abgelehnt: %d %s", rec.Code, rec.Body)
	}
	// Geprüft wird gegen den gespeicherten Arbeitsordner: Ein Ordner darin ist ein Fehler.
	if err := os.Mkdir(filepath.Join(nas, "Papa"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dir     string
		ok      bool
		foreign string
	}{{nas, true, "Papa"}, {"", false, ""}, {filepath.Join(nas, "fehlt"), false, ""}, {filepath.Join(work, "NAS"), false, ""}} {
		rec := post("/api/archive/check", map[string]string{"archiveDir": c.dir})
		var res archiveCheck
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != 200 || res.OK != c.ok || strings.Join(res.Foreign, ",") != c.foreign {
			t.Errorf("Check(%q) = %d %s, ok erwartet %v, fremd %q", c.dir, rec.Code, rec.Body, c.ok, c.foreign)
		}
	}
}

// Der Plan bekommt die Event-Ordner vom NAS – gelesen beim Einlesen der Karte
// (fresh), sonst aus dem Merker. Fehlt der NAS-Ordner, steht es in NASError.
func TestPlanWithNAS(t *testing.T) {
	cfg := config.Default()
	cfg.WorkDir = t.TempDir()
	cfg.ArchiveDir = t.TempDir()
	cfg.Cameras = map[string]string{"X-T2": "Fujifilm X-T2"}
	japan := filepath.Join(cfg.ArchiveDir, "Fujifilm X-T2", "2024", "2024-07-13 Japan")
	if err := os.MkdirAll(japan, 0o755); err != nil {
		t.Fatal(err)
	}
	items := []importer.Item{{Name: "DSCF0001.RAF", Size: 1, Model: "X-T2", Date: "2024-07-14"}}
	s := &Server{}
	ctx := context.Background()
	nasEvents := func(p importer.Plan) int {
		n := 0
		for _, ex := range p.Existing {
			if ex.NAS {
				n++
			}
		}
		return n
	}

	if p := s.planWithNAS(ctx, items, cfg, planRequest{}, true); nasEvents(p) != 1 || p.NASError != "" || p.NASDir != cfg.ArchiveDir {
		t.Fatalf("beim Einlesen: %+v, Fehler %q, Ordner %q", p.Existing, p.NASError, p.NASDir)
	}
	if err := os.Remove(japan); err != nil {
		t.Fatal(err)
	}
	if p := s.planWithNAS(ctx, items, cfg, planRequest{}, false); nasEvents(p) != 1 {
		t.Error("Neuplanen hat das NAS erneut gelesen statt den Merker zu nehmen")
	}
	if p := s.planWithNAS(ctx, items, cfg, planRequest{}, true); nasEvents(p) != 0 {
		t.Error("neues Einlesen hat das NAS nicht erneut gelesen")
	}
	cfg.ArchiveDir = filepath.Join(cfg.ArchiveDir, "fehlt")
	if p := s.planWithNAS(ctx, items, cfg, planRequest{}, false); !strings.Contains(p.NASError, "stimmt der Pfad") {
		t.Errorf("anderer NAS-Ordner, der fehlt: NASError %q", p.NASError)
	}
	// Abgleich aus: kein Zugriff, kein Hinweis – auch wenn der Ordner fehlt.
	off := cfg
	off.NASSync = false
	if p := s.planWithNAS(ctx, items, off, planRequest{}, true); p.NASError != "" || p.NASDir != "" || nasEvents(p) != 0 {
		t.Errorf("Abgleich aus: %+v, %q", p.Existing, p.NASError)
	}
	// Wieder an: frisch lesen statt des gemerkten Fehlers von vorhin.
	if err := os.MkdirAll(filepath.Join(cfg.ArchiveDir, "Fujifilm X-T2", "2024", "2024-07-20 Rom"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p := s.planWithNAS(ctx, items, cfg, planRequest{}, false); p.NASError != "" || nasEvents(p) != 1 {
		t.Errorf("nach Wiedereinschalten: %+v, %q – Merker nicht geleert?", p.Existing, p.NASError)
	}
	// An, aber noch kein Ordner eingestellt: kein Hinweis beim Import.
	unset := cfg
	unset.ArchiveDir = ""
	if p := s.planWithNAS(ctx, items, unset, planRequest{}, true); p.NASError != "" || p.NASDir != "" {
		t.Errorf("an ohne Ordner: NASError %q", p.NASError)
	}
}

// Eine Anfrage ohne "nasSync" (ältere Oberfläche) schaltet den Abgleich nicht aus.
func TestSaveKeepsNASSync(t *testing.T) {
	h := newTestServer(t)
	body, _ := json.Marshal(map[string]string{"workDir": t.TempDir()})
	req := httptest.NewRequest("POST", "/api/config", bytes.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var c config.Config
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || rec.Code != 200 || !c.NASSync {
		t.Errorf("%d %s: NASSync = %v, erwartet true", rec.Code, rec.Body, c.NASSync)
	}
}

// previewJSON startet eine Vorschau und fragt nach wie die Oberfläche, bis sie
// fertig ist. Zurück kommt die letzte Antwort (das Ergebnis).
func previewJSON(t *testing.T, h http.Handler) []byte {
	t.Helper()
	var st struct {
		Job  int  `json:"job"`
		Done bool `json:"done"`
	}
	rec := call(h, "POST", "/api/archive/preview", struct{}{})
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != 200 || st.Job == 0 {
		t.Fatalf("Vorschau starten: %d %s", rec.Code, rec.Body)
	}
	job := st.Job
	for deadline := time.Now().Add(10 * time.Second); !st.Done; {
		if time.Now().After(deadline) {
			t.Fatal("Vorschau wird nicht fertig")
		}
		time.Sleep(5 * time.Millisecond)
		rec = call(h, "GET", "/api/archive/preview/status", nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Job != job {
			t.Fatalf("Status: %s (Job %d erwartet)", rec.Body, job)
		}
	}
	return rec.Body.Bytes()
}

func TestSyncPreviewEndpoint(t *testing.T) {
	h := newTestServer(t)
	preview := func() map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(previewJSON(t, h), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	work, nas := t.TempDir(), t.TempDir()
	japan := filepath.Join(work, "Unbekannt", "2024", "2024-07-13 Japan", "RAW")
	if err := os.MkdirAll(japan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(japan, "A.RAF"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	call(h, "POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": true})
	if m := preview(); m["copy"] != 1.0 || m["error"] != nil || m["previewId"] == nil || m["progress"] != nil {
		t.Errorf("Vorschau: %v", m)
	}

	// Solange sie läuft, gibt es einen Zwischenstand. Ein neuer Start bricht die
	// alte ab; der Status gehört dann zur neuen.
	for i := range 300 {
		dir := filepath.Join(work, "Unbekannt", "2024", fmt.Sprintf("2024-01-%03d", i), "RAW")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var first struct {
		Job      int            `json:"job"`
		Done     bool           `json:"done"`
		Progress map[string]int `json:"progress"`
	}
	rec := call(h, "POST", "/api/archive/preview", struct{}{})
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil || (first.Progress == nil && !first.Done) {
		t.Errorf("gerade gestartet, kein Zwischenstand: %s", rec.Body)
	}
	var second map[string]any
	if err := json.Unmarshal(previewJSON(t, h), &second); err != nil || second["job"].(float64) <= float64(first.Job) || second["copy"] != 1.0 {
		t.Errorf("zweite Vorschau: %v (erste %d)", second, first.Job)
	}

	call(h, "POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": false})
	if m := preview(); m["error"] == nil {
		t.Errorf("NAS-Abgleich aus, trotzdem Vorschau: %v", m)
	}
}

func TestSyncEndpoint(t *testing.T) {
	h := newTestServer(t)
	do := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	work, nas := t.TempDir(), t.TempDir()
	folder := filepath.Join("Unbekannt", "2024", "2024-07-13 Japan")
	if err := os.MkdirAll(filepath.Join(work, folder, "RAW"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, folder, "RAW", "A.RAF"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	do("POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": false})
	if code, _ := do("POST", "/api/archive/sync", map[string]any{"folders": []string{folder}}); code != 400 {
		t.Errorf("Sync aus: %d, erwartet 400", code)
	}
	do("POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": true})
	if code, _ := do("POST", "/api/archive/sync", map[string]any{"folders": []string{}}); code != 400 {
		t.Errorf("ohne Ordner: %d, erwartet 400", code)
	}
	if code, m := do("POST", "/api/archive/sync", map[string]any{"folders": []string{folder}}); code != 200 || m["running"] != true {
		t.Fatalf("Start: %d %v", code, m)
	}
	var m map[string]any
	for range 500 {
		if _, m = do("GET", "/api/archive/sync/status", nil); m["running"] != true {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m["finished"] != true || m["copied"] != 1.0 || m["errors"] != nil {
		t.Fatalf("Ende: %v", m)
	}
	if _, err := os.Stat(filepath.Join(nas, folder, "RAW", "A.RAF")); err != nil {
		t.Errorf("nicht aufs NAS kopiert: %v", err)
	}

	// Ein langer Sync (viele Dateien): kein zweiter Sync und kein Import daneben,
	// Abbrechen hält ihn an.
	big := filepath.Join("Unbekannt", "2024", "2024-08-01 Viele")
	for i := range 200 {
		p := filepath.Join(work, big, "RAW", fmt.Sprintf("B%03d.RAF", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := do("POST", "/api/archive/sync", map[string]any{"folders": []string{big}}); code != 200 {
		t.Fatalf("Start: %d", code)
	}
	if code, _ := do("POST", "/api/archive/sync", map[string]any{"folders": []string{big}}); code != 409 {
		t.Errorf("zweiter Sync: %d, erwartet 409", code)
	}
	if code, m := do("POST", "/api/import", map[string]any{}); code != 409 {
		t.Errorf("Import während des Syncs: %d %v, erwartet 409", code, m)
	}
	if code, m := do("POST", "/api/archive/delete", map[string]any{"files": []string{"x"}}); code != 409 {
		t.Errorf("Löschen während des Syncs: %d %v, erwartet 409", code, m)
	}
	do("POST", "/api/archive/sync/cancel", struct{}{})
	for range 500 {
		if _, m = do("GET", "/api/archive/sync/status", nil); m["running"] != true {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m["cancelled"] != true || m["done"].(float64) >= 200 {
		t.Errorf("Abbrechen: %v", m)
	}
}

// Löschen über den Server: Vorschau liefert Vorschläge + Nummer, Vorschaubilder
// nur per gültiger Nummer, gelöscht wird als Job.
func TestDeleteEndpoint(t *testing.T) {
	store, err := config.Load(filepath.Join(t.TempDir(), config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	proto, _ := archive.LoadProtocol(filepath.Join(t.TempDir(), archive.ProtocolFile))
	h := New(store, nil, proto, Options{})
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	status := func() map[string]any {
		t.Helper()
		var m map[string]any
		for range 500 {
			_ = json.Unmarshal(call("GET", "/api/archive/sync/status", nil).Body.Bytes(), &m)
			if m["running"] != true {
				return m
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("Job endet nicht")
		return nil
	}
	work, nas := t.TempDir(), t.TempDir()
	folder := filepath.Join("Unbekannt", "2024", "2024-07-13 Japan")
	for _, n := range []string{"A.RAF", "B.RAF"} {
		p := filepath.Join(work, folder, "RAW", n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call("POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": false})
	if code := call("POST", "/api/archive/delete", map[string]any{"files": []string{"x"}}).Code; code != 400 {
		t.Errorf("NAS-Abgleich aus: %d, erwartet 400", code)
	}
	call("POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": true})
	if code := call("POST", "/api/archive/delete", map[string]any{}).Code; code != 400 {
		t.Errorf("nichts ausgewählt: %d, erwartet 400", code)
	}
	call("POST", "/api/archive/sync", map[string]any{"folders": []string{folder}})
	if m := status(); m["copied"] != 2.0 {
		t.Fatalf("Sync: %v", m)
	}
	b := filepath.Join(folder, "RAW", "B.RAF")
	if err := os.Remove(filepath.Join(work, b)); err != nil {
		t.Fatal(err)
	}
	thumb := append(append([]byte{0xFF, 0xD8}, bytes.Repeat([]byte{0xAB}, 200)...), 0xFF, 0xD9)                    // mind. 128 Byte, sonst kein Vorschaubild
	if err := os.WriteFile(filepath.Join(work, folder, "RAW", "C.JPG"), jpegWithThumb(thumb), 0o644); err != nil { // neu: der Sync würde sie kopieren
		t.Fatal(err)
	}
	var p struct {
		PreviewID int `json:"previewId"`
		Delete    []struct {
			Path string `json:"path"`
		} `json:"delete"`
	}
	if err := json.Unmarshal(previewJSON(t, h), &p); err != nil || p.PreviewID == 0 || len(p.Delete) != 1 || p.Delete[0].Path != b {
		t.Fatalf("Vorschau: %+v %v", p, err)
	}
	for _, q := range []string{"p=999&i=0", fmt.Sprintf("p=%d&i=1", p.PreviewID), fmt.Sprintf("p=%d&i=-1", p.PreviewID), "path=C:/Windows/win.ini"} {
		if code := call("GET", "/api/archive/thumb?"+q, nil).Code; code != 404 {
			t.Errorf("Vorschaubild %s: %d, erwartet 404", q, code)
		}
	}
	// Vorschaubild einer Datei, die der Sync kopieren würde – nur per Nummer.
	if rec := call("GET", fmt.Sprintf("/api/archive/thumb?p=%d&i=0&side=local", p.PreviewID), nil); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), thumb) {
		t.Errorf("lokales Vorschaubild: %d, %d Byte", rec.Code, rec.Body.Len())
	}
	if code := call("GET", fmt.Sprintf("/api/archive/thumb?p=%d&i=1&side=local", p.PreviewID), nil).Code; code != 404 {
		t.Errorf("lokales Vorschaubild außerhalb der Liste: %d, erwartet 404", code)
	}
	if code := call("GET", "/api/archive/thumb?p=999&i=0&side=local", nil).Code; code != 404 {
		t.Errorf("lokales Vorschaubild einer fremden Vorschau: %d, erwartet 404", code)
	}
	// Arbeitsordner nach der Vorschau geändert: Die alte Liste gilt nicht mehr.
	call("POST", "/api/config", map[string]any{"workDir": t.TempDir(), "archiveDir": nas, "nasSync": true})
	if code := call("GET", fmt.Sprintf("/api/archive/thumb?p=%d&i=0&side=local", p.PreviewID), nil).Code; code != 404 {
		t.Errorf("lokales Vorschaubild nach Wechsel des Arbeitsordners: %d, erwartet 404", code)
	}
	call("POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": true})
	if code := call("POST", "/api/archive/delete", map[string]any{"files": []string{b}}).Code; code != 200 {
		t.Fatalf("Löschen: %d", code)
	}
	if m := status(); m["deleted"] != 1.0 || m["deleting"] != true || m["errors"] != nil {
		t.Fatalf("Löschen: %v", m)
	}
	if _, err := os.Stat(filepath.Join(nas, b)); !os.IsNotExist(err) {
		t.Error("B liegt noch auf dem NAS")
	}
	if _, err := os.Stat(filepath.Join(nas, folder, "RAW", "A.RAF")); err != nil {
		t.Errorf("A wurde gelöscht: %v", err)
	}

	// Lokal Platz schaffen: Japan liegt jetzt komplett auf dem NAS (A, C).
	call("POST", "/api/archive/sync", map[string]any{"folders": []string{folder}})
	status()
	if code := call("POST", "/api/archive/free", map[string]any{"folders": []string{}}).Code; code != 400 {
		t.Errorf("nichts ausgewählt: %d, erwartet 400", code)
	}
	if code := call("POST", "/api/archive/free", map[string]any{"folders": []string{folder}}).Code; code != 200 {
		t.Fatalf("Freigeben: %d", code)
	}
	if m := status(); m["freed"] != 1.0 || m["freeing"] != true || m["errors"] != nil {
		t.Fatalf("Freigeben: %v", m)
	}
	if _, err := os.Stat(filepath.Join(work, folder)); !os.IsNotExist(err) {
		t.Error("Japan liegt lokal noch")
	}
	if _, err := os.Stat(filepath.Join(nas, folder, "RAW", "A.RAF")); err != nil {
		t.Errorf("A fehlt auf dem NAS: %v", err)
	}
}

// jpegWithThumb baut ein JPEG, dessen EXIF ein Vorschaubild (thumb) enthält.
func jpegWithThumb(thumb []byte) []byte {
	bo := binary.LittleEndian
	var t bytes.Buffer
	entry := func(tag, typ uint16, count, val uint32) {
		binary.Write(&t, bo, tag)
		binary.Write(&t, bo, typ)
		binary.Write(&t, bo, count)
		binary.Write(&t, bo, val)
	}
	ifd1 := uint32(8 + 2 + 12 + 4) // nach IFD0 mit einem Eintrag
	t.WriteString("II")
	binary.Write(&t, bo, uint16(42))
	binary.Write(&t, bo, uint32(8))
	binary.Write(&t, bo, uint16(1))
	entry(0x0112, 3, 1, 1) // Orientation: normal
	binary.Write(&t, bo, ifd1)
	binary.Write(&t, bo, uint16(2))
	entry(0x0201, 4, 1, ifd1+2+2*12+4) // Offset des Vorschaubilds
	entry(0x0202, 4, 1, uint32(len(thumb)))
	binary.Write(&t, bo, uint32(0))
	t.Write(thumb)
	var j bytes.Buffer
	j.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	binary.Write(&j, binary.BigEndian, uint16(2+6+t.Len()))
	j.WriteString("Exif\x00\x00")
	j.Write(t.Bytes())
	j.Write([]byte{0xFF, 0xD9})
	return j.Bytes()
}
