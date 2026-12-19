package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProtocol(t *testing.T) {
	path := filepath.Join(t.TempDir(), ProtocolFile)
	p, err := LoadProtocol(path)
	if err != nil || len(p.Files("w1", `X:\NAS`)) != 0 {
		t.Fatalf("leer: %v", err)
	}
	t0 := time.Date(2024, 7, 13, 12, 0, 0, 0, time.UTC)
	a := Synced{Path: `Fuji\2024\Japan\RAW\A.RAF`, Size: 10, Time: t0, Hash: "aa"}
	b := Synced{Path: `Fuji\2024\Japan\RAW\B.RAF`, Size: 20, Time: t0, Hash: "bb"}
	p.Record("w1", `X:\NAS`, a, b)
	p.Record("w1", `X:\NAS`, Synced{Path: a.Path, Size: 11, Time: t0, Hash: "a2"}) // ersetzt
	moved := b
	moved.Path = `Fuji\2024\Japan 2024\RAW\B.RAF`
	p.Forget("w1", `X:\NAS`, b.Path)
	p.Record("w1", `X:\NAS`, moved)
	p.Record("", `X:\NAS`, a)                                                                      // ohne Kennung: nichts
	p.SetFreed("w1", `X:\NAS`, true, strings.ToUpper(moved.Path), `Fuji\2024\Japan\RAW\Fehlt.RAF`) // Groß/Klein egal, Unbekanntes ignoriert
	p.SetFreed("w2", `X:\NAS`, true, a.Path)                                                       // anderes Paar: nichts

	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	p, err = LoadProtocol(path)
	if err != nil {
		t.Fatal(err)
	}
	f := p.Files("w1", `x:\nas`+string(filepath.Separator)) // Groß/Klein und Schrägstrich am Ende egal (auf dem Mac ist \ ein normales Zeichen)
	if len(f) != 2 || f[`fuji\2024\japan\raw\a.raf`].Hash != "a2" || f[`fuji\2024\japan 2024\raw\b.raf`].Size != 20 ||
		f[`fuji\2024\japan\raw\a.raf`].Freed || !f[`fuji\2024\japan 2024\raw\b.raf`].Freed {
		t.Errorf("nach Neuladen: %+v", f)
	}
	p.Record("w1", `X:\NAS`, moved) // neu eingetragen (Sync): wieder normal
	if p.Files("w1", `X:\NAS`)[strings.ToLower(moved.Path)].Freed {
		t.Error("neuer Eintrag bleibt freigegeben")
	}
	if len(p.Files("w2", `X:\NAS`)) != 0 || len(p.Files("w1", `X:\Anders`)) != 0 {
		t.Error("anderer Arbeits- oder NAS-Ordner sieht fremde Einträge")
	}
	if len(p.Files("", `X:\NAS`)) != 0 {
		t.Error("ohne Kennung gibt es Einträge")
	}
}

func TestProtocolBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), ProtocolFile)
	if err := os.WriteFile(path, []byte("{kaputt"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := LoadProtocol(path)
	if err == nil || p == nil || len(p.Files("w", "N:")) != 0 {
		t.Fatalf("erwartet Fehler + leeres Protokoll: %v", err)
	}
	if _, err := os.Stat(path + ".kaputt"); err != nil {
		t.Errorf("nicht beiseitegelegt: %v", err)
	}
}
