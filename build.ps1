# Builds bin\fastvideo-receiver.exe (Go, no console window). Run media\Build-Media.ps1 first for streamer-media.exe (the same media program as FastVideo Streamer).
$ErrorActionPreference = 'Stop'
$go = 'C:\Fastvideo_dev\work\go-runtime\go\bin\go.exe'
if (-not (Test-Path $go)) { $go = 'go' }
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
Push-Location $PSScriptRoot
try {
    $version = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'VERSION'))).Trim()
    & $go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }
    & $go build -trimpath -buildvcs=false -ldflags "-H windowsgui -s -w -X main.version=$version" -o bin\fastvideo-receiver.exe .
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    Get-Item bin\fastvideo-receiver.exe | Select-Object Name, Length, LastWriteTime
} finally {
    Pop-Location
}
