# Builds bin\fastvideo-receiver.exe (Go, no console window). Run media\Build-Media.ps1 first for streamer-media.exe (the same media program as FastVideo Streamer).
$ErrorActionPreference = 'Stop'
$go = 'C:\Fastvideo_dev\work\go-runtime\go\bin\go.exe'
if (-not (Test-Path $go)) { $go = 'go' }
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
Push-Location $PSScriptRoot
try {
    $version = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'VERSION'))).Trim()
    # Link of our tally server, public with every setup, but never in the source.
    $tally = Join-Path (Split-Path $PSScriptRoot -Parent) 'fastvideo_tally'
    $link = ([IO.File]::ReadAllText((Join-Path $tally 'data\server\link.txt'))).Trim()
    if ($link -notmatch '^fvtally://tally\.fastvideo\.ch:443/\?key=[^&\s]+&fp=[0-9a-f]{64}$') { throw 'fastvideo_tally\data\server\link.txt is not the link of tally.fastvideo.ch' }
    # The protocol of the tally server must be the same as in FastVideo Tally.
    foreach ($f in 'wire\wire.go', 'wire\dial.go', 'usbtally\port_windows.go') {
        if ((Get-FileHash (Join-Path $PSScriptRoot $f)).Hash -ne (Get-FileHash (Join-Path $tally $f)).Hash) { throw "$f is not the same as in fastvideo_tally" }
    }
    & $go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }
    # With bin\*-media.exe built, this also switches tiles in the real media process (TestLiveTiles).
    & $go test -count=1 . ./datalink ./talkback ./wire
    if ($LASTEXITCODE -ne 0) { throw 'go test failed' }
    & $go build -trimpath -buildvcs=false -ldflags "-H windowsgui -s -w -X main.version=$version -X main.builtinLink=$link" -o bin\fastvideo-receiver.exe .
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    # libsrt, loaded by the Go program (srtlib.go); built by third_party\build-srt.cmd
    $srt = Join-Path $PSScriptRoot 'third_party\srt\bin\srt.dll'
    if (-not (Test-Path $srt)) { throw 'third_party\srt\bin\srt.dll missing: run third_party\build-srt.cmd' }
    Copy-Item $srt bin -Force
    # Opus for the talkback (talkback\opus_windows.go)
    Copy-Item (Join-Path $PSScriptRoot 'third_party\opus\libopus-0.dll') bin -Force
    Get-Item bin\fastvideo-receiver.exe | Select-Object Name, Length, LastWriteTime
} finally {
    Pop-Location
}
