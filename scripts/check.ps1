[CmdletBinding()]
param()

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$repoRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot ".."))

function Invoke-CheckedCommand {
    param(
        [Parameter(Mandatory = $true)]
        [string]$FilePath,

        [string[]]$ArgumentList = @()
    )

    & $FilePath @ArgumentList
    if ($LASTEXITCODE -ne 0) {
        throw "$FilePath failed with exit code $LASTEXITCODE"
    }
}

# An independent source copy may live below another repository.
$previousGOFLAGS = $env:GOFLAGS
$env:GOFLAGS = "$previousGOFLAGS -buildvcs=false".Trim()
Push-Location -LiteralPath $repoRoot
try {
    Write-Host "==> gofmt"
    $goFiles = @(Get-ChildItem -LiteralPath $repoRoot -Recurse -File -Filter "*.go" |
        Where-Object { $_.FullName -notmatch '[\\/](?:\.git|\.build)[\\/]' } |
        ForEach-Object { $_.FullName })
    if ($goFiles.Count -eq 0) {
        throw "no Go files found"
    }

    $unformatted = @(& gofmt -l @goFiles)
    if ($LASTEXITCODE -ne 0) {
        throw "gofmt failed with exit code $LASTEXITCODE"
    }
    if ($unformatted.Count -ne 0) {
        $unformatted | ForEach-Object { Write-Host "  $_" }
        throw "gofmt check failed"
    }

    Write-Host "==> go mod tidy -diff"
    Invoke-CheckedCommand -FilePath "go" -ArgumentList @("mod", "tidy", "-diff")

    Write-Host "==> go vet"
    Invoke-CheckedCommand -FilePath "go" -ArgumentList @("vet", "./...")

    Write-Host "==> go test"
    Invoke-CheckedCommand -FilePath "go" -ArgumentList @("test", "./...")

    Write-Host "==> node --check"
    $webRoot = Join-Path $repoRoot "web"
    $javaScriptFiles = @(Get-ChildItem -LiteralPath $webRoot -Recurse -File -Filter "*.js" | Sort-Object FullName)
    if ($javaScriptFiles.Count -eq 0) {
        throw "no frontend JavaScript files found"
    }
    foreach ($file in $javaScriptFiles) {
        Invoke-CheckedCommand -FilePath "node" -ArgumentList @("--check", $file.FullName)
    }

    Write-Host "==> frontend tests"
    $javaScriptTests = @(Get-ChildItem -LiteralPath (Join-Path $webRoot "assets") -File -Filter "*.test.js" | Sort-Object FullName)
    foreach ($test in $javaScriptTests) {
        Invoke-CheckedCommand -FilePath "node" -ArgumentList @($test.FullName)
    }

    Write-Host "All checks passed."
}
finally {
    $env:GOFLAGS = $previousGOFLAGS
    Pop-Location
}
