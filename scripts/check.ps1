[CmdletBinding()]
param([switch]$SkipBrowser)
$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest
$repoRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot ".."))
function Invoke-CheckedCommand {
    param([string]$FilePath, [string[]]$ArgumentList = @())
    & $FilePath @ArgumentList
    if ($LASTEXITCODE -ne 0) { throw "$FilePath failed with exit code $LASTEXITCODE" }
}
$previousGOFLAGS = $env:GOFLAGS
$env:GOFLAGS = "$previousGOFLAGS -buildvcs=false".Trim()
Push-Location -LiteralPath $repoRoot
try {
    Write-Host "==> gofmt (canonical source only)"
    $sourceDirectories = @("app", "web", "tests", "scripts", "sdk", "plugins")
    $goFiles = @(Get-ChildItem -LiteralPath $repoRoot -File -Filter "*.go")
    foreach ($name in $sourceDirectories) {
        $goFiles += @(Get-ChildItem -LiteralPath (Join-Path $repoRoot $name) -Recurse -File -Filter "*.go")
    }
    if ($goFiles.Count -eq 0) { throw "no Go files found" }
    # Relative paths and short batches also work under Windows' argv limit.
    $names = @($goFiles | ForEach-Object { $_.FullName.Substring($repoRoot.Length + 1) })
    for ($offset = 0; $offset -lt $names.Count; $offset += 40) {
        $last = [Math]::Min($offset + 39, $names.Count - 1)
        $unformatted = @(& gofmt -l @($names[$offset..$last]))
        if ($LASTEXITCODE -ne 0) { throw "gofmt failed" }
        if ($unformatted.Count -ne 0) { throw "gofmt check failed: $unformatted" }
    }
    Write-Host "==> go mod tidy -diff"
    Invoke-CheckedCommand "go" @("mod", "tidy", "-diff")
    $packages = @(".", "./app/...", "./web/...", "./tests/...", "./scripts/...", "./sdk/...", "./plugins/...")
    Write-Host "==> go build / vet / test"
    Invoke-CheckedCommand "go" (@("build") + $packages)
    Invoke-CheckedCommand "go" (@("vet") + $packages)
    Invoke-CheckedCommand "go" (@("test") + $packages)
    Write-Host "==> frontend syntax / tests"
    Invoke-CheckedCommand "node" @("scripts/check-frontend.cjs")
    if (!$SkipBrowser) {
        Write-Host "==> browser smoke"
        Invoke-CheckedCommand "node" @("scripts/check-browser.cjs")
    }
    Write-Host "All checks passed."
} finally {
    $env:GOFLAGS = $previousGOFLAGS
    Pop-Location
}
