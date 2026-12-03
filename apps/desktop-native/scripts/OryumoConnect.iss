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
; 使用圆角控件，安装向导先显示语言选择框，默认选中系统界面语言。
WizardStyle=modern windows11
ShowLanguageDialog=yes
LanguageDetectionMethod=uilanguage
UsePreviousLanguage=no

[Languages]
; 英文作为其他系统语言的默认选项，简体中文消息随源码提供，支持离线打包。
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "chinesesimplified"; MessagesFile: "languages\ChineseSimplified.isl"

[Files]
Source: "{#PayloadDir}\oryumo-connect.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadDir}\oryumo-agent.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadDir}\desktop-release.json"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadDir}\COPYING"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#AppIcon}"; DestDir: "{app}"; DestName: "Oryumo.ico"; Flags: ignoreversion

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked

[Icons]
Name: "{userprograms}\Oryumo Connect"; Filename: "{app}\oryumo-connect.exe"; IconFilename: "{app}\Oryumo.ico"
Name: "{userdesktop}\Oryumo Connect"; Filename: "{app}\oryumo-connect.exe"; IconFilename: "{app}\Oryumo.ico"; Tasks: desktopicon

[Run]
Filename: "{app}\oryumo-connect.exe"; Description: "{cm:LaunchProgram,Oryumo Connect}"; Flags: nowait postinstall skipifsilent

[Code]
const
  { Windows 桌面窗口管理器使用属性 33 和取值 2 表示标准圆角。 }
  WindowCornerPreference = 33;
  RoundCorners = 2;

var
  { 安装和卸载各在独立进程运行。保留当前窗体原有的尺寸变化处理。 }
  PreviousResize: TNotifyEvent;

{ 系统支持时由桌面窗口管理器处理边框、阴影和不同显示器的缩放。 }
function DwmSetWindowAttribute(Window: HWND; Attribute: Cardinal;
  var Value: Integer; ValueSize: Cardinal): Integer;
  external 'DwmSetWindowAttribute@dwmapi.dll stdcall';

{ 旧系统使用窗口区域绘制圆角，三个接口分别负责创建、交接和释放区域。 }
function CreateRoundRectRgn(Left, Top, Right, Bottom, Width, Height: Integer): THandle;
  external 'CreateRoundRectRgn@gdi32.dll stdcall';
function SetWindowRgn(Window: HWND; Region: THandle; Redraw: Integer): Integer;
  external 'SetWindowRgn@user32.dll stdcall';
function DeleteObject(Obj: THandle): Integer;
  external 'DeleteObject@gdi32.dll stdcall';

procedure FitRoundedRegion(Form: TSetupForm);
var
  Diameter: Integer;
  Region: THandle;
begin
  { 基准半径为 8 像素，按窗体当前 DPI 换算。区域的右边界和下边界为开区间。 }
  Diameter := (16 * Form.Font.PixelsPerInch + 48) div 96;
  Region := CreateRoundRectRgn(0, 0, Form.Width + 1, Form.Height + 1, Diameter, Diameter);
  if Region <> 0 then
    if SetWindowRgn(Form.Handle, Region, 1) = 0 then
      DeleteObject(Region);  { 设置成功后区域由系统持有，仅在失败时释放。 }
end;

procedure ResizeRoundedForm(Sender: TObject);
begin
  { 先让向导完成布局，再用实际尺寸刷新边缘，避免缩放后窗口被裁切。 }
  if PreviousResize <> nil then
    PreviousResize(Sender);
  FitRoundedRegion(TSetupForm(Sender));
end;

procedure RoundSetupForm(Form: TSetupForm);
var
  Preference: Integer;
begin
  { 支持原生圆角的系统自动处理后续变化，旧系统随窗体尺寸更新圆角区域。 }
  Preference := RoundCorners;
  if DwmSetWindowAttribute(Form.Handle, WindowCornerPreference, Preference, SizeOf(Preference)) <> 0 then
  begin
    PreviousResize := Form.OnResize;
    Form.OnResize := @ResizeRoundedForm;
    FitRoundedRegion(Form);
  end;
end;

procedure InitializeWizard;
begin
  { 主向导显示前设置边缘，语言切换共用同一套样式。 }
  RoundSetupForm(WizardForm);
end;

procedure InitializeUninstallProgressForm;
begin
  { 卸载进度使用独立窗体，也需要在显示前设置圆角。 }
  RoundSetupForm(UninstallProgressForm);
end;
