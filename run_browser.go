//go:build !((windows || darwin) && production)

package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"

	"github.com/quendo05/rawflow/internal/web"
)

// Browser mode: everything except the release builds for Windows and macOS (so `go run .` too).

func setupLog(string) {} // output goes to the console window

func fatal(msg string) { log.Fatal(msg) }

func run(a app) {
	// Bind to 127.0.0.1 only: that way the app can't be reached from outside (network).
	ln, err := net.Listen("tcp", a.addr)
	if err != nil {
		log.Fatal(err)
	}
	url := fmt.Sprintf("http://%s/", ln.Addr())
	fmt.Println("rawflow läuft auf", url, "– Fenster schließen zum Beenden")

	if !a.noBrowser {
		openBrowser(url)
	}
	log.Fatal(http.Serve(ln, web.New(a.store, a.hist, a.proto, web.Options{})))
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
