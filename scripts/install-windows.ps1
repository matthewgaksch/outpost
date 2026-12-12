#Requires -Version 5.1
[CmdletBinding()]
param(
    [ValidateSet('Install', 'Uninstall', 'Start', 'Stop', 'Status', 'Logs', 'Open', 'SignIn', 'Tray', 'PanelStart', 'Restart', 'SetupInfo', 'CheckDocker')]
    [string]$Action = 'Install',
    [ValidateRange(1024, 65535)]
    [int]$Port = 8080,
    [ValidateRange(1024, 65535)]
    [int]$SftpPort = 2022,
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9./:@_-]*$')]
    [string]$Image = 'ghcr.io/matthewgaksch/outpost:latest',
    [switch]$Setup,
    [switch]$PromptPorts,
    [ValidateSet(0, 1)][int]$DesktopShortcut = 1,
    [ValidateSet(0, 1)][int]$MenuShortcut = 1,
    [ValidateSet(0, 1)][int]$StartAtLogin = 0,
    [ValidateSet(0, 1)][int]$RestartOnFailure = 1
)

$ErrorActionPreference = 'Stop'
$localData = [Environment]::GetFolderPath('LocalApplicationData')
$root = Join-Path $localData 'Gaksch\Outpost'
$programRoot = Join-Path $localData 'Programs\Gaksch Outpost'
$registration = Get-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gaksch Outpost' -ErrorAction SilentlyContinue
if ($registration.InstallLocation) { $programRoot = $registration.InstallLocation }
$compose = Join-Path $root 'compose.yml'
$settingsFile = Join-Path $root '.env'
$installScript = Join-Path $root 'outpost.ps1'
$project = 'gaksch-outpost-windows'
$volume = "$project-data"
$appName = 'Gaksch Outpost'
$launcher = if ($Setup -or $registration.InstallLocation) { Join-Path $programRoot 'outpost.ps1' } else { $installScript }
$shortcutCommand = "-NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File ""$launcher"" -Action Open"

function Assert-OrdinaryPath($file, [switch]$Directory) {
    $item = Get-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue
    if ($item -and (($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        $item.PSIsContainer -ne $Directory.IsPresent)) {
        throw "Outpost requires a regular file or directory at $file. Move the existing item and try again."
    }
}

function Invoke-Docker {
    & $docker.Source --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw "Docker failed with exit code $LASTEXITCODE." }
}

function Get-DockerDesktop([switch]$Installing) {
    $docker = Get-Command docker.exe -CommandType Application -ErrorAction SilentlyContinue
    if (-not $docker) {
        throw 'Docker CLI not found. Install Docker Desktop with the WSL 2 backend, then reopen Setup.'
    }
    try {
        $engine = Invoke-Docker version --format '{{.Server.Os}} {{.Server.Version}}' 2>$null
    } catch {
        # The Linux context can be offline when Desktop is serving Windows containers.
        $mode = $null
        try { $mode = & $docker.Source --context desktop-windows version --format '{{.Server.Os}}' 2>$null } catch {}
        if ($mode -eq 'windows') { throw 'Switch Docker Desktop to Linux containers, then retry.' }
        throw 'Docker Desktop is not ready. Start Docker Desktop in Linux containers mode, wait for the engine to start, then retry.'
    }
    if ($engine -notmatch '^linux (\d+)\.') { throw 'Switch Docker Desktop to Linux containers, then retry.' }
    if ($Installing -and [int]$Matches[1] -lt 26) {
        throw 'Update Docker Desktop to Docker Engine 26 or newer, then retry.'
    }
    if ($Installing) {
        try { Invoke-Docker compose version --short 2>$null | Out-Null }
        catch { throw 'Docker Compose is unavailable. Update or repair Docker Desktop, then retry.' }
    }
    return $docker
}

if ($Action -eq 'CheckDocker') {
    try {
        Get-DockerDesktop -Installing | Out-Null
        Write-Output 'Docker Desktop is ready. Linux containers and Compose are available.'
    } catch {
        Write-Output $_.Exception.Message
        exit 1
    }
    return
}

