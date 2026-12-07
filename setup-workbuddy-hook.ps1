param(
    [string]$ConfigPath
)

$ErrorActionPreference = 'Stop'
if (!$ConfigPath) {
    $configDir = $env:WORKBUDDY_CONFIG_DIR
    if (!$configDir) { $configDir = Join-Path $env:USERPROFILE '.workbuddy' }
    $ConfigPath = Join-Path $configDir 'settings.json'
}
$ConfigPath = [IO.Path]::GetFullPath($ConfigPath)
$hookPath = Join-Path $PSScriptRoot 'agent-hook.ps1'
$command = 'powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File "' + $hookPath + '" -Provider workbuddy'
$config = [ordered]@{}
$hadConfig = Test-Path -LiteralPath $ConfigPath
if ($hadConfig) {
    $config = Get-Content -Raw -LiteralPath $ConfigPath | ConvertFrom-Json -AsHashtable
    if ($config -isnot [System.Collections.IDictionary]) {
        throw 'Expected a JSON object in WorkBuddy settings.'
    }
}
if ($config.disableAllHooks -eq $true -or $config.allowManagedHooksOnly -eq $true) {
    throw 'WorkBuddy settings disallow user hooks.'
}
if ($null -eq $config.hooks) { $config.hooks = [ordered]@{} }
if ($config.hooks -isnot [System.Collections.IDictionary]) {
    throw 'Expected a hooks object in WorkBuddy settings.'
}

$changed = $false
foreach ($eventName in 'UserPromptSubmit', 'PermissionRequest', 'Notification', 'PostToolUse', 'Stop', 'StopFailure') {
    $groups = @()
    if ($config.hooks.Contains($eventName)) { $groups = @($config.hooks[$eventName]) }
    $matcher = if ($eventName -eq 'Notification') { '^permission_prompt$' } else { $null }
    $existing = $groups | Where-Object {
        $_.matcher -eq $matcher -and ($_.hooks | Where-Object {
            $_.type -eq 'command' -and $_.command -eq $command
        })
    }
    if ($existing) { continue }
    $group = @{ hooks = @(@{ type = 'command'; command = $command; timeout = 6 }) }
    if ($matcher) { $group.matcher = $matcher }
    $config.hooks[$eventName] = @($groups + $group)
    $changed = $true
}
if (!$changed) {
    Write-Output "WorkBuddy hooks already configured in $ConfigPath"
    exit 0
}

$configDir = Split-Path -Parent $ConfigPath
$null = New-Item -ItemType Directory -Path $configDir -Force
$tempPath = Join-Path $configDir ('settings.jiezhezuo-' + [guid]::NewGuid().ToString('N') + '.tmp')
try {
    $json = ConvertTo-Json -InputObject $config -Depth 100 -WarningAction Stop
    [IO.File]::WriteAllText($tempPath, $json + [Environment]::NewLine, [Text.UTF8Encoding]::new($false))
    if ($hadConfig) {
        $backup = $tempPath + '.bak'
        [IO.File]::Replace($tempPath, $ConfigPath, $backup)
        Write-Output "Original settings backed up to $backup"
    } else {
        [IO.File]::Move($tempPath, $ConfigPath)
    }
    Write-Output "WorkBuddy hooks configured in $ConfigPath"
} finally {
    if (Test-Path -LiteralPath $tempPath) { Remove-Item -LiteralPath $tempPath }
}
