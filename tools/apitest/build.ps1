# Builds dist\fastvideo-API-Tester.exe: one file, nothing to install.
$ErrorActionPreference = 'Stop'
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$go = 'C:\Fastvideo_dev\work\go-runtime\go\bin\go.exe'
if (-not (Test-Path $go)) { $go = 'go' }
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
$version = ([IO.File]::ReadAllText((Join-Path $root 'VERSION'))).Trim()
Copy-Item (Join-Path $root 'rsrc_windows_amd64.syso') $PSScriptRoot -Force # icon and manifest of the receiver
Push-Location $root
try {
    & $go test -count=1 ./tools/apitest
    if ($LASTEXITCODE -ne 0) { throw 'go test failed' }
    & $go build -trimpath -buildvcs=false -ldflags "-H windowsgui -s -w -X main.version=$version" -o dist\fastvideo-API-Tester.exe ./tools/apitest
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    Get-Item dist\fastvideo-API-Tester.exe | Select-Object Name, Length, LastWriteTime
} finally { Pop-Location }
