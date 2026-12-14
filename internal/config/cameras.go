package config

// Camera ist ein Kameramodell aus der eingebauten Liste.
type Camera struct {
	Model string `json:"model"` // genau so, wie es im EXIF steht, z. B. "X-T2"
	Name  string `json:"name"`  // Vorschlag für den Ordnernamen, z. B. "Fujifilm X-T2"
}

// KnownCameras ist die Auswahl in den Einstellungen. Sie muss nicht vollständig
// sein: Ein Modell, das hier fehlt, erkennt rawflow beim Einlesen der Karte und
// schlägt es dann selbst vor. Die Modellnamen stammen aus dem EXIF-Feld "Model".
var KnownCameras = []Camera{
	// Fujifilm
	{"X-T1", "Fujifilm X-T1"}, {"X-T2", "Fujifilm X-T2"}, {"X-T3", "Fujifilm X-T3"},
	{"X-T4", "Fujifilm X-T4"}, {"X-T5", "Fujifilm X-T5"}, {"X-T10", "Fujifilm X-T10"},
	{"X-T20", "Fujifilm X-T20"}, {"X-T30", "Fujifilm X-T30"}, {"X-T30 II", "Fujifilm X-T30 II"},
	{"X-T50", "Fujifilm X-T50"}, {"X-H1", "Fujifilm X-H1"}, {"X-H2", "Fujifilm X-H2"},
	{"X-H2S", "Fujifilm X-H2S"}, {"X-S10", "Fujifilm X-S10"}, {"X-S20", "Fujifilm X-S20"},
	{"X-E3", "Fujifilm X-E3"}, {"X-E4", "Fujifilm X-E4"}, {"X-Pro2", "Fujifilm X-Pro2"},
	{"X-Pro3", "Fujifilm X-Pro3"}, {"X100F", "Fujifilm X100F"}, {"X100V", "Fujifilm X100V"},
	{"X100VI", "Fujifilm X100VI"}, {"X-M5", "Fujifilm X-M5"},
	{"GFX 50S", "Fujifilm GFX 50S"}, {"GFX100S", "Fujifilm GFX100S"},

	// Sony
	{"ILCE-7M2", "Sony A7 II"}, {"ILCE-7M3", "Sony A7 III"}, {"ILCE-7M4", "Sony A7 IV"},
	{"ILCE-7RM3", "Sony A7R III"}, {"ILCE-7RM4", "Sony A7R IV"}, {"ILCE-7RM5", "Sony A7R V"},
	{"ILCE-7SM3", "Sony A7S III"}, {"ILCE-7C", "Sony A7C"}, {"ILCE-7CM2", "Sony A7C II"},
	{"ILCE-1", "Sony A1"}, {"ILCE-9", "Sony A9"}, {"ILCE-6000", "Sony A6000"},
	{"ILCE-6100", "Sony A6100"}, {"ILCE-6400", "Sony A6400"}, {"ILCE-6600", "Sony A6600"},
	{"ILCE-6700", "Sony A6700"}, {"ZV-E10", "Sony ZV-E10"}, {"ZV-1", "Sony ZV-1"},

	// Canon
	{"Canon EOS R", "Canon EOS R"}, {"Canon EOS RP", "Canon EOS RP"}, {"Canon EOS R3", "Canon EOS R3"},
	{"Canon EOS R5", "Canon EOS R5"}, {"Canon EOS R6", "Canon EOS R6"}, {"Canon EOS R6m2", "Canon EOS R6 Mark II"},
	{"Canon EOS R7", "Canon EOS R7"}, {"Canon EOS R8", "Canon EOS R8"}, {"Canon EOS R10", "Canon EOS R10"},
	{"Canon EOS R50", "Canon EOS R50"}, {"Canon EOS 5D Mark III", "Canon EOS 5D Mark III"},
	{"Canon EOS 5D Mark IV", "Canon EOS 5D Mark IV"}, {"Canon EOS 6D", "Canon EOS 6D"},
	{"Canon EOS 6D Mark II", "Canon EOS 6D Mark II"}, {"Canon EOS 80D", "Canon EOS 80D"},
	{"Canon EOS 90D", "Canon EOS 90D"}, {"Canon EOS M50", "Canon EOS M50"},

	// Nikon
	{"NIKON Z 5", "Nikon Z5"}, {"NIKON Z 6", "Nikon Z6"}, {"NIKON Z 6_2", "Nikon Z6 II"},
	{"NIKON Z 7", "Nikon Z7"}, {"NIKON Z 7_2", "Nikon Z7 II"}, {"NIKON Z 8", "Nikon Z8"},
	{"NIKON Z 9", "Nikon Z9"}, {"NIKON Z 50", "Nikon Z50"}, {"NIKON Z 30", "Nikon Z30"},
	{"NIKON Z fc", "Nikon Z fc"}, {"NIKON Z f", "Nikon Z f"}, {"NIKON D750", "Nikon D750"},
	{"NIKON D780", "Nikon D780"}, {"NIKON D850", "Nikon D850"}, {"NIKON D7500", "Nikon D7500"},

	// Panasonic
	{"DC-G9", "Panasonic G9"}, {"DC-G9M2", "Panasonic G9 II"}, {"DC-GH5", "Panasonic GH5"},
	{"DC-GH5S", "Panasonic GH5S"}, {"DC-GH6", "Panasonic GH6"}, {"DC-S5", "Panasonic S5"},
	{"DC-S5M2", "Panasonic S5 II"}, {"DC-S1", "Panasonic S1"}, {"DC-G100", "Panasonic G100"},
	{"DC-GX9", "Panasonic GX9"},

	// Olympus / OM System
	{"PEN-F", "Olympus PEN-F"}, {"E-M1MarkII", "Olympus E-M1 Mark II"},
	{"E-M1MarkIII", "Olympus E-M1 Mark III"}, {"E-M5MarkII", "Olympus E-M5 Mark II"},
	{"E-M5MarkIII", "Olympus E-M5 Mark III"}, {"E-M10MarkIV", "Olympus E-M10 Mark IV"},
	{"OM-1", "OM System OM-1"}, {"OM-5", "OM System OM-5"},

	// Ricoh
	{"RICOH GR III", "Ricoh GR III"}, {"RICOH GR IIIx", "Ricoh GR IIIx"},
}

// SuggestName schlägt einen Ordnernamen für ein Modell vor: aus der eingebauten
// Liste, sonst das Modell selbst.
func SuggestName(model string) string {
	for _, c := range KnownCameras {
		if c.Model == model {
			return c.Name
		}
	}
	return model
}

// HasCamera meldet, ob das Modell in den Einstellungen steht – nur dann darf es
// importiert werden (siehe importer.Plan.UnknownCameras).
func (c Config) HasCamera(model string) bool {
	_, ok := c.Cameras[model]
	return ok
}
