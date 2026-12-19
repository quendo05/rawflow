package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultPath(t *testing.T) {
	base := t.TempDir()
	exeDir, conf := filepath.Join(base, "Downloads"), filepath.Join(base, "AppData")
	if err := os.Mkdir(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(exeDir, "rawflow.exe")
	inAppData := filepath.Join(conf, AppDir, FileName)
	if got := defaultPath(exe, conf); got != inAppData {
		t.Errorf("ohne Config neben der Exe: %s, erwartet %s", got, inAppData)
	}
	// Portabel: Eine vorhandene Config neben der Exe gewinnt.
	portable := filepath.Join(exeDir, FileName)
	if err := os.WriteFile(portable, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := defaultPath(exe, conf); got != portable {
		t.Errorf("portabel: %s, erwartet %s", got, portable)
	}
	if got := defaultPath(filepath.Join(base, "sonstwo", "rawflow.exe"), ""); got != filepath.Join(base, "sonstwo", FileName) {
		t.Errorf("ohne Benutzerordner: %s", got)
	}
	if got := defaultPath("", ""); got != FileName {
		t.Errorf("gar nichts bekannt: %s", got)
	}
}

func TestCacheDir(t *testing.T) {
	conf, cache := filepath.Join(`X:\`, "AppData", "Roaming"), filepath.Join(`X:\`, "AppData", "Local")
	cases := []struct{ cfg, want string }{
		{filepath.Join(conf, AppDir, FileName), filepath.Join(cache, AppDir)},
		{filepath.Join(conf, "RAWFLOW", FileName), filepath.Join(cache, AppDir)}, // Windows: Schreibweise egal
		{filepath.Join(`X:\`, "Tools", FileName), filepath.Join(`X:\`, "Tools")}, // portabel
		{filepath.Join(conf, "anders", FileName), filepath.Join(conf, "anders")},
	}
	for _, c := range cases {
		if got := cacheDir(c.cfg, conf, cache); got != c.want {
			t.Errorf("%s: %s, erwartet %s", c.cfg, got, c.want)
		}
	}
	if got := cacheDir(filepath.Join(conf, AppDir, FileName), conf, ""); got != filepath.Join(conf, AppDir) {
		t.Errorf("ohne Cache-Ordner: %s", got)
	}
}

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("kein Benutzerordner:", err)
	}
	for _, tc := range []struct{ in, want string }{
		{"~", home},
		{"~/Desktop/DCIM", filepath.Join(home, "Desktop", "DCIM")},
		{"~" + string(filepath.Separator) + "Fotos", filepath.Join(home, "Fotos")},
		{"~other/Fotos", "~other/Fotos"},
		{"Fotos/~", "Fotos/~"},
		{"", ""},
		{filepath.Join("X:", "Fotos"), filepath.Join("X:", "Fotos")},
	} {
		if got := ExpandHome(tc.in); got != tc.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
