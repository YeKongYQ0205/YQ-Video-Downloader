// Both locations use one AppId. Running either uninstaller during a move
// would remove shared shortcuts and the other installation's registration.
type
  TRegistrationValue = record
    Text: String;
    Number: Cardinal;
    IsText: Boolean;
  end;

var
  MoveSource, MoveTarget: String;
  RetirePrevious, RestorePending: Boolean;
  OldManifest, OldUninstaller, OldLog: String;
  OldSums, ValueNames: TArrayOfString;
  Values: array of TRegistrationValue;
  LinkCopies: array[0..2] of String;
  HadLink: array[0..2] of Boolean;

function PathAttributes(const Name: String): Cardinal;
  external 'GetFileAttributesW@kernel32.dll stdcall setuponly';

// Fail closed on missing files, junctions and links, including in ancestors.
function PlainPath(Name: String): Boolean;
begin
  Result := False;
  if (Copy(Name, 2, 2) <> ':\') or not PathSame(Name, ExpandFileName(Name)) then Exit;
  while Length(Name) > 3 do
  begin
    if (PathAttributes(Name) and $400) <> 0 then Exit;
    Name := ExtractFileDir(Name);
  end;
  Result := True;
end;

function Digest(const Name: String): String;
begin
  Result := '';
  if not PlainPath(Name) or not FileExists(Name) then Exit;
  try
    Result := Lowercase(GetSHA256OfFile(Name));
  except
    Log('Cannot verify ' + Name);
  end;
end;

function ManifestDigest(const Lines: TArrayOfString; const Relative: String): String;
var
  I: Integer;
begin
  Result := '';
  for I := 0 to GetArrayLength(Lines) - 1 do
    if Copy(Lines[I], 65, MaxInt) = '  ' + Relative then
    begin
      Result := Lowercase(Copy(Lines[I], 1, 64));
      Exit;
    end;
end;

function RegisteredProgram(const Dir: String): Boolean;
var
  Location, Command, Exe: String;
begin
  Result := False;
  if Length(Dir) <= 3 then Exit;
#ifdef TestRoot
  if not PathStartsWith(Dir, AddBackslash(ExpandConstant('{#TestRoot}')), True) then Exit;
#endif
  Exe := AddBackslash(Dir) + 'maintenance\unins000.exe';
  Result := RegQueryStringValue(HKCU, '{#UninstallKey}', 'InstallLocation', Location) and
    PathSame(Dir, RemoveBackslashUnlessRoot(Location)) and
    RegQueryStringValue(HKCU, '{#UninstallKey}', 'UninstallString', Command) and
    PathSame(Exe, RemoveQuotes(Command)) and PlainPath(Exe) and FileExists(Exe) and
    PlainPath(ChangeFileExt(Exe, '.dat')) and FileExists(ChangeFileExt(Exe, '.dat'));
end;

// A registry path alone does not authorize overwriting a non-empty folder.
function KnownInstallation(const Dir: String): Boolean;
var
  Manifest, Hash, Root: String;
  Lines: TArrayOfString;
begin
  Result := False;
  Root := AddBackslash(Dir);
  Manifest := Root + 'SHA256SUMS.txt';
  if not RegisteredProgram(Dir) or not PlainPath(Manifest) or
    (DirExists(Root + 'runtime') and not PlainPath(Root + 'runtime')) or
    (DirExists(Root + 'licenses') and not PlainPath(Root + 'licenses')) or
    not LoadStringsFromFile(Manifest, Lines) then Exit;
  Hash := Digest(Root + '{#ExeName}');
  Result := (Hash <> '') and (Hash = ManifestDigest(Lines, '{#ExeName}'));
end;

function ReadPreviousFiles(const Dir: String): Boolean;
var
  Root: String;
begin
  Root := AddBackslash(Dir);
  OldManifest := Digest(Root + 'SHA256SUMS.txt');
  OldUninstaller := Digest(Root + 'maintenance\unins000.exe');
  OldLog := Digest(Root + 'maintenance\unins000.dat');
  Result := (OldManifest <> '') and (OldUninstaller <> '') and (OldLog <> '') and
    LoadStringsFromFile(Root + 'SHA256SUMS.txt', OldSums) and
    (ManifestDigest(OldSums, '{#ExeName}') <> '');
end;

function SourceUnchanged(): Boolean;
var
  Root: String;
begin
  Root := AddBackslash(MoveSource);
  Result := (Digest(Root + 'SHA256SUMS.txt') = OldManifest) and
    (Digest(Root + 'maintenance\unins000.exe') = OldUninstaller) and
    (Digest(Root + 'maintenance\unins000.dat') = OldLog) and
    (Digest(Root + '{#ExeName}') = ManifestDigest(OldSums, '{#ExeName}'));
end;

function LinkPath(Index: Integer): String;
begin
  case Index of
    0: Result := ExpandConstant('{#MenuDir}\{#Title}.lnk');
    1: Result := ExpandConstant('{#MenuDir}\卸载 {#Title}.lnk');
    2: Result := ExpandConstant('{#DesktopDir}\{#Title}.lnk');
  end;
end;

function PointsTo(Index: Integer; const Dir: String): Boolean;
var
  Shell, Link: Variant;
  Name, Target: String;
begin
  Result := False;
  if not FileExists(LinkPath(Index)) then Exit;
  if Index = 1 then Name := 'maintenance\unins000.exe' else Name := '{#ExeName}';
  try
    Shell := CreateOleObject('WScript.Shell');
    Link := Shell.CreateShortcut(LinkPath(Index));
    Target := Link.TargetPath;
    Result := PathSame(Target, AddBackslash(Dir) + Name);
  except
    Log('Cannot verify shortcut ' + LinkPath(Index));
  end;
end;

function CanWriteLink(Index: Integer): Boolean;
begin
  Result := not FileExists(LinkPath(Index));
  if Result then Exit;
  if MoveSource = '' then Result := Index <> 2
  else Result := (LinkCopies[Index] <> '') and PointsTo(Index, MoveSource);
end;

// Inno replaces the uninstall key before saving its final log. If that save
// fails the rollback can leave no registration, even with the old files intact.
function SavePreviousState(): Boolean;
var
  I: Integer;
begin
  Result := False;
  if RetirePrevious and (not RegisteredProgram(MoveSource) or not SourceUnchanged()) then Exit;
  if not RegGetValueNames(HKCU, '{#UninstallKey}', ValueNames) then Exit;
  SetArrayLength(Values, GetArrayLength(ValueNames));
  for I := 0 to GetArrayLength(ValueNames) - 1 do
  begin
    Values[I].IsText := RegQueryStringValue(HKCU, '{#UninstallKey}', ValueNames[I], Values[I].Text);
    if not Values[I].IsText and
      not RegQueryDWordValue(HKCU, '{#UninstallKey}', ValueNames[I], Values[I].Number) then Exit;
  end;
  for I := 0 to 2 do
  begin
    LinkCopies[I] := '';
    HadLink[I] := FileExists(LinkPath(I));
    if PointsTo(I, MoveSource) then
    begin
      LinkCopies[I] := GenerateUniqueName(ExpandConstant('{tmp}'), '.lnk');
      if not CopyFile(LinkPath(I), LinkCopies[I], True) then Exit;
    end;
  end;
  Result := True;
end;

procedure RestorePreviousState();
var
  I: Integer;
  Location: String;
  Ok: Boolean;
begin
  Ok := True;
  if not RegQueryStringValue(HKCU, '{#UninstallKey}', 'InstallLocation', Location) or
    PathSame(RemoveBackslashUnlessRoot(Location), MoveTarget) then
    for I := 0 to GetArrayLength(ValueNames) - 1 do
    begin
      if Values[I].IsText then
        Ok := RegWriteStringValue(HKCU, '{#UninstallKey}', ValueNames[I], Values[I].Text) and Ok
      else
        Ok := RegWriteDWordValue(HKCU, '{#UninstallKey}', ValueNames[I], Values[I].Number) and Ok;
    end;
  for I := 0 to 2 do
  begin
    if (LinkCopies[I] <> '') and (not FileExists(LinkPath(I)) or PointsTo(I, MoveTarget)) then
      Ok := ForceDirectories(ExtractFileDir(LinkPath(I))) and
        CopyFile(LinkCopies[I], LinkPath(I), False) and Ok
    else if not HadLink[I] and PointsTo(I, MoveTarget) then
      Ok := DeleteFile(LinkPath(I)) and Ok;
  end;
  if not Ok then
    SuppressibleMsgBox('原目录已保留，但未能完全恢复卸载信息或快捷方式。' + #13#10 +
      MoveSource, mbError, MB_OK, IDOK);
end;

// Authenticate the exact bytes before decoding the UTF-8 payload manifest.
// The old manifest supplies comparison hashes, never paths for file operations.
function PackageFiles(Entries: TStringList): Boolean;
var
  Bytes: AnsiString;
begin
  Result := False;
  if not LoadStringFromFile(AddBackslash(MoveTarget) + 'SHA256SUMS.txt', Bytes) or
    (CompareText(GetSHA256OfString(Bytes), '{#GetSHA256OfFile(Payload + "\SHA256SUMS.txt")}') <> 0) then Exit;
  Entries.Text := Utf8Decode(Bytes);
  Entries.Add('{#GetSHA256OfFile(SmallLogo)}  maintenance/brand.png');
  Entries.Add('{#LoginCleanerHash}  runtime/YQClearLogins.exe');
  Entries.Add('{#GetSHA256OfFile(Payload + "\SHA256SUMS.txt")}  SHA256SUMS.txt');
  Result := True;
end;

function PackagePath(const Dir, Entry: String): String;
begin
  Result := Copy(Entry, 67, MaxInt);
  StringChangeEx(Result, '/', '\', True);
  Result := AddBackslash(Dir) + Result;
end;

function VerifiedDestination(Entries: TStringList): Boolean;
var
  I: Integer;
begin
  Result := False;
  if not RegisteredProgram(MoveTarget) or
    (Digest(AddBackslash(MoveTarget) + 'maintenance\unins000.exe') = '') or
    (Digest(AddBackslash(MoveTarget) + 'maintenance\unins000.dat') = '') then Exit;
  for I := 0 to 2 do
    if (LinkCopies[I] <> '') and ((I <> 2) or WizardIsTaskSelected('desktopicon')) and
      not PointsTo(I, MoveTarget) then Exit;
  for I := 0 to Entries.Count - 1 do
    if Digest(PackagePath(MoveTarget, Entries[I])) <> Lowercase(Copy(Entries[I], 1, 64)) then Exit;
  Result := True;
end;

procedure RetireFiles(Entries: TStringList);
var
  I: Integer;
  Root, Relative, Name, Hash: String;
begin
  if not SourceUnchanged() then
  begin
    Log('Old files changed during installation. Leaving old location intact.');
    Exit;
  end;
  if not WizardIsTaskSelected('desktopicon') and (LinkCopies[2] <> '') and
    PointsTo(2, MoveSource) then DeleteFile(LinkPath(2));
  Root := AddBackslash(MoveSource);
  for I := 0 to Entries.Count - 1 do
  begin
    Relative := Copy(Entries[I], 67, MaxInt);
    Name := PackagePath(MoveSource, Entries[I]);
    Hash := ManifestDigest(OldSums, Relative);
    if Relative = 'SHA256SUMS.txt' then Hash := OldManifest
    else if (Relative = 'maintenance/brand.png') or (Relative = 'runtime/YQClearLogins.exe') then
      Hash := Lowercase(Copy(Entries[I], 1, 64));
    if (Hash <> '') and (Digest(Name) = Hash) then
      if not DeleteFile(Name) then Log('Old file retained: ' + Name);
  end;
  if Digest(Root + 'maintenance\unins000.exe') = OldUninstaller then
    if DeleteFile(Root + 'maintenance\unins000.exe') and
      (Digest(Root + 'maintenance\unins000.dat') = OldLog) then DeleteFile(Root + 'maintenance\unins000.dat');
  if PlainPath(Root + 'maintenance') then RemoveDir(Root + 'maintenance');
  if PlainPath(Root + 'runtime') then RemoveDir(Root + 'runtime');
  if PlainPath(Root + 'licenses') then RemoveDir(Root + 'licenses');
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Entries: TStringList;
begin
  if MoveSource = '' then Exit;
  if CurStep = ssInstall then RestorePending := True;
  if CurStep <> ssPostInstall then Exit;
  MigrationFailed := True;
  Entries := TStringList.Create;
  try
    MigrationFailed := not PackageFiles(Entries) or not VerifiedDestination(Entries);
    if MigrationFailed then
    begin
      SuppressibleMsgBox('新位置的安装文件校验失败，原目录已保留。请检查目标磁盘后重试。' + #13#10 +
        MoveSource, mbError, MB_OK, IDOK);
      Exit;
    end;
    RestorePending := False;
    if RetirePrevious then RetireFiles(Entries);
  finally
    Entries.Free;
  end;
end;

procedure DeinitializeSetup();
begin
  if RestorePending then RestorePreviousState();
end;

function CanLaunch(): Boolean;
begin
  Result := not MigrationFailed;
end;

function GetCustomSetupExitCode(): Integer;
begin
  if MigrationFailed then Result := 1 else Result := 0;
end;
