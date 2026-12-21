#Requires -Version 5.1
# Use only with build-installer-fixture.py output in a clean test account.
$ErrorActionPreference = 'Stop'
$fixture = Join-Path $PSScriptRoot '..\bin\installer-tests'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Outpost CI Fixture'
$app = "$env:LOCALAPPDATA\Programs\Outpost CI Fixture"
$data = "$env:LOCALAPPDATA\OutpostCI\Fixture"
$settings = Join-Path ([Environment]::GetFolderPath('Programs')) 'Outpost CI Fixture Settings.lnk'
$startup = Join-Path ([Environment]::GetFolderPath('Startup')) 'Outpost CI Fixture.lnk'
foreach ($item in @($app,$data,$key,$settings,$startup)) {
    if (Test-Path -LiteralPath $item) { throw "Fixture already exists at $item" }
}
function Install-Fixture($version, [switch]$Reject) {
    if ($Reject) {
        $proc = Start-Process "$fixture\$version.exe" -ArgumentList '/S' -Wait -PassThru
        if (!$proc.ExitCode) { throw 'Unexpected silent downgrade' }
        return
    }
    for ($attempt = 1; $attempt -le 3; $attempt++) {
        $proc = Start-Process "$fixture\$version.exe" -ArgumentList '/S' -Wait -PassThru
        $installed = (Get-ItemProperty -LiteralPath $key -ErrorAction SilentlyContinue).DisplayVersion
        if ($proc.ExitCode -eq 0 -and $installed -eq $version) { return }
        if ($attempt -lt 3) {
            Write-Warning "Setup attempt $attempt for $version failed (exit=$($proc.ExitCode), installed='$installed'); retrying..."
            Start-Sleep -Seconds 2
        } else {
            throw "Setup failed for $version after $attempt attempts (exit=$($proc.ExitCode), installed='$installed')"
        }
    }
}
Install-Fixture '1.0.0-preview.3cbd51a'
Install-Fixture '1.0.0-rc.1'
Install-Fixture '1.0.0-rc.2'
Install-Fixture '1.0.0-rc.3'
Install-Fixture '1.0.0-rc.2' -Reject
if ((Get-ItemProperty $key).DisplayVersion -ne '1.0.0-rc.3') { throw 'Downgrade changed installed version' }
Install-Fixture '1.0.0-rc.4'
Install-Fixture '1.0.0-rc.3' -Reject
if ((Get-ItemProperty $key).DisplayVersion -ne '1.0.0-rc.4') { throw 'Downgrade changed installed version' }
Install-Fixture '1.0.0-rc.1' -Reject
Install-Fixture '1.0.0-preview.3cbd51a' -Reject
Install-Fixture '1.0.0'
Install-Fixture '1.0.0-rc.4' -Reject
Install-Fixture '1.0.0-rc.3' -Reject
Install-Fixture '1.0.0-rc.2' -Reject
if (!(Test-Path $settings) -or !(Test-Path $startup)) { throw 'Missing shortcuts' }
Set-ItemProperty $key ShowTray 0
Set-Content "$app\personal.txt" 'keep'
Install-Fixture '1.1.0'
Install-Fixture '1.0.0' -Reject
$state = Get-ItemProperty $key
if ($state.DisplayVersion -ne '1.1.0' -or $state.ShowTray -ne 0) { throw 'Version or preference changed' }
Copy-Item "$app\Uninstall.exe" "$fixture\remove.exe"
$proc = Start-Process "$fixture\remove.exe" -ArgumentList '/S',"_?=$app" -PassThru -Wait
if ($proc.ExitCode -or (Test-Path $settings) -or (Test-Path $startup) -or (Test-Path $key) -or
    (Get-Content "$app\personal.txt") -ne 'keep' -or !(Test-Path "$data\.env") -or
    @(Get-ChildItem $app -Force).Count -ne 1) { throw 'Unsafe or incomplete uninstall' }
Remove-Item -LiteralPath "$app\personal.txt","$data\.env","$data\compose.yml","$fixture\remove.exe"
[IO.Directory]::Delete($app)
[IO.Directory]::Delete($data)
'Windows installation, upgrade, downgrade refusal and uninstall passed'
