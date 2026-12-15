//go:build !windows

package importer

// hide: Unter macOS und Linux ist eine Datei mit Punkt am Anfang schon versteckt.
func hide(string) {}
