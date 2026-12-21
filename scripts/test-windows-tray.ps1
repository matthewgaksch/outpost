#Requires -Version 5.1
$ErrorActionPreference = 'Stop'
$exe = (Resolve-Path "$PSScriptRoot\windows\OutpostTray.exe").Path
$assembly = [Reflection.Assembly]::Load([IO.File]::ReadAllBytes($exe))
$newer = $assembly.GetType('Tray').GetMethod('Newer', [Reflection.BindingFlags]'NonPublic,Static')
function Test-Release($Current, $Latest, $Expected) {
    if ($newer.Invoke($null, @($Current, $Latest)) -ne $Expected) {
        throw "Incorrect update decision for $Current -> $Latest"
    }
}
Test-Release '1.0.0-preview' 'v1.0.0' $true
Test-Release '1.9.0' 'v1.10.0' $true
Test-Release '1.0.0' 'v1.0.0' $false
Test-Release '1.0.0' 'v0.9.9' $false
Test-Release '1.0.0' 'v1.1.0-beta' $false
Test-Release '1.0.0' 'invalid' $false

Test-Release '1.0.0-preview.3cbd51a' '1.0.0-rc.2' $true
Test-Release '1.0.0-rc.2' '1.0.0-rc.10' $true
Test-Release '1.0.0-rc.10' '1.0.0-rc.2' $false
Test-Release '1.0.0-rc.2' '1.0.0-rc.2' $false
Test-Release '1.0.0' '1.1.0-rc.1' $false
Test-Release '1.0.0-rc.2' '1.0.0' $true

Test-Release '1.0.0-rc.2' '1.0.0-rc.3' $true
Test-Release '1.0.0-rc.3' '1.0.0-rc.2' $false
Test-Release '1.0.0-rc.3' '1.0.0-rc.3' $false
Test-Release '1.0.0-rc.3' '1.0.0' $true

Test-Release '1.0.0-rc.3' '1.0.0-rc.4' $true
Test-Release '1.0.0-rc.4' '1.0.0-rc.3' $false
Test-Release '1.0.0-rc.4' '1.0.0-rc.4' $false
Test-Release '1.0.0-rc.4' '1.0.0' $true

# Exercise the actual process with no installed controller and no Docker changes.
$first = Start-Process $exe -ArgumentList '19983','1.0.0' -PassThru
try {
    Start-Sleep -Seconds 2
    if ($first.HasExited) { throw 'Tray failed to start' }
    $second = Start-Process $exe -ArgumentList '19983','1.0.0' -PassThru
    try {
        if (!$second.WaitForExit(5000) -or $second.ExitCode) { throw 'Duplicate tray instance' }
    } finally { if (!$second.HasExited) { $second.Kill() } }
    $programRoot = Split-Path $exe
    $ast = [Management.Automation.Language.Parser]::ParseFile(
        "$PSScriptRoot\install-windows.ps1", [ref]$null, [ref]$null)
    foreach ($node in $ast.EndBlock.Statements) {
        if ($node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Close-OutpostTray') {
            . ([scriptblock]::Create($node.Extent.Text))
        }
    }
    Close-OutpostTray
    if (!$first.WaitForExit(5000) -or $first.ExitCode) { throw 'Tray failed to shut down' }
} finally { if (!$first.HasExited) { $first.Kill() } }
'Windows tray tests passed.'

# Exercise preference changes without accessing the user's registry, shortcuts or Docker.
& {
    foreach ($node in $ast.EndBlock.Statements) {
        if ($node -is [Management.Automation.Language.FunctionDefinitionAst] -and
            $node.Name -in 'Save-OutpostPreferences','Get-OutpostRestartPolicy','Assert-OrdinaryPath') {
            . ([scriptblock]::Create($node.Extent.Text))
        }
    }
    $project = [Guid]::NewGuid().ToString()
    $registrationPath = 'mock'
    $registration = @{ InstallLocation=$programRoot; DisplayVersion='1.0.0'; ShowTray=1
        StartAtLogin=1; OpenAtLogin=0; RestartOnFailure=1; AutoCheckUpdates=1 }
    $stored = $registration.Clone()
    $calls = [Collections.Generic.List[string]]::new()
    function Get-ItemProperty { $stored.Clone() }
    function Set-ItemProperty($LiteralPath,$Name,$Value,$Type) { $stored[$Name] = $Value }
    function Close-OutpostTray { $calls.Add('close') }
    function Start-OutpostTray { $calls.Add('start') }
    function Update-OutpostShortcuts { $calls.Add('shortcut') }
    function Get-DockerDesktop { $calls.Add('docker') }
    function Get-OutpostContainer { 'fixture' }
    function Invoke-Docker { $calls.Add(($args -join ' ')) }
    $compose = [IO.Path]::GetTempFileName()
    try {
        $initial = '    restart: "unless-stopped"'
        [IO.File]::WriteAllText($compose, $initial)
        $values = @{ShowTray=0; StartAtLogin=1; OpenAtLogin=0; RestartOnFailure=1; AutoCheckUpdates=0}
        Save-OutpostPreferences $values
        if (($calls -join ',') -ne 'close' -or $stored.AutoCheckUpdates -ne 0) { throw 'Tray-only save failed' }
        $registration = $stored.Clone()
        $values.ShowTray = 1
        $values.StartAtLogin = 0
        Save-OutpostPreferences $values
        if (!$calls.Contains('container update --restart=on-failure fixture') -or
            !$calls.Contains('shortcut') -or !$calls.Contains('start') -or
            [IO.File]::ReadAllText($compose) -ne '    restart: "on-failure"') { throw 'Startup save failed' }
        $registration = $stored.Clone()
        $values.StartAtLogin = 1
        function Start-OutpostTray { throw 'Simulated failure' }
        try {
            Save-OutpostPreferences $values
            throw 'Expected a failed save'
        } catch { if ($_.Exception.Message -ne 'Simulated failure') { throw } }
        if ($stored.StartAtLogin -ne 0 -or [IO.File]::ReadAllText($compose) -ne '    restart: "on-failure"') {
            throw 'Preference rollback failed'
        }
    } finally { [IO.File]::Delete($compose) }
}
'Windows preference tests passed.'

# Setup must close the tray before it changes the panel. If the tray cannot be closed,
# Setup then stops with the previous panel, files and registration still in place.
$install = $null
foreach ($switch in $ast.FindAll({ $args[0] -is [Management.Automation.Language.SwitchStatementAst] }, $true)) {
    foreach ($clause in $switch.Clauses) {
        if ($clause.Item1.Extent.Text -eq "'Install'") { $install = $clause.Item2 }
    }
}
if (-not $install) { throw 'Install action not found' }
function Get-FirstCall($Name, $Argument) {
    $calls = $install.FindAll({ $args[0] -is [Management.Automation.Language.CommandAst] -and
        $args[0].GetCommandName() -eq $Name -and
        (-not $Argument -or $args[0].CommandElements[1].Extent.Text -eq $Argument) }, $true)
    if (-not $calls) { throw "$Name not found in the Install action" }
    return ($calls | ForEach-Object { $_.Extent.StartOffset } | Measure-Object -Minimum).Minimum
}
$close = Get-FirstCall 'Close-OutpostTray'
foreach ($change in @(@('Import-OutpostBundle', $null), @('Invoke-Docker', 'volume'), @('Invoke-OutpostCompose', 'up'))) {
    if ($close -gt (Get-FirstCall $change[0] $change[1])) { throw "Setup closes the tray after $($change[0])" }
}
'Windows Setup order tests passed.'
