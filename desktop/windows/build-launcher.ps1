param([Parameter(Mandatory = $true)][string]$OutputDir)
$ErrorActionPreference = 'Stop'
# Reuse the same pinned WebView2 SDK, icon and version on Windows and macOS.
& python (Join-Path $PSScriptRoot 'build-launcher.py') --output $OutputDir
if ($LASTEXITCODE -ne 0) { throw "SubRelay launcher build failed ($LASTEXITCODE)" }
