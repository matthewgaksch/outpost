#Requires -Version 5.1
# Load only the port functions. Never run setup or access the user's Docker engine.
$ErrorActionPreference = 'Stop'
$errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile(
    (Join-Path $PSScriptRoot 'install-windows.ps1'), [ref]$null, [ref]$errors)
if ($errors) { throw ($errors -join [Environment]::NewLine) }
foreach ($node in $ast.EndBlock.Statements) {
    if ($node -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $node.Name -in 'Get-OutpostInstallPorts','Test-OutpostPort','Find-OutpostPort','Resolve-OutpostPorts',
            'Get-OutpostRestartPolicy','Get-DockerDesktop','Assert-OrdinaryPath','Assert-ProgramDirectory') {
        . ([scriptblock]::Create($node.Extent.Text))
    }
}

function Assert-Pair($Actual, $Expected) {
    if (($Actual -join ',') -ne $Expected) { throw "Expected $Expected but got $Actual" }
}
function Confirm-OutpostPorts($Message) {
    if ($Message -notmatch 'Web panel:' -or $Message -notmatch 'SFTP:') { throw 'Missing proposed ports' }
    return $approve
}

Assert-Pair (Get-OutpostInstallPorts @{} @{} $false) '8080,2022'
$old = @{OUTPOST_PORT='18080'; OUTPOST_SFTP_PORT='12022'}
Assert-Pair (Get-OutpostInstallPorts $old @{} $true) '18080,12022'
Assert-Pair (Get-OutpostInstallPorts $old @{Port=9090} $true) '9090,12022'
Assert-Pair (Get-OutpostInstallPorts @{OUTPOST_PORT=9988; OUTPOST_SFTP_PORT=9099} @{} $true) '9988,9099'
try {
    Get-OutpostInstallPorts @{} @{} $true
    throw 'Missing settings were silently reset'
} catch { if ($_.Exception.Message -notlike 'Saved Outpost ports are missing*') { throw } }

# Real sockets: detection and probe release. The OS assigns ports from the ephemeral
# range, where other processes on a shared runner can take a neighbouring port at any
# moment, so retry a few times. A real bug fails every attempt.
for ($attempt = 1; ; $attempt++) {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    try {
        $listener.Start()
        $busy = $listener.LocalEndpoint.Port
        if (Test-OutpostPort $busy) { throw 'Failed to detect a real TCP listener' }
        $free = Find-OutpostPort $busy 8080
        if ($free -in $busy,8080) { throw 'Find-OutpostPort returned an excluded port' }
        if (-not (Test-OutpostPort $free)) { throw 'Probe did not release the port' }
        break
    } catch {
        if ($attempt -ge 3) { throw }
        Write-Host "Real port check attempt $attempt failed: $($_.Exception.Message). Retrying."
    } finally { $listener.Stop() }
}

# Port selection logic: fake availability so no other process can change the result.
$unavailable = @(18080)
function Test-OutpostPort([int]$Number) { return $Number -notin $unavailable }
$busy = 18080
$free = Find-OutpostPort $busy 8080
Assert-Pair @($free) '18081'
Assert-Pair (Resolve-OutpostPorts $busy $free @($busy) $true $false) "$busy,$free"
foreach ($existing in @($false, $true)) {
    try {
        Resolve-OutpostPorts $busy $free @() $existing $false
        throw 'Silent install changed a busy port'
    } catch { if ($_.Exception.Message -notlike '*-Port *-SftpPort *') { throw } }
}
$approve = $false
if (Resolve-OutpostPorts $busy $free @() $false $true) { throw 'Cancellation was ignored' }
$approve = $true
Assert-Pair (Resolve-OutpostPorts $busy $free @() $false $true) '18082,18081'
Assert-Pair (Resolve-OutpostPorts $free $busy @() $false $true) '18081,18082'

# Make consecutive unavailable ports deterministic even on shared runners.
function Test-OutpostPort([int]$Number) { return $Number -notin 8080,8081,2022,2023 }
Assert-Pair (Resolve-OutpostPorts 8080 2022 @() $false $true) '8082,2024'
Assert-Pair (Resolve-OutpostPorts 8080 2022 @(8080,2022) $true $false) '8080,2022'
Write-Host 'Windows port tests passed'

# Isolate dependency checks from the runner's actual Docker configuration.
& {
    function Get-Command {
        if ($case -ne 'missing') { return @{Source='MockDocker'} }
    }
    function MockDocker { if ($case -eq 'windows') { return 'windows' } }
    function Invoke-Docker {
        if ($case -in 'windows','offline') { throw 'No Linux engine' }
        if ($args[0] -eq 'compose' -and $case -eq 'compose') { throw 'No Compose' }
        if ($case -eq 'old') { return 'linux 25.0.0' }
        return 'linux 29.0.0'
    }
    $expected = @{missing='Docker CLI not found*'; offline='Docker Desktop is not ready*'
        windows='Switch Docker Desktop*'; old='Update Docker Desktop*'; compose='Docker Compose is unavailable*'}
    foreach ($case in $expected.Keys) {
        try {
            Get-DockerDesktop -Installing | Out-Null
            throw "Should have rejected $case"
        } catch { if ($_.Exception.Message -notlike $expected[$case]) { throw } }
    }
    $case = 'ready'
    if ((Get-DockerDesktop -Installing).Source -ne 'MockDocker') { throw 'Ready Docker rejected' }
}
Write-Host 'Docker checks passed'

foreach ($atLogin in @($true, $false)) {
    if ((Get-OutpostRestartPolicy $false $atLogin) -ne 'no') { throw 'Crash recovery should be off' }
}
if ((Get-OutpostRestartPolicy $true $true) -ne 'unless-stopped') { throw 'Automatic restart policy changed' }
if ((Get-OutpostRestartPolicy $true $false) -ne 'on-failure') { throw 'Manual mode must not start with Docker' }
Write-Host 'Windows startup policy tests passed'
