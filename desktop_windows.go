//go:build windows && production

package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/options"
	winopts "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/quendo05/rawflow/internal/config"
)

// Windows-Teil des Desktop-Modus (siehe run_desktop.go).

// desktopHost: Von hier lädt WebView2 die Seite (http://wails.localhost/).
const desktopHost = "wails.localhost"

func platformOptions(o *options.App, a app, theme string) {
	o.Windows = &winopts.Options{
		// Sonst legt WebView2 %APPDATA%\<Name der Exe> an – je Dateiname ein neuer Ordner.
		WebviewUserDataPath: filepath.Join(config.CacheDir(a.cfgPath), "WebView2"),
		Theme:               winTheme(theme), // Titelleiste wie die Seite
	}
}

// fatal zeigt den Fehler als Meldung – ohne Konsole passierte beim Doppelklick sonst einfach nichts.
func fatal(msg string) {
	log.Print(msg)
	text, _ := windows.UTF16PtrFromString(msg)
	title, _ := windows.UTF16PtrFromString("rawflow")
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	os.Exit(1)
}

// confirm fragt Ja/Nein; Enter wählt Nein. Windows beschriftet die Knöpfe selbst.
func confirm(ctx context.Context, title, message string) bool {
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		DefaultButton: "No", // Enter bricht nichts ab
	})
	return err == nil && answer == "Yes"
}

// winTheme übersetzt die Einstellung (config.Theme) für die Titelleiste.
func winTheme(theme string) winopts.Theme {
	switch theme {
	case "dark":
		return winopts.Dark
	case "light":
		return winopts.Light
	}
	return winopts.SystemDefault
}

// setFrameTheme stellt die Titelleiste um.
func setFrameTheme(ctx context.Context, theme string) {
	switch winTheme(theme) {
	case winopts.Dark:
		runtime.WindowSetDarkTheme(ctx)
	case winopts.Light:
		runtime.WindowSetLightTheme(ctx)
	default:
		runtime.WindowSetSystemDefaultTheme(ctx)
	}
}

// systemDark: Ist Windows auf dunkle Apps gestellt?
func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}
