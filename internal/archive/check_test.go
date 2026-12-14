package archive

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestValidatePaths(t *testing.T) {
	base := t.TempDir()
	work := filepath.Join(base, "Fotos")
	cases := []struct {
		name, archive string
		wantErr       bool
	}{
		{"leer = kein NAS", "", false},
		{"daneben", filepath.Join(base, "NAS"), false},
		{"gleicher Anfang, anderer Ordner", work + "-NAS", false},
		{"relativ", "NAS", true},
		{"gleicher Ordner", work, true},
		{"im Arbeitsordner", filepath.Join(work, "NAS"), true},
		{"Arbeitsordner liegt darin", base, true},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases, struct {
			name, archive string
			wantErr       bool
		}{"andere Schreibweise", filepath.Join(base, "FOTOS", "nas"), true})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidatePaths(c.archive, work)
			if (err != nil) != c.wantErr {
				t.Fatalf("ValidatePaths(%q) = %v, Fehler erwartet: %v", c.archive, err, c.wantErr)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	base := t.TempDir()
	nas := filepath.Join(base, "NAS")
	if err := os.Mkdir(nas, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "datei.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(base, "Fotos")
	ctx := context.Background()

	if err := Check(ctx, nas, work); err != nil {
		t.Fatalf("erreichbarer Ordner: %v", err)
	}
	if left, _ := os.ReadDir(nas); len(left) != 0 {
		t.Fatalf("Testdatei liegen geblieben: %v", left)
	}
	for name, c := range map[string]struct {
		dir  string
		want error
	}{
		"nicht eingestellt":  {"", ErrNotSet},
		"fehlt":              {filepath.Join(base, "weg"), ErrUnreachable},
		"Datei statt Ordner": {file, ErrUnreachable},
		"im Arbeitsordner":   {filepath.Join(work, "NAS"), ErrOverlap},
	} {
		if err := Check(ctx, c.dir, work); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, erwartet %v", name, err, c.want)
		}
	}
}

// Ein hängendes NAS darf die Oberfläche nicht blockieren.
func TestCheckTimeout(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := check(ctx, "egal", func(string) error { <-block; return nil })
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("Fehler %v, erwartet ErrUnreachable", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("hat %s gewartet", d)
	}
}

// Darauf verlässt sich der ganze NAS-Sync: Über ein os.Root am eigenen Ordner
// kommt rawflow nicht an den Ordner daneben heran.
func TestRootStaysInside(t *testing.T) {
	base := t.TempDir()
	mine, other := filepath.Join(base, "Ich"), filepath.Join(base, "Papa")
	for _, d := range []string{mine, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(other, "foto.raf")
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(mine)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	for _, p := range []string{"../Papa/foto.raf", victim, `..\Papa\foto.raf`} {
		if err := root.Remove(p); err == nil {
			t.Errorf("Remove(%q) ging durch", p)
		}
		if f, err := root.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0); err == nil {
			f.Close()
			t.Errorf("OpenFile(%q) ging durch", p)
		}
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "x" {
		t.Fatalf("Datei daneben verändert: %q, %v", b, err)
	}
}

// Der eigentliche Grund für os.Root: Eine Verknüpfung im eigenen Ordner, die auf
// den Ordner daneben zeigt, darf nicht hinausführen. Unter Windows ohne
// Symlink-Recht als Junction (mklink /J braucht keine Adminrechte).
func TestRootRefusesLinkOutside(t *testing.T) {
	base := t.TempDir()
	mine, other := filepath.Join(base, "Ich"), filepath.Join(base, "Papa")
	for _, d := range []string{mine, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(other, "foto.raf")
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(mine, "link")
	if err := os.Symlink(other, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("Symlink nicht möglich: %v", err)
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, other).CombinedOutput(); err != nil {
			t.Skipf("weder Symlink noch Junction möglich: %v %s", err, out)
		}
	}
	root, err := os.OpenRoot(mine)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Remove("link/foto.raf"); err == nil {
		t.Error("Remove über die Verknüpfung ging durch")
	}
	if f, err := root.OpenFile("link/foto.raf", os.O_WRONLY|os.O_TRUNC, 0); err == nil {
		f.Close()
		t.Error("OpenFile über die Verknüpfung ging durch")
	}
	if f, err := root.Create("link/neu.raf"); err == nil {
		f.Close()
		t.Error("Create über die Verknüpfung ging durch")
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "x" {
		t.Fatalf("Datei daneben verändert: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(other, "neu.raf")); err == nil {
		t.Fatal("Datei daneben angelegt")
	}
}
