// rawflow importiert Fotos von der SD-Karte in eine saubere Ordnerstruktur.
// Start: unter Windows und macOS (Release-Build mit -tags production) als eigenes
// Fenster, sonst als Webserver auf localhost, und der Browser öffnet sich (run_browser.go).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quendo05/rawflow/internal/archive"
	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/importer"
)

// app ist, was beide Startarten brauchen: geladene Daten und Startoptionen.
type app struct {
	cfgPath   string // Log und Browser-Cache richten sich danach (config.CacheDir)
	store     *config.Store
	hist      *importer.History
	proto     *archive.Protocol
	addr      string // nur Browser-Modus
	noBrowser bool   // nur Browser-Modus
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "Adresse (Port 0 = freien Port wählen)")
	cfgPath := flag.String("config", config.DefaultPath(), "Pfad zur Konfigurationsdatei")
	noBrowser := flag.Bool("no-browser", false, "Browser nicht automatisch öffnen")
	// Beim ersten Start einer heruntergeladenen App hängt macOS manchmal -psn_0_…
	// an. flag kennt das nicht und würde rawflow sofort beenden.
	os.Args = slices.DeleteFunc(os.Args, func(a string) bool { return strings.HasPrefix(a, "-psn_") })
	flag.Parse()
	setupLog(*cfgPath) // als Erstes: Die Warnungen beim Laden sollen im Log landen
	// Welche Config gilt, steht im Log: Eine Exe an neuem Ort startet sonst
	// scheinbar grundlos mit leeren Einstellungen (siehe config.DefaultPath).
	log.Printf("rawflow startet, Einstellungen: %s", *cfgPath)
	// Beim ersten Start gibt es den Ordner im Benutzerordner noch nicht.
	if err := os.MkdirAll(filepath.Dir(*cfgPath), 0o755); err != nil {
		log.Printf("Warnung: Ordner für die Einstellungen: %v", err) // Speichern meldet es dann genauer
	}

	store, err := config.Load(*cfgPath)
	if err != nil {
		fatal(fmt.Sprintf("Konfiguration %s: %v", *cfgPath, err))
	}
	i18n.Set(i18n.Resolve(store.Get().Language, "")) // bis die erste Anfrage sie genauer kennt

	// Historie und Sync-Protokoll liegen immer neben der Config (siehe config.DefaultPath).
	hist, err := importer.LoadHistory(filepath.Join(filepath.Dir(*cfgPath), importer.HistoryFile))
	if err != nil {
		log.Printf("Warnung: %v", err) // läuft trotzdem weiter, nur ohne die alte Historie
	}
	proto, err := archive.LoadProtocol(filepath.Join(filepath.Dir(*cfgPath), archive.ProtocolFile))
	if err != nil {
		log.Printf("Warnung: %v", err) // läuft weiter; verschoben wird erst wieder, was neu eingetragen ist
	}
	// Einmalig nach dem Update: alte Einträge dem eingestellten Arbeitsordner zuordnen.
	if n, err := hist.AdoptLegacy(store.Get().WorkDir); err != nil {
		log.Printf("Warnung: Import-Historie dem Arbeitsordner zuordnen: %v", err)
	} else if n > 0 {
		log.Printf("Import-Historie: %d ältere Einträge dem Arbeitsordner zugeordnet", n)
	}

	run(app{cfgPath: *cfgPath, store: store, hist: hist, proto: proto, addr: *addr, noBrowser: *noBrowser})
}
