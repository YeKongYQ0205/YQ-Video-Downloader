#define Title "YQ视频下载器"
#define ExeName "YQ视频下载器.exe"
#define InstallFolder "YQDownloader"
#define UninstallKey "Software\Microsoft\Windows\CurrentVersion\Uninstall\" + ApplicationId + "_is1"
#ifdef TestRoot
  #define MenuDir TestRoot + "\Menu"
  #define DesktopDir TestRoot + "\Desktop"
#else
  #define MenuDir "{userprograms}\YQ视频下载器"
  #define DesktopDir "{userdesktop}"
#endif

[Setup]
AppId={#ApplicationId}
AppName={#Title}
AppVersion={#ProductVersion}
AppVerName={#Title} v{#ProductVersion}
AppPublisher=YQ
AppPublisherURL=https://github.com/{#Repo}
AppUpdatesURL=https://github.com/{#Repo}/releases/latest
AppSupportURL=https://github.com/{#Repo}/issues
VersionInfoVersion={#ProductVersion}.0
VersionInfoProductName={#Title}
VersionInfoCompany=YQ
VersionInfoDescription={#Title} 安装程序
SetupArchitecture=x64
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.22000
PrivilegesRequired=lowest
DefaultDirName=D:\{#InstallFolder}
UsePreviousAppDir=yes
DisableDirPage=no
AppendDefaultDirName=no
DirExistsWarning=no
AllowRootDirectory=no
DisableProgramGroupPage=yes
DisableWelcomePage=yes
DisableReadyPage=yes
ShowLanguageDialog=no
UsePreviousTasks=yes
UninstallFilesDir={app}\maintenance
UninstallDisplayIcon={app}\{#ExeName}
UninstallDisplayName={#Title}
#ifdef TestRoot
AppMutex=Local\{#ApplicationId}.AppRunning
SetupMutex=Local\{#ApplicationId}.Installing
#else
AppMutex=Local\YQVideoDownloader.AppRunning
SetupMutex=Local\YQVideoDownloader.Installing
#endif
CloseApplications=no
RestartApplications=no
AlwaysRestart=no
SetupIconFile={#BuildCache}\YQ.ico
WizardStyle=modern dynamic windows11 hidebevels
WizardSizePercent=100,100
WizardBackColor=#f5f6f9
WizardBackColorDynamicDark=#15161c
WizardImageBackColor=#f5f6f9
WizardImageBackColorDynamicDark=#15161c
WizardSmallImageBackColor=#f5f6f9
WizardSmallImageBackColorDynamicDark=#15161c
WizardImageFile={#BuildCache}\wizard-done.png
WizardImageFileDynamicDark={#BuildCache}\wizard-done-dark.png
WizardSmallImageFile={#SmallLogo}
WizardSmallImageFileDynamicDark={#SmallLogo}
OutputBaseFilename=YQVideoDownloader-Setup-{#ProductVersion}-x64
Compression=lzma2/normal
LZMADictionarySize=131072
SolidCompression=yes
DiskSpanning=no

[Languages]
Name: "chinesesimplified"; MessagesFile: "compiler:Languages\ChineseSimplified.isl"

[LangOptions]
DialogFontName=Microsoft YaHei UI

[Messages]
SetupWindowTitle=安装 %1
ButtonInstall=立即安装
ButtonBack=返回
ButtonNext=立即安装
ButtonCancel=取消
ButtonFinish=完成
ButtonWizardBrowse=更改
ButtonNewFolder=新建文件夹
BrowseDialogTitle=选择安装位置
BrowseDialogLabel=安装位置
SelectDirLabel3=安装位置
ExitSetupMessage=确定要退出安装吗？
FinishedHeadingLabel=安装完成
SetupAppRunningError=请先退出 %1，包括托盘中的窗口。
UninstallAppRunningError=请先退出 %1，包括托盘中的窗口。
ConfirmUninstall=确认卸载 %1？%n%n将移除程序及快捷方式，自动清除未完成的任务和临时文件。个人设置、下载历史和检索记录、登录信息按上一步的选择处理。已下载的视频、音频和附件会保留。
UninstalledAll=已卸载 %1。

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"

[Files]
Source: "{#SmallLogo}"; DestDir: "{app}\maintenance"; DestName: "brand.png"; Flags: ignoreversion
Source: "{#LoginCleaner}"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\{#ExeName}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\{#ExeName}.config"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\使用说明.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\SHA256SUMS.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Payload}\runtime\ffmpeg.exe"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\runtime\ffprobe.exe"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\runtime\yt-dlp.exe"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\runtime\YQEngine.exe"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\runtime\Microsoft.Web.WebView2.Core.dll"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\runtime\Microsoft.Web.WebView2.WinForms.dll"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\runtime\WebView2Loader.dll"; DestDir: "{app}\runtime"; Flags: ignoreversion
Source: "{#Payload}\licenses\Go-LICENSE.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\GPL-3.0.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\LGPL-3.0.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\THIRD-PARTY.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\WebView2-LICENSE.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\WebView2-NOTICE.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\x-sys-LICENSE.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#Payload}\licenses\yt-dlp-LICENSE.txt"; DestDir: "{app}\licenses"; Flags: ignoreversion

[Icons]
Name: "{#MenuDir}\{#Title}"; Filename: "{app}\{#ExeName}"; WorkingDir: "{app}"
Name: "{#MenuDir}\卸载 {#Title}"; Filename: "{uninstallexe}"; WorkingDir: "{app}"
Name: "{#DesktopDir}\{#Title}"; Filename: "{app}\{#ExeName}"; WorkingDir: "{app}"; Tasks: desktopicon; Check: CanCreateDesktopLink

[Run]
Filename: "{app}\{#ExeName}"; WorkingDir: "{app}"; Description: "启动 {#Title}"; Flags: nowait postinstall skipifsilent

[Code]
#include "wizard.iss"
#include "uninstall.iss"

function CanCreateDesktopLink(): Boolean;
begin
  Result := not FileExists(ExpandConstant('{#DesktopDir}\{#Title}.lnk'));
end;

function FolderHasContents(const Dir: String): Boolean;
var
  Found: TFindRec;
begin
  Result := False;
  if not FindFirst(AddBackslash(Dir) + '*', Found) then Exit;
  try
    repeat
      if (Found.Name <> '.') and (Found.Name <> '..') then
      begin
        Result := True;
        Exit;
      end;
    until not FindNext(Found);
  finally
    FindClose(Found);
  end;
end;

// Never run a registry command. Only accept the known, local uninstaller
// inside this product's registered directory, and never run it elevated.
function PreviousUninstaller(const Dir: String): String;
var
  Location, Command, Exe: String;
begin
  Result := '';
  if IsAdmin or (Copy(Dir, 2, 2) <> ':\') or not PathSame(Dir, ExpandFileName(Dir)) then Exit;
#ifdef TestRoot
  if not PathStartsWith(Dir, AddBackslash(ExpandConstant('{#TestRoot}')), True) then Exit;
#endif
  Exe := AddBackslash(Dir) + 'maintenance\unins000.exe';
  if RegQueryStringValue(HKCU, '{#UninstallKey}', 'InstallLocation', Location) and
    PathSame(Dir, RemoveBackslashUnlessRoot(Location)) and
    RegQueryStringValue(HKCU, '{#UninstallKey}', 'UninstallString', Command) and
    PathSame(Exe, RemoveQuotes(Command)) and FileExists(Exe) and
    FileExists(ChangeFileExt(Exe, '.dat')) and FileExists(AddBackslash(Dir) + '{#ExeName}') then
    Result := Exe;
end;

function PreviousDirectory(): String;
begin
  // PrevAppDir is a snapshot and survives a successful change of location.
  Result := '';
  if RegKeyExists(HKCU, '{#UninstallKey}') then
    Result := RemoveBackslashUnlessRoot(WizardForm.PrevAppDir);
end;

function CheckDestination(const Dir: String; CanAsk: Boolean): String;
var
  ExePath, Previous: String;
  InstalledVersion, NextVersion: Int64;
begin
  Result := '';
#ifdef TestRoot
  if not PathStartsWith(ExpandFileName(Dir), AddBackslash(ExpandConstant('{#TestRoot}')), True) then
  begin
    Result := '测试安装必须位于隔离目录中。';
    Exit;
  end;
#endif
  Previous := PreviousDirectory();
  if (Previous = '') or not PathSame(Previous, RemoveBackslashUnlessRoot(Dir)) then
  begin
    if FileExists(Dir) or FolderHasContents(Dir) then
      Result := '此位置已有文件，请选择空文件夹。'
    else if (Previous <> '') and PathStartsWith(AddBackslash(Dir), AddBackslash(Previous), True) then
      Result := '请选择原安装目录以外的文件夹。'
    else if (Previous <> '') and (not CanAsk or WizardSilent or (PreviousUninstaller(Previous) = '')) then
      Result := '更换安装位置前，请先卸载旧版。';
    if (Result <> '') or (Previous = '') then Exit;
  end;
  ExePath := AddBackslash(Previous) + '{#ExeName}';
  if FileExists(ExePath) then
  begin
    if not GetPackedVersion(ExePath, InstalledVersion) then
      Result := '无法确认现有版本。请先通过 Windows 设置卸载原版本。'
    else if not StrToVersion('{#ProductVersion}.0',NextVersion) then
      Result := '安装包版本无效。'
    else if ComparePackedVersion(InstalledVersion,NextVersion) > 0 then
      Result := '已安装的版本较新，请使用最新版安装包。';
  end;
end;

// Do this while the location page can still reject the operation. A failure
// inside a [Files] or [Icons] callback does not reliably abort Setup.
function ChangeLocation(const Previous, Dir: String): String;
var
  Uninstaller, Probe: String;
  FreeBytes, TotalBytes: Int64;
  Code: Integer;
begin
  Result := '无法确认原安装位置，请先卸载旧版。';
  Uninstaller := PreviousUninstaller(Previous);
  if WizardSilent or (Uninstaller = '') then Exit;
  Result := '无法写入此位置，请选择其他文件夹。';
  if not DirExists(Dir) and not ForceDirectories(Dir) then Exit;
  if not GetSpaceOnDisk64(Dir, FreeBytes, TotalBytes) then Exit;
  if FreeBytes < {#PayloadBytes} + 8 * 1024 * 1024 then
  begin
    Result := '此位置空间不足，请选择其他文件夹。';
    Exit;
  end;
  Probe := GenerateUniqueName(Dir, '.tmp');
  if not SaveStringToFile(Probe, 'YQ', False) then Exit;
  if not DeleteFile(Probe) or FolderHasContents(Dir) then Exit;
  Result := '无法移除旧版，请关闭占用安装文件的程序后重试。';
  WizardForm.Enabled := False;
  try
    if not Exec(Uninstaller, '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /YQMIGRATE=1 /YQCLEARLOGINS=0', ExpandConstant('{tmp}'),
      SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then Exit;
  finally
    WizardForm.Enabled := True;
  end;
  if not RegKeyExists(HKCU, '{#UninstallKey}') and
    not FileExists(AddBackslash(Previous) + '{#ExeName}') then Result := '';
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  Error, Previous: String;
begin
  Result := True;
  if CurPageID <> wpSelectDir then Exit;
  Error := CheckDestination(WizardDirValue, True);
  Previous := PreviousDirectory();
  if (Error = '') and (Previous <> '') and not PathSame(Previous, RemoveBackslashUnlessRoot(WizardDirValue)) then
  begin
    Result := SuppressibleMsgBox('要更换安装位置吗？' + #13#10#13#10 +
      '只移动程序，保留下载文件、未完成的任务和所有个人数据。' + #13#10 +
      MinimizePathName(Previous, WizardForm.Font, ScaleX(320)),
      mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) = IDYES;
    if not Result then Exit;
    Error := ChangeLocation(Previous, WizardDirValue);
  end;
  Result := Error = '';
  if not Result then
  begin
    SuppressibleMsgBox(Error, mbError, MB_OK, IDOK);
    if WizardForm.DirEdit.CanFocus then WizardForm.ActiveControl := WizardForm.DirEdit;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := CheckDestination(ExpandConstant('{app}'), False);
end;
