# Starts a program in the logged-on user's desktop session from a login that
# has no desktop (a service session, ssh), by registering a one-shot
# interactive scheduled task, running it and removing it.
param(
    [Parameter(Mandatory)] [string] $Exe,
    [Parameter(Mandatory)] [string] $ArgumentsFile,
    [string] $TaskName = "aarma-spike-launch"
)
$ErrorActionPreference = "Stop"

$arguments = (Get-Content -Raw $ArgumentsFile).Trim()
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$action = New-ScheduledTaskAction -Execute $Exe -Argument $arguments -WorkingDirectory (Split-Path $Exe)
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited

Register-ScheduledTask -TaskName $TaskName -Action $action -Principal $principal -Force | Out-Null
try {
    Start-ScheduledTask -TaskName $TaskName
    Start-Sleep -Seconds 3
    $info = Get-ScheduledTaskInfo -TaskName $TaskName
    "task state=$((Get-ScheduledTask -TaskName $TaskName).State) lastResult=$($info.LastTaskResult)"
} finally {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
}
