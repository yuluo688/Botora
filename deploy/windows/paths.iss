const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{#BotoraAppId}_is1';
  FileAttributeReparsePoint = $400;
  InvalidFileAttributes = $FFFFFFFF;
  OpenExisting = 3;
  GenericReadWrite = $C0000000;

function GetFileAttributesW(const FileName: String): Cardinal;
  external 'GetFileAttributesW@kernel32.dll stdcall';
function CreateFileW(const FileName: String; Access, ShareMode: Cardinal; Security: NativeUInt;
  Creation, Flags: Cardinal; Template: NativeUInt): NativeUInt;
  external 'CreateFileW@kernel32.dll stdcall';
function CloseHandle(Handle: NativeUInt): Boolean;
  external 'CloseHandle@kernel32.dll stdcall';

function BotoraDataPath: String;
begin
  Result := ExpandConstant('{#BotoraDataDir}');
end;

function BotoraDataLabel: String;
begin
#ifdef BotoraAcceptanceRoot
  Result := BotoraDataPath;
#else
  Result := '%LOCALAPPDATA%\Botora';
#endif
end;

function NormalDirectory(const Directory: String): String;
begin
  Result := RemoveBackslashUnlessRoot(ExpandFileName(Directory));
end;

function AtOrBelow(const Path, Parent: String): Boolean;
var
  NormalPath, NormalParent: String;
begin
  NormalPath := Lowercase(NormalDirectory(Path));
  NormalParent := Lowercase(NormalDirectory(Parent));
  Result := (NormalPath = NormalParent)
    or (Pos(AddBackslash(NormalParent), NormalPath) = 1);
end;

function HasReparseComponent(const Path: String): Boolean;
var
  Current: String;
  Attributes: Cardinal;
begin
  Result := False;
  Current := NormalDirectory(Path);
  while Length(Current) > 3 do begin
    Attributes := GetFileAttributesW(Current);
    if (Attributes <> InvalidFileAttributes) and ((Attributes and FileAttributeReparsePoint) <> 0) then begin
      Result := True;
      exit;
    end;
    Current := RemoveBackslashUnlessRoot(ExtractFileDir(Current));
  end;
end;

function DirectoryHasEntries(const Directory: String): Boolean;
var
  Entry: TFindRec;
begin
  Result := False;
  if not FindFirst(AddBackslash(Directory) + '*', Entry) then exit;
  try
    repeat
      if (Entry.Name <> '.') and (Entry.Name <> '..') then begin
        Result := True;
        exit;
      end;
    until not FindNext(Entry);
  finally
    FindClose(Entry);
  end;
end;

function OpenFileBlocked(const Path: String): Boolean;
var
  Handle: NativeUInt;
begin
  Result := False;
  if not FileExists(Path) then exit;
  Handle := CreateFileW(Path, GenericReadWrite, 0, 0, OpenExisting, 0, 0);
  Result := Handle = NativeUInt(-1);
  if not Result then CloseHandle(Handle);
end;

function InstallationProblem(const Requested: String): String;
var
  Directory, Registered: String;
  AlreadyInstalled: Boolean;
begin
  Result := '请选择磁盘上的一个文件夹作为安装位置。';
  Directory := Trim(Requested);
  if Length(Directory) < 4 then exit;
  if (Directory[2] <> ':') or (Directory[3] <> '\') then exit;
  Directory := NormalDirectory(Directory);
  if Length(Directory) < 4 then exit;

  Result := '安装位置必须与 Botora 的本地数据目录分开。';
  if AtOrBelow(Directory, BotoraDataPath) or AtOrBelow(BotoraDataPath, Directory) then exit;

  Result := '请选择不含目录联接或符号链接的安装位置。';
  if HasReparseComponent(Directory) then exit;

  Result := '该安装位置已被文件占用。';
  if FileExists(Directory) then exit;

  AlreadyInstalled := RegQueryStringValue(HKCU64, UninstallKey, 'InstallLocation', Registered);
  if AlreadyInstalled and (Registered <> '') then begin
    Result := '请使用现有安装位置进行升级。更换位置前，请先卸载当前版本。';
    if CompareText(NormalDirectory(Registered), Directory) <> 0 then exit;
  end else begin
    Result := '请选择空文件夹，或在当前目录中新建一个 Botora 文件夹。';
    if DirectoryHasEntries(Directory) then exit;
  end;

  Result := '';
end;

function ProgramInUse(const Directory: String): Boolean;
begin
  Result := OpenFileBlocked(AddBackslash(Directory) + 'botora.exe')
    or OpenFileBlocked(AddBackslash(Directory) + 'botora-tray.exe');
end;

function DataRemovalProblem: String;
var
  DataPath: String;
begin
  Result := '';
  DataPath := BotoraDataPath;
  if not DirExists(DataPath) then exit;
  if HasReparseComponent(DataPath) then begin
    Result := '本地数据目录包含目录联接或符号链接，不能在此向导中删除。';
    exit;
  end;
  if OpenFileBlocked(AddBackslash(DataPath) + '.botora.lock')
    or OpenFileBlocked(AddBackslash(DataPath) + '.bothub.lock') then
    Result := '本地数据正在使用。请关闭使用该目录的 Botora，再重试。';
end;

function RemoveLocalData: String;
begin
  Result := DataRemovalProblem;
  if (Result = '') and DirExists(BotoraDataPath) then begin
    if not DelTree(BotoraDataPath, True, True, True) then
      Result := '有些本地数据未能删除。请检查数据目录后重试。';
  end;
end;

function HasArgument(const Value: String): Boolean;
var
  Index: Integer;
begin
  Result := True;
  for Index := 1 to ParamCount do
    if CompareText(ParamStr(Index), Value) = 0 then exit;
  Result := False;
end;
