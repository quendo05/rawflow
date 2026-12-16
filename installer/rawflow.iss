; Installer für rawflow (Inno Setup 6) – baut build.ps1 nach dist\rawflow-<Version>-setup.exe.
; Version und Icon kommen von build.ps1 (/DAppVersion, /DIconFile): Die Version steht nur in
; winres\winres.json, das Icon nur in winres\icon.png.
;
; Installiert pro Benutzer ohne Admin-Rechte nach %LOCALAPPDATA%\Programs\rawflow, mit
; Startmenü-Eintrag „rawflow“ und Eintrag unter „Apps“ zum Deinstallieren. Einstellungen,
; Historie und Sync-Protokoll (%APPDATA%\rawflow) bleiben beim Deinstallieren – wer neu
; installiert, findet alles wieder.

#ifndef AppVersion
  #error AppVersion fehlt – den Installer über build.ps1 bauen
#endif

[Setup]
; Fest: Daran erkennt Windows Updates und Deinstallation. Nie ändern.
AppId={{4F4AF9A0-845A-4BCB-A641-88115FF7421A}
AppName=rawflow
AppVersion={#AppVersion}
AppVerName=rawflow {#AppVersion}
VersionInfoVersion={#AppVersion}
DefaultDirName={localappdata}\Programs\rawflow
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
OutputDir=..\dist
OutputBaseFilename=rawflow-{#AppVersion}-setup
SetupIconFile={#IconFile}
UninstallDisplayIcon={app}\rawflow.exe
UninstallDisplayName=rawflow
WizardStyle=modern
Compression=lzma2/max
SolidCompression=yes
; Läuft rawflow beim Update noch, schließt der Installer es (und startet es danach wieder).
CloseApplications=yes
RestartApplications=yes
; Name der Einmal-Sperre von Wails ("wails-app-" + UniqueId in run_desktop.go): Läuft rawflow
; noch, sagen Setup und Deinstallation sicher Bescheid.
AppMutex=wails-app-rawflow-6f0c1d2e-desktop

[Languages]
Name: "german"; MessagesFile: "compiler:Languages\German.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "..\dist\windows\rawflow.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\rawflow"; Filename: "{app}\rawflow.exe"
Name: "{autodesktop}\rawflow"; Filename: "{app}\rawflow.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\rawflow.exe"; Description: "{cm:LaunchProgram,rawflow}"; Flags: nowait postinstall skipifsilent
