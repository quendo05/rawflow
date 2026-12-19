; Installer für rawflow (Inno Setup 6) – baut build.ps1 nach dist\rawflow-<Version>-setup.exe.
; Version und Icon kommen von build.ps1 (/DAppVersion, /DIconFile): Die Version steht nur in
; winres\winres.json, das Icon nur in winres\icon.png.
;
; Installiert pro Benutzer ohne Admin-Rechte nach %LOCALAPPDATA%\Programs\rawflow, mit
; Startmenü-Eintrag „rawflow“ und Eintrag unter „Apps“ zum Deinstallieren. Die Sprache folgt
; Windows (Deutsch, sonst Englisch). Beim Deinstallieren fragt rawflow, ob auch Einstellungen,
; Historie und Sync-Protokoll (%APPDATA%\rawflow) und der Cache (%LOCALAPPDATA%\rawflow) weg
; sollen – Standard ist Nein, dann findet eine neue Installation alles wieder.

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
; Name der Einmal-Sperre von Wails: "wails-app-" + UniqueId (run_desktop.go) + "sim", siehe
; SetupSingleInstance in Wails v2. Läuft rawflow noch, sagen Setup und Deinstallation Bescheid –
; sonst löscht die Deinstallation Ordner, die das Programm noch offen hat.
AppMutex=wails-app-rawflow-6f0c1d2e-desktopsim

; Kein Auswahl-Dialog: Setup nimmt die Sprache von Windows. Passt keine, gilt die erste – Englisch.
ShowLanguageDialog=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "german"; MessagesFile: "compiler:Languages\German.isl"

[CustomMessages]
english.DeleteUserData=Also delete settings and import history?%n%nThis removes your settings, the import history and the sync log. Your photos are not affected.%n%nChoose No if you want to install rawflow again later.
german.DeleteUserData=Auch Einstellungen und Historie löschen?%n%nDas entfernt deine Einstellungen, die Import-Historie und das Sync-Protokoll. Deine Fotos bleiben unberührt.%n%nWähle Nein, wenn du rawflow später wieder installieren willst.

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "..\dist\windows\rawflow.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\rawflow"; Filename: "{app}\rawflow.exe"
Name: "{autodesktop}\rawflow"; Filename: "{app}\rawflow.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\rawflow.exe"; Description: "{cm:LaunchProgram,rawflow}"; Flags: nowait postinstall skipifsilent

[Code]
// Ordner im Benutzerprofil löschen – nie, wenn der Basisordner leer wäre (dann hieße der
// Pfad "\rawflow" auf dem aktuellen Laufwerk).
procedure DeleteDataDir(Base: String);
begin
  if Base <> '' then
    DelTree(AddBackslash(Base) + 'rawflow', True, True, True);
end;

// Nach dem Deinstallieren: Auf Wunsch auch die Daten von rawflow löschen. Ein Update
// deinstalliert nicht, fragt also nie. Still (/SILENT, /VERYSILENT) wird nicht gefragt,
// die Daten bleiben.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if (CurUninstallStep <> usPostUninstall) or UninstallSilent then
    exit;
  if SuppressibleMsgBox(CustomMessage('DeleteUserData'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) <> IDYES then
    exit;
  DeleteDataDir(ExpandConstant('{userappdata}'));
  DeleteDataDir(ExpandConstant('{localappdata}'));
end;
