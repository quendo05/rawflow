package importer

import (
	"path/filepath"
	"strings"
)

// FolderDate beschreibt, welches Datum im Ordnernamen steht. Das ist nicht
// immer der Aufnahmetag: Ein Event heißt nach seinem Starttag, und Tage ohne
// Event können zu einem Monatsordner zusammengefasst werden.
type FolderDate struct {
	Year, Month, Day string // Day ist leer bei Monatsordnern
	Label            string // Text für {Datum}
}

// DayDate: ein einzelner Tag, "2024-07-13".
func DayDate(date string) FolderDate {
	if len(date) != 10 {
		return FolderDate{Label: date}
	}
	return FolderDate{Year: date[:4], Month: date[5:7], Day: date[8:10], Label: date}
}

// MonthDate: ganzer Monat, {Datum} wird "2024-07".
func MonthDate(date string) FolderDate {
	if len(date) != 10 {
		return FolderDate{Label: date}
	}
	return FolderDate{Year: date[:4], Month: date[5:7], Label: date[:7]}
}

// RenderTemplate setzt die Platzhalter ein und liefert einen relativen Pfad.
//
//	{Kamera} {Jahr} {Monat} {Tag} {Datum} {Event}
//
// Ohne Event wird z. B. aus "{Datum} {Event}" einfach "2024-07-13".
// Als Trenner sind \ und / erlaubt, damit dieselbe Vorlage auf Windows und macOS geht.
func RenderTemplate(tpl, camera string, d FolderDate, event string) string {
	r := strings.NewReplacer(
		"{Kamera}", camera,
		"{Jahr}", d.Year,
		"{Monat}", d.Month,
		"{Tag}", d.Day,
		"{Datum}", d.Label,
		"{Event}", strings.TrimSpace(event),
	)
	var parts []string
	for _, seg := range strings.FieldsFunc(tpl, func(c rune) bool { return c == '\\' || c == '/' }) {
		s := sanitize(r.Replace(seg))
		if s != "" {
			parts = append(parts, s)
		}
	}
	return filepath.Join(parts...)
}

// sanitize entfernt Zeichen, die in Windows-Dateinamen verboten sind, und
// räumt übrig gebliebene Trenner/Leerzeichen am Rand auf.
func sanitize(s string) string {
	s = strings.Map(func(c rune) rune {
		if strings.ContainsRune(`<>:"|?*`, c) || c < 32 {
			return '_'
		}
		return c
	}, s)
	s = strings.Join(strings.Fields(s), " ") // Mehrfach-Leerzeichen zusammenfassen
	return strings.Trim(s, " -_.")
}
