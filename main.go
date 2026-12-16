// rawflow importiert Fotos von der SD-Karte in eine saubere Ordnerstruktur.
// Start: unter Windows (Release-Build mit -tags production) als eigenes Fenster,
// sonst als Webserver auf localhost, und der Browser öffnet sich (run_browser.go).
package main

import (
	"flag"
	"fmt"
	"log"
	"path/filepath"

	"github.com/quendo05/rawflow/internal/archive"
	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
)

// app ist, was beide Startarten brauchen: geladene Daten und Startoptionen.
type app struct {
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
	flag.Parse()
	setupLog(*cfgPath) // als Erstes: Die Warnungen beim Laden sollen im Log landen

	store, err := config.Load(*cfgPath)
	if err != nil {
		fatal(fmt.Sprintf("Konfiguration %s: %v", *cfgPath, err))
	}

	// Die Import-Historie liegt immer neben der Config – zieht die Config um
	// (z. B. später nach %APPDATA%), zieht die Historie automatisch mit.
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

	run(app{store: store, hist: hist, proto: proto, addr: *addr, noBrowser: *noBrowser})
}
