$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot
$env:GOROOT = Join-Path $PSScriptRoot ".toolchain\go"
$env:GOPATH = Join-Path $PSScriptRoot ".toolchain\gopath"
$env:GOCACHE = Join-Path $PSScriptRoot ".toolchain\gocache"
$env:CGO_ENABLED = "0"
$go = Join-Path $env:GOROOT "bin\go.exe"

Write-Host "Compilando manhua-translator.exe..."
& $go mod tidy
& $go build -ldflags="-s -w" -o "manhua-translator.exe" .
Get-Item "manhua-translator.exe" | Select-Object Name, @{Name="MB";Expression={[math]::Round($_.Length/1MB, 2)}}
