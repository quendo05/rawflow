; Installer for rawflow (Inno Setup 6) – build.ps1 builds it into dist\rawflow-<Version>-setup.exe.
; Version and icon come from build.ps1 (/DAppVersion, /DIconFile): the version lives only in
; winres\winres.json, the icon only in winres\icon.png.
;
; Installs per user without admin rights to %LOCALAPPDATA%\Programs\rawflow, with a
; Start menu entry “rawflow” and an entry under “Apps” for uninstalling. The language follows
; Windows (German, otherwise English). When uninstalling, rawflow asks whether settings,
; history and sync log (%APPDATA%\rawflow) and the cache (%LOCALAPPDATA%\rawflow) should be
; removed too – default is No, so a new installation finds everything again.

#ifndef AppVersion
  #error AppVersion fehlt – den Installer über build.ps1 bauen
#endif

[Setup]
; Fixed: Windows uses this to recognize updates and uninstallation. Never change it.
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
; If rawflow is still running during an update, the installer closes it (and restarts it afterwards).
CloseApplications=yes
RestartApplications=yes
; Name of the Wails single-instance lock: "wails-app-" + UniqueId (run_desktop.go) + "sim", see
; SetupSingleInstance in Wails v2. If rawflow is still running, setup and uninstall say so –
; otherwise uninstall would delete folders the program still has open.
AppMutex=wails-app-rawflow-6f0c1d2e-desktopsim

; No selection dialog: setup uses the Windows language. If none matches, the first one applies – English.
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
// Delete a folder in the user profile – never if the base folder were empty (then the
// path would be "\rawflow" on the current drive).
procedure DeleteDataDir(Base: String);
begin
  if Base <> '' then
    DelTree(AddBackslash(Base) + 'rawflow', True, True, True);
end;

// After uninstalling: on request, delete rawflow's data too. An update
// doesn't uninstall, so it never asks. When silent (/SILENT, /VERYSILENT) it doesn't ask,
// the data stays.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if (CurUninstallStep <> usPostUninstall) or UninstallSilent then
    exit;
  if SuppressibleMsgBox(CustomMessage('DeleteUserData'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) <> IDYES then
    exit;
  DeleteDataDir(ExpandConstant('{userappdata}'));
  DeleteDataDir(ExpandConstant('{localappdata}'));
end;