function Invoke-OutpostCompose {
    Invoke-Docker compose --project-name $project --project-directory $root --env-file $settingsFile --file $compose @args
}

function Get-OutpostContainer([switch]$RequireExclusive) {
    $members = Invoke-Docker container ls -aq --filter "label=com.docker.compose.project=$project"
    foreach ($id in $members) {
        $labels = Invoke-Docker container inspect --format '{{json .Config.Labels}}' $id | ConvertFrom-Json
        if ($labels.'com.docker.compose.service' -eq 'outpost' -and
            $labels.'com.docker.compose.oneoff' -eq 'False' -and
            $labels.'com.docker.compose.project.working_dir' -eq $root -and
            $labels.'com.docker.compose.project.config_files' -eq $compose) {
            $id
        } elseif ($RequireExclusive) {
            throw "The Docker project $project already contains containers managed from a different configuration."
        }
    }
}

function Remove-OutpostContainer {
    foreach ($id in (Get-OutpostContainer)) {
        Invoke-Docker container stop --time 30 $id | Out-Null
        Invoke-Docker container rm $id | Out-Null
    }
}

function Wait-Outpost($url) {
    $deadline = [DateTime]::UtcNow.AddSeconds(45)
    do {
        try {
            $health = Invoke-RestMethod -Uri "$url/api/system/health" -TimeoutSec 3 -MaximumRedirection 0
            if ($health.status -eq 'ok' -and $health.docker_connected -eq $true) { return }
        } catch {
            # The panel may still be starting.
        }
        Start-Sleep -Seconds 1
    } while ([DateTime]::UtcNow -lt $deadline)
    throw "Outpost did not become healthy at $url. Check the Docker container logs for details."
}

function Get-OutpostSettings {
    if (Test-Path -LiteralPath $settingsFile) {
        $saved = Get-Content -LiteralPath $settingsFile -Raw
        if ($saved) { return (ConvertFrom-StringData $saved) }
    }
    return @{}
}

function Get-OutpostInstallPorts($Saved, $Overrides, [bool]$Existing) {
    if ($Existing -and (-not $Saved.ContainsKey('OUTPOST_PORT') -or -not $Saved.ContainsKey('OUTPOST_SFTP_PORT'))) {
        throw 'Saved Outpost ports are missing. Restore the original .env before updating.'
    }
    $panel = if ($Existing) { [int]$Saved.OUTPOST_PORT } else { 8080 }
    $sftp = if ($Existing) { [int]$Saved.OUTPOST_SFTP_PORT } else { 2022 }
    if ($Overrides.ContainsKey('Port')) { $panel = $Overrides.Port }
    if ($Overrides.ContainsKey('SftpPort')) { $sftp = $Overrides.SftpPort }
    if ($panel -lt 1024 -or $panel -gt 65535 -or $sftp -lt 1024 -or $sftp -gt 65535 -or $panel -eq $sftp -or $sftp -eq 8080) {
        throw 'Choose distinct TCP ports between 1024 and 65535. Port 8080 is reserved for HTTP inside the container.'
    }
    return $panel, $sftp
}

function Test-OutpostPort([int]$Number) {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Number)
    try {
        $listener.ExclusiveAddressUse = $true
        $listener.Start()
        return $true
    } catch [Net.Sockets.SocketException] {
        if ($_.Exception.SocketErrorCode -notin 'AddressAlreadyInUse', 'AccessDenied') { throw }
        return $false
    } finally {
        $listener.Stop()
    }
}

function Find-OutpostPort([int]$Preferred, [int]$Other) {
    for ($offset = 1; $offset -le 1024; $offset++) {
        $candidate = 1024 + (($Preferred - 1024 + $offset) % 64512)
        if ($candidate -ne $Other -and $candidate -ne 8080 -and (Test-OutpostPort $candidate)) {
            return $candidate
        }
    }
    throw "No available port found near $Preferred. Choose ports with -Port and -SftpPort."
}

function Confirm-OutpostPorts($Message) {
    Add-Type -AssemblyName System.Windows.Forms
    return [Windows.Forms.MessageBox]::Show($Message, 'Gaksch Outpost Setup', 'YesNo',
        'Question', 'Button2', 'DefaultDesktopOnly') -eq 'Yes'
}

