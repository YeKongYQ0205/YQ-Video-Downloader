// One shared header and action row for location, progress and completion.
var
  DesktopShortcut: TNewCheckBox;
  ProgressText, PercentText: TNewStaticText;
  CloseButton: TNewButton;
  PrimaryButton: TBitmapButton;
  ProgressTrack: TBitmapImage;
  NativeNextClick: TNotifyEvent;
  PageWidth, PageHeight, Gutter, ButtonTop, ButtonHeight: Integer;
  Background, Surface, Ink, Edge, Track: TColor;

const
  WizardWidth = 576;
  Brand = $6952ED;
  Primary = $4C2FC8;

procedure SetColors(Dark: Boolean);
begin
  // The desktop CSS colours in Delphi's BGR order.
  if Dark then
  begin
    Background := $1C1615;
    Surface := $261F1D;
    Ink := $F7F4F4;
    Edge := $534642;
    Track := $4C3D38;
  end else
  begin
    Background := $F9F6F5;
    Surface := clWhite;
    Ink := $302423;
    Edge := $D2C6C2;
    Track := $EAE1DF;
  end;
end;

procedure DrawSurface(Bitmap: TBitmap; W, H, Radius: Integer; Fill, Outline: TColor);
begin
  Bitmap.Width := W;
  Bitmap.Height := H;
  with Bitmap.Canvas do
  begin
    Brush.Color := Background;
    Pen.Color := Background;
    Rectangle(0, 0, W, H);
    Brush.Color := Fill;
    Pen.Color := Outline;
    RoundRect(0, 0, W, H, Radius, Radius);
  end;
end;

procedure PaintButton(Button: TBitmapButton; const Text: String; Fill, Outline, TextColor: TColor);
var
  W, H: Integer;
begin
  Button.Caption := Text;
  W := Button.Width - 4;
  H := Button.Height - 4;
  DrawSurface(Button.Bitmap, W, H, ScaleY(15), Fill, Outline);
  with Button.Bitmap.Canvas do
  begin
    Font.Name := 'Microsoft YaHei UI';
    Font.Size := 10;
    Font.Style := [fsBold];
    Font.Color := TextColor;
    TextOut((W - TextWidth(Text)) div 2, (H - TextHeight(Text)) div 2, Text);
  end;
end;

procedure SetPrimaryCaption(const Text: String);
begin
  WizardForm.NextButton.Caption := Text;
  if HighContrastActive then Exit;
  PaintButton(PrimaryButton, Text, Primary, Primary, clWhite);
  PrimaryButton.Visible := True;
  WizardForm.NextButton.Visible := False;
end;

procedure StyleLabel(LabelControl: TNewStaticText; Points: Integer; Bold: Boolean);
begin
  LabelControl.Font.Name := 'Microsoft YaHei UI';
  LabelControl.Font.Size := Points;
  if Bold then LabelControl.Font.Style := [fsBold] else LabelControl.Font.Style := [];
  LabelControl.WordWrap := False;
  LabelControl.AutoSize := True;
  if not HighContrastActive then
  begin
    LabelControl.StyleElements := [seClient, seBorder];
    LabelControl.Color := Background;
    LabelControl.Font.Color := Ink;
  end;
end;

#include "location.iss"

procedure Advance(Sender: TObject);
begin
  if not WizardForm.NextButton.Enabled then Exit;
  // Inno validates the path before calling NextButtonClick. Leave typing
  // uninterrupted until the user commits the path, including with Enter.
  if WizardForm.CurPageID = wpSelectDir then
    WizardForm.DirEdit.Text := InstallationPath(WizardForm.DirEdit.Text);
  NativeNextClick(WizardForm.NextButton);
end;

procedure WizardKeyDown(Sender: TObject; var Key: Word; Shift: TShiftState);
begin
  if (Key <> 13) or (Shift <> []) or not PrimaryButton.Visible then Exit;
  if not (WizardForm.DirEdit.Focused or PrimaryButton.Focused or DesktopShortcut.Focused) then Exit;
  Key := 0;
  Advance(Sender);
end;

procedure PlaceBrand(Host: TSetupForm; Logo: TBitmapImage);
var
  TitleLabel: TNewStaticText;
  Left, Size: Integer;
begin
  TitleLabel := TNewStaticText.Create(Host);
  TitleLabel.Parent := Host;
  TitleLabel.Caption := '{#Title}';
  StyleLabel(TitleLabel, 18, True);
  Size := ScaleY(40);
  Left := (Host.ClientWidth - Size - ScaleX(10) - TitleLabel.Width) div 2;
  Logo.Parent := Host;
  Logo.AutoSize := False;
  Logo.Stretch := True;
  Logo.SetBounds(Left, ScaleY(34), Size, Size);
  TitleLabel.Left := Left + Size + ScaleX(10);
  TitleLabel.Top := Logo.Top + (Size - TitleLabel.Height) div 2;
end;

