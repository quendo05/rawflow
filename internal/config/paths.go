package config

import (
	"os"
	"path/filepath"
	"strings"
)

// AppDir heißt der Ordner von rawflow im Benutzerordner.
const AppDir = "rawflow"

// DefaultPath liefert, wo die Config liegt – und mit ihr Historie und
// Sync-Protokoll. Wie bei anderen Programmen im Benutzerordner:
// %APPDATA%\rawflow, unter macOS ~/Library/Application Support/rawflow. Die
// Exe kann dann irgendwo liegen, etwa im Download-Ordner, ohne ihn vollzumüllen.
//
// Portabel: Liegt neben der Exe schon eine Config (so lief rawflow bis 0.7,
// oder es läuft vom USB-Stick), bleibt alles dort – nichts zieht von selbst um.
func DefaultPath() string {
	exe, _ := os.Executable()
	conf, _ := os.UserConfigDir()
	return defaultPath(exe, conf)
}

// defaultPath ist DefaultPath mit festen Ordnern für den Test; "" = unbekannt.
func defaultPath(exe, userConfig string) string {
	if exe != "" {
		if p := filepath.Join(filepath.Dir(exe), FileName); exists(p) {
			return p
		}
	}
	if userConfig != "" {
		return filepath.Join(userConfig, AppDir, FileName)
	}
	if exe != "" {
		return filepath.Join(filepath.Dir(exe), FileName)
	}
	return FileName
}

// CacheDir liefert den Ordner für Log und Browser-Cache der Desktop-App. Liegt
// die Config im Benutzerordner, ist das der Cache-Ordner (%LOCALAPPDATA%\rawflow,
// ~/Library/Caches/rawflow) – sonst (portabel, -config) der Ordner der Config.
func CacheDir(cfgPath string) string {
	conf, _ := os.UserConfigDir()
	cache, _ := os.UserCacheDir()
	return cacheDir(cfgPath, conf, cache)
}

func cacheDir(cfgPath, userConfig, userCache string) string {
	dir := filepath.Dir(cfgPath)
	if userConfig != "" && userCache != "" && strings.EqualFold(filepath.Clean(dir), filepath.Join(userConfig, AppDir)) {
		return filepath.Join(userCache, AppDir)
	}
	return dir
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// ExpandHome ersetzt ein führendes ~ durch den Benutzerordner, wie es das
// Terminal tut: "~/Desktop/DCIM" → "/Users/name/Desktop/DCIM". Unter Windows
// geht auch ~\. Andere Pfade, auch "~name/…", bleiben, wie sie sind.
func ExpandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, "~"+string(filepath.Separator)) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p // dann meldet die Prüfung danach den Pfad, wie er dasteht
	}
	return filepath.Join(home, p[1:])
}
