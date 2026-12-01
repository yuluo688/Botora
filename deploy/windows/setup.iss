#ifdef BotoraArch
  #if BotoraArch == "arm64"
    #define BotoraAllowedArch "arm64"
    #define BotoraSetupSuffix "-arm64"
  #else
    #define BotoraAllowedArch "x64compatible"
    #define BotoraSetupSuffix ""
  #endif
#else
  #define BotoraAllowedArch "x64compatible"
  #define BotoraSetupSuffix ""
#endif

#ifdef BotoraAcceptanceRoot
  #define BotoraAppId "Botora.Installer.Acceptance"
  #define BotoraDataDir BotoraAcceptanceRoot + "\data"
  #define BotoraInstallDir BotoraAcceptanceRoot + "\program"
  #define BotoraStartLink BotoraAcceptanceRoot + "\start\Botora"
  #define BotoraDesktopLink BotoraAcceptanceRoot + "\desktop\Botora"
#else
  #define BotoraAppId "Botora"
  #define BotoraDataDir "{localappdata}\Botora"
  #define BotoraInstallDir "{localappdata}\Programs\Botora"
  #define BotoraStartLink "{userprograms}\Botora\Botora"
  #define BotoraDesktopLink "{userdesktop}\Botora"
  #define BotoraAutoStartKey "Software\Microsoft\Windows\CurrentVersion\Run"
#endif

[Setup]
AppId={#BotoraAppId}
AppName=Botora
AppVersion={#BotoraVersion}
AppPublisher=Botora
DefaultDirName={#BotoraInstallDir}
DefaultGroupName=Botora
DisableWelcomePage=yes
DisableDirPage=no
DisableProgramGroupPage=yes
DisableReadyPage=yes
DisableReadyMemo=yes
AppendDefaultDirName=no
PrivilegesRequired=lowest
ArchitecturesAllowed={#BotoraAllowedArch}
ArchitecturesInstallIn64BitMode={#BotoraAllowedArch}
SetupArchitecture=x64
SetupMutex={#BotoraAppId}.Setup
CloseApplications=no
RestartApplications=no
UsePreviousLanguage=no
ShowLanguageDialog=no
WizardStyle=modern dark
UninstallDisplayIcon={app}\botora.ico
UninstallDisplayName=Botora
SetupIconFile={#BotoraIcon}
#ifdef BotoraAcceptanceRoot
OutputBaseFilename=botora-setup-acceptance
#else
OutputBaseFilename=botora-setup{#BotoraSetupSuffix}
#endif
Compression=lzma2/fast
SolidCompression=yes

[Languages]
Name: "zh"; MessagesFile: "compiler:Languages\ChineseSimplified.isl"

[Files]
Source: "{#BotoraLogo}"; DestDir: "{app}"; DestName: "botora-logo.png"; Flags: ignoreversion
Source: "{#BotoraIcon}"; DestDir: "{app}"; DestName: "botora.ico"; Flags: ignoreversion
Source: "{#BotoraBinary}"; DestDir: "{app}"; DestName: "botora.exe"; Flags: ignoreversion
Source: "{#BotoraTray}"; DestDir: "{app}"; DestName: "botora-tray.exe"; Flags: ignoreversion
Source: "{#BotoraTrayLicense}"; DestDir: "{app}\licenses"; DestName: "fyne-systray.txt"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion

[Tasks]
Name: "desktopicon"; Description: "在桌面创建快捷方式"; Flags: unchecked

[Icons]
Name: "{#BotoraStartLink}"; Filename: "{app}\botora-tray.exe"; Parameters: "-open"; WorkingDir: "{app}"; IconFilename: "{app}\botora.ico"
Name: "{#BotoraDesktopLink}"; Filename: "{app}\botora-tray.exe"; Parameters: "-open"; WorkingDir: "{app}"; IconFilename: "{app}\botora.ico"; Tasks: desktopicon

#ifdef BotoraAutoStartKey
[Registry]
Root: HKCU64; Subkey: "{#BotoraAutoStartKey}"; ValueType: string; ValueName: "Botora"; ValueData: """{app}\botora-tray.exe"""; Flags: createvalueifdoesntexist; Check: EnableDefaultAutoStart
#endif

[Code]
#include "paths.iss"
#include "controls.iss"
#include "wizard.iss"
