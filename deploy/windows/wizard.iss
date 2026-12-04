const
  Background = $151915;
  SidebarColor = $232C23;
  FooterColor = $181D18;
  CardColor = $1E241D;
  FieldColor = $1A1F19;
  EdgeColor = $3B483A;
  TextColor = $EDF4F2;
  SecondaryText = $B9C4BB;
  AccentColor = $A2FDD0;
  SelectedColor = $253627;
  DangerColor = $ABB0F7;
  DangerSurface = $262438;
  InfoColor = $A69998;
  InteractiveUninstall = '/BOTORAUI';
  InteractiveUpdate = '/BOTORAUPDATE';
  UpdateNoLaunch = '/BOTORANOLAUNCH';

var
  Body, Footer, OptionsPage, ProgressPage, CompletePage: TPanel;
  InstallButtonOutline: TPanel;
  StepLabels: array[0..2] of TNewStaticText;
  StepDots: array[0..2] of TPanel;
  ProgressText, ProgressDetail, ProgressPercent, CompleteHeading, CompleteDetail: TNewStaticText;
  DataResult, ErrorText: TNewStaticText;
  ProgramPathText: TNewStaticText;
  ProgressFill, ProgressTrack, WarningCard, KeepCard, DeleteCard, DataLocation: TPanel;
  KeepOption, DeleteOption: TNewRadioButton;
  DesktopOption: TNewCheckBox;
  UninstallWindow: TSetupForm;
  OpenButton, UninstallButton, UninstallCancel: TNewButton;
  OpenAfterInstall: Boolean;
  RemoveData, ShowUninstall, UninstallBusy, UninstallAccepted, UpdatingOptions: Boolean;
  ProgressParent: TPanel;

procedure Bounds(Control: TControl; X, Y, W, H: Integer);
begin
  Control.SetBounds(ScaleX(X), ScaleY(Y), ScaleX(W), ScaleY(H));
end;

function Panel(Parent: TWinControl; X, Y, W, H: Integer; Color: TColor): TPanel;
begin
  Result := TPanel.Create(Parent);
  Result.Parent := Parent;
  Result.BevelOuter := bvNone;
  Result.ParentBackground := False;
  Result.StyleElements := [];
  Result.Color := Color;
  Bounds(Result, X, Y, W, H);
end;

procedure SetFont(Font: TFont; Size: Integer; Color: TColor; Bold: Boolean);
begin
  Font.Name := 'Microsoft YaHei UI';
  Font.Height := -ScaleY(Size);
  Font.Color := Color;
  if Bold then Font.Style := [fsBold] else Font.Style := [];
end;

function LabelText(Parent: TWinControl; X, Y, W, H: Integer; const Caption: String;
  Size: Integer; Color: TColor; Bold: Boolean): TNewStaticText;
begin
  Result := TNewStaticText.Create(Parent);
  Result.Parent := Parent;
  Result.StyleElements := [];
  Result.ShowAccelChar := False;
  Result.AutoSize := False;
  Result.WordWrap := True;
  Result.Caption := Caption;
  if Parent is TPanel then Result.Color := TPanel(Parent).Color;
  SetFont(Result.Font, Size, Color, Bold);
  Bounds(Result, X, Y, W, H);
end;

function ActionButton(Parent: TWinControl; X, Y, W, H: Integer;
  const Caption: String; Clicked: TNotifyEvent): TNewButton;
begin
  Result := TNewButton.Create(Parent);
  Result.Parent := Parent;
  Result.Caption := Caption;
  Result.OnClick := Clicked;
  Result.TabStop := True;
  SetFont(Result.Font, 14, TextColor, False);
  Bounds(Result, X, Y, W, H);
end;

procedure DrawLogo(Parent: TWinControl; const FileName: String);
var
  Image: TBitmapImage;
  Plate: TPanel;
