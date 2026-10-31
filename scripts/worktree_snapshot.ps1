[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [string]$OutputPath
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$repoRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot ".."))
$timestamp = [System.DateTimeOffset]::Now.ToString("yyyyMMdd-HHmmss")

if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    $OutputPath = Join-Path $repoRoot ".build\worktree-snapshot-$timestamp.json"
}
elseif (![System.IO.Path]::IsPathRooted($OutputPath)) {
    $OutputPath = Join-Path (Get-Location).ProviderPath $OutputPath
}
$OutputPath = [System.IO.Path]::GetFullPath($OutputPath)

function Invoke-GitLines {
    param(
        [Parameter(Mandatory = $true)]
        [string[]]$ArgumentList
    )

    $output = @(& git -c "core.quotePath=false" @ArgumentList)
    if ($LASTEXITCODE -ne 0) {
        throw "git $($ArgumentList -join ' ') failed with exit code $LASTEXITCODE"
    }
    return $output
}

function Convert-StatusPath {
    param(
        [Parameter(Mandatory = $true)]
        [string]$RawPath
    )

    $path = $RawPath.Trim()
    $arrow = " -> "
    $index = $path.LastIndexOf($arrow)
    if ($index -ge 0) {
        $path = $path.Substring($index + $arrow.Length)
    }
    return $path
}

Push-Location -LiteralPath $repoRoot
try {
    $head = (& git rev-parse HEAD).Trim()
    if ($LASTEXITCODE -ne 0) {
        throw "git rev-parse failed with exit code $LASTEXITCODE"
    }
    $branch = (& git branch --show-current).Trim()
    if ($LASTEXITCODE -ne 0) {
        throw "git branch failed with exit code $LASTEXITCODE"
    }

    $statusLines = Invoke-GitLines -ArgumentList @("status", "--short")
    $items = foreach ($line in $statusLines) {
        if ([string]::IsNullOrWhiteSpace($line)) {
            continue
        }
        $status = if ($line.Length -ge 2) { $line.Substring(0, 2) } else { $line }
        $rawPath = if ($line.Length -gt 3) { $line.Substring(3) } else { "" }
        $path = Convert-StatusPath -RawPath $rawPath
        $fullPath = Join-Path $repoRoot $path
        $exists = Test-Path -LiteralPath $fullPath -PathType Leaf
        $hash = $null
        $length = $null
        if ($exists) {
            $file = Get-Item -LiteralPath $fullPath
            $length = $file.Length
            $hash = (Get-FileHash -LiteralPath $fullPath -Algorithm SHA256).Hash.ToLowerInvariant()
        }
        [pscustomobject]@{
            status = $status
            path   = $path
            exists = $exists
            bytes  = $length
            sha256 = $hash
        }
    }

    $payload = [pscustomobject]@{
        generated_at = [System.DateTimeOffset]::Now.ToString("o")
        repository   = $repoRoot
        head         = $head
        branch       = $branch
        summary      = [pscustomobject]@{
            changed = @($items | Where-Object { $_.status -ne "??" }).Count
            untracked = @($items | Where-Object { $_.status -eq "??" }).Count
            total = $items.Count
        }
        items        = @($items)
    }

    [System.IO.Directory]::CreateDirectory((Split-Path -Parent $OutputPath)) | Out-Null
    [System.IO.File]::WriteAllText(
        $OutputPath,
        (($payload | ConvertTo-Json -Depth 5) + "`n"),
        [System.Text.UTF8Encoding]::new($false)
    )
    Write-Host "Snapshot: $OutputPath"
}
finally {
    Pop-Location
}
