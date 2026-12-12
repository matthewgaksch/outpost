#Requires -Version 5.1
[CmdletBinding()]
param(
    [ValidateSet('Install', 'Uninstall', 'Start', 'Stop', 'Status', 'Logs', 'Open')]
    [string]$Action = 'Install',
    [ValidateRange(1024, 65535)]
    [int]$Port = 18080,
    [ValidateRange(1024, 65535)]
    [int]$SftpPort = 12022,
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9./:@_-]*$')]
    [string]$Image = 'ghcr.io/matthewgaksch/outpost:latest',
    [switch]$Setup
)

$ErrorActionPreference = 'Stop'
$localData = [Environment]::GetFolderPath('LocalApplicationData')
$root = Join-Path $localData 'Gaksch\Outpost'
$programRoot = Join-Path $localData 'Programs\Gaksch Outpost'
$compose = Join-Path $root 'compose.yml'
$settingsFile = Join-Path $root '.env'
$installScript = Join-Path $root 'outpost.ps1'
$project = 'gaksch-outpost-windows'
$volume = "$project-data"
$appName = 'Gaksch Outpost'
$shortcutCommand = "-NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File ""$installScript"" -Action Open"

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

function Update-OutpostShortcuts([switch]$Remove, [int]$PreviousPort, [int]$NewPort) {
    $desktop = [Environment]::GetFolderPath('DesktopDirectory')
    if ($desktop -and (Test-Path -LiteralPath $desktop)) {
        $link = Join-Path $desktop "$appName.url"
        $item = Get-Item -LiteralPath $link -Force -ErrorAction SilentlyContinue
        $expected = "[InternetShortcut]" + [Environment]::NewLine + "URL=http://127.0.0.1:$PreviousPort"
        $owned = $item -and -not ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -and
            -not $item.PSIsContainer -and [IO.File]::ReadAllText($link).TrimEnd() -ceq $expected
        if ($Remove) {
            if ($owned) { Remove-Item -LiteralPath $link }
        } elseif (-not $item -or $owned) {
            @('[InternetShortcut]', "URL=http://127.0.0.1:$NewPort") |
                Set-Content -LiteralPath $link -Encoding ascii
        }
    }

    if ($Setup -or $Remove) {
        $programs = [Environment]::GetFolderPath('Programs')
        if (-not $programs -or -not (Test-Path -LiteralPath $programs)) { return }
        $link = Join-Path $programs "$appName.lnk"
        $item = Get-Item -LiteralPath $link -Force -ErrorAction SilentlyContinue
        if ($item -and ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint))) { return }
        if ($Remove -and -not $item) { return }
        $shell = New-Object -ComObject WScript.Shell
        $shortcut = $shell.CreateShortcut($link)
        $targets = @("$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe",
            "$env:SystemRoot\SysWOW64\WindowsPowerShell\v1.0\powershell.exe")
        $owned = $item -and $shortcut.TargetPath -in $targets -and $shortcut.Arguments -ceq $shortcutCommand
        if ($Remove) {
            if ($owned) { Remove-Item -LiteralPath $link }
        } elseif (-not $item -or $owned) {
            $shortcut.TargetPath = $targets[0]
            $shortcut.Arguments = $shortcutCommand
            $shortcut.Save()
        }
    }
}

if ($Action -ne 'Install' -and ($PSBoundParameters.ContainsKey('Port') -or
    $PSBoundParameters.ContainsKey('SftpPort') -or $PSBoundParameters.ContainsKey('Image'))) {
    throw 'Specify ports or an image with -Action Install.'
}

# Setup uses fixed per-user paths. Refuse to traverse junctions or replace linked files.
Assert-OrdinaryPath (Split-Path -Parent $root) -Directory
Assert-OrdinaryPath $root -Directory
foreach ($file in @($compose, $settingsFile, $installScript)) { Assert-OrdinaryPath $file }
if ($Setup) {
    Assert-OrdinaryPath (Split-Path -Parent $programRoot) -Directory
    Assert-OrdinaryPath $programRoot -Directory
    foreach ($name in @('LICENSE', 'NOTICE', 'Uninstall.exe')) {
        Assert-OrdinaryPath (Join-Path $programRoot $name)
    }
}

