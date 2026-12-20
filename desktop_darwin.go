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

// macOS part of desktop mode (see run_desktop.go). It is only built on
// a Mac (Wails needs cgo and WebKit) – by build-mac.sh, as rawflow.app.

// desktopHost: WebKit loads the page from here (wails://wails/).
const desktopHost = "wails"

// version is set by build-mac.sh (-ldflags -X main.version=…) from winres/winres.json.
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
	// Without a menu, neither ⌘Q nor copy and paste (⌘C, ⌘V) in text fields work on the Mac.
	o.Menu = menu.NewMenuFromItems(menu.AppMenu(), menu.EditMenu(), menu.WindowMenu())
}

// fatal shows the error as a message – as an app without a terminal, nothing would happen otherwise.
func fatal(msg string) {
	log.Print(msg)
	// The text is passed as an argument, not into the script: that way quotes in it don't break anything.
	_ = exec.Command("osascript",
		"-e", "on run argv",
		"-e", `display alert "rawflow" message (item 1 of argv) as critical`,
		"-e", "end run", msg).Run()
	os.Exit(1)
}

// confirm asks yes/no; Enter picks No. Unlike on Windows, on the Mac
// there is only "OK" without custom buttons.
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

// macAppearance: window frame light, dark or like macOS.
func macAppearance(theme string) mac.AppearanceType {
	switch theme {
	case "dark":
		return mac.NSAppearanceNameDarkAqua
	case "light":
		return mac.NSAppearanceNameAqua
	}
	return mac.DefaultAppearance
}

// setFrameTheme: on the Mac, Wails can only set the frame at startup –
// after a change in the settings it matches from the next launch on.
func setFrameTheme(context.Context, string) {}

// systemDark: is macOS set to "Dark"? (With "Light" the key doesn't exist.)
func systemDark() bool {
	out, err := exec.Command("defaults", "read", "-g", "AppleInterfaceStyle").Output()
	return err == nil && strings.TrimSpace(string(out)) == "Dark"
}
