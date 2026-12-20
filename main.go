// rawflow imports photos from the SD card into a clean folder structure.
// Startup: on Windows and macOS (release build with -tags production) as its own
// window, otherwise as a web server on localhost, and the browser opens (run_browser.go).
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

// app is what both startup modes need: loaded data and startup options.
type app struct {
	cfgPath   string // log and browser cache are based on it (config.CacheDir)
	store     *config.Store
	hist      *importer.History
	proto     *archive.Protocol
	addr      string // browser mode only
	noBrowser bool   // browser mode only
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "Adresse (Port 0 = freien Port wählen)")
	cfgPath := flag.String("config", config.DefaultPath(), "Pfad zur Konfigurationsdatei")
	noBrowser := flag.Bool("no-browser", false, "Browser nicht automatisch öffnen")
	// On the first launch of a downloaded app, macOS sometimes appends -psn_0_…;
	// the flag package doesn't know it and would exit rawflow right away.
	os.Args = slices.DeleteFunc(os.Args, func(a string) bool { return strings.HasPrefix(a, "-psn_") })
	flag.Parse()
	setupLog(*cfgPath) // first thing: the warnings while loading should end up in the log
	// The log says which config applies: otherwise an exe in a new location starts
	// with empty settings for no apparent reason (see config.DefaultPath).
	log.Printf("rawflow startet, Einstellungen: %s", *cfgPath)
	// On first launch the folder in the user folder doesn't exist yet.
	if err := os.MkdirAll(filepath.Dir(*cfgPath), 0o755); err != nil {
		log.Printf("Warnung: Ordner für die Einstellungen: %v", err) // saving then reports it in more detail
	}

	store, err := config.Load(*cfgPath)
	if err != nil {
		fatal(fmt.Sprintf("Konfiguration %s: %v", *cfgPath, err))
	}
	i18n.Set(i18n.Resolve(store.Get().Language, "")) // until the first request knows it more precisely

	// History and sync log always live next to the config (see config.DefaultPath).
	hist, err := importer.LoadHistory(filepath.Join(filepath.Dir(*cfgPath), importer.HistoryFile))
	if err != nil {
		log.Printf("Warnung: %v", err) // keeps running anyway, just without the old history
	}
	proto, err := archive.LoadProtocol(filepath.Join(filepath.Dir(*cfgPath), archive.ProtocolFile))
	if err != nil {
		log.Printf("Warnung: %v", err) // keeps running; only newly recorded entries get moved again
	}
	// Once after the update: assign old entries to the configured working folder.
	if n, err := hist.AdoptLegacy(store.Get().WorkDir); err != nil {
		log.Printf("Warnung: Import-Historie dem Arbeitsordner zuordnen: %v", err)
	} else if n > 0 {
		log.Printf("Import-Historie: %d ältere Einträge dem Arbeitsordner zugeordnet", n)
	}

	run(app{cfgPath: *cfgPath, store: store, hist: hist, proto: proto, addr: *addr, noBrowser: *noBrowser})
}