function Resolve-OutpostPorts([int]$Panel, [int]$Sftp, [int[]]$Owned, [bool]$Existing, [bool]$Prompt) {
    $busy = @()
    if ($Panel -notin $Owned -and -not (Test-OutpostPort $Panel)) {
        $busy += "Web panel ($Panel)"
        $Panel = Find-OutpostPort $Panel $Sftp
    }
    if ($Sftp -notin $Owned -and -not (Test-OutpostPort $Sftp)) {
        $busy += "SFTP ($Sftp)"
        $Sftp = Find-OutpostPort $Sftp $Panel
    }
    if ($busy.Count) {
        $message = "Unavailable TCP ports: $($busy -join ', ')."
        $suggestion = "Web panel: http://127.0.0.1:$Panel`r`nSFTP: 127.0.0.1:$Sftp"
        if ($Existing -or -not $Prompt) {
            $message += " No settings changed. Free the ports or rerun install-windows.ps1 with -Port $Panel -SftpPort $Sftp."
            if ($Prompt) {
                Add-Type -AssemblyName System.Windows.Forms
                [void][Windows.Forms.MessageBox]::Show($message, 'Gaksch Outpost Setup', 'OK',
                    'Warning', 'Button1', 'DefaultDesktopOnly')
                exit 2
            }
            throw $message
        }
        if (-not (Confirm-OutpostPorts "$message`r`n`r`nUse these ports instead?`r`n`r`n$suggestion")) {
            Write-Host 'Setup cancelled. No settings changed.'
            return
        }
    }
    return $Panel, $Sftp
}

function Start-OutpostTray {
    $exe = Join-Path $programRoot 'OutpostTray.exe'
    if ($registration.ShowTray -ne 1 -or -not (Test-Path -LiteralPath $exe)) { return }
    Assert-OrdinaryPath $exe
    $version = [string]$registration.DisplayVersion
    if ($version -notmatch '^[a-zA-Z0-9._+-]+$') { $version = '0.0.0' }
    Start-Process -FilePath $exe -ArgumentList @("$Port", $version) -WorkingDirectory $programRoot
}

function Close-OutpostTray {
    $exe = Join-Path $programRoot 'OutpostTray.exe'
    if (-not (Test-Path -LiteralPath $exe)) { return }
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $bytes = $sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($exe.ToUpperInvariant())) }
    finally { $sha.Dispose() }
    $name = 'Local\OutpostTray-' + [BitConverter]::ToString($bytes).Replace('-', '')
    $signal = $null
    if ([Threading.EventWaitHandle]::TryOpenExisting($name, [ref]$signal)) {
        try { [void]$signal.Set() } finally { $signal.Dispose() }
    }
    # 32-bit Setup cannot reliably read a 64-bit process path. Wait for
    # Windows to release this specific executable, even across sessions.
    for ($i=0; $i -lt 50; $i++) {
        try {
            [IO.File]::Open($exe, 'Open', 'ReadWrite', 'None').Dispose()
            return
        } catch [IO.IOException] { Start-Sleep -Milliseconds 100 }
    }
    throw 'Exit the Outpost tray application and retry.'
}

function Get-OutpostRestartPolicy([bool]$Enabled, [bool]$AtLogin) {
    if (-not $Enabled) { return 'no' }
    if ($AtLogin) { return 'unless-stopped' }
    # Do not start a manually managed panel just because Docker starts.
    return 'on-failure'
}

function Start-OutpostDesktop {
    try { return Get-DockerDesktop -Installing } catch {
        $cli = Get-Command docker.exe -CommandType Application -ErrorAction SilentlyContinue
        if (-not $cli) { throw }
        # Start Desktop for this session only. Do not change its global preferences.
        & $cli.Source desktop start --timeout 120 | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Start Docker Desktop manually and retry.' }
        return Get-DockerDesktop -Installing
    }
}