begin
  Plate := Panel(Parent, 52, 43, 114, 114, SelectedColor);
  RoundControl(Plate, 31);
  if not FileExists(FileName) then exit;
  Image := TBitmapImage.Create(Plate);
  Image.Parent := Plate;
  Image.AutoSize := False;
  Image.Stretch := True;
  Image.PngImage.LoadFromFile(FileName);
  Bounds(Image, 12, 12, 90, 90);
end;

procedure MakeChrome(Form: TSetupForm; Uninstall: Boolean; const Logo: String);
var
  Rail: TPanel;
  Index, Y: Integer;
  StepName: String;
begin
  Form.BorderStyle := bsSingle;
  Form.BorderIcons := [biSystemMenu];
  Form.CenterOnShow := True;
  Form.ClientWidth := ScaleX(800);
  Form.ClientHeight := ScaleY(476);
  if Uninstall then Form.Caption := 'Botora 卸载程序'
  else Form.Caption := 'Botora 安装程序';

  Rail := Panel(Form, 0, 0, 220, 476, SidebarColor);
  DrawLogo(Rail, Logo);
  Panel(Rail, 37, 226, 1, 108, EdgeColor);
  for Index := 0 to 2 do begin
    case Index of
      0: if Uninstall then StepName := '卸载选项' else StepName := '安装位置';
      1: if Uninstall then StepName := '卸载进度' else StepName := '安装进度';
      2: StepName := '完成';
    end;
    Y := 216 + Index * 54;
    StepDots[Index] := Panel(Rail, 30, Y + 3, 15, 15, EdgeColor);
    RoundControl(StepDots[Index], 16);
    StepLabels[Index] := LabelText(Rail, 62, Y, 132, 26, StepName, 14, SecondaryText, False);
  end;
  Panel(Rail, 26, 409, 168, 1, EdgeColor);
  LabelText(Rail, 26, 423, 180, 20, '{#BotoraVersion}  ·  Windows x64', 11, InfoColor, False);
  Panel(Form, 220, 0, 1, 476, EdgeColor);
  Body := Panel(Form, 221, 0, 579, 404, Background);
  Panel(Form, 221, 404, 579, 1, EdgeColor);
  Footer := Panel(Form, 221, 405, 579, 71, FooterColor);
  OptionsPage := Panel(Body, 0, 0, 579, 404, Background);
  ProgressPage := Panel(Body, 0, 0, 579, 404, Background);
  CompletePage := Panel(Body, 0, 0, 579, 404, Background);
end;

procedure SetStage(Stage: Integer);
var
  Index: Integer;
begin
  OptionsPage.Visible := Stage = 0;
  ProgressPage.Visible := Stage = 1;
  CompletePage.Visible := Stage = 2;
  for Index := 0 to 2 do begin
    if Index = Stage then begin
      StepDots[Index].Color := AccentColor;
      SetFont(StepLabels[Index].Font, 14, TextColor, True);
    end else begin
      if Index < Stage then StepDots[Index].Color := $558460
      else StepDots[Index].Color := EdgeColor;
      SetFont(StepLabels[Index].Font, 14, SecondaryText, False);
    end;
  end;
end;

function PathCard(Parent: TWinControl; Y: Integer; const Caption, Path: String): TNewStaticText;
var
  Border, Card: TPanel;
begin
  Border := Panel(Parent, 35, Y, 508, 61, EdgeColor);
  RoundControl(Border, 17);
  Card := Panel(Border, 1, 1, 506, 59, CardColor);
  RoundControl(Card, 16);
  LabelText(Card, 13, 9, 480, 20, Caption, 12, SecondaryText, True);
  Result := LabelText(Card, 13, 29, 480, 24, Path, 13, TextColor, False);
end;

procedure ProgressAndCompletion(Uninstall: Boolean);
var
  Activity, Completion: String;
