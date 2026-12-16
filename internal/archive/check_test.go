package archive

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quendo05/rawflow/internal/config"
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

	if foreign, err := Check(ctx, config.Config{ArchiveDir: nas, WorkDir: work}); err != nil || foreign != nil {
		t.Fatalf("erreichbarer Ordner: %v, %v", foreign, err)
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
		if _, err := Check(ctx, config.Config{ArchiveDir: c.dir, WorkDir: work}); !errors.Is(err, c.want) {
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
	_, err := check(ctx, "egal", func(string) ([]string, error) { <-block; return nil, nil })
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

// Liegt im NAS-Ordner mehr als Kameraordner – etwa weil die ganze Freigabe mit
// dem Ordner der Familie gewählt wurde –, meldet Check das, ohne abzulehnen.
func TestCheckForeign(t *testing.T) {
	base := t.TempDir()
	work, nas := filepath.Join(base, "Fotos"), filepath.Join(base, "NAS")
	for _, d := range []string{
		filepath.Join(work, "Fujifilm X-T2"),
		filepath.Join(nas, "Fujifilm X-T2"), filepath.Join(nas, "Papa"), filepath.Join(nas, ".zfs"), filepath.Join(nas, "$RECYCLE.BIN"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"desktop.ini", "notiz.txt"} {
		if err := os.WriteFile(filepath.Join(nas, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	foreign, err := Check(context.Background(), config.Config{ArchiveDir: nas, WorkDir: work, Layout: config.LayoutCameraYear})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(foreign)
	if want := []string{"Papa", "notiz.txt"}; !slices.Equal(foreign, want) {
		t.Fatalf("fremd: %v, erwartet %v", foreign, want)
	}
}

func TestExpectedTop(t *testing.T) {
	work := t.TempDir()
	if err := os.Mkdir(filepath.Join(work, "Kamera von früher"), 0o755); err != nil {
		t.Fatal(err)
	}
	cams := map[string]string{"X-T2": "Fujifilm X-T2", "Odd": "Marke: Modell."}
	cases := []struct {
		layout string
		name   string
		want   bool
	}{
		{config.LayoutCameraYear, "Fujifilm X-T2", true},
		{config.LayoutCameraYear, "fujifilm x-t2", true},     // Windows: Schreibweise egal
		{config.LayoutCameraYear, "Marke_ Modell", true},     // so legt der Import den Ordner an
		{config.LayoutCameraYear, "Unbekannt", true},         // Fotos ohne Kameramodell
		{config.LayoutCameraYear, "KAMERA VON FRÜHER", true}, // liegt im Arbeitsordner
		{config.LayoutCameraYear, "2024", false},
		{config.LayoutCameraYear, "Papa", false},
		{config.LayoutYearCamera, "2024", true},
		{config.LayoutYearCamera, "Fujifilm X-T2", false},
		{config.LayoutYear, "2024", true},
		{config.LayoutYear, "20245", false},
		{config.LayoutYear, "Kamera von früher", true},
		{config.LayoutYearMonth, "2024", true},
		{config.LayoutYearMonth, "Fujifilm X-T2", false},
	}
	for _, c := range cases {
		known := ExpectedTop(config.Config{WorkDir: work, Layout: c.layout, Cameras: cams})
		if got := known(c.name); got != c.want {
			t.Errorf("%s: %q = %v, erwartet %v", c.layout, c.name, got, c.want)
		}
	}
}

// Die Meldung sagt, ob es an der Verbindung oder am Pfad liegt – auch bei den
// Fehlercodes, mit denen Windows ein ausgeschaltetes NAS meldet.
func TestExplainStatErr(t *testing.T) {
	offline := errors.New("Der Netzwerkpfad wurde nicht gefunden") // ERROR_BAD_NETPATH, kein ErrNotExist
	up := func(string) error { return nil }
	down := func(string) error { return offline }
	cases := []struct {
		name string
		dir  string
		err  error
		stat func(string) error
		want string
	}{
		{"Laufwerk weg", `X:\Fotos`, offline, down, "X: ist nicht verbunden"},
		{"Freigabe weg", `\\nas\fotos\Ich`, offline, down, "ist nicht verbunden"},
		{"Ordner fehlt", `X:\Fotoz`, fs.ErrNotExist, up, "stimmt der Pfad"},
		{"sonst", `X:\Fotos`, offline, up, offline.Error()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if runtime.GOOS != "windows" && c.dir[0] != '/' {
				t.Skip("Laufwerke und Freigaben gibt es nur unter Windows")
			}
			err := explainStatErr(c.dir, c.err, c.stat)
			if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v, erwartet %q", err, c.want)
			}
		})
	}
	// Echt, ohne Laufwerksbuchstaben: Ordner fehlt in einem vorhandenen Ordner.
	_, err := Check(context.Background(), config.Config{ArchiveDir: filepath.Join(t.TempDir(), "Ich")})
	if err == nil || !strings.Contains(err.Error(), "stimmt der Pfad") {
		t.Errorf("Ordner fehlt: %v", err)
	}
}

// Events liest die Event-Ordner aus dem NAS-Ordner und sagt, wenn er fehlt.
func TestEvents(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Cameras = map[string]string{"X-T2": "Fujifilm X-T2"}
	if _, err := Events(ctx, cfg, nil); !errors.Is(err, ErrNotSet) {
		t.Errorf("ohne NAS-Ordner: %v", err)
	}
	cfg.ArchiveDir = t.TempDir()
	parent := filepath.Join("Fujifilm X-T2", "2024")
	if err := os.MkdirAll(filepath.Join(cfg.ArchiveDir, parent, "2024-07-13 Japan", "RAW"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := Events(ctx, cfg, []string{parent, filepath.Join("Fujifilm X-T2", "2025")})
	if err != nil || len(got) != 1 || got[0].Event != "2024-07-13 Japan" {
		t.Errorf("Events: %+v, %v", got, err)
	}
	cfg.ArchiveDir = filepath.Join(cfg.ArchiveDir, "gibtsnicht")
	if _, err := Events(ctx, cfg, []string{parent}); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "stimmt der Pfad") {
		t.Errorf("Ordner fehlt: %v", err)
	}
}

// "Fujifilm XT-2" auf dem NAS ist kein fremder Ordner, nur anders geschrieben.
func TestLookalikes(t *testing.T) {
	cfg := config.Default()
	cfg.Cameras = map[string]string{"X-T2": "Fujifilm X-T2"}
	got := Lookalikes(cfg, []string{"Fujifilm XT-2", "fujifilm x t2", "Papa", "Fujifilm X-T3", "---"})
	want := map[string]string{"Fujifilm XT-2": "Fujifilm X-T2", "fujifilm x t2": "Fujifilm X-T2"}
	if !maps.Equal(got, want) {
		t.Errorf("Lookalikes = %v, erwartet %v", got, want)
	}
	// Zwei Kameras, die vereinfacht gleich heißen: kein Hinweis statt eines zufälligen.
	two := cfg
	two.Cameras = map[string]string{"X-T2": "Fujifilm X-T2", "XT2": "Fujifilm XT2"}
	if got := Lookalikes(two, []string{"Fujifilm XT-2"}); got != nil {
		t.Errorf("mehrdeutig: %v, erwartet nichts", got)
	}
	for _, l := range []string{config.LayoutYearCamera, config.LayoutYear, config.LayoutYearMonth} {
		cfg.Layout = l
		if got := Lookalikes(cfg, []string{"Fujifilm XT-2"}); got != nil {
			t.Errorf("Layout %s: %v, erwartet nichts (Kameras liegen unter den Jahren)", l, got)
		}
	}
}

// Ohne eingetragene Kamera und mit leerem Arbeitsordner erkennt Check
// Kameraordner auf dem NAS am Inhalt: Jahresordner darin. Ein fast gleich
// geschriebener Name einer eingetragenen Kamera bleibt gemeldet (Hinweis zum Umbenennen).
func TestCheckRecognizesCameraFolders(t *testing.T) {
	work, nas := t.TempDir(), t.TempDir()
	for _, d := range []string{
		filepath.Join("Fujifilm X-T2", "2024", "2024-07-13 Japan"),
		filepath.Join("Meine Kamera", "2019"),
		filepath.Join("Fujifilm XT-2", "2023"),
		filepath.Join("Papa", "Urlaub"),
		"Leer",
	} {
		if err := os.MkdirAll(filepath.Join(nas, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"2024", filepath.Join("Papa", "2019")} { // Dateien, keine Jahresordner
		if err := os.WriteFile(filepath.Join(nas, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Config{ArchiveDir: nas, WorkDir: work, Layout: config.LayoutCameraYear}
	check := func(cams map[string]string, want ...string) {
		t.Helper()
		cfg.Cameras = cams
		foreign, err := Check(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(foreign)
		if !slices.Equal(foreign, want) {
			t.Errorf("Kameras %v: fremd %v, erwartet %v", cams, foreign, want)
		}
	}
	check(nil, "2024", "Leer", "Papa")
	check(map[string]string{"X-T2": "Fujifilm X-T2"}, "2024", "Fujifilm XT-2", "Leer", "Papa")
	// Bei Jahr oben gehört ein Kameraordner nicht nach oben – weiter melden.
	cfg.Layout = config.LayoutYearCamera
	check(nil, "Fujifilm X-T2", "Fujifilm XT-2", "Leer", "Meine Kamera", "Papa")
}

func TestIsMonthOf(t *testing.T) {
	for name, want := range map[string]bool{
		"2024-07": true, "2024-01": true, "2024-12": true,
		"2024-00": false, "2024-13": false, "2024-7": false, "2024-0x": false,
		"2023-07": false, "2024_07": false, "2024-07-13": false, "Fujifilm": false,
	} {
		if got := isMonthOf("2024", name); got != want {
			t.Errorf("isMonthOf(2024, %q) = %v, erwartet %v", name, got, want)
		}
	}
}
