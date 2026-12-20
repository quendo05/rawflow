package web

import (
	"os"
	"testing"
)

// The tests check German messages – regardless of the machine's language.
func TestMain(m *testing.M) {
	os.Setenv("RAWFLOW_LANG", "de")
	os.Exit(m.Run())
}