begin
  if Uninstall then begin
    Activity := '正在卸载 Botora';
    Completion := '卸载完成';
  end else begin
    Activity := '正在安装 Botora';
    Completion := '安装完成';
  end;
  LabelText(ProgressPage, 35, 39, 508, 48, Activity, 32, TextColor, True);
  LabelText(ProgressPage, 35, 93, 508, 25, '请保持此窗口打开。', 15, SecondaryText, False);
  ProgressParent := Panel(ProgressPage, 35, 154, 508, 113, CardColor);
  ProgressText := LabelText(ProgressParent, 17, 13, 385, 26, '', 15, TextColor, True);
  ProgressDetail := LabelText(ProgressParent, 17, 73, 474, 24, '', 13, SecondaryText, False);
  if not Uninstall then begin
    ProgressPercent := LabelText(ProgressParent, 407, 13, 84, 24, '0%', 15, AccentColor, True);
    ProgressPercent.Alignment := taRightJustify;
    ProgressTrack := Panel(ProgressParent, 17, 48, 474, 7, EdgeColor);
    ProgressFill := Panel(ProgressTrack, 0, 0, 0, 7, AccentColor);
    ProgramPathText := PathCard(ProgressPage, 295, '安装位置', '');
  end;

  CompleteHeading := LabelText(CompletePage, 35, 90, 508, 49, Completion, 32, TextColor, True);
  CompleteDetail := LabelText(CompletePage, 35, 144, 508, 42, '', 15, SecondaryText, False);
  if Uninstall then
    DataResult := PathCard(CompletePage, 213, '保留的数据目录', BotoraDataLabel)
  else begin
    DataResult := PathCard(CompletePage, 213, '安装位置', '');
    CompleteDetail.Caption := '现在可以在默认浏览器中打开 Botora。';
  end;
end;

procedure ChooseInstallDirectory(Sender: TObject);
var
  Path: String;
begin
  Path := WizardDirValue;
  if BrowseForFolder('选择安装位置', Path, True) then begin
    WizardForm.DirEdit.Text := Path;
    ErrorText.Caption := '';
  end;
end;

procedure OpenInstalledBotora(Sender: TObject);
var
  FinishClick: TNotifyEvent;
begin
  OpenAfterInstall := True;
  FinishClick := WizardForm.NextButton.OnClick;
  FinishClick(WizardForm.NextButton);
end;

procedure ToggleDesktopShortcut(Sender: TObject);
begin
  DesktopOption.Checked := not DesktopOption.Checked;
end;

procedure InitializeWizard;
var
  Field, LocalCard: TPanel;
