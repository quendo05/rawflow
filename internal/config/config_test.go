package config

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// Gelöschte Kameras dürfen nach einem Neustart nicht zurückkommen.
func TestCamerasSurviveReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Get().Cameras) != 0 {
		t.Fatalf("ohne Datei: %v, erwartet keine Kameras", s.Get().Cameras)
	}
	c := s.Get()
	c.Cameras = map[string]string{"X-T2": "Fujifilm X-T2"}
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	s, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get().Cameras; !maps.Equal(got, c.Cameras) {
		t.Fatalf("nach dem Laden: %v, erwartet %v", got, c.Cameras)
	}
}

func TestKnownCameras(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range KnownCameras {
		if c.Model == "" || c.Name == "" || seen[c.Model] {
			t.Errorf("Eintrag leer oder doppelt: %+v", c)
		}
		seen[c.Model] = true
	}
	if SuggestName("X-T2") != "Fujifilm X-T2" || SuggestName("Bastelkamera") != "Bastelkamera" {
		t.Error("SuggestName")
	}
}

// Ältere Einstellungsdateien ohne "nasSync" behalten den NAS-Abgleich;
// ausgeschaltet bleibt er aus.
func TestNASSyncDefault(t *testing.T) {
	for _, c := range []struct {
		json string
		want bool
	}{{`{"archiveDir":"N:\\Ich"}`, true}, {`{"nasSync":false}`, false}, {`{"nasSync":true}`, true}} {
		path := filepath.Join(t.TempDir(), FileName)
		if err := os.WriteFile(path, []byte(c.json), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Get().NASSync; got != c.want {
			t.Errorf("%s: NASSync = %v, erwartet %v", c.json, got, c.want)
		}
	}
}
