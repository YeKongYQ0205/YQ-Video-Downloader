// Only a drive root implies the product folder. Keep an explicit subfolder
// intact, including when the user opens the dialog again.
function InstallationPath(const Value: String): String;
var
  Drive: String;
begin
  Result := Trim(Value);
  Drive := Uppercase(RemoveBackslash(Result));
  if (Length(Drive) = 2) and (Drive[2] = ':') and
    (Drive[1] >= 'A') and (Drive[1] <= 'Z') then
    Result := Drive + '\{#InstallFolder}';
end;

type
  TPickerMonitorInfo = record
    Size: Cardinal;
    Monitor, Work: TRect;
    Flags: Cardinal;
  end;

function MonitorFromWindow(Window: HWND; Flags: Cardinal): THandle;
  external 'MonitorFromWindow@user32.dll stdcall';
function GetMonitorInfo(Monitor: THandle; var Info: TPickerMonitorInfo): BOOL;
  external 'GetMonitorInfoW@user32.dll stdcall';

procedure SizePicker(Dialog: TSetupForm);
var
  Info: TPickerMonitorInfo;
  W, H: Integer;
begin
  Dialog.BorderStyle := bsSizeable;
  Dialog.BorderIcons := [biSystemMenu, biMaximize];
  Dialog.ClientWidth := WizardForm.ClientWidth;
  Dialog.Constraints.MinWidth := ScaleX(380);
  Dialog.Constraints.MinHeight := ScaleY(280);
  // Account for the taskbar and non-client borders on small, high-DPI displays.
  Info.Size := SizeOf(Info);
  if GetMonitorInfo(MonitorFromWindow(WizardForm.Handle, 2), Info) then
  begin
    W := Info.Work.Right - Info.Work.Left;
    H := Info.Work.Bottom - Info.Work.Top;
    if Dialog.Width > W then Dialog.Width := W;
    if Dialog.Height > H then Dialog.Height := H;
  end;
end;

var
  PickerTree: TFolderTreeView;
  PickerPath: TNewPathEdit;
  PickerNew, PickerOK: TNewButton;

procedure PickerSelectionChanged(Sender: TObject);
begin
  PickerNew.Enabled := PickerTree.Directory <> '';
  PickerPath.Text := InstallationPath(PickerTree.Directory);
end;

procedure PickerTextChanged(Sender: TObject);
begin
  PickerOK.Enabled := Trim(PickerPath.Text) <> '';
end;

procedure NewFolderClick(Sender: TObject);
begin
  PickerTree.CreateNewDirectory('{#InstallFolder}');
end;

procedure CheckFolderName(Sender: TCustomFolderTreeView; var NewName: String; var Accept: Boolean);
begin
  NewName := Trim(NewName);
  Accept := (NewName <> '') and (Pos('\', NewName) = 0) and (Pos('/', NewName) = 0) and
    not PathHasInvalidCharacters(NewName, False);
  if not Accept then MsgBox(SetupMessage(msgInvalidDirName), mbError, MB_OK);
end;

function PickerButton(Dialog: TSetupForm; const Caption: String; X, Y, W: Integer): TNewButton;
begin
  Result := TNewButton.Create(Dialog);
  Result.Parent := Dialog;
  Result.Caption := Caption;
  Result.Font.Size := 10;
  Result.Cursor := crHand;
  Result.SetBounds(X, Y, W, ScaleY(32));
  Result.Anchors := [akRight, akBottom];
end;

procedure BrowseInstallationPath(Sender: TObject);
var
  Dialog: TSetupForm;
  PathLabel: TNewStaticText;
  Cancel: TNewButton;
  Margin, Right, Y, W: Integer;
  Initial, DriveRoot: String;
begin
  Dialog := CreateCustomForm(WizardWidth, 448, True, True);
  try
    Dialog.Caption := SetupMessage(msgBrowseDialogTitle);
    if not HighContrastActive then Dialog.Color := Background;
    SizePicker(Dialog);
    Margin := ScaleX(24);
    Right := Dialog.ClientWidth - Margin;
    PathLabel := TNewStaticText.Create(Dialog);
    PathLabel.Parent := Dialog;
    PathLabel.Caption := SetupMessage(msgBrowseDialogLabel);
    StyleLabel(PathLabel, 10, True);
    PathLabel.Left := Margin;
    PathLabel.Top := ScaleY(18);
    PickerPath := TNewPathEdit.Create(Dialog);
    PickerPath.Parent := Dialog;
    PathLabel.FocusControl := PickerPath;
    PickerPath.Font.Size := 10;
    PickerPath.SetBounds(Margin, PathLabel.Top + PathLabel.Height + ScaleY(8),
      Right - Margin, PickerPath.Height);
    PickerPath.Anchors := [akLeft, akTop, akRight];

    Y := Dialog.ClientHeight - ScaleY(52);
    PickerTree := TFolderTreeView.Create(Dialog);
    PickerTree.Parent := Dialog;
    PickerTree.Top := PickerPath.Top + PickerPath.Height + ScaleY(10);
    PickerTree.SetBounds(Margin, PickerTree.Top, Right - Margin, Y - ScaleY(16) - PickerTree.Top);
    PickerTree.Anchors := [akLeft, akTop, akRight, akBottom];

    W := ScaleX(88);
    PickerNew := PickerButton(Dialog, SetupMessage(msgButtonNewFolder), Margin, Y, ScaleX(108));
    PickerNew.Anchors := [akLeft, akBottom];
    PickerNew.OnClick := @NewFolderClick;
    PickerOK := PickerButton(Dialog, SetupMessage(msgButtonOK), Right - 2 * W - ScaleX(10), Y, W);
    PickerOK.Default := True;
    PickerOK.ModalResult := mrOK;
    Cancel := PickerButton(Dialog, SetupMessage(msgButtonCancel), Right - W, Y, W);
    Cancel.Cancel := True;
    Cancel.ModalResult := mrCancel;

    Initial := InstallationPath(WizardForm.DirEdit.Text);
    DriveRoot := AddBackslash(ExtractFileDrive(Initial));
    // A suggested folder need not exist yet. Show the drives immediately
    // without listing every folder on the default drive.
    if (Length(DriveRoot) = 3) and PathSame(Initial, DriveRoot + '{#InstallFolder}') then
      PickerTree.ChangeDirectory(DriveRoot, False)
    else
      PickerTree.ChangeDirectory(Initial, True);
    PickerNew.Enabled := PickerTree.Directory <> '';
    PickerTree.OnChange := @PickerSelectionChanged;
    PickerTree.OnRename := @CheckFolderName;
    PickerPath.Text := Initial;
    PickerPath.OnChange := @PickerTextChanged;
    PickerTextChanged(PickerPath);
    if PickerNew.Enabled then Dialog.ActiveControl := PickerTree
    else Dialog.ActiveControl := PickerPath;
    Dialog.FlipAndCenterIfNeeded(True, WizardForm, False);
    if Dialog.ShowModal = mrOK then
      WizardForm.DirEdit.Text := InstallationPath(PickerPath.Text);
  finally
    Dialog.Free;
  end;
end;
