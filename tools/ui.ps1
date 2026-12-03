# 截图与点击小工具：先声明 DPI 感知，否则 GetWindowRect 与 SetCursorPos 用的坐标系不一致，
# 点击会整体偏移，看起来就像“点一次没反应”。
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public class UIWin {
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
  [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr v);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern void mouse_event(uint f, uint dx, uint dy, int d, IntPtr e);
}
'@
try { [UIWin]::SetProcessDpiAwarenessContext([IntPtr](-4)) | Out-Null } catch { }

function Get-UIWindow([string]$name = "MyHongguo") {
    $p = Get-Process $name -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
    if (-not $p) { return $null }
    $r = New-Object UIWin+RECT
    [UIWin]::GetWindowRect($p.MainWindowHandle, [ref]$r) | Out-Null
    [pscustomobject]@{ Proc = $p; Handle = $p.MainWindowHandle; Left = $r.Left; Top = $r.Top; Width = ($r.Right - $r.Left); Height = ($r.Bottom - $r.Top) }
}

function Focus-Win($win) {
    # SetForegroundWindow is refused unless this process may take focus; a first
    # click on an unfocused window is swallowed by activation, which looks like
    # "点了没反应". Give focus, then a harmless click on the title bar.
    for ($i = 0; $i -lt 3; $i++) {
        [UIWin]::SetForegroundWindow($win.Handle) | Out-Null
        Start-Sleep -Milliseconds 200
        if ([UIWin]::GetForegroundWindow() -eq $win.Handle) { return $true }
        [UIWin]::SetCursorPos(($win.Left + 600), ($win.Top + 12)) | Out-Null
        [UIWin]::mouse_event(2, 0, 0, 0, [IntPtr]::Zero)
        [UIWin]::mouse_event(4, 0, 0, 0, [IntPtr]::Zero)
        Start-Sleep -Milliseconds 250
    }
    return ([UIWin]::GetForegroundWindow() -eq $win.Handle)
}

function Click-At($win, [int]$x, [int]$y) {
    Focus-Win $win | Out-Null
    Start-Sleep -Milliseconds 120
    [UIWin]::SetCursorPos(($win.Left + $x), ($win.Top + $y)) | Out-Null
    Start-Sleep -Milliseconds 120
    [UIWin]::mouse_event(2, 0, 0, 0, [IntPtr]::Zero)
    Start-Sleep -Milliseconds 80
    [UIWin]::mouse_event(4, 0, 0, 0, [IntPtr]::Zero)
    Start-Sleep -Milliseconds 150
}

function Shot($win, [string]$path) {
    Add-Type -AssemblyName System.Drawing
    $bmp = New-Object System.Drawing.Bitmap $win.Width, $win.Height
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($win.Left, $win.Top, 0, 0, (New-Object System.Drawing.Size $win.Width, $win.Height))
    $bmp.Save($path)
    $g.Dispose(); $bmp.Dispose()
    Write-Output "saved $path ($($win.Width)x$($win.Height))"
}
# Shot-Small writes a screenshot scaled to at most $maxW points wide, as JPEG:
# the full-size PNG of a maximized window is too big to hand around.
function Shot-Small($win, [string]$path, [int]$maxW = 1500) {
    Add-Type -AssemblyName System.Drawing
    $src = New-Object System.Drawing.Bitmap $win.Width, $win.Height
    $g = [System.Drawing.Graphics]::FromImage($src)
    $g.CopyFromScreen($win.Left, $win.Top, 0, 0, (New-Object System.Drawing.Size $win.Width, $win.Height))
    $scale = [Math]::Min(1.0, $maxW / $win.Width)
    $w = [int]($win.Width * $scale); $h = [int]($win.Height * $scale)
    $dst = New-Object System.Drawing.Bitmap $w, $h
    $g2 = [System.Drawing.Graphics]::FromImage($dst)
    $g2.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
    $g2.DrawImage($src, 0, 0, $w, $h)
    $enc = [System.Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() | Where-Object { $_.MimeType -eq 'image/jpeg' }
    $ps = New-Object System.Drawing.Imaging.EncoderParameters 1
    $ps.Param[0] = New-Object System.Drawing.Imaging.EncoderParameter ([System.Drawing.Imaging.Encoder]::Quality), 82
    $dst.Save($path, $enc, $ps)
    $g.Dispose(); $g2.Dispose(); $src.Dispose(); $dst.Dispose()
    Write-Output "saved $path ($w x $h, scale $([Math]::Round($scale,3)))"
}