#Requires -Version 5.1
# Run inside a disposable folder containing the extracted NSIS payload.
param([Parameter(Mandatory)][string]$Folder)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $Folder
$metadata = Get-Content windows.json -Raw | ConvertFrom-Json
$setupFile = Get-Item -LiteralPath $metadata.file
if ($setupFile.VersionInfo.ProductName -ne 'Gaksch Outpost' -or
    $setupFile.VersionInfo.ProductVersion -ne $metadata.tag_name -or
    (Get-FileHash $setupFile.FullName).Hash -ne $metadata.sha256) { throw 'Invalid Setup metadata' }
'PASS Windows filename, product version and SHA-256'
$errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile(
    (Resolve-Path 'install-windows.ps1').Path, [ref]$null, [ref]$errors)
if ($errors) { throw ($errors -join [Environment]::NewLine) }
$functions = foreach ($node in $ast.EndBlock.Statements) {
    if ($node -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $node.Name -in 'Invoke-Docker','Import-OutpostBundle','Get-DockerDesktop') {
        $node.Extent.Text
    }
}
$Setup = $true
# Dot-source only the selected definitions from a file so PowerShell sets
# PSScriptRoot to the actual extracted payload directory.
$testModule = Join-Path (Get-Location).Path ([IO.Path]::GetRandomFileName() + '.ps1')
try {
    Set-Content -LiteralPath $testModule -Value $functions -Encoding UTF8
    . $testModule
} finally { Remove-Item -LiteralPath $testModule }
$docker = Get-DockerDesktop -Installing
$arch = Invoke-Docker version --format '{{.Server.Arch}}'
$row = Get-Content preview.txt | Where-Object { $_.StartsWith("$arch ") }
$expected = "outpost-cloudflare:$($row.Split(' ')[1])-$arch"
if (Invoke-Docker image ls -q $expected) { throw "Candidate tag in use: $expected" }
function Reject-Change($file, $message) {
    $path = (Resolve-Path -LiteralPath $file).Path
    $content = [IO.File]::ReadAllBytes($path)
    try {
        [IO.File]::AppendAllText($path, 'x')
        try { Import-OutpostBundle; throw 'Tamper accepted' }
        catch { if ($_.Exception.Message -notmatch $message) { throw } }
    } finally { [IO.File]::WriteAllBytes($path, $content) }
}
Reject-Change 'preview.txt' 'damaged Outpost release manifest'
Reject-Change "image-$arch.tar.gz" 'checksum mismatch'
'PASS tampered manifest and image rejected'
$tag = Import-OutpostBundle
if ($tag -ne $expected) { throw 'Unexpected image' }
try {
    $version = Invoke-Docker run --rm --network none --pull never $tag --version
    if ($version -ne "Gaksch Outpost v$($metadata.tag_name)") { throw 'Image version mismatch' }
    "PASS $version on $arch"
} finally {
    if (!(Invoke-Docker ps -aq --filter "ancestor=$tag")) { Invoke-Docker image rm --no-prune $tag | Out-Null }
}
