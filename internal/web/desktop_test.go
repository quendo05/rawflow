package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/archive"
	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// call sends a request the way the UI does (local host, JSON).
func call(h http.Handler, method, url string, body any) *httptest.ResponseRecorder {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, url, bytes.NewReader(b))
	req.Host = "127.0.0.1:8080"
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newServer(t *testing.T, opts Options) *Server {
	t.Helper()
	store, err := config.Load(filepath.Join(t.TempDir(), config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return New(store, nil, nil, opts)
}

// The UI shows the "Wählen…" buttons only in the desktop app – also after
// saving, which returns the settings again.
func TestDesktopFlag(t *testing.T) {
	pick := func(string, string) (string, error) { return "", nil }
	for _, c := range []struct {
		opts Options
		want bool
	}{{Options{}, false}, {Options{PickFolder: pick}, true}} {
		s := newServer(t, c.opts)
		for _, rec := range []*httptest.ResponseRecorder{
			call(s, "GET", "/api/config", nil),
			call(s, "POST", "/api/config", map[string]string{"workDir": t.TempDir()}),
		} {
			var res struct {
				Desktop bool   `json:"desktop"`
				WorkDir string `json:"workDir"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != 200 || res.Desktop != c.want {
				t.Errorf("%d %s: desktop erwartet %v", rec.Code, rec.Body, c.want)
			}
		}
	}
}

func TestBusyAndCancelAllIdle(t *testing.T) {
	s := newServer(t, Options{})
	if b := s.Busy(); b != "" {
		t.Errorf("Busy ohne Jobs: %q", b)
	}
	s.CancelAll() // without jobs: nothing happens
}

// The folder dialog: title and start folder per field, only in the desktop app,
// one at a time. The request names only the field, never a path.
func TestPickFolder(t *testing.T) {
	work := t.TempDir()
	type got struct{ title, start string }
	calls := make(chan got, 10)
	answer, release := "", make(chan struct{})
	s := newServer(t, Options{PickFolder: func(title, start string) (string, error) {
		calls <- got{title, start}
		<-release
		return answer, nil
	}})
	call(s, "POST", "/api/config", map[string]string{"workDir": work, "source": filepath.Join(work, "fehlt")})

	pick := func(field string) *httptest.ResponseRecorder {
		return call(s, "POST", "/api/pick-folder", map[string]string{"field": field})
	}
	answer = `X:\Neu`
	close(release)
	for _, c := range []struct{ field, title, start string }{
		{"workDir", "Arbeitsordner wählen", work},
		{"source", "Standard-Quelle (SD-Karte) wählen", ""}, // doesn't exist → no start folder
		{"archiveDir", "NAS-Ordner wählen", ""},             // empty
	} {
		rec := pick(c.field)
		var res struct{ Path string }
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != 200 || res.Path != answer {
			t.Errorf("%s: %d %s", c.field, rec.Code, rec.Body)
		}
		if g := <-calls; g.title != c.title || g.start != c.start {
			t.Errorf("%s: Dialog %+v, erwartet %q ab %q", c.field, g, c.title, c.start)
		}
	}
	// Whatever is currently in the field (not saved yet) wins as the start folder.
	typed := t.TempDir()
	call(s, "POST", "/api/pick-folder", map[string]string{"field": "workDir", "start": typed})
	if g := <-calls; g.start != typed {
		t.Errorf("getippter Startordner: %q, erwartet %q", g.start, typed)
	}
	if rec := pick("C:\\Windows"); rec.Code != 400 {
		t.Errorf("unbekanntes Feld: %d", rec.Code)
	}
	if rec := call(newServer(t, Options{}), "POST", "/api/pick-folder", map[string]string{"field": "workDir"}); rec.Code != 400 {
		t.Errorf("im Browser: %d", rec.Code)
	}

	// One dialog at a time: while one is open, the answer is 409.
	block := make(chan struct{})
	s2 := newServer(t, Options{PickFolder: func(string, string) (string, error) { <-block; return "", nil }})
	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- call(s2, "POST", "/api/pick-folder", map[string]string{"field": "workDir"}) }()
	for s2.pickMu.TryLock() { // wait until the first dialog is open
		s2.pickMu.Unlock()
		time.Sleep(time.Millisecond)
	}
	if rec := call(s2, "POST", "/api/pick-folder", map[string]string{"field": "workDir"}); rec.Code != 409 {
		t.Errorf("zweiter Dialog: %d, erwartet 409", rec.Code)
	}
	close(block)
	if rec := <-first; rec.Code != 200 || !strings.Contains(rec.Body.String(), `"path":""`) {
		t.Errorf("abgebrochen: %d %s", rec.Code, rec.Body)
	}
}

// In the desktop app the page comes from "wails.localhost" – allowed only there.
func TestAllowHost(t *testing.T) {
	desk, browser := newServer(t, Options{AllowHost: "wails.localhost"}), newServer(t, Options{})
	for _, c := range []struct {
		h            http.Handler
		host, origin string
		code         int
	}{
		{desk, "wails.localhost", "", 200},
		{desk, "WAILS.localhost:80", "http://wails.localhost", 200},
		{desk, "127.0.0.1:8080", "", 200}, // localhost stays allowed
		{desk, "wails.localhost", "https://boese.example", 403},
		{desk, "evil.wails.localhost", "", 403},
		{browser, "wails.localhost", "", 403},
		{browser, "127.0.0.1:8080", "http://wails.localhost", 403},
	} {
		req := httptest.NewRequest("GET", "/api/config", nil)
		req.Host = c.host
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		if rec.Code != c.code {
			t.Errorf("Host %q, Origin %q: %d, erwartet %d", c.host, c.origin, rec.Code, c.code)
		}
	}
}

// blockPreview replaces the comparison with one that waits until it is canceled
// or released – so we can check what happens in the meantime.
func blockPreview(t *testing.T) (release chan archive.Preview) {
	release = make(chan archive.Preview, 4)
	old := syncPreviewFunc
	syncPreviewFunc = func(ctx context.Context, _ config.Config, _ *archive.Protocol, _ *archive.Progress) (archive.Preview, error) {
		select {
		case p := <-release:
			return p, nil
		case <-ctx.Done():
			return archive.Preview{}, ctx.Err()
		}
	}
	t.Cleanup(func() { syncPreviewFunc = old })
	return release
}

func waitDone(t *testing.T, j *previewJob) previewStatus {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if st := j.status(); st.syncPreview != nil {
			return st
		}
	}
	t.Fatal("Vorschau wird nicht fertig")
	return previewStatus{}
}

// A new preview cancels the old one; only the new one gets a preview
// number, and only its thumbnails are available.
func TestPreviewSuperseded(t *testing.T) {
	release := blockPreview(t)
	s := newServer(t, Options{})
	work, nas := t.TempDir(), t.TempDir()
	call(s, "POST", "/api/config", map[string]any{"workDir": work, "archiveDir": nas, "nasSync": true})

	call(s, "POST", "/api/archive/preview", struct{}{})
	s.mu.Lock()
	a := s.prev
	s.mu.Unlock()
	call(s, "POST", "/api/archive/preview", struct{}{})
	if st := waitDone(t, a); st.Error != "Abgebrochen." || st.PreviewID != 0 {
		t.Errorf("alte Vorschau: %+v", st.syncPreview)
	}
	release <- archive.Preview{Delete: []archive.DeleteFile{{Path: "x.RAF"}}}
	s.mu.Lock()
	b := s.prev
	s.mu.Unlock()
	st := waitDone(t, b)
	if st.Error != "" || st.PreviewID == 0 || st.Job <= a.id {
		t.Fatalf("neue Vorschau: %+v (Job %d)", st.syncPreview, st.Job)
	}
	s.mu.Lock()
	view := s.view
	s.mu.Unlock()
	if view.id != st.PreviewID || len(view.del) != 1 {
		t.Errorf("Dateilisten: Nummer %d, erwartet %d, %d Einträge", view.id, st.PreviewID, len(view.del))
	}
}

// When the desktop app closes, CancelAll also cancels a running preview.
func TestCancelAllStopsPreview(t *testing.T) {
	blockPreview(t)
	s := newServer(t, Options{})
	call(s, "POST", "/api/config", map[string]any{"workDir": t.TempDir(), "archiveDir": t.TempDir(), "nasSync": true})
	call(s, "POST", "/api/archive/preview", struct{}{})
	s.mu.Lock()
	j := s.prev
	s.mu.Unlock()
	s.CancelAll()
	if st := waitDone(t, j); st.Error != "Abgebrochen." {
		t.Errorf("nach CancelAll: %+v", st.syncPreview)
	}
}

// If the old preview still finishes despite being canceled (file access can't
// be interrupted), its file lists must not replace those of the new one.
func TestPreviewLateResultIgnored(t *testing.T) {
	results := []chan archive.Preview{make(chan archive.Preview, 1), make(chan archive.Preview, 1)}
	var n atomic.Int32
	started := make(chan struct{}, 2)
	old := syncPreviewFunc
	syncPreviewFunc = func(context.Context, config.Config, *archive.Protocol, *archive.Progress) (archive.Preview, error) {
		i := n.Add(1) - 1
		started <- struct{}{}
		return <-results[i], nil // deliberately ignores ctx
	}
	t.Cleanup(func() { syncPreviewFunc = old })
	s := newServer(t, Options{})
	call(s, "POST", "/api/config", map[string]any{"workDir": t.TempDir(), "archiveDir": t.TempDir(), "nasSync": true})

	call(s, "POST", "/api/archive/preview", struct{}{})
	s.mu.Lock()
	a := s.prev
	s.mu.Unlock()
	<-started // otherwise the second preview might take the result of the first
	call(s, "POST", "/api/archive/preview", struct{}{})
	results[0] <- archive.Preview{Delete: []archive.DeleteFile{{Path: "alt.RAF"}}}
	if st := waitDone(t, a); st.PreviewID != 0 {
		t.Errorf("alte Vorschau bekam eine Nummer: %+v", st.syncPreview)
	}
	s.mu.Lock()
	del := s.view.del
	s.mu.Unlock()
	if len(del) != 0 {
		t.Errorf("Dateilisten der alten Vorschau übernommen: %+v", del)
	}
	results[1] <- archive.Preview{}
	s.mu.Lock()
	b := s.prev
	s.mu.Unlock()
	waitDone(t, b) // only then restore the real comparison (Cleanup)
}

// The desktop app's title bar follows the saved colors – after every save,
// but not when saving fails.
func TestSetThemeOnSave(t *testing.T) {
	var got []string
	s := newServer(t, Options{SetTheme: func(theme string) { got = append(got, theme) }})
	for _, theme := range []string{"dark", "", "light"} {
		if rec := call(s, "POST", "/api/config", map[string]any{"workDir": t.TempDir(), "theme": theme}); rec.Code != 200 {
			t.Fatalf("Speichern mit %q: %d %s", theme, rec.Code, rec.Body)
		}
	}
	work := t.TempDir() // NAS folder inside the working folder: rejected
	if rec := call(s, "POST", "/api/config", map[string]any{"workDir": work, "archiveDir": filepath.Join(work, "NAS"), "theme": "dark"}); rec.Code != 400 {
		t.Fatalf("ungültige Einstellungen: %d", rec.Code)
	}
	if want := []string{"dark", "", "light"}; !slices.Equal(got, want) {
		t.Errorf("SetTheme: %q, erwartet %q", got, want)
	}
}

// The page comes with size and colors in the <html> tag – no flash on startup.
func TestIndexCarriesLook(t *testing.T) {
	s := newServer(t, Options{})
	page := func() string {
		rec := call(s, "GET", "/", nil)
		if rec.Code != 200 {
			t.Fatalf("GET /: %d", rec.Code)
		}
		return rec.Body.String()
	}
	if p := page(); !strings.Contains(p, `<html lang="de">`) {
		t.Errorf("Standard: %q", p[:min(len(p), 80)])
	}
	if rec := call(s, "POST", "/api/config", map[string]any{"workDir": t.TempDir(), "theme": "light", "uiScale": "large"}); rec.Code != 200 {
		t.Fatalf("Speichern: %d %s", rec.Code, rec.Body)
	}
	if want := `<html lang="de" data-theme="light" style="zoom: 1.15">`; !strings.Contains(page(), want) {
		t.Errorf("fehlt %s", want)
	}
	if rec := call(s, "POST", "/api/config", map[string]any{"workDir": t.TempDir(), "theme": `"><script>`, "uiScale": "riesig"}); rec.Code != 200 {
		t.Fatalf("Speichern: %d %s", rec.Code, rec.Body)
	}
	if p := page(); !strings.Contains(p, `<html lang="de">`) {
		t.Errorf("unbekannte Werte landen im HTML: %q", p[:min(len(p), 80)])
	}
}

// "imported" tells the UI whether to warn before a new folder structure.
func TestConfigImported(t *testing.T) {
	store, err := config.Load(filepath.Join(t.TempDir(), config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	hist, err := importer.LoadHistory(filepath.Join(t.TempDir(), "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(store, hist, nil, Options{})
	imported := func() bool {
		var c struct{ Imported bool }
		if err := json.Unmarshal(call(s, "GET", "/api/config", nil).Body.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		return c.Imported
	}
	if imported() {
		t.Error("leere Historie: imported, erwartet nicht")
	}
	hist.Add(t.TempDir(), "", time.Now(), importer.Item{Name: "A.RAF", Size: 1, ModTime: time.Now()})
	if !imported() {
		t.Error("nach einem Import: nicht imported")
	}
}

// ~ becomes the home folder on save – just as you'd type it in a terminal.
func TestConfigExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)        // macOS, Linux
	t.Setenv("USERPROFILE", home) // Windows
	s := newServer(t, Options{})
	rec := call(s, "POST", "/api/config", map[string]string{"workDir": "~/Fotos", "source": "~/Desktop/DCIM", "archiveDir": "~/NAS"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Speichern: %d %s", rec.Code, rec.Body)
	}
	c := s.cfg.Get()
	for name, got := range map[string][2]string{
		"workDir":    {c.WorkDir, filepath.Join(home, "Fotos")},
		"source":     {c.Source, filepath.Join(home, "Desktop", "DCIM")},
		"archiveDir": {c.ArchiveDir, filepath.Join(home, "NAS")},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %q, want %q", name, got[0], got[1])
		}
	}
}

// If the system blocks the source folder, the scan says so instead of reporting "0 Fotos".
// Runs on macOS and Linux (chmod); Windows has no such simple lock.
func TestScanNoAccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod sperrt unter Windows keinen Ordner")
	}
	src := filepath.Join(t.TempDir(), "DCIM")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(src, 0o755) }) // otherwise TempDir can't delete it
	if _, err := os.ReadDir(src); err == nil {
		t.Skip("Ordner trotz chmod 0 lesbar (root?)")
	}
	s := newServer(t, Options{})
	rec := call(s, "POST", "/api/scan", map[string]string{"source": src})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Kein Zugriff auf") {
		t.Fatalf("Scan: %d %s", rec.Code, rec.Body)
	}
}
