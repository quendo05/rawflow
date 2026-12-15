// rawflow importiert Fotos von der SD-Karte in eine saubere Ordnerstruktur.
// Start: Webserver auf localhost, Browser öffnet sich automatisch.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/quendo05/rawflow/internal/archive"
	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/importer"
	"github.com/quendo05/rawflow/internal/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "Adresse (Port 0 = freien Port wählen)")
	cfgPath := flag.String("config", config.DefaultPath(), "Pfad zur Konfigurationsdatei")
	noBrowser := flag.Bool("no-browser", false, "Browser nicht automatisch öffnen")
	flag.Parse()

	store, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("Konfiguration %s: %v", *cfgPath, err)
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

	// Nur an 127.0.0.1 binden: die App ist so von außen (Netzwerk) nicht erreichbar.
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	url := fmt.Sprintf("http://%s/", ln.Addr())
	fmt.Println("rawflow läuft auf", url, "– Fenster schließen zum Beenden")

	if !*noBrowser {
		openBrowser(url)
	}
	log.Fatal(http.Serve(ln, web.New(store, hist, proto)))
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
