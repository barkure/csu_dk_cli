$ErrorActionPreference = "Stop"

$HomeDir = $HOME
$BinDir = Join-Path $HomeDir ".local\bin"
$ConfigDir = Join-Path $HomeDir ".config\csu-dk"
$DataDir = Join-Path $HomeDir ".local\share\csu-dk"
$StateDir = Join-Path $HomeDir ".csu_dk"
$TaskName = "csu-dk"

if (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
    Write-Host "Removed scheduled task: $TaskName"
}

Remove-Item -LiteralPath (Join-Path $BinDir "csu-dk.exe") -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $BinDir "csu-dk-run.ps1") -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $ConfigDir -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $DataDir -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $StateDir -Recurse -Force -ErrorAction SilentlyContinue

Write-Host "Uninstalled csu-dk."
