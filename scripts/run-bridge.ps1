# Starts the guarded WhatsApp bridge. Interactive by default (QR pairing);
# -Service writes timestamped output to store/logs/bridge-<start>.log (one file
# per run, the last 14 kept) and records start, end and exit code of every run
# in store/logs/lifecycle.log, so an incident can still be read after a restart.
param([switch]$Service)

$ErrorActionPreference = 'Stop'
$bridgeDir = Join-Path $PSScriptRoot '..\whatsapp-bridge'
Set-Location $bridgeDir

$env:WHATSAPP_DEVICE_NAME = 'Claude bridge'
# 8080 is taken on this machine (YACReaderLibrary on ::).
$env:WHATSAPP_BRIDGE_PORT = '18080'
$env:WEBHOOK_ENABLED = 'false'
$env:WHATSAPP_AUTO_DOWNLOAD_MEDIA = 'false'

if (-not $Service) {
    & .\whatsapp-bridge.exe
    exit $LASTEXITCODE
}

# Under 'Stop', Windows PowerShell turns the bridge's first stderr line into a
# terminating NativeCommandError: the script exits 1, the log stays empty and
# the bridge is left without its parent. Native stderr must stay plain output.
$ErrorActionPreference = 'Continue'

$logDir = Join-Path $bridgeDir 'store\logs'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
$lifecycle = Join-Path $logDir 'lifecycle.log'
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
$log = Join-Path $logDir "bridge-$stamp.log"

Get-ChildItem $logDir -Filter 'bridge-*.log' | Sort-Object Name -Descending |
    Select-Object -Skip 13 | Remove-Item -Force

function Write-Lifecycle([string]$text) {
    Add-Content -Path $lifecycle -Encoding utf8 -Value "$(Get-Date -Format 'yyyy-MM-ddTHH:mm:sszzz') pid=$PID $text"
}

Write-Lifecycle "start log=$(Split-Path $log -Leaf)"
$code = $null
try {
    & .\whatsapp-bridge.exe 2>&1 | ForEach-Object {
        "$(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') $_"
    } | Out-File -FilePath $log -Append -Encoding utf8
    $code = $LASTEXITCODE
} finally {
    # Runs on a normal exit and on Ctrl+C; a hard console close skips it, and
    # a start line without its end line is itself the trace of that case.
    Write-Lifecycle "end exit=$code"
}
exit $code
