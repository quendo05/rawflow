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

// Windows part of desktop mode (see run_desktop.go).

// desktopHost: WebView2 loads the page from here (http://wails.localhost/).
const desktopHost = "wails.localhost"

func platformOptions(o *options.App, a app, theme string) {
	o.Windows = &winopts.Options{
		// Otherwise WebView2 creates %APPDATA%\<exe name> – a new folder per file name.
		WebviewUserDataPath: filepath.Join(config.CacheDir(a.cfgPath), "WebView2"),
		Theme:               winTheme(theme), // title bar matches the page
	}
}

// fatal shows the error as a message box – without a console, a double-click would otherwise just do nothing.
func fatal(msg string) {
	log.Print(msg)
	text, _ := windows.UTF16PtrFromString(msg)
	title, _ := windows.UTF16PtrFromString("rawflow")
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	os.Exit(1)
}

// confirm asks yes/no; Enter picks No. Windows labels the buttons itself.
func confirm(ctx context.Context, title, message string) bool {
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		DefaultButton: "No", // Enter doesn't cancel anything
	})
	return err == nil && answer == "Yes"
}

// winTheme translates the setting (config.Theme) for the title bar.
func winTheme(theme string) winopts.Theme {
	switch theme {
	case "dark":
		return winopts.Dark
	case "light":
		return winopts.Light
	}
	return winopts.SystemDefault
}

// setFrameTheme switches the title bar.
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

// systemDark: is Windows set to dark apps?
func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}
