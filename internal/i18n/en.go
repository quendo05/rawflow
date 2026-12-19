package i18n

// en: deutscher Text → englischer Text. Platzhalter bleiben gleich: %s, %w …
// in derselben Reihenfolge (Go), {0}, {1} … beliebig (app.js). "Einzahl|Mehrzahl"
// sind Paare für plural() in app.js. Der Gedankenstrich " – " trennt in
// manchen Meldungen Grund und Tipp (app.js zeigt den Tipp extra) – auch auf Englisch.
var en = map[string]string{
	// --- Meldungen vom Server ---

	// Allgemein
	"Ungültige Anfrage: ":                       "Invalid request: ",
	"Ungültige Einstellungen: ":                 "Invalid settings: ",
	"Anfrage muss JSON sein":                    "Request must be JSON",
	"Anfrage von fremder Seite abgelehnt":       "Request from another site refused",
	"rawflow ist nur über localhost erreichbar": "rawflow is only reachable via localhost",
	"interner Fehler – Details in rawflow.log":  "internal error – details in rawflow.log",
	"Unbekanntes Feld: ":                        "Unknown field: ",
	"Nichts ausgewählt":                         "Nothing selected",
	"Kein Ordner ausgewählt":                    "No folder selected",
	"Abgebrochen.":                              "Cancelled.",

	// Desktop-App
	"rawflow beenden?": "Quit rawflow?",
	".\n\nTrotzdem schließen? Der Vorgang wird abgebrochen.": ".\n\nClose anyway? It will be cancelled.",
	"das Fenster ist noch nicht bereit":                      "the window is not ready yet",
	"Ordner wählen gibt es nur in der Desktop-App":           "Choosing a folder only works in the desktop app",
	"Es ist schon ein Ordner-Dialog offen":                   "A folder dialog is already open",
	"Ordner-Dialog: ":                                        "Folder dialog: ",
	"Arbeitsordner wählen":                                   "Choose work folder",
	"Standard-Quelle (SD-Karte) wählen":                      "Choose default source (SD card)",
	"NAS-Ordner wählen":                                      "Choose NAS folder",
	"Ja":                                                     "Yes",
	"Nein":                                                   "No",
	"Fotos von der Karte importieren, aufs NAS sichern, lokal Platz schaffen.": "Import photos from the card, back them up to the NAS, free up local space.",

	// Was gerade läuft
	"Es läuft bereits ein Import":           "An import is already running",
	"Es läuft bereits ein Sync":             "A sync is already running",
	"Auf dem NAS wird gerade gelöscht":      "Files are being deleted on the NAS",
	"Es wird gerade lokal Platz geschaffen": "Local space is being freed up",

	// Import
	"Quelle nicht gefunden: ": "Source not found: ",
	"Kein Zugriff auf %s – macOS sperrt den Ordner. Freigeben unter Systemeinstellungen → Datenschutz & Sicherheit → Dateien und Ordner (bei rawflow, oder beim Terminal, wenn du rawflow dort startest).": "No access to %s – macOS is blocking the folder. Allow it in System Settings → Privacy & Security → Files and Folders (for rawflow, or for Terminal if you start rawflow there).",
	"Kein Zugriff auf %s":                              "No access to %s",
	"Erst scannen":                                     "Read the card first",
	"Erst die Kamera hinzufügen: ":                     "Add the camera first: ",
	"Prüfsumme stimmt nicht – Kopie verworfen":         "Checksum mismatch – copy discarded",
	"Ziel existiert schon – nichts überschrieben":      "Target already exists – nothing overwritten",
	"Der %s passt nicht in %q – das Event liegt in %s": "%s does not fit into %q – the event is in %s",
	"Event %q geht über den Jahreswechsel (%s/%s) – bitte pro Jahr ein eigenes Event": "Event %q spans the turn of the year (%s/%s) – please use one event per year",
	"Import-Historie lesen: %w":                                 "Reading import history: %w",
	"Import-Historie war beschädigt, beiseitegelegt als %s: %w": "Import history was damaged, moved aside as %s: %w",
	"Kennung des Arbeitsordners lesen: %w":                      "Reading the work folder ID: %w",
	"Kennung des Arbeitsordners anlegen: %w":                    "Creating the work folder ID: %w",
	"Arbeitsordner anlegen: %w":                                 "Creating the work folder: %w",
	"Kennungsdatei unbrauchbar":                                 "ID file unusable",
	"Erkennt diesen Arbeitsordner wieder, auch nach dem Verschieben. Bitte nicht löschen.": "Recognises this work folder, even after moving it. Please do not delete.",

	// NAS-Ordner prüfen
	"kein NAS-Ordner eingestellt":                                                          "no NAS folder set",
	"NAS-Ordner nicht erreichbar":                                                          "NAS folder not reachable",
	"im NAS-Ordner darf rawflow nicht schreiben":                                           "rawflow is not allowed to write to the NAS folder",
	"NAS-Ordner und Arbeitsordner dürfen nicht ineinander liegen":                          "NAS folder and work folder must not be inside each other",
	"NAS-Ordner muss ein vollständiger Pfad sein, z. B. Z:\\Fotos oder \\\\nas\\fotos: %q": "NAS folder must be a full path, e.g. Z:\\Photos or \\\\nas\\photos: %q",
	"Arbeitsordner muss ein vollständiger Pfad sein: %q":                                   "Work folder must be a full path: %q",
	"keine Antwort nach %s – ist das NAS eingeschaltet und mit dem Netzwerk verbunden?":    "no answer after %s – is the NAS switched on and connected to the network?",
	"Event-Ordner nach %s noch nicht gelesen – das NAS antwortet, aber sehr langsam":       "event folders not read after %s – the NAS answers, but very slowly",
	"%w: abgebrochen":        "%w: cancelled",
	"%w: %s ist kein Ordner": "%w: %s is not a folder",
	"%w (%s) – bist du am NAS mit dem richtigen Benutzer angemeldet?":                              "%w (%s) – are you signed in to the NAS with the right user?",
	"Testdatei %s im NAS-Ordner nicht löschbar: %w":                                                "Cannot delete test file %s in the NAS folder: %w",
	"%w: %s ist nicht verbunden – Netzlaufwerk im Explorer verbinden und prüfen, ob das NAS läuft": "%w: %s is not connected – connect the network drive in Explorer and check that the NAS is running",
	"%w: den Ordner %s gibt es nicht – stimmt der Pfad in den Einstellungen?":                      "%w: the folder %s does not exist – is the path in the settings right?",
	"NAS-Ordner nicht lesbar: %w":                                                                  "NAS folder not readable: %w",
	"%w: seit %s keine Antwort mehr vom NAS – ist es eingeschlafen oder die Verbindung weg?":       "%w: no answer from the NAS for %s – has it gone to sleep or is the connection lost?",
	"Der NAS-Abgleich ist in den Einstellungen ausgeschaltet.":                                     "NAS sync is turned off in the settings.",
	"1 Minute":    "1 minute",
	"%d Minuten":  "%d minutes",
	"1 Sekunde":   "1 second",
	"%d Sekunden": "%d seconds",

	// Abgleich mit dem NAS
	"im Arbeitsordner gibt es keine Fotoordner – stimmt der Arbeitsordner in den Einstellungen?": "there are no photo folders in the work folder – is the work folder in the settings right?",
	"keine Antwort mehr": "no answer anymore",
	"Arbeitsordner: seit %s keine Antwort mehr – ist die Platte noch angeschlossen?": "Work folder: no answer for %s – is the drive still connected?",
	"Arbeitsordner %s nicht gefunden – ist die Platte angeschlossen?":                "Work folder %s not found – is the drive connected?",
	"Arbeitsordner lesen: %w":  "Reading the work folder: %w",
	"Arbeitsordner öffnen: %v": "Opening the work folder: %v",
	"NAS-Ordner lesen: %w":     "Reading the NAS folder: %w",
	"NAS-Ordner öffnen: %v":    "Opening the NAS folder: %v",
	"Der letzte Sync lief mit dem Arbeitsordner %s. Löschen schlägt rawflow erst nach einem Sync mit dem jetzigen Arbeitsordner vor.": "The last sync ran with the work folder %s. rawflow only suggests deletions after a sync with the current work folder.",
	"Sync-Protokoll lesen: %w":                                 "Reading the sync log: %w",
	"Sync-Protokoll speichern: %v":                             "Saving the sync log: %v",
	"Sync-Protokoll war beschädigt, beiseitegelegt als %s: %w": "Sync log was damaged, moved aside as %s: %w",
	"%s aufräumen: %v":                                         "Cleaning up %s: %v",
	"am Ziel liegt schon eine Datei – nicht verschoben":        "a file already exists at the target – not moved",

	// Auf dem NAS löschen
	"nicht leer":              "not empty",
	"Import-Historie: %v":     "Import history: %v",
	"%s: %v – bleibt":         "%s: %v – kept",
	"%s: nicht leer – bleibt": "%s: not empty – kept",
	"%s liegt nicht in %s":    "%s is not inside %s",
	"hat sich geändert":       "has changed",
	"Der Arbeitsordner hat keine Kennung – gelöscht wird nichts": "The work folder has no ID – nothing is deleted",
	"%s lokal aufräumen: %v": "Cleaning up %s locally: %v",

	// Lokal Platz schaffen
	"Das Sync-Protokoll ließ sich beim Start nicht lesen – lokal löscht rawflow erst nach einem Neustart wieder etwas.": "The sync log could not be read at startup – rawflow only deletes locally again after a restart.",
	"%s ist eine Verknüpfung":                            "%s is a shortcut",
	"%s ist keine normale Datei":                         "%s is not a regular file",
	"%s liegt nicht auf dem NAS":                         "%s is not on the NAS",
	"lässt sich nicht ganz lesen: %v":                    "cannot be read completely: %v",
	"%s: liegt nicht mehr komplett auf dem NAS – bleibt": "%s: no longer completely on the NAS – kept",
	"%s: nur teilweise gelöscht: %v":                     "%s: only partly deleted: %v",
	"%s steht nicht im Sync-Protokoll":                   "%s is not in the sync log",
	"%s auf dem NAS: %w":                                 "%s on the NAS: %w",
	"%s: NAS-Ordner und Arbeitsordner sind dieselbe Platte – gelöscht wird nichts": "%s: NAS folder and work folder are the same drive – nothing is deleted",
	"auf dem NAS":                        "on the NAS",
	"lokal":                              "locally",
	"%s %s lesen: %w":                    "Reading %s %s: %w",
	"%s %s: Inhalt anders als beim Sync": "%s %s: content differs from the sync",
	"%s hat sich gerade geändert":        "%s has just changed",
	"keine normale Datei":                "not a regular file",
	"seit dem Sync verändert":            "changed since the sync",
}
