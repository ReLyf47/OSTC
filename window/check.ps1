# Use the disposable Windows runner's desktop. No simulated input.
param([Parameter(Mandatory)][string]$App)
$ErrorActionPreference = 'Stop'
Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class FixedFrame {
    [DllImport("user32.dll", EntryPoint="GetWindowLongW")]
    public static extern int GetStyle(IntPtr hwnd, int index);
    [DllImport("user32.dll")]
    public static extern bool GetClientRect(IntPtr hwnd, out Rect bounds);
    [DllImport("user32.dll")]
    public static extern uint GetDpiForWindow(IntPtr hwnd);
    [StructLayout(LayoutKind.Sequential)]
    public struct Rect { public int left, top, right, bottom; }
}
'@
$root = [IO.Directory]::CreateTempSubdirectory('ostc-window-').FullName
$source = Join-Path $root 'incoming\Games\Downloads\Silver Palace\PersistentDownloadDir\Paks\Normal-1.0.0.1-017'
$dest = Join-Path $root 'target'
New-Item -ItemType Directory -Path $source, $dest | Out-Null
$file = Join-Path $source 'pakchunk42-Windows.zip'
Set-Content -LiteralPath $file -Value 'OSTC window size fixture'
$launch = [Diagnostics.ProcessStartInfo]::new($App)
$launch.UseShellExecute = $false
foreach ($arg in '--drop-copy',$dest,$file) { $launch.ArgumentList.Add($arg) }
$start = [Diagnostics.Stopwatch]::StartNew()
$process = [Diagnostics.Process]::Start($launch)
$observed = $false
while (!$process.HasExited -and $start.Elapsed.TotalSeconds -lt 45) {
    $process.Refresh()
    if (!$observed -and $process.MainWindowTitle -like '*Copy complete*') {
        $handle = $process.MainWindowHandle
        # WS_THICKFRAME and WS_MAXIMIZEBOX must both be absent.
        $style = [FixedFrame]::GetStyle($handle, -16)
        if ($style -eq 0 -or ($style -band 0x50000)) { throw 'Unexpected resize controls' }
        $bounds = [FixedFrame+Rect]::new()
        if (![FixedFrame]::GetClientRect($handle, [ref]$bounds)) { throw 'Missing client area' }
        $scale = [FixedFrame]::GetDpiForWindow($handle) / 96.0
        if ([Math]::Abs($bounds.right - 724*$scale) -gt 1 -or [Math]::Abs($bounds.bottom - 256*$scale) -gt 1) {
            throw "Unexpected compact dimensions $($bounds.right) x $($bounds.bottom) at scale $scale"
        }
        $observed = $true
        $observedAt = $start.Elapsed.TotalSeconds
        Write-Host "Fixed WebView2 frame $($bounds.right) x $($bounds.bottom)"
    }
    Start-Sleep -Milliseconds 100
}
if (!$process.HasExited) { throw "Window did not close after the copy. Title was $($process.MainWindowTitle)" }
if (!$observed -or $process.ExitCode -ne 0) { throw "Native completion window was not observed, exit $($process.ExitCode)" }
$elapsed = $start.Elapsed.TotalSeconds - $observedAt
if ($elapsed -lt 4 -or $elapsed -gt 10) { throw "Unexpected auto-close timing $elapsed" }
$copy = Join-Path $dest (Split-Path -Leaf $file)
if ((Get-FileHash -LiteralPath $copy).Hash -ne (Get-FileHash -LiteralPath $file).Hash) { throw 'Copy differs' }
Write-Host "Verified copy and automatic close after $elapsed seconds"
