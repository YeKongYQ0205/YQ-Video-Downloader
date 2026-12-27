// Windows Settings and Start launch Inno directly. Give those users a review
// page before Inno's own final Yes/No prompt. The desktop has its own two steps.
function SetTimer(Wnd: HWND; Id: UINT_PTR; Delay: UINT; Callback: NativeInt): UINT_PTR;
  external 'SetTimer@user32.dll stdcall uninstallonly';

procedure UninstallBrand(Host: TSetupForm);
var
  Logo: TBitmapImage;
begin
  if not HighContrastActive then
  begin
    Host.StyleElements := [];
    Host.Color := Background;
  end;
  Logo := TBitmapImage.Create(Host);
  if not HighContrastActive then Logo.BackColor := Background;
  try
    Logo.PngImage.LoadFromFile(ExpandConstant('{app}\maintenance\brand.png'));
  except
    // A missing cosmetic resource must never block maintenance.
    Log('Uninstall logo unavailable');
  end;
  PlaceBrand(Host, Logo);
end;

procedure UninstallLabel(Host: TSetupForm; const Text: String; Y, Points: Integer; Bold: Boolean);
var
  LabelControl: TNewStaticText;
begin
  LabelControl := TNewStaticText.Create(Host);
  LabelControl.Parent := Host;
  LabelControl.Caption := Text;
  StyleLabel(LabelControl, Points, Bold);
  LabelControl.Left := ScaleX(30);
  LabelControl.Top := ScaleY(Y);
end;

var
  ReviewAccepted, Relocating, ClearSiteLogins, ClearSettings, ClearHistory: Boolean;
  ReviewNext: TBitmapButton;
  LoginChoice, SettingsChoice, HistoryChoice: TNewCheckBox;

procedure ReviewClick(Sender: TObject);
begin
  ReviewAccepted := Sender = ReviewNext;
  TSetupForm(TBitmapButton(Sender).Parent).Close;
end;

procedure ReviewKeyDown(Sender: TObject; var Key: Word; Shift: TShiftState);
begin
  if Shift <> [] then Exit;
  if (LoginChoice.Focused or SettingsChoice.Focused or HistoryChoice.Focused) and (Key <> 27) then Exit;
  if (Key <> 13) and (Key <> 27) and (Key <> 32) then Exit;
  ReviewAccepted := (Key <> 27) and ReviewNext.Focused;
  Key := 0;
  TSetupForm(Sender).Close;
end;

function ReviewButton(Dialog: TSetupForm; X, Y, W: Integer): TBitmapButton;
begin
  Result := TBitmapButton.Create(Dialog);
  Result.Parent := Dialog;
  Result.AutoSize := False;
  Result.SetBounds(X-2, Y-2, W+4, ScaleY(36)+4);
  Result.Cursor := crHand;
  Result.TabStop := True;
  Result.OnClick := @ReviewClick;
end;

function RemovalChoice(Dialog: TSetupForm; const Text: String; Y: Integer): TNewCheckBox;
begin
  Result := TNewCheckBox.Create(Dialog);
  Result.Parent := Dialog;
  Result.SetBounds(ScaleX(30), ScaleY(Y), Dialog.ClientWidth - ScaleX(60), ScaleY(26));
  Result.Font.Name := 'Microsoft YaHei UI';
  Result.Font.Size := 10;
  if not HighContrastActive then
  begin
    Result.StyleElements := [seClient, seBorder];
    Result.Font.Color := Ink;
    Result.Color := Background;
  end;
  Result.Caption := Text;
  Result.Cursor := crHand;
  Result.Checked := True;
end;

function InitializeUninstall(): Boolean;
var
  Dialog: TSetupForm;
  Cancel, Next: TNewButton;
  Back: TBitmapButton;
  Theme: String;
  X, Y, W: Integer;
begin
  Result := True;
  Theme := ExpandConstant('{param:YQTHEME|system}');
  SetColors((Theme = 'dark') or ((Theme <> 'light') and IsDarkInstallMode));
  // A relocation removes the old binaries only. The desktop passes explicit
  // choices after both confirmations. A silent uninstall has no optional consent.
  Relocating := UninstallSilent and (ExpandConstant('{param:YQMIGRATE|0}') = '1');
  ClearSiteLogins := ExpandConstant('{param:YQCLEARLOGINS|0}') = '1';
  ClearSettings := ExpandConstant('{param:YQCLEARSETTINGS|0}') = '1';
  ClearHistory := ExpandConstant('{param:YQCLEARHISTORY|0}') = '1';
  if UninstallSilent then Exit;
  Result := False;
  ReviewAccepted := False;
  Dialog := CreateCustomForm(480, 374, True, True);
  try
    Dialog.Caption := '卸载 {#Title}';
    UninstallBrand(Dialog);
    UninstallLabel(Dialog, '卸载前请确认', 98, 12, True);
    UninstallLabel(Dialog, '将移除程序、快捷方式、未完成的任务和临时文件。', 132, 10, False);
    UninstallLabel(Dialog, '已下载的视频、音频和附件会保留。', 158, 10, False);
    SettingsChoice := RemovalChoice(Dialog, '清除个人设置（含下载选项和默认保存位置）', 194);
    HistoryChoice := RemovalChoice(Dialog, '清除下载历史和检索记录（含查重记录和最近保存位置）', 226);
    LoginChoice := RemovalChoice(Dialog, '清除本机 YQ 中 bilibili 和抖音的登录信息', 258);
    W := ScaleX(94);
    X := Dialog.ClientWidth - ScaleX(30) - W;
    Y := Dialog.ClientHeight - ScaleY(60);
    if HighContrastActive then
    begin
      Cancel := PickerButton(Dialog, '取消', X - W - ScaleX(10), Y, W);
      Cancel.Cancel := True;
      Cancel.ModalResult := mrCancel;
      Next := PickerButton(Dialog, '继续', X, Y, W);
      Next.ModalResult := mrOk;
      Dialog.ActiveControl := Cancel;
    end else
    begin
      Back := ReviewButton(Dialog, X - W - ScaleX(10), Y, W);
      PaintButton(Back, '取消', Surface, Edge, Ink);
      ReviewNext := ReviewButton(Dialog, X, Y, W);
      PaintButton(ReviewNext, '继续', Primary, Primary, clWhite);
      Dialog.ActiveControl := Back;
      Dialog.KeyPreview := True;
      Dialog.OnKeyDown := @ReviewKeyDown;
    end;
    Dialog.FlipAndCenterIfNeeded(False, nil, False);
    Result := (Dialog.ShowModal = mrOk) or ReviewAccepted;
    ClearSettings := Result and SettingsChoice.Checked;
    ClearHistory := Result and HistoryChoice.Checked;
    ClearSiteLogins := Result and LoginChoice.Checked;
  finally
    Dialog.Free;
  end;
