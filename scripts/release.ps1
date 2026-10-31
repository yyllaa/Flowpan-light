[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [string]$Version,

    [Parameter(Position = 1)]
    [string]$OutputPath,

    [ValidateSet("auto", "docker", "local")]
    [string]$BuildMode = "auto"
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$repoRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot ".."))
$callerRoot = (Get-Location).ProviderPath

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

function Invoke-CapturedCommand {
    param(
        [Parameter(Mandatory = $true)]
        [string]$FilePath,

        [string[]]$ArgumentList = @()
    )

    $output = @(& $FilePath @ArgumentList)
    if ($LASTEXITCODE -ne 0) {
        throw "$FilePath failed with exit code $LASTEXITCODE"
    }
    return ($output -join "`n").Trim()
}

function Test-DockerDaemonAvailable {
    try {
        & docker version --format "{{.Server.Version}}" 2>$null | Out-Null
        return $LASTEXITCODE -eq 0
    }
    catch {
        return $false
    }
}

function Invoke-DockerReleaseBuild {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Version,

        [Parameter(Mandatory = $true)]
        [string]$Commit,

        [Parameter(Mandatory = $true)]
        [string]$BuildTime
    )

    Write-Host "==> docker build"
    Invoke-CheckedCommand -FilePath "docker" -ArgumentList @(
        "build",
        "--platform", $platform,
        "--build-arg", "FLOWPAN_VERSION=$Version",
        "--build-arg", "FLOWPAN_COMMIT=$Commit",
        "--build-arg", "FLOWPAN_BUILD_TIME=$BuildTime",
        "--tag", $imageTag,
        "."
    )

    Write-Host "==> export Linux binary"
    [System.IO.Directory]::CreateDirectory($buildDirectory) | Out-Null
    $script:containerID = Invoke-CapturedCommand -FilePath "docker" -ArgumentList @("create", $imageTag)
    if ([string]::IsNullOrWhiteSpace($script:containerID)) {
        throw "docker create returned an empty container ID"
    }
    Invoke-CheckedCommand -FilePath "docker" -ArgumentList @(
        "cp",
        "${script:containerID}:/usr/local/bin/flowpan",
        $binaryPath
    )
    Invoke-CheckedCommand -FilePath "docker" -ArgumentList @("rm", $script:containerID)
    $script:containerID = ""
}

function Invoke-LocalLinuxReleaseBuild {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Version,

        [Parameter(Mandatory = $true)]
        [string]$Commit,

        [Parameter(Mandatory = $true)]
        [string]$BuildTime
    )

    if ($null -eq (Get-Command "zig" -ErrorAction SilentlyContinue)) {
        throw "Docker daemon is unavailable and zig was not found; install/start Docker or install zig for local CGO cross-builds"
    }

    Write-Host "==> local Linux build (zig cc)"
    [System.IO.Directory]::CreateDirectory($buildDirectory) | Out-Null
    $previous = @{
        GOOS        = $env:GOOS
        GOARCH      = $env:GOARCH
        CGO_ENABLED = $env:CGO_ENABLED
        CC          = $env:CC
    }
    try {
        $env:GOOS = "linux"
        $env:GOARCH = "amd64"
        $env:CGO_ENABLED = "1"
        $env:CC = "zig cc -target x86_64-linux-musl"
        Invoke-CheckedCommand -FilePath "go" -ArgumentList @(
            "build",
            "-ldflags", "-s -w -X flowpan/app/version.Version=$Version -X flowpan/app/version.Commit=$Commit -X flowpan/app/version.BuildTime=$BuildTime",
            "-o", $binaryPath,
            "."
        )
    }
    finally {
        foreach ($name in $previous.Keys) {
            if ($null -eq $previous[$name]) {
                Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue
            }
            else {
                Set-Item -LiteralPath "Env:$name" -Value $previous[$name]
            }
        }
    }
}

$Version = $Version.Trim()
if ($Version -notmatch "^[0-9A-Za-z][0-9A-Za-z._-]{0,127}$") {
    throw "version must contain only letters, digits, dot, underscore, and hyphen"
}

if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    $OutputPath = Join-Path $repoRoot "flowpan-core-update-$Version.zip"
}
elseif (![System.IO.Path]::IsPathRooted($OutputPath)) {
    $OutputPath = Join-Path $callerRoot $OutputPath
}
$OutputPath = [System.IO.Path]::GetFullPath($OutputPath)
if ([System.IO.Path]::GetExtension($OutputPath) -ne ".zip") {
    throw "output path must end in .zip"
}

