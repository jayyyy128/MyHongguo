# ui2.ps1 - click and shoot one specific window by handle (no title matching)
Add-Type -AssemblyName System.Drawing
Add-Type -Namespace U2 -Name W -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int c);
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
[DllImport("user32.dll")] public static extern void mouse_event(uint f, uint dx, uint dy, uint d, IntPtr e);
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[StructLayout(LayoutKind.Sequential)] public struct RECT { public int Left, Top, Right, Bottom; }
'@

function U2-Rect($h) {
    $r = New-Object U2.W+RECT
    [U2.W]::GetWindowRect($h, [ref]$r) | Out-Null
    return $r
}

function U2-Focus($h) {
    [U2.W]::ShowWindow($h, 9) | Out-Null
    [U2.W]::SetForegroundWindow($h) | Out-Null
    Start-Sleep -Milliseconds 350
}

function U2-Click($h, $x, $y) {
    U2-Focus $h
    $r = U2-Rect $h
    [U2.W]::SetCursorPos(($r.Left + $x), ($r.Top + $y)) | Out-Null
    Start-Sleep -Milliseconds 150
    [U2.W]::mouse_event(0x0002, 0, 0, 0, [IntPtr]::Zero)
    Start-Sleep -Milliseconds 60
    [U2.W]::mouse_event(0x0004, 0, 0, 0, [IntPtr]::Zero)
    Start-Sleep -Milliseconds 250
}

function U2-Shot($h, $path, [double]$scale = 0.58) {
    Add-Type -AssemblyName System.Drawing
    $r = U2-Rect $h
    $wd = $r.Right - $r.Left
    $ht = $r.Bottom - $r.Top
    U2-Focus $h
    $bmp = New-Object System.Drawing.Bitmap $wd, $ht
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($r.Left, $r.Top, 0, 0, (New-Object System.Drawing.Size $wd, $ht))
    $g.Dispose()
    $sw = [int]($wd * $scale)
    $sh = [int]($ht * $scale)
    $small = New-Object System.Drawing.Bitmap $sw, $sh
    $g2 = [System.Drawing.Graphics]::FromImage($small)
    $g2.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
    $g2.DrawImage($bmp, 0, 0, $sw, $sh)
    $g2.Dispose()
    $bmp.Dispose()
    $small.Save($path, [System.Drawing.Imaging.ImageFormat]::Jpeg)
    $small.Dispose()
    "saved $path ($sw x $sh, scale $scale)"
}