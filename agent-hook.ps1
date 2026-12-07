param(
    [ValidateSet('codex', 'claude', 'workbuddy', 'custom')]
    [string]$Provider = 'codex'
)

$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [Text.Encoding]::UTF8
# An empty JSON result leaves the agent's normal behavior intact, including on preflight returns.
if ($Provider -eq 'codex') { [Console]::WriteLine('{}') }
try {
    $eventData = [Console]::In.ReadToEnd() | ConvertFrom-Json
    $eventName = $eventData.hook_event_name
    $sessionId = $eventData.session_id
    if (!$sessionId -and $Provider -eq 'codex') { $sessionId = $eventData.thread_id }
    if (!$sessionId -or !$eventName) { exit 0 }
    if ($Provider -eq 'workbuddy' -and $eventName -eq 'Notification') {
        if ($eventData.notification_type -ne 'permission_prompt') { exit 0 }
        $eventName = 'PermissionRequest'
    }
    $turnId = $eventData.turn_id
    if (!$turnId -and $Provider -eq 'workbuddy') { $turnId = $eventData.generation_id }
    $dataPath = $env:JIEZHEZUO_DATA_DIR
    if (!$dataPath) { $dataPath = Join-Path $env:APPDATA 'JieZheZuo' }
    $apiPath = Join-Path $dataPath 'api.json'
    if (!(Test-Path -LiteralPath $apiPath)) { exit 0 }
    $api = Get-Content -Raw -LiteralPath $apiPath | ConvertFrom-Json
    if ($api.baseUrl -notmatch '^http://127\.0\.0\.1:\d+/v1$') { exit 0 }
    $headers = @{ Authorization = "Bearer $($api.token)" }
    $payload = @{
        provider = $Provider
        sessionId = $sessionId
        turnId = [string]$turnId
        event = $eventName
    } | ConvertTo-Json -Compress
    $null = Invoke-RestMethod -UseBasicParsing -Method Post -Uri "$($api.baseUrl)/agent-events" -Headers $headers -ContentType 'application/json' -Body $payload -TimeoutSec 2
} catch {
    # Scheduler availability must never block the agent or print hook instructions.
}
