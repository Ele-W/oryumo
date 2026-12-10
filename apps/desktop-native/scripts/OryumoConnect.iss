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
; 安装前按完整路径停止目标目录的客户端与后台，避免同名的其他安装受到影响。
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

[CustomMessages]
english.ClientStillOpen=The client or Agent in the selected directory is running. Allow Setup to close applications, or stop it and retry.
chinesesimplified.ClientStillOpen=目标目录中的客户端或 Agent 仍在运行。请允许安装程序关闭应用，或停止对应进程后重试。
english.FileInUse=Setup cannot replace %1 because another process still holds the file (Windows error %2). Setup has stopped the accessible client and Agent processes in this installation. Wait briefly and retry. If the error persists, restart Windows and install before opening the client.
chinesesimplified.FileInUse=文件 %1 仍被其他进程占用（Windows 错误 %2）。安装程序已停止此安装目录中能够访问的客户端和 Agent。请稍等后重试；若仍失败，请重启电脑后直接安装。
english.AccessDenied=Setup cannot replace %1 because access is denied (Windows error %2). Check this file's permissions and read-only attribute, or run Setup as administrator if the existing installation belongs to another user.
chinesesimplified.AccessDenied=安装程序没有权限替换 %1（Windows 错误 %2）。请检查该文件的写入权限和只读属性；如果原安装属于其他用户，请使用管理员身份安装。
english.CannotReplace=Setup cannot replace %1 (Windows error %2). Check the installation log for details and retry.
chinesesimplified.CannotReplace=安装程序暂时无法替换 %1（Windows 错误 %2）。请检查安装日志后重试。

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

  { Windows 文件共享和进程查询标志。探测只打开现有文件，随后释放句柄。 }
  QueryLimitedInformation = $1000;
  ProcessTerminateAccess = $0001;
  FileWriteAndDeleteAccess = $40010000;
  ShareReadWriteDelete = 7;
  OpenExistingFile = 3;
  NextWindow = 2;
  WindowCloseMessage = $0010;

type
  { 固定大小的连续 DWORD 数组直接交给 Windows，避免依赖 WMI、PowerShell 或外部工具。 }
  TInstallProcessIds = array[0..16383] of Cardinal;

var
  { 安装和卸载各在独立进程运行。保留当前窗体原有的尺寸变化处理。 }
  PreviousResize: TNotifyEvent;

function GetTopWindowForInstall(Parent: HWND): HWND;
  external 'GetTopWindow@user32.dll stdcall';
function GetNextWindowForInstall(Window: HWND; Direction: Cardinal): HWND;
  external 'GetWindow@user32.dll stdcall';
function IsInstallWindowVisible(Window: HWND): BOOL;
  external 'IsWindowVisible@user32.dll stdcall';
function GetInstallWindowTitleLength(Window: HWND): Integer;
  external 'GetWindowTextLengthW@user32.dll stdcall';
function GetWindowOwnerPid(Window: HWND; var ProcessId: Cardinal): Cardinal;
  external 'GetWindowThreadProcessId@user32.dll stdcall';
function OpenProcessForInstall(Access: Cardinal; Inherit: BOOL; ProcessId: Cardinal): THandle;
  external 'OpenProcess@kernel32.dll stdcall';
function GetProcessImage(Process: THandle; Flags: Cardinal; Buffer: String; var Count: Cardinal): BOOL;
  external 'QueryFullProcessImageNameW@kernel32.dll stdcall';
function CloseInstallHandle(Handle: THandle): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';
function EnumerateInstallProcesses(var ProcessIds: TInstallProcessIds; Bytes: Cardinal;
  var UsedBytes: Cardinal): BOOL;
  external 'K32EnumProcesses@kernel32.dll stdcall';
function TerminateInstallProcess(Process: THandle; ExitCode: Cardinal): BOOL;
  external 'TerminateProcess@kernel32.dll stdcall';
function GetInstallProcessId: Cardinal;
  external 'GetCurrentProcessId@kernel32.dll stdcall';
function GetInstallSessionId(ProcessId: Cardinal; var SessionId: Cardinal): BOOL;
  external 'ProcessIdToSessionId@kernel32.dll stdcall';
function OpenInstalledFile(Name: String; Access, Share: Cardinal; Security: LongWord;
  Disposition, Attributes: Cardinal; Template: THandle): THandle;
  external 'CreateFileW@kernel32.dll stdcall';

{ 同名测试版和其他目录的后台可能同时运行。只向目标程序的可见窗口发送标准关闭消息。 }
function VisitClientWindows(const ClientPath: String; CloseWindows: Boolean): Boolean;
var
  Window, Following: HWND;
  ProcessId, Count: Cardinal;
  Process: THandle;
  Image: String;
begin
  Result := False;
  Window := GetTopWindowForInstall(0);
  while Window <> 0 do begin
    Following := GetNextWindowForInstall(Window, NextWindow);
    { 无标题的 Winit 事件窗口必须留到应用自行销毁，否则主窗口关闭后进程可能挂起。 }
    if Boolean(IsInstallWindowVisible(Window)) and (GetInstallWindowTitleLength(Window) > 0) then begin
      GetWindowOwnerPid(Window, ProcessId);
      Process := OpenProcessForInstall(QueryLimitedInformation, False, ProcessId);
      if Process <> 0 then begin
        Count := 32768;
        SetLength(Image, Count);
        if GetProcessImage(Process, 0, Image, Count) then begin
          SetLength(Image, Count);
          if CompareText(Image, ClientPath) = 0 then begin
            Result := True;
            if CloseWindows then PostMessage(Window, WindowCloseMessage, 0, 0);
          end;
        end;
        CloseInstallHandle(Process);
      end;
    end;
    Window := Following;
  end;
