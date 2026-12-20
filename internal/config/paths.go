package config

import (
	"os"
	"path/filepath"
	"strings"
)

// AppDir is the name of rawflow's folder in the user folder.
const AppDir = "rawflow"

// DefaultPath returns where the config lives – and with it the history and
// sync log. Like other programs, in the user folder:
// %APPDATA%\rawflow, on macOS ~/Library/Application Support/rawflow. The
// exe can then live anywhere, say in the Downloads folder, without cluttering it.
//
// Portable: if there already is a config next to the exe (that's how rawflow ran up to 0.7,
// or it runs from a USB stick), everything stays there – nothing moves on its own.
func DefaultPath() string {
	exe, _ := os.Executable()
	conf, _ := os.UserConfigDir()
	return defaultPath(exe, conf)
}

// defaultPath is DefaultPath with fixed folders for the test; "" = unknown.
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

// CacheDir returns the folder for the desktop app's log and browser cache. If
// the config is in the user folder, that's the cache folder (%LOCALAPPDATA%\rawflow,
// ~/Library/Caches/rawflow) – otherwise (portable, -config) the config's folder.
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

// ExpandHome replaces a leading ~ with the user folder, as the
// terminal does: "~/Desktop/DCIM" → "/Users/name/Desktop/DCIM". On Windows
// ~\ works too. Other paths, including "~name/…", stay as they are.
func ExpandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, "~"+string(filepath.Separator)) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p // then the check after this reports the path as written
	}
	return filepath.Join(home, p[1:])
}
