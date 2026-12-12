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
