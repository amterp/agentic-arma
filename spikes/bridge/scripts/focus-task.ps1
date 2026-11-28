# Moves keyboard focus away from a process's main window, or back, and
# reports who holds the foreground. Meant to run inside the desktop session,
# where the window lives.
param(
    [Parameter(Mandatory)] [int] $ProcessId,
    [Parameter(Mandatory)] [ValidateSet("report", "minimize", "restore", "cover")] [string] $Action,
    [int] $Seconds = 20
)
$ErrorActionPreference = "Stop"

Add-Type -Namespace Spike -Name Window -MemberDefinition @"
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr window, int command);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr window);
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll")] public static extern bool IsIconic(IntPtr window);
[DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr window, out uint processId);
"@

$resultFile = "$PSScriptRoot\focus-result.txt"
$window = (Get-Process -Id $ProcessId).MainWindowHandle

function Report([string] $step) {
    $foregroundPid = 0
    [void][Spike.Window]::GetWindowThreadProcessId([Spike.Window]::GetForegroundWindow(), [ref] $foregroundPid)
    $name = if ($foregroundPid) { (Get-Process -Id $foregroundPid).ProcessName } else { "none" }
    "$step foregroundPid=$foregroundPid foregroundName=$name targetHasForeground=$($foregroundPid -eq $ProcessId) targetMinimized=$([Spike.Window]::IsIconic($window))" |
        Out-File -Encoding ascii -Append $resultFile
}

"action=$Action" | Out-File -Encoding ascii $resultFile
Report "before"
switch ($Action) {
    "minimize" { "showWindow=$([Spike.Window]::ShowWindow($window, 6))" | Out-File -Encoding ascii -Append $resultFile }
    "restore" {
        "showWindow=$([Spike.Window]::ShowWindow($window, 9))" | Out-File -Encoding ascii -Append $resultFile
        "setForeground=$([Spike.Window]::SetForegroundWindow($window))" | Out-File -Encoding ascii -Append $resultFile
    }
    "cover" {
        # A topmost window that asks for the foreground, held open so the
        # caller can measure the target while it is covered.
        Add-Type -AssemblyName System.Windows.Forms
        $form = New-Object System.Windows.Forms.Form
        $form.Text = "aarma-spike focus test"
        $form.TopMost = $true
        $form.WindowState = "Maximized"
        $form.Show()
        $form.Activate()
        "setForeground=$([Spike.Window]::SetForegroundWindow($form.Handle))" | Out-File -Encoding ascii -Append $resultFile
        [System.Windows.Forms.Application]::DoEvents()
        Start-Sleep -Milliseconds 500
        Report "covered"
        $until = (Get-Date).AddSeconds($Seconds)
        while ((Get-Date) -lt $until) {
            [System.Windows.Forms.Application]::DoEvents()
            Start-Sleep -Milliseconds 100
        }
        $form.Close()
    }
}
Start-Sleep -Milliseconds 500
Report "after"