function Update-OutpostShortcuts([switch]$Remove, [int]$PreviousPort, [int]$NewPort) {
    $desktop = [Environment]::GetFolderPath('DesktopDirectory')
    $programs = [Environment]::GetFolderPath('Programs')
    $targets = @("$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe",
        "$env:SystemRoot\SysWOW64\WindowsPowerShell\v1.0\powershell.exe")
    $legacy = "-NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File ""$installScript"" -Action Open"
    if ($desktop -and (Test-Path -LiteralPath $desktop)) {
        $link = Join-Path $desktop "$appName.url"
        $item = Get-Item -LiteralPath $link -Force -ErrorAction SilentlyContinue
        $expected = "[InternetShortcut]" + [Environment]::NewLine + "URL=http://127.0.0.1:$PreviousPort"
        $owned = $item -and -not ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -and
            -not $item.PSIsContainer -and [IO.File]::ReadAllText($link).TrimEnd() -ceq $expected
        if ($Remove -or $Setup) {
            if ($owned) { Remove-Item -LiteralPath $link }
        } elseif (-not $registration -and (-not $item -or $owned)) {
            @('[InternetShortcut]', "URL=http://127.0.0.1:$NewPort") |
                Set-Content -LiteralPath $link -Encoding ascii
        }
    }
    if (-not ($Setup -or $Remove)) { return }
    $shell = New-Object -ComObject WScript.Shell
    $startup = [Environment]::GetFolderPath('Startup')
    $choices = @(
        @{Path=$desktop; Enabled=$DesktopShortcut}
        @{Path=$programs; Enabled=$MenuShortcut}
        @{Path=$startup; Enabled=$StartAtLogin; Login=$true}
    )
    foreach ($choice in $choices) {
        if (-not $choice.Path -or -not (Test-Path -LiteralPath $choice.Path)) { continue }
        $link = Join-Path $choice.Path "$appName.lnk"
        $item = Get-Item -LiteralPath $link -Force -ErrorAction SilentlyContinue
        if ($item -and ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint))) { continue }
        $shortcut = $shell.CreateShortcut($link)
        $arguments = $shortcutCommand
        $allowed = @($shortcutCommand, $legacy)
        if ($choice.Login) {
            $arguments = $shortcutCommand -replace '-Action Open$', '-Action SignIn'
            $allowed = @($arguments)
        }
        $owned = $item -and $shortcut.TargetPath -in $targets -and $shortcut.Arguments -cin $allowed
        if ($Remove -or -not $choice.Enabled) {
            if ($owned) { Remove-Item -LiteralPath $link }
        } elseif (-not $item -or $owned) {
            $shortcut.TargetPath = $targets[0]
            $shortcut.Arguments = $arguments
            $shortcut.IconLocation = "$programRoot\outpost.ico,0"
            $shortcut.Description = 'Open Gaksch Outpost'
            $shortcut.Save()
        }
    }
}