begin
  ExtractTemporaryFile('botora-logo.png');
  WizardForm.OuterNotebook.Hide;
  WizardForm.Bevel.Hide;
  MakeChrome(WizardForm, False, ExpandConstant('{tmp}\botora-logo.png'));
  ProgressAndCompletion(False);
  LabelText(OptionsPage, 35, 39, 508, 48, '安装 Botora', 32, TextColor, True);
  LabelText(OptionsPage, 35, 121, 508, 25, '安装位置', 14, TextColor, True);
  Field := Panel(OptionsPage, 35, 146, 410, 46, EdgeColor);
  RoundControl(Field, 16);
  Field := Panel(Field, 1, 1, 408, 44, FieldColor);
  RoundControl(Field, 15);
  WizardForm.DirEdit.Parent := Field;
  WizardForm.DirEdit.Anchors := [akLeft, akTop];
  WizardForm.DirEdit.StyleElements := [];
  WizardForm.DirEdit.Color := FieldColor;
  WizardForm.DirEdit.BorderStyle := bsNone;
  WizardForm.DirEdit.AutoSelect := False;
  SetFont(WizardForm.DirEdit.Font, 13, TextColor, False);
  Bounds(WizardForm.DirEdit, 13, 12, 382, 25);
  ActionButton(OptionsPage, 455, 146, 88, 46, '浏览', @ChooseInstallDirectory);
  DesktopOption := TNewCheckBox.Create(OptionsPage);
  DesktopOption.Parent := OptionsPage;
  DesktopOption.Caption := '在桌面创建快捷方式';
  DesktopOption.StyleElements := [];
  DesktopOption.Color := Background;
  DesktopOption.TabStop := True;
  SetFont(DesktopOption.Font, 14, TextColor, False);
  Bounds(DesktopOption, 36, 214, 18, 27);
  LabelText(OptionsPage, 62, 218, 270, 25, '在桌面创建快捷方式', 14, TextColor, False).OnClick := @ToggleDesktopShortcut;
  DesktopOption.Checked := FileExists(ExpandConstant('{#BotoraDesktopLink}.lnk'));
  LocalCard := TPanel(PathCard(OptionsPage, 279, '本地数据目录', BotoraDataLabel).Parent);
  LabelText(LocalCard, 318, 21, 175, 23, '设置、对话和工作区', 12, InfoColor, False).Alignment := taRightJustify;
  ErrorText := LabelText(OptionsPage, 35, 352, 508, 43, '', 13, DangerColor, False);

  InstallButtonOutline := Panel(Footer, 431, 15, 112, 40, AccentColor);
  RoundControl(InstallButtonOutline, 12);
  InstallButtonOutline.Hide;
  WizardForm.NextButton.Parent := Footer;
  WizardForm.NextButton.Anchors := [akLeft, akTop];
  WizardForm.CancelButton.Parent := Footer;
  WizardForm.CancelButton.Anchors := [akLeft, akTop];
  SetFont(WizardForm.NextButton.Font, 14, TextColor, True);
  SetFont(WizardForm.CancelButton.Font, 14, TextColor, False);
  OpenButton := ActionButton(Footer, 397, 15, 146, 40, '打开 Botora', @OpenInstalledBotora);
  SetStage(0);
end;

function IsUpdateMode: Boolean;
begin
  Result := HasArgument(InteractiveUpdate);
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := (PageID = wpSelectTasks) or (IsUpdateMode and (PageID = wpSelectDir));
end;

function NextButtonClick(CurPageID: Integer): Boolean;
begin
  Result := True;
  if CurPageID <> wpSelectDir then exit;
  ErrorText.Caption := InstallationProblem(WizardDirValue);
  Result := ErrorText.Caption = '';
  if not Result then begin
    if WizardSilent then Log(ErrorText.Caption);
    exit;
  end;
  if not WizardSilent then begin
    if DesktopOption.Checked then WizardSelectTasks('desktopicon')
    else WizardSelectTasks('');
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := InstallationProblem(WizardDirValue);
  if (Result = '') and ProgramInUse(WizardDirValue) then
    Result := '请先关闭正在运行的 Botora，再继续安装。';
end;

#ifdef BotoraAutoStartKey
function EnableDefaultAutoStart: Boolean;
begin
  Result := not FileExists(ExpandConstant('{#BotoraDataDir}\botora.sqlite'));
end;

procedure RemoveAutoStart;
var
  Command: String;
begin
  if RegQueryStringValue(HKCU64, '{#BotoraAutoStartKey}', 'Botora', Command)
    and (CompareText(Command, '"' + ExpandConstant('{app}\botora-tray.exe') + '"') = 0) then
    if not RegDeleteValue(HKCU64, '{#BotoraAutoStartKey}', 'Botora') then
      Log('无法移除 Botora 开机启动项。');
end;
#endif

procedure CancelButtonClick(CurPageID: Integer; var Cancel, Confirm: Boolean);
begin
  Confirm := False;
  if CurPageID = wpInstalling then Cancel := False;
end;

