package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quendo05/rawflow/internal/config"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	store, err := config.Load(filepath.Join(t.TempDir(), config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return New(store)
}

// httptest.NewRecorder spielt den Browser: kein echter Port, kein Netzwerk.
func TestRequests(t *testing.T) {
	h := newTestServer(t)
	cases := []struct {
		name, method, url, body string
		code                    int
		errPart                 string // erwarteter Teil der Fehlermeldung
	}{
		{"kaputtes JSON", "POST", "/api/scan", "{kaputt", http.StatusBadRequest, "Ungültige Anfrage"},
		{"leerer Body ist ok", "POST", "/api/scan", "", http.StatusBadRequest, "Quelle nicht gefunden"},
		{"Import ohne Scan", "POST", "/api/import", "{}", http.StatusBadRequest, "Erst scannen"},
		// Vorschaubilder gibt es nur per Scan-Nummer, nie per Pfad.
		{"Vorschau ohne Scan", "GET", "/api/thumb?scan=1&i=0", "", http.StatusNotFound, ""},
		{"Vorschau per Pfad", "GET", "/api/thumb?path=C:/Windows/win.ini", "", http.StatusNotFound, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(c.method, c.url, strings.NewReader(c.body)))
			if rec.Code != c.code {
				t.Fatalf("Status %d, erwartet %d (%s)", rec.Code, c.code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), c.errPart) {
				t.Errorf("Antwort %q enthält nicht %q", rec.Body, c.errPart)
			}
		})
	}
}
