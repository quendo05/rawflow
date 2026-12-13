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

// RenderTemplate setzt die Platzhalter ein und liefert einen relativen Pfad.
//
//	{Kamera} {Jahr} {Monat} {MonatName} {Tag} {Datum} {Event}
//
// Ohne Event wird z. B. aus "{Datum} {Event}" einfach "2024-07-13".
// Als Trenner sind \ und / erlaubt, damit dieselbe Vorlage auf Windows und macOS geht.
func RenderTemplate(tpl, camera, date, event string) string {
	year, month, day := "", "", ""
	if len(date) == 10 {
		year, month, day = date[:4], date[5:7], date[8:10]
	}
	r := strings.NewReplacer(
		"{Kamera}", camera,
		"{Jahr}", year,
		"{MonatName}", monthName(month),
		"{Monat}", month,
		"{Tag}", day,
		"{Datum}", date,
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
