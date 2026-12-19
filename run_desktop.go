//go:build (windows || darwin) && production

package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/quendo05/rawflow/internal/config"
	"github.com/quendo05/rawflow/internal/i18n"
	"github.com/quendo05/rawflow/internal/web"
)

// Desktop-Modus: die Release-Builds für Windows und macOS (-tags production). Die
// Oberfläche läuft in einem eigenen Fenster (WebView2 bzw. WebKit); Wails reicht
// ihre Anfragen direkt an den Server weiter – ohne Port und ohne Browser. Was nur
// ein System betrifft, steht in desktop_windows.go und desktop_darwin.go.

// logFile liegt im Cache-Ordner (config.CacheDir). Ohne Konsole landen dort die Warnungen.
const logFile = "rawflow.log"

func setupLog(cfgPath string) {
	dir := config.CacheDir(cfgPath)
	_ = os.MkdirAll(dir, 0o755) // klappt es nicht, scheitert gleich OpenFile – dann ohne Log
	path := filepath.Join(dir, logFile)
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		_ = os.Truncate(path, 0) // nicht endlos wachsen lassen
	}
	// Anhängen statt neu anlegen: Eine zweite Instanz, die sich gleich wieder
	// beendet, soll das Log der ersten nicht leeren.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return // dann eben ohne Log
	}
	log.SetOutput(f) // bleibt offen, solange rawflow läuft
	// Ein Absturz (panic) in irgendeiner Goroutine landet auch hier – ohne Konsole
	// wäre er sonst spurlos weg.
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// wailsLog leitet die Meldungen von Wails (WebView2, Anfragen) ins selbe Log.
type wailsLog struct{}

var _ logger.Logger = wailsLog{}

func (wailsLog) Print(m string)   { log.Print("[wails] " + m) }
func (wailsLog) Trace(m string)   {}
func (wailsLog) Debug(m string)   {}
func (wailsLog) Info(m string)    { log.Print("[wails] " + m) }
func (wailsLog) Warning(m string) { log.Print("[wails] Warnung: " + m) }
func (wailsLog) Error(m string)   { log.Print("[wails] Fehler: " + m) }
func (wailsLog) Fatal(m string)   { fatal("Wails: " + m) }

// recovering fängt einen panic in einer Anfrage ab, wie es net/http im
// Browser-Modus tut. Wails ruft den Handler ohne diesen Schutz auf – eine
// kaputte Datei auf der Karte würde sonst das ganze Fenster beenden.
func recovering(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Printf("panic bei %s: %v\n%s", r.URL.Path, v, debug.Stack())
				msg, _ := json.Marshal(map[string]string{"error": i18n.T("interner Fehler – Details in rawflow.log")})
				http.Error(w, string(msg), http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type desktop struct {
	srv      *web.Server
	ctx      atomic.Pointer[context.Context] // aus OnStartup; vorher nil
	asking   atomic.Bool                     // die Frage "Trotzdem schließen?" ist offen
	closing  atomic.Bool                     // "Ja" geklickt, es wird gleich geschlossen
	quitting atomic.Bool                     // jetzt wirklich schließen
}

func run(a app) {
	d := &desktop{}
	d.srv = web.New(a.store, a.hist, a.proto, web.Options{PickFolder: d.pickFolder, AllowHost: desktopHost, SetTheme: d.setTheme})
	theme := a.store.Get().Theme
	o := &options.App{
		Title:            "rawflow",
		Width:            1200,
		Height:           860,
		MinWidth:         760,
		MinHeight:        560,
		AssetServer:      &assetserver.Options{Handler: recovering(d.srv)},
		Logger:           wailsLog{},
		BackgroundColour: background(theme),
		OnStartup:        func(ctx context.Context) { d.ctx.Store(&ctx) },
		OnBeforeClose:    d.beforeClose,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "rawflow-6f0c1d2e-desktop",
			OnSecondInstanceLaunch: d.secondInstance,
		},
		DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true}, // reingezogene Datei ≠ Seite verlassen
	}
	platformOptions(o, a, theme)
	if err := wails.Run(o); err != nil {
		fatal("Fenster: " + err.Error())
	}
}

// pickFolder öffnet den Ordner-Dialog (für POST /api/pick-folder; läuft in
// dessen Goroutine, nie auf dem UI-Thread – sonst hinge der Dialog).
func (d *desktop) pickFolder(title, start string) (string, error) {
	ctx := d.ctx.Load()
	if ctx == nil {
		return "", i18n.Error("das Fenster ist noch nicht bereit")
	}
	return runtime.OpenDirectoryDialog(*ctx, runtime.OpenDialogOptions{Title: title, DefaultDirectory: start})
}

// secondInstance: rawflow wurde nochmal gestartet – das offene Fenster nach vorn
// holen (WindowShow holt es auch aus der Taskleiste, ein maximiertes bleibt maximiert).
func (d *desktop) secondInstance(options.SecondInstanceData) {
	if ctx := d.ctx.Load(); ctx != nil {
		runtime.WindowShow(*ctx)
	}
}

// beforeClose läuft unter Windows auf dem UI-Thread und darf nicht warten, auf
// dem Mac in einer eigenen Goroutine je Schließen-Versuch. Läuft etwas, wird
// gefragt; bei "Ja" wird abgebrochen und im Hintergrund bis zu closeWait gewartet,
// dann geschlossen – auch wenn noch etwas läuft (Kopien landen erst als .part und
// werden dann umbenannt; Lokal-Freigeben speichert vor dem Löschen).
func (d *desktop) beforeClose(ctx context.Context) (prevent bool) {
	if d.quitting.Load() {
		return false
	}
	if d.closing.Load() {
		return true // schon bestätigt – das Warten läuft
	}
	busy := d.srv.Busy()
	if busy == "" {
		return false
	}
	if !d.asking.CompareAndSwap(false, true) {
		return true // die Frage ist schon offen (Mac: ⌘Q und roter Knopf kurz hintereinander)
	}
	yes := confirm(ctx, i18n.T("rawflow beenden?"), busy+i18n.T(".\n\nTrotzdem schließen? Der Vorgang wird abgebrochen."))
	d.asking.Store(false)
	if !yes {
		return true
	}
	d.closing.Store(true)
	d.srv.CancelAll()
	go func() {
		for end := time.Now().Add(closeWait); d.srv.Busy() != "" && time.Now().Before(end); {
			time.Sleep(100 * time.Millisecond)
		}
		d.quitting.Store(true)
		runtime.Quit(ctx) // ruft beforeClose nochmal – dann mit quitting
	}()
	return true
}

const closeWait = 10 * time.Second

// setTheme stellt Fensterrahmen und Fensterfarbe auf die gespeicherten Farben um.
func (d *desktop) setTheme(theme string) {
	ctx := d.ctx.Load()
	if ctx == nil {
		return
	}
	setFrameTheme(*ctx, theme)
	bg := background(theme) // sonst blitzt beim Vergrößern bis zum Neustart die alte Farbe auf
	runtime.WindowSetBackgroundColour(*ctx, bg.R, bg.G, bg.B, bg.A)
}

// background: Fensterfarbe vor dem ersten Bild, passend zur Einstellung oder
// zum hellen/dunklen Design des Systems (wie --bg) – kein weißes Aufblitzen.
func background(theme string) *options.RGBA {
	if theme == "dark" || theme != "light" && systemDark() { // sonst "System"
		return options.NewRGB(0x18, 0x18, 0x1a) // --bg dunkel
	}
	return options.NewRGB(0xf5, 0xf5, 0xf3) // --bg hell
}