$outputDirectory = Split-Path -Parent $OutputPath
$checksumPath = "$OutputPath.sha256"
$artifactName = [System.IO.Path]::GetFileName($OutputPath)
$temporaryOutputPath = Join-Path $outputDirectory ".$artifactName.$PID.tmp.zip"
$temporaryChecksumPath = "$temporaryOutputPath.sha256"
$buildDirectory = Join-Path $repoRoot ".build"
$binaryPath = Join-Path $buildDirectory "flowpan"
$imageTag = "flowpan-light-core:release-local"
$platform = "linux/amd64"
$containerID = ""

$previousGOFLAGS = $env:GOFLAGS
$env:GOFLAGS = "$previousGOFLAGS -buildvcs=false".Trim()
Push-Location -LiteralPath $repoRoot
try {
    Write-Host "==> checks"
    & (Join-Path $PSScriptRoot "check.ps1")

    $commit = "core-local"
    $epochText = $env:SOURCE_DATE_EPOCH
    if (Test-Path -LiteralPath (Join-Path $repoRoot ".git")) {
        $commit = Invoke-CapturedCommand -FilePath "git" -ArgumentList @("rev-parse", "HEAD")
        $worktreeStatus = Invoke-CapturedCommand -FilePath "git" -ArgumentList @("status", "--porcelain")
        if (![string]::IsNullOrWhiteSpace($worktreeStatus)) { $commit = "$commit-dirty" }
        if ([string]::IsNullOrWhiteSpace($epochText)) {
            $epochText = Invoke-CapturedCommand -FilePath "git" -ArgumentList @("show", "-s", "--format=%ct", "HEAD")
        }
    }
    if ([string]::IsNullOrWhiteSpace($epochText)) {
        $epochText = [System.DateTimeOffset]::UtcNow.ToUnixTimeSeconds().ToString()
    }
    [long]$epoch = 0
    if (![long]::TryParse($epochText, [ref]$epoch) -or $epoch -lt 0) {
        throw "SOURCE_DATE_EPOCH must be a non-negative integer"
    }
    $buildTime = [System.DateTimeOffset]::FromUnixTimeSeconds($epoch).UtcDateTime.ToString(
        "yyyy-MM-ddTHH:mm:ssZ",
        [System.Globalization.CultureInfo]::InvariantCulture
    )

    if ($BuildMode -eq "local") {
        Invoke-LocalLinuxReleaseBuild -Version $Version -Commit $commit -BuildTime $buildTime
    }
    elseif ($BuildMode -eq "docker" -or (Test-DockerDaemonAvailable)) {
        Invoke-DockerReleaseBuild -Version $Version -Commit $commit -BuildTime $buildTime
    }
    else {
        Write-Host "==> docker daemon unavailable; falling back to local Linux build"
        Invoke-LocalLinuxReleaseBuild -Version $Version -Commit $commit -BuildTime $buildTime
    }

    Write-Host "==> package update"
    [System.IO.Directory]::CreateDirectory($outputDirectory) | Out-Null
    Remove-Item -LiteralPath $temporaryOutputPath, $temporaryChecksumPath -Force -ErrorAction SilentlyContinue
    Invoke-CheckedCommand -FilePath "go" -ArgumentList @(
        "run",
        "./scripts/pack_update.go",
        $Version,
        $temporaryOutputPath
    )

    $hash = (Get-FileHash -LiteralPath $temporaryOutputPath -Algorithm SHA256).Hash.ToLowerInvariant()
    $checksumLine = "$hash  $artifactName`n"
    [System.IO.File]::WriteAllText(
        $temporaryChecksumPath,
        $checksumLine,
        [System.Text.UTF8Encoding]::new($false)
    )
    Move-Item -LiteralPath $temporaryOutputPath -Destination $OutputPath -Force
    try {
        Move-Item -LiteralPath $temporaryChecksumPath -Destination $checksumPath -Force
    }
    catch {
        Remove-Item -LiteralPath $checksumPath -Force -ErrorAction SilentlyContinue
        throw
    }

    Write-Host "Package:  $OutputPath"
    Write-Host "SHA256:  $hash"
    Write-Host "Checksum: $checksumPath"
}
finally {
    if (![string]::IsNullOrWhiteSpace($containerID)) {
        & docker rm -f $containerID 2>$null | Out-Null
    }
    Remove-Item -LiteralPath $temporaryOutputPath, $temporaryChecksumPath -Force -ErrorAction SilentlyContinue
    $env:GOFLAGS = $previousGOFLAGS
    Pop-Location
}