procedure PlaceButton(Button: TNewButton; Left, Width: Integer);
begin
  Button.SetBounds(Left, ButtonTop, Width, ButtonHeight);
  Button.Font.Size := 10;
  Button.Cursor := crHand;
end;

procedure CloseWithoutLaunching(Sender: TObject);
begin
  WizardForm.RunList.Checked[0] := False;
  WizardForm.NextButton.OnClick(WizardForm.NextButton);
end;

procedure FocusDirectory(Sender: TObject);
begin
  if WizardForm.DirEdit.CanFocus then WizardForm.ActiveControl := WizardForm.DirEdit;
end;

procedure InitializeWizard;
var
  PreviousTasks: String;
  Field: TBitmapImage;
  X, Y: Integer;
begin
  SetColors(IsDarkInstallMode);
  Gutter := ScaleX(36);
  PageWidth := ScaleX(WizardWidth) - 2 * Gutter;
  PageHeight := ScaleY(122);
  ButtonTop := ScaleY(234);
  ButtonHeight := ScaleY(36);
  with WizardForm do
  begin
    ClientWidth := PageWidth + 2 * Gutter;
    ClientHeight := ButtonTop + ButtonHeight + ScaleY(30);
    PlaceBrand(WizardForm, WizardSmallBitmapImage);
    MainPanel.Visible := False;
    OuterNotebook.SetBounds(Gutter, ScaleY(98), PageWidth, PageHeight);
    InnerNotebook.SetBounds(0, 0, PageWidth, PageHeight);

    SelectDirBitmapImage.Visible := False;
    SelectDirBrowseLabel.Visible := False;
    DiskSpaceLabel.Visible := False;
    StyleLabel(SelectDirLabel, 10, True);
    SelectDirLabel.Left := 0;
    SelectDirLabel.Top := 0;
    SelectDirLabel.FocusControl := DirEdit;

    X := PageWidth - ScaleX(75);
    Y := ScaleY(28);
    DirEdit.Font.Size := 9;
    DirEdit.AutoSelect := False;
    if not HighContrastActive then
    begin
      Field := TBitmapImage.Create(WizardForm);
      Field.Parent := SelectDirPage;
      Field.AutoSize := False;
      Field.Cursor := crIBeam;
      Field.OnClick := @FocusDirectory;
      Field.SetBounds(0, Y, X - ScaleX(8), ButtonHeight);
      DrawSurface(Field.Bitmap, Field.Width, Field.Height, ScaleY(14), Surface, Edge);
      DirEdit.StyleElements := [];
      DirEdit.BorderStyle := bsNone;
      DirEdit.AutoSize := False;
      DirEdit.Height := ScaleY(17);
      DirEdit.Color := Surface;
      DirEdit.Font.Color := Ink;
    end;
    DirEdit.SetBounds(ScaleX(10), Y + (ButtonHeight - DirEdit.Height) div 2, X - ScaleX(28), DirEdit.Height);
    if HighContrastActive then DirEdit.SetBounds(0, DirEdit.Top, X - ScaleX(8), DirEdit.Height);
    DirBrowseButton.SetBounds(X, Y, ScaleX(75), ButtonHeight);
    DirBrowseButton.Caption := '更改';
    DirBrowseButton.Cursor := crHand;
    DirBrowseButton.OnClick := @BrowseInstallationPath;
    DesktopShortcut := TNewCheckBox.Create(WizardForm);
    DesktopShortcut.Parent := SelectDirPage;
    DesktopShortcut.SetBounds(0, ScaleY(76), PageWidth, ScaleY(24));
    DesktopShortcut.Caption := '创建桌面快捷方式';
    DesktopShortcut.Cursor := crHand;
    RegQueryStringValue(HKCU, '{#UninstallKey}', 'Inno Setup: Deselected Tasks', PreviousTasks);
    DesktopShortcut.Checked := Pos(',desktopicon,', ',' + Lowercase(PreviousTasks) + ',') = 0;
    DesktopShortcut.Visible := not FileExists(ExpandConstant('{#DesktopDir}\{#Title}.lnk'));

    StatusLabel.Visible := False;
    FilenameLabel.Visible := False;
    ProgressText := TNewStaticText.Create(WizardForm);
    ProgressText.Parent := InstallingPage;
    ProgressText.Caption := '正在安装';
    StyleLabel(ProgressText, 11, True);
    ProgressText.Top := ScaleY(30);
    PercentText := TNewStaticText.Create(WizardForm);
    PercentText.Parent := InstallingPage;
    PercentText.Caption := '0%';
    StyleLabel(PercentText, 11, True);
    PercentText.Top := ProgressText.Top;
    PercentText.Left := PageWidth - PercentText.Width;
    ProgressGauge.SetBounds(0, ScaleY(65), PageWidth, ScaleY(7));
    ProgressTrack := TBitmapImage.Create(WizardForm);
    ProgressTrack.Parent := InstallingPage;
    ProgressTrack.AutoSize := False;
    ProgressTrack.SetBounds(0, ProgressGauge.Top, PageWidth, ProgressGauge.Height);
    ProgressTrack.Visible := not HighContrastActive;
    ProgressGauge.Visible := not ProgressTrack.Visible;
    DrawSurface(ProgressTrack.Bitmap, PageWidth, ProgressTrack.Height, ProgressTrack.Height, Track, Track);

    PlaceButton(NextButton, Gutter + PageWidth - ScaleX(112), ScaleX(112));
    NextButton.Font.Style := [fsBold];
    NativeNextClick := NextButton.OnClick;
    NextButton.OnClick := @Advance;
    PrimaryButton := TBitmapButton.Create(WizardForm);
    PrimaryButton.Parent := WizardForm;
    PrimaryButton.AutoSize := False;
    PrimaryButton.SetBounds(NextButton.Left - 2, ButtonTop - 2, NextButton.Width + 4, ButtonHeight + 4);
    PrimaryButton.Cursor := crHand;
    PrimaryButton.TabStop := True;
    PrimaryButton.Visible := False;
    PrimaryButton.OnClick := @Advance;
    KeyPreview := True;
    OnKeyDown := @WizardKeyDown;
    PlaceButton(CancelButton, NextButton.Left - ScaleX(98), ScaleX(88));
    PlaceButton(BackButton, Gutter, ScaleX(88));
    CloseButton := TNewButton.Create(WizardForm);
    CloseButton.Parent := WizardForm;
    CloseButton.Caption := '关闭';
    CloseButton.OnClick := @CloseWithoutLaunching;
    CloseButton.Visible := False;
    PlaceButton(CloseButton, CancelButton.Left, CancelButton.Width);
    WizardBitmapImage2.AutoSize := False;
    WizardBitmapImage2.Stretch := True;
    X := ScaleY(52);
    WizardBitmapImage2.SetBounds((PageWidth - X) div 2, ScaleY(8), X, X);
  end;
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := PageID = wpSelectTasks;
  // The native task list is populated only as Setup reaches this page.
  if Result and not WizardSilent and DesktopShortcut.Visible then
  begin
    if DesktopShortcut.Checked then WizardSelectTasks('desktopicon')
    else WizardSelectTasks('!desktopicon');
  end;
