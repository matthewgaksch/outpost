#Requires -Version 5.1
$ErrorActionPreference = 'Stop'
$folder = Join-Path $PSScriptRoot 'windows'
$compiler = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
& $compiler /nologo /target:winexe /platform:anycpu /optimize+ /warnaserror+ /codepage:65001 `
    "/win32icon:$folder\outpost.ico" "/out:$folder\OutpostTray.exe" `
    /reference:System.Windows.Forms.dll /reference:System.Drawing.dll /reference:System.Net.Http.dll `
    /reference:System.Web.Extensions.dll "$folder\Tray.cs"
if ($LASTEXITCODE) { throw 'Could not compile the Outpost tray application.' }
