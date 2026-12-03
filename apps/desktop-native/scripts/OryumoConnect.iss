[Setup]
AppId={{9FC6E73E-A9D3-5AD2-8189-074207AADAD3}
AppName=Oryumo Connect
AppVersion={#Version}
AppPublisher=Oryumo
AppPublisherURL=https://github.com/Ele-W/oryumo
DefaultDirName={localappdata}\Programs\Oryumo Connect
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
CloseApplications=no
RestartApplications=no
SetupIconFile={#AppIcon}
UninstallDisplayIcon={app}\Oryumo.ico
OutputDir={#OutputDir}
OutputBaseFilename={#OutputName}
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Files]
Source: "{#PayloadDir}\oryumo-connect.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadDir}\oryumo-agent.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadDir}\desktop-release.json"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadDir}\COPYING"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#AppIcon}"; DestDir: "{app}"; DestName: "Oryumo.ico"; Flags: ignoreversion

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; Flags: unchecked

[Icons]
Name: "{userprograms}\Oryumo Connect"; Filename: "{app}\oryumo-connect.exe"; IconFilename: "{app}\Oryumo.ico"
Name: "{userdesktop}\Oryumo Connect"; Filename: "{app}\oryumo-connect.exe"; IconFilename: "{app}\Oryumo.ico"; Tasks: desktopicon

[Run]
Filename: "{app}\oryumo-connect.exe"; Description: "Launch Oryumo Connect"; Flags: nowait postinstall skipifsilent