end;

procedure PaintProgress(Bar: TBitmapImage; CurProgress, MaxProgress: Integer);
var
  W, H: Integer;
begin
  if (MaxProgress <= 0) or (CurProgress <= 0) then Exit;
  W := Round(1.0 * Bar.Width * CurProgress / MaxProgress);
  H := Bar.Height;
  with Bar.Bitmap.Canvas do
  begin
    Pen.Color := Brand;
    Brush.Color := Brand;
    RoundRect(0, 0, W, H, H, H);
  end;
  Bar.Invalidate;
end;

procedure CurInstallProgressChanged(CurProgress, MaxProgress: Integer);
var
  Value: String;
begin
  if MaxProgress <= 0 then Exit;
  Value := IntToStr(Trunc(100.0 * CurProgress / MaxProgress)) + '%';
  if Value = PercentText.Caption then Exit;
  PercentText.Caption := Value;
  PercentText.Left := PageWidth - PercentText.Width;
  if ProgressTrack.Visible then PaintProgress(ProgressTrack, CurProgress, MaxProgress);
end;

procedure CurPageChanged(CurPageID: Integer);
begin
  with WizardForm do
  begin
    PrimaryButton.Visible := False;
    if (CurPageID = wpSelectDir) and not WizardSilent then SetPrimaryCaption('立即安装');
    if CurPageID = wpInstalling then
      CancelButton.Left := Gutter + PageWidth - CancelButton.Width
    else CancelButton.Left := CloseButton.Left;
    if CurPageID = wpFinished then
    begin
      if MigrationFailed then
      begin
        FinishedHeadingLabel.Caption := '安装未完成';
        FinishedLabel.Caption := '原目录已保留。请检查目标磁盘后重新安装。';
        RunList.Visible := False;
        Exit;
      end;
      if YesRadio.Visible or NoRadio.Visible then
      begin
        WizardBitmapImage2.Visible := False;
        FinishedHeadingLabel.Visible := False;
        FinishedLabel.SetBounds(0, 0, PageWidth, ScaleY(60));
        YesRadio.SetBounds(0, ScaleY(65), PageWidth, ScaleY(20));
        NoRadio.SetBounds(0, ScaleY(90), PageWidth, ScaleY(20));
        Exit;
      end;
      FinishedLabel.Visible := False;
      StyleLabel(FinishedHeadingLabel, 13, True);
      FinishedHeadingLabel.Left := (PageWidth - FinishedHeadingLabel.Width) div 2;
      FinishedHeadingLabel.Top := ScaleY(72);
      if RunList.Visible and (RunList.Items.Count > 0) then
      begin
        RunList.Visible := False;
        CloseButton.Visible := True;
        SetPrimaryCaption('立即启动');
        if PrimaryButton.CanFocus then ActiveControl := PrimaryButton;
      end;
    end;
  end;
end;