end;

// Run only after the final Yes/No and mutex checks, while the packaged
// WebView2 libraries still exist. Cancellation never enters this step.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Cleaner, Args, Error: String;
  Code: Integer;
begin
  if (CurUninstallStep <> usUninstall) or Relocating then Exit;
  Cleaner := ExpandConstant('{app}\runtime\YQClearLogins.exe');
  Args := '--uninstall';
  if ClearSettings then Args := Args + ' --settings';
  if ClearHistory then Args := Args + ' --history';
  if ClearSiteLogins then Args := Args + ' --logins';
  CreateMutex('Local\{#ApplicationId}.ClearLogins');
  repeat
    Error := '未能完全清除任务、临时文件或已选择的数据。' + #13#10#13#10 +
      '请退出 YQ 并关闭占用文件的程序后重试。如果程序文件缺失，请先覆盖安装以修复。';
    try
      if FileExists(Cleaner) and (CompareText(GetSHA256OfFile(Cleaner), '{#LoginCleanerHash}') = 0) and
        Exec(Cleaner, Args, ExtractFileDir(Cleaner), SW_HIDE, ewWaitUntilTerminated, Code) then
      begin
        if Code = 0 then Exit;
        if Code = 3 then
        begin
          Log('WebView2 disk cache cleanup incomplete. Continuing uninstall.');
          SuppressibleMsgBox('浏览器缓存未能完全清除，将继续卸载。' + #13#10 +
            '这不影响已选择的数据清理。', mbInformation, MB_OK, IDOK);
          Exit;
        end;
        if Code = 4 then
          Error := '未能完全清除所选的浏览器设置或登录信息。' + #13#10#13#10 +
            '请关闭占用程序后重试。如 WebView2 运行时损坏，请先修复，或取消卸载后重新选择要保留的数据。';
      end;
    except
      Log('Uninstall cleanup unavailable');
    end;
    if SuppressibleMsgBox(Error + #13#10 +
      '取消将停止卸载，已经清除的数据无法恢复。',
      mbError, MB_RETRYCANCEL, IDCANCEL) <> IDRETRY then Abort;
  until False;
end;

// There is no CurUninstallProgressChanged event. Mirror Inno's actual position
// on the UI thread for the lifetime of the progress window.
procedure RefreshRemovalBar(Wnd: HWND; Msg: UINT; Id: UINT_PTR; Ticks: DWORD);
begin
  with UninstallProgressForm.ProgressBar do
    PaintProgress(ProgressTrack, Position, Max);
end;

procedure InitializeUninstallProgressForm;
begin
  with UninstallProgressForm do
  begin
    Caption := '卸载 {#Title}';
    ClientWidth := ScaleX(480);
    ClientHeight := ScaleY(208);
    OuterNotebook.Visible := False;
    Bevel.Visible := False;
    CancelButton.Visible := False;
    UninstallBrand(UninstallProgressForm);
    UninstallLabel(UninstallProgressForm, '正在卸载…', 98, 11, True);
    UninstallLabel(UninstallProgressForm, '已下载的视频、音频和附件会保留。', 155, 10, False);
    ProgressBar.Parent := UninstallProgressForm;
    ProgressBar.SetBounds(ScaleX(30), ScaleY(134), ClientWidth - ScaleX(60), ScaleY(7));
    if not HighContrastActive then
    begin
      ProgressTrack := TBitmapImage.Create(UninstallProgressForm);
      ProgressTrack.Parent := UninstallProgressForm;
      ProgressTrack.AutoSize := False;
      ProgressTrack.SetBounds(ProgressBar.Left, ProgressBar.Top, ProgressBar.Width, ProgressBar.Height);
      DrawSurface(ProgressTrack.Bitmap, ProgressTrack.Width, ProgressTrack.Height, ProgressTrack.Height, Track, Track);
      ProgressTrack.Visible := SetTimer(Handle, 41701, 65, CreateCallback(@RefreshRemovalBar)) <> 0;
      ProgressBar.Visible := not ProgressTrack.Visible;
    end;
  end;
end;
