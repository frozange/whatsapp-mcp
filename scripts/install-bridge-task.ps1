# Registers the bridge as a per-user task: started at logon, then re-checked
# every 15 minutes. IgnoreNew makes the check a no-op while the bridge runs, so
# it only revives a bridge that died (a console Ctrl+C left it down for a day on
# 2026-10-29). Hammering WhatsApp stays impossible: the connect budget and the
# HALTED marker live on disk inside the bridge and survive every restart.
$ErrorActionPreference = 'Stop'
$taskName = 'WhatsAppBridge'
$runner = Join-Path $PSScriptRoot 'run-bridge.ps1'

$action = New-ScheduledTaskAction -Execute 'powershell.exe' `
    -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$runner`" -Service"
$logon = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$recheck = New-ScheduledTaskTrigger -Once -At (Get-Date).Date `
    -RepetitionInterval (New-TimeSpan -Minutes 15)
$settings = New-ScheduledTaskSettingsSet `
    -MultipleInstances IgnoreNew `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
    -StartWhenAvailable:$false
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Limited

Register-ScheduledTask -TaskName $taskName -Action $action -Trigger @($logon, $recheck) `
    -Settings $settings -Principal $principal -Force | Out-Null
Write-Output "registered $taskName"
