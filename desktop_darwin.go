//go:build darwin && production

package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"os/exec"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/quendo05/rawflow/internal/i18n"
)

// macOS-Teil des Desktop-Modus (siehe run_desktop.go). Gebaut wird er nur auf
// einem Mac (Wails braucht cgo und WebKit) – von build-mac.sh, als rawflow.app.

// desktopHost: Von hier lädt WebKit die Seite (wails://wails/).
const desktopHost = "wails"

// version setzt build-mac.sh (-ldflags -X main.version=…) aus winres/winres.json.
var version = "dev"

//go:embed winres/icon.png
var icon []byte

func platformOptions(o *options.App, a app, theme string) {
	o.Mac = &mac.Options{
		TitleBar:   mac.TitleBarDefault(),
		Appearance: macAppearance(theme),
		About: &mac.AboutInfo{
			Title:   "rawflow " + version,
			Message: i18n.T("Fotos von der Karte importieren, aufs NAS sichern, lokal Platz schaffen."),
			Icon:    icon,
		},
	}
	// Ohne Menü gehen auf dem Mac weder ⌘Q noch Kopieren und Einfügen (⌘C, ⌘V) in Textfeldern.
	o.Menu = menu.NewMenuFromItems(menu.AppMenu(), menu.EditMenu(), menu.WindowMenu())
}

// fatal zeigt den Fehler als Meldung – als App ohne Terminal passierte sonst einfach nichts.
func fatal(msg string) {
	log.Print(msg)
	// Der Text geht als Argument hinein, nicht ins Skript: Anführungszeichen darin stören so nicht.
	_ = exec.Command("osascript",
		"-e", "on run argv",
		"-e", `display alert "rawflow" message (item 1 of argv) as critical`,
		"-e", "end run", msg).Run()
	os.Exit(1)
}

// confirm fragt Ja/Nein; Enter wählt Nein. Anders als unter Windows gibt es auf
// dem Mac ohne eigene Knöpfe nur "OK".
func confirm(ctx context.Context, title, message string) bool {
	yes, no := i18n.T("Ja"), i18n.T("Nein")
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		Buttons:       []string{no, yes},
		DefaultButton: no,
	})
	return err == nil && answer == yes
}

// macAppearance: Fensterrahmen hell, dunkel oder wie macOS.
func macAppearance(theme string) mac.AppearanceType {
	switch theme {
	case "dark":
		return mac.NSAppearanceNameDarkAqua
	case "light":
		return mac.NSAppearanceNameAqua
	}
	return mac.DefaultAppearance
}

// setFrameTheme: Wails kann den Rahmen auf dem Mac nur beim Start einstellen –
// nach einer Änderung in den Einstellungen passt er ab dem nächsten Start.
func setFrameTheme(context.Context, string) {}

// systemDark: Ist macOS auf "Dunkel" gestellt? (Bei "Hell" gibt es den Schlüssel nicht.)
func systemDark() bool {
	out, err := exec.Command("defaults", "read", "-g", "AppleInterfaceStyle").Output()
	return err == nil && strings.TrimSpace(string(out)) == "Dark"
}
