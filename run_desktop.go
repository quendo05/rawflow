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

// Desktop mode: the release builds for Windows and macOS (-tags production). The
// UI runs in its own window (WebView2 or WebKit); Wails passes
// its requests straight to the server – no port and no browser. Whatever only
// concerns one system is in desktop_windows.go and desktop_darwin.go.

// logFile lives in the cache folder (config.CacheDir). Without a console, the warnings end up there.
const logFile = "rawflow.log"

func setupLog(cfgPath string) {
	dir := config.CacheDir(cfgPath)
	_ = os.MkdirAll(dir, 0o755) // if this fails, OpenFile fails right after – then no log
	path := filepath.Join(dir, logFile)
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		_ = os.Truncate(path, 0) // don't let it grow forever
	}
	// Append instead of recreating: a second instance that exits right
	// away must not clear the first one's log.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return // then just without a log
	}
	log.SetOutput(f) // stays open as long as rawflow runs
	// A crash (panic) in any goroutine ends up here too – without a console
	// it would otherwise vanish without a trace.
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// wailsLog routes the messages from Wails (WebView2, requests) into the same log.
type wailsLog struct{}

var _ logger.Logger = wailsLog{}

func (wailsLog) Print(m string)   { log.Print("[wails] " + m) }
func (wailsLog) Trace(m string)   {}
func (wailsLog) Debug(m string)   {}
func (wailsLog) Info(m string)    { log.Print("[wails] " + m) }
func (wailsLog) Warning(m string) { log.Print("[wails] Warnung: " + m) }
func (wailsLog) Error(m string)   { log.Print("[wails] Fehler: " + m) }
func (wailsLog) Fatal(m string)   { fatal("Wails: " + m) }

// recovering catches a panic in a request, as net/http does in
// browser mode. Wails calls the handler without this protection – a
// broken file on the card would otherwise close the whole window.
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
	ctx      atomic.Pointer[context.Context] // from OnStartup; nil before that
	asking   atomic.Bool                     // the "Close anyway?" question is open
	closing  atomic.Bool                     // "Yes" clicked, closing shortly
	quitting atomic.Bool                     // really close now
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
		DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true}, // dropped-in file ≠ leaving the page
	}
	platformOptions(o, a, theme)
	if err := wails.Run(o); err != nil {
		fatal("Fenster: " + err.Error())
	}
}

// pickFolder opens the folder dialog (for POST /api/pick-folder; runs in
// its goroutine, never on the UI thread – otherwise the dialog would hang).
func (d *desktop) pickFolder(title, start string) (string, error) {
	ctx := d.ctx.Load()
	if ctx == nil {
		return "", i18n.Error("das Fenster ist noch nicht bereit")
	}
	return runtime.OpenDirectoryDialog(*ctx, runtime.OpenDialogOptions{Title: title, DefaultDirectory: start})
}

// secondInstance: rawflow was started again – bring the open window to the
// front (WindowShow also restores it from the taskbar, a maximized one stays maximized).
func (d *desktop) secondInstance(options.SecondInstanceData) {
	if ctx := d.ctx.Load(); ctx != nil {
		runtime.WindowShow(*ctx)
	}
}

// beforeClose runs on the UI thread on Windows and must not wait; on
// the Mac it runs in its own goroutine per close attempt. If something is running, it
// asks; on "Yes" it cancels and waits in the background for up to closeWait,
// then closes – even if something is still running (copies land as .part first and
// are then renamed; freeing local space saves before deleting).
func (d *desktop) beforeClose(ctx context.Context) (prevent bool) {
	if d.quitting.Load() {
		return false
	}
	if d.closing.Load() {
		return true // already confirmed – the wait is running
	}
	busy := d.srv.Busy()
	if busy == "" {
		return false
	}
	if !d.asking.CompareAndSwap(false, true) {
		return true // the question is already open (Mac: ⌘Q and the red button in quick succession)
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
		runtime.Quit(ctx) // calls beforeClose again – this time with quitting
	}()
	return true
}

const closeWait = 10 * time.Second

// setTheme switches the window frame and window color to the saved colors.
func (d *desktop) setTheme(theme string) {
	ctx := d.ctx.Load()
	if ctx == nil {
		return
	}
	setFrameTheme(*ctx, theme)
	bg := background(theme) // otherwise the old color flashes when resizing until the next restart
	runtime.WindowSetBackgroundColour(*ctx, bg.R, bg.G, bg.B, bg.A)
}

// background: window color before the first frame, matching the setting or
// the system's light/dark mode (like --bg) – no white flash.
func background(theme string) *options.RGBA {
	if theme == "dark" || theme != "light" && systemDark() { // otherwise "System"
		return options.NewRGB(0x18, 0x18, 0x1a) // --bg dark
	}
	return options.NewRGB(0xf5, 0xf5, 0xf3) // --bg light
}
