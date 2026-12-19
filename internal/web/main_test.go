package web

import (
	"os"
	"testing"
)

// Die Tests prüfen deutsche Meldungen – unabhängig von der Sprache des Rechners.
func TestMain(m *testing.M) {
	os.Setenv("RAWFLOW_LANG", "de")
	os.Exit(m.Run())
}