procedure CurPageChanged(CurPageID: Integer);
begin
  WizardForm.BackButton.Hide;
  OpenButton.Hide;
  InstallButtonOutline.Hide;
  Bounds(WizardForm.CancelButton, 337, 15, 82, 40);
  WizardForm.CancelButton.Caption := '取消';
  if CurPageID = wpInstalling then begin
    SetStage(1);
    if IsUpdateMode then begin
      ProgressText.Caption := '正在更新 Botora';
      ProgressDetail.Caption := '更新完成后将自动重启托盘服务。';
    end else begin
      ProgressText.Caption := '正在复制程序文件';
      ProgressDetail.Caption := '接下来将创建启动入口。';
    end;
    ProgramPathText.Caption := WizardDirValue;
    WizardForm.CancelButton.Caption := '关闭';
    WizardForm.CancelButton.Enabled := False;
    Bounds(WizardForm.CancelButton, 455, 15, 88, 40);
  end else if CurPageID = wpFinished then begin
    SetStage(2);
    DataResult.Caption := WizardDirValue;
    WizardForm.CancelButton.Hide;
    WizardForm.NextButton.Caption := '关闭';
    SetWindowRgn(WizardForm.NextButton.Handle, 0, True);
    Bounds(WizardForm.NextButton, 303, 15, 82, 40);
    OpenButton.Show;
  end else begin
    SetStage(0);
    InstallButtonOutline.Show;
    FitOutlinedButton(WizardForm.NextButton, InstallButtonOutline);
    WizardForm.NextButton.BringToFront;
    WizardForm.NextButton.Caption := '安装';
  end;
end;

procedure CurInstallProgressChanged(CurProgress, MaxProgress: Integer);
var
  Percent: Integer;
begin
  if MaxProgress <= 0 then exit;
  Percent := Round(100.0 * CurProgress / MaxProgress);
  ProgressPercent.Caption := IntToStr(Percent) + '%';
  ProgressFill.Width := (ProgressTrack.Width * Percent) div 100;
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Code: Integer;
  Directory: String;
begin
  if CurStep = ssPostInstall then begin
    if not RegWriteStringValue(HKCU64, UninstallKey, 'UninstallString',
      AddQuotes(ExpandConstant('{uninstallexe}')) + ' /VERYSILENT ' + InteractiveUninstall) then
      Log('无法更新 Botora 卸载入口。');
  end else if (CurStep = ssDone) and (OpenAfterInstall or (WizardSilent and IsUpdateMode and not HasArgument(UpdateNoLaunch))) then begin
    Directory := ExpandConstant('{app}');
    if not Exec(AddBackslash(Directory) + 'botora-tray.exe', '-open', Directory,
      SW_SHOWNORMAL, ewNoWait, Code) then
      MsgBox('无法打开 Botora。可以从 Windows 开始菜单重试。', mbError, MB_OK);
  end;
end;

procedure UpdateRemovalChoice(Value: Boolean);
begin
  UpdatingOptions := True;
  RemoveData := Value;
  KeepOption.Checked := not Value;
  DeleteOption.Checked := Value;
  if Value then begin
    KeepCard.Color := CardColor;
    DeleteCard.Color := DangerSurface;
    UninstallButton.Caption := '卸载并删除数据';
    Bounds(UninstallButton, 389, 15, 154, 40);
    Bounds(UninstallCancel, 295, 15, 82, 40);
  end else begin
    KeepCard.Color := SelectedColor;
    DeleteCard.Color := CardColor;
    UninstallButton.Caption := '卸载';
    Bounds(UninstallButton, 431, 15, 112, 40);
    Bounds(UninstallCancel, 337, 15, 82, 40);
  end;
  KeepOption.Color := KeepCard.Color;
  DeleteOption.Color := DeleteCard.Color;
  WarningCard.Visible := Value;
  DataLocation.Visible := not Value;
  ErrorText.Caption := '';
  UpdatingOptions := False;
end;

procedure KeepLocally(Sender: TObject);
begin
  if not UpdatingOptions then UpdateRemovalChoice(False);
end;

