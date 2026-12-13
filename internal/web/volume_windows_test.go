package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// cardID: Seriennummer im Windows-Format + Pfad auf dem Laufwerk, klein geschrieben.
func TestCardID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Karte")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := cardID(dir)
	if !regexp.MustCompile(`^[0-9A-F]{4}-[0-9A-F]{4}:\\`).MatchString(id) || !strings.HasSuffix(id, `\karte`) {
		t.Errorf("cardID(%s) = %q", dir, id)
	}
	if cardID(dir+`\`) != id {
		t.Error("abschließender Backslash ändert die ID")
	}
	if root := filepath.VolumeName(dir) + `\`; !strings.HasSuffix(cardID(root), `:\`) {
		t.Errorf("ganzes Laufwerk: %q", cardID(root))
	}
}