end;

{ 只处理当前登录会话、完整程序路径匹配的进程；使用同一个句柄核对路径和终止，避免 PID 复用误杀。 }
function VisitInstalledProcesses(const ProgramPath: String; StopProcesses: Boolean): Boolean;
var
  ProcessIds: TInstallProcessIds;
  UsedBytes, Access, Count, CurrentSession, ProcessSession: Cardinal;
  I: Integer;
  Process: THandle;
  Image: String;
begin
  Result := False;
  if not Boolean(GetInstallSessionId(GetInstallProcessId, CurrentSession)) then Exit;
  if not Boolean(EnumerateInstallProcesses(ProcessIds, SizeOf(ProcessIds), UsedBytes)) then begin
    Log('无法枚举安装目录中的进程，错误：' + IntToStr(DLLGetLastError));
    Exit;
  end;
  { 缓冲区满时拒绝使用不完整结果；后续文件预检仍会阻止不安全的覆盖安装。 }
  if UsedBytes >= SizeOf(ProcessIds) then begin
    Log('进程列表超出安装器缓冲区，保留文件占用检查。');
    Exit;
  end;
  Access := QueryLimitedInformation;
  if StopProcesses then Access := Access or ProcessTerminateAccess;
  for I := 0 to (UsedBytes div SizeOf(ProcessIds[0])) - 1 do begin
    if Boolean(GetInstallSessionId(ProcessIds[I], ProcessSession)) then
      if ProcessSession = CurrentSession then begin
        Process := OpenProcessForInstall(Access, False, ProcessIds[I]);
        if Process <> 0 then begin
          Count := 32768;
          SetLength(Image, Count);
          if GetProcessImage(Process, 0, Image, Count) then begin
            SetLength(Image, Count);
            if CompareText(Image, ProgramPath) = 0 then begin
              Result := True;
              if StopProcesses then begin
                if Boolean(TerminateInstallProcess(Process, 0)) then
                  Log('已停止目标安装目录进程：' + ProgramPath + '，PID=' + IntToStr(ProcessIds[I]))
                else
                  Log('停止目标安装目录进程失败：' + ProgramPath + '，错误=' + IntToStr(DLLGetLastError));
              end;
            end;
          end;
          CloseInstallHandle(Process);
        end;
      end;
  end;
end;

{ 检查两个程序和版本清单能否替换，避免后台仍占用时已经写入部分新版本。 }
function ReplacementError(const Name: String): String;
var
  Handle: THandle;
  ErrorCode: Integer;
begin
  Result := '';
  if not FileExists(Name) then Exit;
  Handle := OpenInstalledFile(Name, FileWriteAndDeleteAccess, ShareReadWriteDelete,
    0, OpenExistingFile, 0, 0);
  if Handle = THandle(-1) then begin
    ErrorCode := DLLGetLastError;
    { 共享冲突与访问拒绝需要不同的处理，不能把错误 32 误导为只读或目录权限。 }
    if (ErrorCode = 32) or (ErrorCode = 33) then
      Result := FmtMessage(CustomMessage('FileInUse'), [Name, IntToStr(ErrorCode)])
    else if ErrorCode = 5 then
      Result := FmtMessage(CustomMessage('AccessDenied'), [Name, IntToStr(ErrorCode)])
    else
      Result := FmtMessage(CustomMessage('CannotReplace'), [Name, IntToStr(ErrorCode)]);
  end else
    CloseInstallHandle(Handle);
end;

{ 先正常关闭窗口，再停止目标目录的残留进程；文件全部释放后才允许写入新版本。 }
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Client, Agent, Manifest: String;
  Attempt, I: Integer;
  RequestClose, ProcessesRunning, AllowClose: Boolean;
begin
  Client := ExpandConstant('{app}\oryumo-connect.exe');
  Agent := ExpandConstant('{app}\oryumo-agent.exe');
  Manifest := ExpandConstant('{app}\desktop-release.json');
  AllowClose := True;
  { 尊重无人值守调用者显式禁止关闭应用的参数，不向窗口发送消息，也不终止后台。 }
  for I := 1 to ParamCount do
    if CompareText(ParamStr(I), '/NOCLOSEAPPLICATIONS') = 0 then AllowClose := False;
  RequestClose := VisitClientWindows(Client, False);
  ProcessesRunning := VisitInstalledProcesses(Client, False);
  if VisitInstalledProcesses(Agent, False) then ProcessesRunning := True;
  if (RequestClose or ProcessesRunning) and not AllowClose then begin
    Result := CustomMessage('ClientStillOpen');
    Exit;
  end;
  if RequestClose and AllowClose then begin
    Log('请求正常关闭客户端窗口：' + Client);
    VisitClientWindows(Client, True);
    { 给正常退出短暂宽限，卡住或无可见窗口的进程随后统一处理。 }
    for Attempt := 0 to 19 do begin
      if not VisitInstalledProcesses(Client, False) then Break;
      Sleep(100);
    end;
  end;
  if AllowClose then begin
    { 先停止客户端，防止其轮询在后台退出后再次拉起 Agent。 }
    VisitInstalledProcesses(Client, True);
    VisitInstalledProcesses(Agent, True);
  end;
  { 终止进程不会同步释放映像；即使列表里已经没有进程，也等待系统与临时扫描句柄释放文件。 }
  for Attempt := 0 to 80 do begin
    Result := ReplacementError(Client);
    if Result = '' then Result := ReplacementError(Agent);
    if Result = '' then Result := ReplacementError(Manifest);
    if Result = '' then Exit;
    Sleep(150);
  end;
  Log(Result);
end;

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