procedure DeleteLocally(Sender: TObject);
begin
  if not UpdatingOptions then UpdateRemovalChoice(True);
end;

procedure BeginUninstall(Sender: TObject);
begin
  ErrorText.Caption := '';
  if ProgramInUse(ExpandConstant('{app}')) then
    ErrorText.Caption := '请先关闭正在运行的 Botora，再继续卸载。'
  else if RemoveData then
    ErrorText.Caption := DataRemovalProblem;
  if ErrorText.Caption = '' then begin
    UninstallAccepted := True;
    UninstallWindow.Close;
  end;
end;

function RemovalOption(Parent: TPanel; const Caption, Detail: String;
  Clicked: TNotifyEvent): TNewRadioButton;
begin
  Parent.OnClick := Clicked;
  Result := TNewRadioButton.Create(Parent);
  Result.Parent := Parent;
  Result.StyleElements := [];
  Result.Color := Parent.Color;
  Result.Caption := Caption;
  Result.OnClick := Clicked;
  Result.TabStop := True;
  SetFont(Result.Font, 14, TextColor, True);
  Bounds(Result, 14, 19, 18, 24);
  LabelText(Parent, 46, 9, 447, 23, Caption, 14, TextColor, True).OnClick := Clicked;
  LabelText(Parent, 46, 33, 447, 23, Detail, 13, SecondaryText, False).OnClick := Clicked;
end;

procedure UninstallCloseQuery(Sender: TObject; var CanClose: Boolean);
begin
  CanClose := not UninstallBusy;
end;

function InitializeUninstall: Boolean;
begin
  Result := True;
  ShowUninstall := not UninstallSilent or HasArgument(InteractiveUninstall);
  if not ShowUninstall then begin
    if ProgramInUse(ExpandConstant('{app}')) then begin
      Log('请先关闭正在运行的 Botora，再继续卸载。');
      Result := False;
    end;
#ifdef BotoraAcceptanceRoot
    if Result and HasArgument('/BOTORAACCEPTANCEDELETEDATA') then begin
      Result := DataRemovalProblem = '';
      RemoveData := Result;
    end;
#endif
    exit;
  end;
  UninstallWindow := CreateCustomForm(800, 476, True, True);
  UninstallWindow.OnCloseQuery := @UninstallCloseQuery;
  MakeChrome(UninstallWindow, True, ExpandConstant('{app}\botora-logo.png'));
  ProgressAndCompletion(True);
  LabelText(OptionsPage, 35, 39, 508, 48, '卸载 Botora', 32, TextColor, True);
  LabelText(OptionsPage, 35, 121, 508, 25, '卸载后的本地数据', 14, TextColor, True);
  KeepCard := Panel(OptionsPage, 35, 146, 508, 62, SelectedColor);
  RoundControl(KeepCard, 17);
  KeepOption := RemovalOption(KeepCard, '保留本地数据', '重新安装后可继续使用设置、对话和工作区。', @KeepLocally);
  DeleteCard := Panel(OptionsPage, 35, 215, 508, 62, CardColor);
  RoundControl(DeleteCard, 17);
  DeleteOption := RemovalOption(DeleteCard, '删除本地数据', '清除保存在本机的 Botora 数据。', @DeleteLocally);
  WarningCard := Panel(OptionsPage, 35, 293, 508, 56, DangerSurface);
  RoundControl(WarningCard, 17);
  LabelText(WarningCard, 14, 7, 482, 21, '此操作无法撤销', 13, DangerColor, True);
  LabelText(WarningCard, 14, 30, 482, 21, '设置、对话、浏览器配置和工作区文件将永久删除。', 13, DangerColor, False);
  DataLocation := Panel(OptionsPage, 35, 305, 508, 43, Background);
  LabelText(DataLocation, 0, 0, 70, 22, '数据位置', 13, SecondaryText, False);
  LabelText(DataLocation, 83, 0, 425, 42, BotoraDataLabel, 13, InfoColor, False);
  ErrorText := LabelText(OptionsPage, 35, 357, 508, 43, '', 13, DangerColor, False);
  UninstallCancel := ActionButton(Footer, 337, 15, 82, 40, '取消', nil);
  UninstallCancel.Cancel := True;
  UninstallCancel.ModalResult := mrCancel;
  UninstallButton := ActionButton(Footer, 431, 15, 112, 40, '卸载', @BeginUninstall);
  SetStage(0);
  UpdateRemovalChoice(False);
