# Asks a process to close its main window, as clicking the close button
# would. Meant to run inside the desktop session, where the window lives.
param([Parameter(Mandatory)] [int] $ProcessId)
$process = Get-Process -Id $ProcessId
"closeMainWindow=$($process.CloseMainWindow())" | Out-File -Encoding ascii "$PSScriptRoot\close-result.txt"
