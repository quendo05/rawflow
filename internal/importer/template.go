package importer

import (
	"path/filepath"
	"strconv"
	"strings"
)

var monthNames = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni",
	"Juli", "August", "September", "Oktober", "November", "Dezember"}

// monthName macht aus "07" "Juli".
func monthName(mm string) string {
	n, err := strconv.Atoi(mm)
	if err != nil || n < 1 || n > 12 {
		return ""
	}
	return monthNames[n-1]
}

// FolderDate beschreibt, welches Datum im Ordnernamen steht. Das ist nicht
// immer der Aufnahmetag: Ein mehrtägiges Event hat einen Zeitraum, und Tage
// ohne Event können zu einem Monatsordner zusammengefasst werden.
type FolderDate struct {
	Year, Month, Day string // Starttag; Day ist leer bei Monatsordnern
	Label            string // Text für {Datum}
}

// DayDate: ein einzelner Tag, "2024-07-13".
func DayDate(date string) FolderDate {
	return RangeDate(date, date)
}

// MonthDate: ganzer Monat, {Datum} wird "2024-07".
func MonthDate(date string) FolderDate {
	if len(date) != 10 {
		return FolderDate{Label: date}
	}
	return FolderDate{Year: date[:4], Month: date[5:7], Label: date[:7]}
}

// RangeDate: Zeitraum von start bis end (beide YYYY-MM-DD).
//
//	gleicher Tag:   2024-07-13
//	gleiches Jahr:  2024-07-13 bis 07-20
//	Jahreswechsel:  2024-12-30 bis 2025-01-02
func RangeDate(start, end string) FolderDate {
	if len(start) != 10 {
		return FolderDate{Label: start}
	}
	d := FolderDate{Year: start[:4], Month: start[5:7], Day: start[8:10], Label: start}
	switch {
	case len(end) != 10 || end == start:
	case end[:4] == start[:4]:
		d.Label = start + " bis " + end[5:]
	default:
		d.Label = start + " bis " + end
	}
	return d
}

// RenderTemplate setzt die Platzhalter ein und liefert einen relativen Pfad.
//
//	{Kamera} {Jahr} {Monat} {MonatName} {Tag} {Datum} {Event}
//
// Ohne Event wird z. B. aus "{Datum} {Event}" einfach "2024-07-13".
// Als Trenner sind \ und / erlaubt, damit dieselbe Vorlage auf Windows und macOS geht.
func RenderTemplate(tpl, camera string, d FolderDate, event string) string {
	r := strings.NewReplacer(
		"{Kamera}", camera,
		"{Jahr}", d.Year,
		"{MonatName}", monthName(d.Month),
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
