function DeleteObject(Value: NativeUInt): Boolean;
  external 'DeleteObject@gdi32.dll stdcall';
function CreateRoundRectRgn(Left, Top, Right, Bottom, W, H: Integer): NativeUInt;
  external 'CreateRoundRectRgn@gdi32.dll stdcall';
function SetWindowRgn(Window: HWND; Region: NativeUInt; Redraw: Boolean): Integer;
  external 'SetWindowRgn@user32.dll stdcall';

procedure ApplyControlRegion(Control: TWinControl; Region: NativeUInt);
begin
  if (Region <> 0) and (SetWindowRgn(Control.Handle, Region, True) = 0) then DeleteObject(Region);
end;

procedure RoundControl(Control: TPanel; Radius: Integer);
begin
  ApplyControlRegion(Control,
    CreateRoundRectRgn(0, 0, Control.Width + 1, Control.Height + 1, ScaleX(Radius), ScaleY(Radius)));
end;

procedure FitOutlinedButton(Button: TNewButton; Outline: TPanel);
var
  InsetX, InsetY, OverhangX, OverhangY: Integer;
begin
  InsetX := ScaleX(3);
  InsetY := ScaleY(3);
  { Allow room to crop the native border while leaving a one-unit outline. }
  OverhangX := InsetX - ScaleX(1);
  OverhangY := InsetY - ScaleY(1);
  Button.SetBounds(Outline.Left - OverhangX, Outline.Top - OverhangY,
    Outline.Width + 2 * OverhangX, Outline.Height + 2 * OverhangY);
  ApplyControlRegion(Button, CreateRoundRectRgn(InsetX, InsetY,
    Button.Width - InsetX, Button.Height - InsetY, ScaleX(10), ScaleY(10)));
end;