function Assert-ProgramDirectory {
    $dir = $env:OUTPOST_SETUP_DIRECTORY
    if (-not $dir -or $dir -notmatch '^[a-zA-Z]:\\.' -or $dir -match '[*"<>?|/]|[. ](\\|$)' -or
        $dir.Substring(2).Contains(':') -or [IO.Path]::GetFullPath($dir) -ne $dir -or $dir.Length -gt 220) {
        throw 'Select a local application folder with a shorter, absolute path.'
    }
    if ($dir -eq $root -or $dir.StartsWith("$root\", [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Select a folder outside the saved Outpost settings directory.'
    }
    for ($part = [IO.DirectoryInfo]::new($dir); $part; $part = $part.Parent) {
        Assert-OrdinaryPath $part.FullName -Directory
    }
    if ($registration) {
        if ($dir -ne $programRoot -or $registration.UninstallString -ne ('"' + $dir + '\Uninstall.exe"')) {
            throw 'The registered installation folder does not match. Reinstall in the original folder.'
        }
    } elseif ($Action -eq 'Uninstall' -or ((Test-Path -LiteralPath $dir) -and
        (Get-ChildItem -LiteralPath $dir -Force | Select-Object -First 1))) {
        throw 'Choose a new or empty application folder.'
    }
    foreach ($name in @('LICENSE', 'NOTICE', 'Uninstall.exe', 'outpost.ico', 'outpost.ps1', 'OutpostTray.exe')) {
        Assert-OrdinaryPath (Join-Path $dir $name)
    }
    return $dir
}

if ($Action -eq 'SetupInfo') {
    if (-not $Setup) { throw 'SetupInfo is reserved for Windows Setup.' }
    $saved = Get-OutpostSettings
    $exists = (Test-Path -LiteralPath $settingsFile) -or (Test-Path -LiteralPath $compose)
    $web, $sftp = Get-OutpostInstallPorts $saved @{} $exists
    @('[Ports]', "Web=$web", "Sftp=$sftp") | Set-Content -LiteralPath (Join-Path $PSScriptRoot 'ports.ini') -Encoding ascii
    return
}

if ($Action -ne 'Install' -and ($PSBoundParameters.ContainsKey('Port') -or
    $PSBoundParameters.ContainsKey('SftpPort') -or $PSBoundParameters.ContainsKey('Image'))) {
    throw 'Specify ports or an image with -Action Install.'
}

# Settings stay at a stable per-user path even when the launcher folder changes.
Assert-OrdinaryPath (Split-Path -Parent $root) -Directory
Assert-OrdinaryPath $root -Directory
foreach ($file in @($compose, $settingsFile, $installScript)) { Assert-OrdinaryPath $file }
if ($Setup) {
    $programRoot = Assert-ProgramDirectory
    $launcher = Join-Path $programRoot 'outpost.ps1'
    $shortcutCommand = "-NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File ""$launcher"" -Action Open"
}

$lock = [Threading.Mutex]::new($false, "Global\$project")
$locked = $false
try {
    try { $locked = $lock.WaitOne(0) } catch [Threading.AbandonedMutexException] { $locked = $true }
    if (-not $locked) { throw 'Another Outpost setup or management operation is running.' }

    if ($Action -eq 'SignIn' -and ($registration.StartAtLogin -ne 1 -or $PSCommandPath -ne $launcher)) {
        return
    }
    if ($Action -eq 'Uninstall') {
        $savedPort = $Port
        try {
            $saved = Get-OutpostSettings
            if ($saved.ContainsKey('OUTPOST_PORT')) { $savedPort = [int]$saved.OUTPOST_PORT }
        } catch {
            Write-Warning 'The panel port could not be read. Only shortcuts matching the default port can be removed.'
        }
    } else {
        if ($Action -ne 'Install' -and (-not (Test-Path -LiteralPath $compose) -or
            -not (Test-Path -LiteralPath $settingsFile))) {
            throw 'Outpost is not installed. Run install-windows.ps1 first.'
        }
        $saved = Get-OutpostSettings
        $existingInstall = (Test-Path -LiteralPath $settingsFile) -or (Test-Path -LiteralPath $compose)
        $Port, $SftpPort = Get-OutpostInstallPorts $saved $PSBoundParameters $existingInstall
        $savedPort = if ($existingInstall) { [int]$saved.OUTPOST_PORT } else { $Port }
        if ($saved.ContainsKey('OUTPOST_IMAGE') -and -not $PSBoundParameters.ContainsKey('Image')) {
            $Image = $saved.OUTPOST_IMAGE
        }
        if ($Image -notmatch '^[A-Za-z0-9][A-Za-z0-9./:@_-]*$') {
            throw 'Outpost requires a valid image.'
        }
        $url = "http://127.0.0.1:$Port"
        if ($Action -eq 'Install' -and $registration) {
            if (-not $PSBoundParameters.ContainsKey('StartAtLogin')) { $StartAtLogin = [int]$registration.StartAtLogin }
            if (-not $PSBoundParameters.ContainsKey('RestartOnFailure') -and $null -ne $registration.RestartOnFailure) {
                $RestartOnFailure = [int]$registration.RestartOnFailure
            }
        }
    }

    if ($Action -in 'SignIn','Open','Tray') {
        Start-OutpostTray
        if ($Action -eq 'Tray') { return }
    }
    if ($Action -in 'SignIn','Open','PanelStart') {
        $docker = Start-OutpostDesktop
    } else {
        $docker = Get-DockerDesktop -Installing:($Action -in 'Install','Start')
    }

    if ($Action -eq 'Uninstall') {
        Close-OutpostTray
        Remove-OutpostContainer
        Update-OutpostShortcuts -Remove -PreviousPort $savedPort
        if (Test-Path -LiteralPath $installScript) { Remove-Item -LiteralPath $installScript }
        Write-Host "Outpost app files removed. Data volume $volume and saved configuration were kept."
        return
    }

    $previousContainer = @(Get-OutpostContainer -RequireExclusive)
    if ($previousContainer.Count -gt 1) { throw 'Multiple panel containers found for this Outpost install.' }
    if ($Action -in 'SignIn','Open','PanelStart','Restart') {
        if ($previousContainer.Count -ne 1) { throw 'Outpost container is missing. Run Setup to repair it.' }
        if ($Action -eq 'Restart') {
            Invoke-Docker container restart --timeout 30 $previousContainer[0] | Out-Null
        } elseif ((Invoke-Docker container inspect --format '{{.State.Running}}' $previousContainer[0]) -ne 'true') {
            Invoke-Docker container start $previousContainer[0] | Out-Null
        }
        Wait-Outpost $url
        if ($Action -eq 'Open' -or ($Action -eq 'SignIn' -and $registration.OpenAtLogin -eq 1)) { Start-Process $url }
        return
    }
    switch ($Action) {
        'Install' {
            if ($previousContainer -and (-not (Test-Path -LiteralPath $compose) -or
                -not (Test-Path -LiteralPath $settingsFile))) {
                throw 'The existing Outpost container is missing its local installation configuration.'
            }

            $previousImage = $null
            $previousRunning = $false
            if ($previousContainer) {
                $previousImage = Invoke-Docker container inspect --format '{{.Image}}' $previousContainer[0]
                $previousRunning = (Invoke-Docker container inspect --format '{{.State.Running}}' $previousContainer[0]) -eq 'true'
            }
            # Only the verified running panel can already own the requested host ports.
            $ownedPorts = @()
            if ($previousRunning) {
                $bindings = Invoke-Docker container inspect --format '{{json .NetworkSettings.Ports}}' $previousContainer[0] | ConvertFrom-Json
                foreach ($entry in $bindings.PSObject.Properties) {
                    if ($entry.Name -notlike '*/tcp') { continue }
                    foreach ($binding in $entry.Value) {
                        if ($binding.HostIp -in '127.0.0.1', '0.0.0.0') { $ownedPorts += [int]$binding.HostPort }
                    }
                }
            }
            $selection = Resolve-OutpostPorts $Port $SftpPort $ownedPorts $existingInstall $PromptPorts.IsPresent
            if (-not $selection) { exit 2 }
            $Port, $SftpPort = $selection
            $url = "http://127.0.0.1:$Port"
            if ($Setup) {
                [void][IO.Directory]::CreateDirectory($programRoot)
                $probe = Join-Path $programRoot ([IO.Path]::GetRandomFileName())
                [IO.File]::Open($probe, 'CreateNew', 'Write', 'None').Dispose()
                [IO.File]::Delete($probe)
            }
            & $docker.Source --context desktop-linux image inspect $Image *> $null
            if ($LASTEXITCODE -ne 0 -or $Image -eq 'ghcr.io/matthewgaksch/outpost:latest') {
                Invoke-Docker pull $Image
            }
            Invoke-Docker volume create --name $volume | Out-Null

            New-Item -ItemType Directory -Path $root -Force | Out-Null
            $previousCompose = if (Test-Path -LiteralPath $compose) { ,([IO.File]::ReadAllBytes($compose)) }
            $previousSettings = if (Test-Path -LiteralPath $settingsFile) { ,([IO.File]::ReadAllBytes($settingsFile)) }
            $policy = if ($Setup -or $registration) { Get-OutpostRestartPolicy $RestartOnFailure $StartAtLogin } else { 'unless-stopped' }
            $composeContent = @"
services:
  outpost:
    image: "$Image"
    restart: "$policy"
    stop_grace_period: 30s
    ports:
      - "127.0.0.1:${Port}:8080"
      - "127.0.0.1:${SftpPort}:${SftpPort}"
    environment:
      OUTPOST_DOCKER_HOST: unix:///var/run/docker.sock
      OUTPOST_DATA_VOLUME: $volume
      OUTPOST_HOST_DATA_DIR: /data
      OUTPOST_SFTP_HOST: 127.0.0.1
      OUTPOST_SFTP_LISTEN: ":$SftpPort"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - data:/data
volumes:
  data:
    name: $volume
    external: true
"@
            try {
                Set-Content -LiteralPath $compose -Value $composeContent -Encoding ascii
                @("OUTPOST_IMAGE=$Image", "OUTPOST_PORT=$Port", "OUTPOST_SFTP_PORT=$SftpPort") |
                    Set-Content -LiteralPath $settingsFile -Encoding ascii
                Invoke-OutpostCompose up -d --no-deps outpost
                Wait-Outpost $url
            } catch {
                try {
                    Remove-OutpostContainer
                    foreach ($file in @($settingsFile, $compose)) {
                        $bytes = if ($file -eq $compose) { ,$previousCompose } else { ,$previousSettings }
                        if ($null -ne $bytes) { [IO.File]::WriteAllBytes($file, $bytes) }
                        elseif (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
                    }
                    if ($previousImage) {
                        $rollback = "${project}:rollback"
                        Invoke-Docker tag $previousImage $rollback
                        $savedImage = $saved.OUTPOST_IMAGE
                        # Support the interpolated Compose file produced by older installers.
                        $restoredCompose = (Get-Content -LiteralPath $compose -Raw).Replace('${OUTPOST_IMAGE}', "$rollback")
                        if ($savedImage) { $restoredCompose = $restoredCompose.Replace("image: ""$savedImage""", "image: ""$rollback""") }
                        Set-Content -LiteralPath $compose -Value $restoredCompose -Encoding ascii -NoNewline
                        $savedText = (Get-Content -LiteralPath $settingsFile -Raw) -replace '(?m)^OUTPOST_IMAGE=[^\r\n]*', "OUTPOST_IMAGE=$rollback"
                        Set-Content -LiteralPath $settingsFile -Value $savedText -Encoding ascii -NoNewline
                        if ($previousRunning) {
                            Invoke-OutpostCompose up -d --no-deps outpost
                            Wait-Outpost "http://127.0.0.1:$savedPort"
                        } else {
                            Invoke-OutpostCompose create --no-deps outpost
                        }
                    }
                } catch {
                    Write-Warning "Could not fully restore the previous installation: $_"
                }
                throw
            }

            if ($Setup) { Close-OutpostTray }
            if ($PSCommandPath -ne $installScript) {
                Copy-Item -LiteralPath $PSCommandPath -Destination $installScript -Force
            }
            if ($Setup) {
                Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'OutpostTray.exe') -Destination $programRoot -Force
                Copy-Item -LiteralPath $PSCommandPath -Destination $launcher -Force
                Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'outpost.ico') -Destination $programRoot -Force
            }
            Update-OutpostShortcuts -PreviousPort $savedPort -NewPort $Port
            Write-Host "Outpost is ready at $url (SFTP: 127.0.0.1:$SftpPort)"
            Write-Host "Manage it with $installScript -Action Status, Start, Stop, or Logs."
        }
        'Start' {
            Invoke-OutpostCompose up -d --no-deps outpost
            Wait-Outpost $url
            Write-Host "Outpost is ready at $url (SFTP: 127.0.0.1:$SftpPort)"
        }
        'Stop' {
            if ($previousContainer.Count -ne 1) { throw 'No verified Outpost panel found.' }
            Invoke-Docker container stop --timeout 30 $previousContainer[0] | Out-Null
        }
        'Status' {
            Invoke-OutpostCompose ps outpost
            Write-Host "Panel: $url"
            Write-Host "SFTP: 127.0.0.1:$SftpPort"
            Write-Host "Data volume: $volume"
        }
        'Logs' { Invoke-OutpostCompose logs --tail 100 outpost }
    }
} finally {
    if ($locked) { $lock.ReleaseMutex() }
    $lock.Dispose()
}
