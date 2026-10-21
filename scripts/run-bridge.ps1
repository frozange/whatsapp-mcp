# Starts the guarded WhatsApp bridge. Interactive by default (QR pairing);
# -Service writes output to store/bridge.log (overwritten per run) for the scheduled task.
param([switch]$Service)

$ErrorActionPreference = 'Stop'
$bridgeDir = Join-Path $PSScriptRoot '..\whatsapp-bridge'
Set-Location $bridgeDir

$env:WHATSAPP_DEVICE_NAME = 'Claude bridge'
# 8080 is taken on this machine (YACReaderLibrary on ::).
$env:WHATSAPP_BRIDGE_PORT = '18080'
$env:WEBHOOK_ENABLED = 'false'
$env:WHATSAPP_AUTO_DOWNLOAD_MEDIA = 'false'

if ($Service) {
    # Under 'Stop', Windows PowerShell turns the bridge's first stderr line into a
    # terminating NativeCommandError: the script exits 1, the log stays empty and
    # the bridge is left without its parent. Native stderr must stay plain output.
    $ErrorActionPreference = 'Continue'
    & .\whatsapp-bridge.exe *> (Join-Path $bridgeDir 'store\bridge.log')
} else {
    & .\whatsapp-bridge.exe
}
exit $LASTEXITCODE
