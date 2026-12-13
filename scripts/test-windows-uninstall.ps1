#Requires -Version 5.1
# Run only with the disposable NSIS build from build-installer-fixture.py --docker.
param([Parameter(Mandatory)][string]$BaseImage,
      [ValidatePattern('^[0-9a-f]{7,40}$')][string]$BundleBuild)
$ErrorActionPreference = 'Stop'
$fixture = Join-Path $PSScriptRoot '..\bin\installer-tests'
$setup = Join-Path $fixture 'fixture-setup.exe'
$project = 'outpost-removal-fixture'
$volume = "$project-data"
$panelImage = "${project}:panel"
$gameImage = "${project}:game"
$app = "$env:LOCALAPPDATA\Programs\Outpost Docker Fixture"
$data = "$env:LOCALAPPDATA\OutpostCI\DockerFixture"
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Outpost Docker Fixture'
$server = '106ce335-aa4e-49e6-87c4-dc8831bf9615'
function Engine {
    & docker.exe --context desktop-linux @args
    if ($LASTEXITCODE) { throw "Docker command failed: $args" }
}
function Run-Test($exe,$arguments) {
    $p = Start-Process -FilePath $exe -ArgumentList $arguments -PassThru
    if (!$p.WaitForExit(90000)) { throw "Timeout in fixture process $($p.Id)" }
    return $p.ExitCode
}
function Install-Test {
    if ((Run-Test $setup @('/S')) -ne 0 -or !(Test-Path $key)) { throw 'Test install failed' }
    if ($BundleBuild -and !(Select-String -LiteralPath "$data\.env" -SimpleMatch "OUTPOST_IMAGE=$panelImage" -Quiet)) {
        throw 'Setup did not use the expected bundled image'
    }
    Copy-Item "$app\Uninstall.exe" "$fixture\remove-docker.exe" -Force
}
function Remove-Test($choice) {
    $env:OUTPOST_FIXTURE_CHOICE = $choice
    $arguments = @("_?=$app")
    if ($choice -eq 'Silent') { $arguments = @('/S', "_?=$app") }
    $code = Run-Test "$fixture\remove-docker.exe" $arguments
    if ($choice -eq 'Cancel') {
        if (!(Test-Path $key)) { throw 'Cancel removed registration' }
    } elseif ($code -or (Test-Path $key)) { throw "Uninstaller failed: $choice, $code" }
}
function Expect-Refusal($confirmation,$expected) {
    $env:OUTPOST_SETUP_DIRECTORY = $app
    $ErrorActionPreference = "Continue"
    $log = & powershell.exe -NoProfile -File "$app\outpost.ps1" -Setup -Action Uninstall -RemovalMode RemoveAll -ConfirmRemoval $confirmation 2>&1
    $result = $LASTEXITCODE
    $ErrorActionPreference = "Stop"
    if (($log | Out-String) -notmatch $expected) { throw "Unexpected refusal: $log" }
    if (!$result -or !(Engine ps -q --filter "label=com.docker.compose.project=$project")) {
        throw 'Unexpected removal during refusal test'
    }
}
foreach ($item in @($app,$data,$key)) {
    if (Test-Path -LiteralPath $item) { throw "Test location in use: $item" }
}
if ((Engine volume ls -q --filter "name=^$volume$") -or (Engine ps -aq --filter "name=$project") -or
    (Engine image ls -q $project) -or (Engine network ls -q --filter "name=$project")) {
    throw 'Fixture resources already exist'
}
$tags = @($panelImage,$gameImage)
if ($BundleBuild) {
    $arch = Engine version --format '{{.Server.Arch}}'
    $panelImage = "outpost-cloudflare:$BundleBuild-$arch"
    if (Engine image ls -q $panelImage) { throw 'Bundled release tag already exists. Use a clean Docker host.' }
    $tags = @($gameImage)
}
foreach ($tag in $tags) {
    $tmp = Engine create --network none $BaseImage
    try { Engine commit --change "LABEL test=$tag" $tmp $tag | Out-Null }
    finally { Engine rm -v $tmp | Out-Null }
}
Install-Test
Engine run --rm --network none -v "${volume}:/data" --entrypoint sh $panelImage -c "mkdir -p /data/servers/$server; echo keep >/data/servers/$server/world"
$game = Engine run -d --init --name "$project-game" --network none --label outpost.managed=true --label "outpost.server_id=$server" --mount "type=volume,source=$volume,target=/data,volume-subpath=servers/$server" --entrypoint sleep $gameImage 600
$other = Engine create --network none --name "$project-other" -v "${volume}:/shared:ro" --entrypoint true $gameImage
Remove-Test Cancel
Expect-Refusal 'delete' 'Type DELETE'
Expect-Refusal 'DELETE' 'Another container'
if ((Engine inspect -f '{{.State.Running}}' $game) -ne 'true') { throw 'Refusal stopped game' }
Engine rm -v $other | Out-Null
'PASS cancellation, wrong confirmation and unrelated volume consumer'
Remove-Test Keep
if (!(Test-Path "$data\.env") -or !(Test-Path "$data\compose.yml") -or (Engine ps -aq --filter "volume=$volume")) { throw 'Keep mode failed' }
if ((Engine run --rm --network none -v "${volume}:/data:ro" --entrypoint cat $panelImage "/data/servers/$server/world") -ne 'keep') { throw 'Missing world' }
'PASS keep data and remove managed containers'
Install-Test
Remove-Test Silent
if (!(Test-Path "$data\.env") -or !(Engine volume ls -q --filter "name=^$volume$")) { throw 'Silent removal lost data' }
'PASS silent removal retains data'
Install-Test
Set-Content "$app\personal.txt" 'keep'
Set-Content "$data\personal.txt" 'keep'
$game = Engine create --name "$project-game" --network none --label outpost.managed=true --label "outpost.server_id=$server" --mount "type=volume,source=$volume,target=/data,volume-subpath=servers/$server" --entrypoint true $gameImage
$other = Engine create --network none --name "$project-other" --entrypoint true $gameImage
Remove-Test RemoveAll
if ((Test-Path "$data\.env") -or (Test-Path "$data\compose.yml") -or (Engine volume ls -q --filter "name=^$volume$") -or
    (Engine image ls -q $panelImage) -or !(Engine image ls -q $gameImage) -or !(Engine ps -aq --filter "id=$other") -or
    (Engine network ls -q --filter "name=^${project}_default$") -or
    (Get-Content "$data\personal.txt") -ne 'keep' -or (Get-Content "$app\personal.txt") -ne 'keep') { throw 'Full removal failed safety checks' }
Engine rm -v $other | Out-Null
Engine image rm $gameImage | Out-Null
Remove-Item -LiteralPath "$app\personal.txt","$data\personal.txt","$fixture\remove-docker.exe"
[IO.Directory]::Delete($app)
[IO.Directory]::Delete($data)
'PASS full removal, unused image deletion, shared image and personal file preservation'
