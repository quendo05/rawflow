//go:build !windows

package importer

// hide: on macOS and Linux a file starting with a dot is already hidden.
func hide(string) {}