#ifdef BotoraAcceptanceRoot
  if HasArgument('/BOTORAACCEPTANCEDELETEDATA') then begin
    UpdateRemovalChoice(True);
    BeginUninstall(UninstallButton);
    Result := UninstallAccepted;
    exit;
  end;
#endif
  UninstallWindow.ActiveControl := KeepOption;
  UninstallWindow.ShowModal;
  Result := UninstallAccepted;
end;

procedure InitializeUninstallProgressForm;
begin
  if not ShowUninstall then exit;
  UninstallBusy := True;
  SetStage(1);
  UninstallCancel.Hide;
  UninstallButton.Enabled := False;
  UninstallButton.Caption := '关闭';
  Bounds(UninstallButton, 455, 15, 88, 40);
  ProgressText.Caption := '正在移除程序文件';
  ProgressDetail.Caption := '正在清理安装目录和快捷方式。';
  if UninstallSilent then begin
    UninstallProgressForm.ProgressBar.Parent := ProgressParent;
    UninstallProgressForm.ProgressBar.Anchors := [akLeft, akTop];
    Bounds(UninstallProgressForm.ProgressBar, 17, 47, 474, 12);
    UninstallWindow.Show;
    UninstallWindow.Update;
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  RemovalError: String;
  ProgramRemains: Boolean;
begin
  if CurUninstallStep <> usPostUninstall then exit;
  ProgramRemains := FileExists(ExpandConstant('{app}\botora.exe'))
    or FileExists(ExpandConstant('{app}\botora-tray.exe'));
#ifdef BotoraAutoStartKey
  if not ProgramRemains then RemoveAutoStart;
#endif
  RemovalError := '';
  if RemoveData and not ProgramRemains then begin
    if ShowUninstall then begin
      ProgressText.Caption := '正在删除本地数据';
      ProgressDetail.Caption := 'Botora 程序和快捷方式已移除。';
      UninstallWindow.Update;
    end;
    RemovalError := RemoveLocalData;
  end;
  if not ShowUninstall then begin
    if RemovalError <> '' then Log(RemovalError);
    exit;
  end;
  UninstallBusy := False;
  DataResult.Parent.Parent.Visible := not RemoveData or (RemovalError <> '') or ProgramRemains;
  if ProgramRemains then begin
    CompleteHeading.Caption := '卸载未完成';
    CompleteDetail.Caption := '程序文件仍在安装目录中。请先关闭正在运行的 Botora。';
  end else if RemovalError <> '' then begin
    CompleteHeading.Caption := '本地数据未全部删除';
    CompleteDetail.Caption := RemovalError;
  end else if RemoveData then
    CompleteDetail.Caption := 'Botora 程序、快捷方式和本地数据已移除。'
  else
    CompleteDetail.Caption := 'Botora 程序和快捷方式已移除，本地数据已保留。';
  SetStage(2);
  UninstallWindow.Hide;
  UninstallButton.Enabled := True;
  UninstallButton.OnClick := nil;
  UninstallButton.Caption := '关闭';
  UninstallButton.ModalResult := mrOK;
  UninstallButton.Default := True;
  Bounds(UninstallButton, 447, 15, 96, 40);
  UninstallWindow.ShowModal;
end;

procedure DeinitializeUninstall;
begin
  if UninstallWindow <> nil then UninstallWindow.Free;
end;