$lock = [Threading.Mutex]::new($false, "Global\$project")
$locked = $false
try {
    try { $locked = $lock.WaitOne(0) } catch [Threading.AbandonedMutexException] { $locked = $true }
    if (-not $locked) { throw 'Another Outpost setup or management operation is running.' }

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
        $savedPort = if ($saved.ContainsKey('OUTPOST_PORT')) { [int]$saved.OUTPOST_PORT } else { 18080 }
        if (-not $PSBoundParameters.ContainsKey('Port')) { $Port = $savedPort }
        if ($saved.ContainsKey('OUTPOST_SFTP_PORT') -and -not $PSBoundParameters.ContainsKey('SftpPort')) {
            $SftpPort = [int]$saved.OUTPOST_SFTP_PORT
        }
        if ($saved.ContainsKey('OUTPOST_IMAGE') -and -not $PSBoundParameters.ContainsKey('Image')) {
            $Image = $saved.OUTPOST_IMAGE
        }
        if ($Port -lt 1024 -or $Port -gt 65535 -or $SftpPort -lt 1024 -or $SftpPort -gt 65535 -or
            $Port -eq $SftpPort -or $Image -notmatch '^[A-Za-z0-9][A-Za-z0-9./:@_-]*$') {
            throw 'Outpost requires a valid image and two distinct ports between 1024 and 65535.'
        }
        $url = "http://127.0.0.1:$Port"
        if ($Action -eq 'Open') {
            Start-Process $url
            return
        }
    }

    $docker = Get-Command docker.exe -CommandType Application -ErrorAction SilentlyContinue
    if (-not $docker) { throw 'Install Docker Desktop for Windows, then try again.' }
    try {
        $engine = Invoke-Docker version --format '{{.Server.Os}} {{.Server.Version}}'
    } catch {
        throw 'Start Docker Desktop in Linux containers mode, wait until its engine is ready, then try again.'
    }
    if ($engine -notmatch '^linux (\d+)\.') { throw 'Switch Docker Desktop to Linux containers mode.' }
    if ($Action -in 'Install', 'Start' -and [int]$Matches[1] -lt 26) {
        throw 'Update Docker Desktop to an engine version of 26 or newer.'
    }

    if ($Action -eq 'Uninstall') {
        Remove-OutpostContainer
        Update-OutpostShortcuts -Remove -PreviousPort $savedPort
        if (Test-Path -LiteralPath $installScript) { Remove-Item -LiteralPath $installScript }
        Write-Host "Outpost app files removed. Data volume $volume and saved configuration were kept."
        return
    }

    $previousContainer = @(Get-OutpostContainer -RequireExclusive)
    if ($previousContainer.Count -gt 1) { throw 'Multiple panel containers found for this Outpost install.' }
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
            & $docker.Source --context desktop-linux image inspect $Image *> $null
            if ($LASTEXITCODE -ne 0 -or $Image -eq 'ghcr.io/matthewgaksch/outpost:latest') {
                Invoke-Docker pull $Image
            }
            Invoke-Docker volume create --name $volume | Out-Null

            New-Item -ItemType Directory -Path $root -Force | Out-Null
            $previousCompose = if (Test-Path -LiteralPath $compose) { ,([IO.File]::ReadAllBytes($compose)) }
            $previousSettings = if (Test-Path -LiteralPath $settingsFile) { ,([IO.File]::ReadAllBytes($settingsFile)) }
            $composeContent = @"
services:
  outpost:
    image: "$Image"
    restart: unless-stopped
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

            if ($PSCommandPath -ne $installScript) {
                Copy-Item -LiteralPath $PSCommandPath -Destination $installScript -Force
            }
            Update-OutpostShortcuts -PreviousPort $savedPort -NewPort $Port
            Write-Host "Outpost is ready at $url"
            Write-Host "Manage it with $installScript -Action Status, Start, Stop, or Logs."
        }
        'Start' {
            Invoke-OutpostCompose up -d --no-deps outpost
            Wait-Outpost $url
            Write-Host "Outpost is ready at $url"
        }
        'Stop' { Invoke-OutpostCompose stop outpost }
        'Status' {
            Invoke-OutpostCompose ps outpost
            Write-Host "Panel: $url"
            Write-Host "Data volume: $volume"
        }
        'Logs' { Invoke-OutpostCompose logs --tail 100 outpost }
    }
} finally {
    if ($locked) { $lock.ReleaseMutex() }
    $lock.Dispose()
}
