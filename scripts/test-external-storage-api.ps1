param(
    [string]$BaseUrl = "http://192.168.9.16:8088",
    [string]$Username = "admin",
    [Parameter(Mandatory = $true)]
    [string]$Password,
    [string]$Token = ("codex-ext-" + [Guid]::NewGuid().ToString("N")),
    [string[]]$Drivers = @("auto", "cookie")
)

$ErrorActionPreference = "Stop"

function Convert-ToJsonBody($Value) {
    return ($Value | ConvertTo-Json -Depth 30 -Compress)
}

function Copy-Properties($Object) {
    $copy = [ordered]@{}
    foreach ($property in $Object.PSObject.Properties) {
        $copy[$property.Name] = $property.Value
    }
    return $copy
}

function Invoke-FlowpanJson($Method, $Path, $Body, $Session, $Headers) {
    $request = @{
        Method      = $Method
        Uri         = ($BaseUrl.TrimEnd("/") + $Path)
        ContentType = "application/json; charset=utf-8"
    }
    if ($Session) {
        $request.WebSession = $Session
    }
    if ($Headers) {
        $request.Headers = $Headers
    }
    if ($null -ne $Body) {
        $request.Body = Convert-ToJsonBody $Body
    }
    return Invoke-RestMethod @request
}

$session = New-Object Microsoft.PowerShell.Commands.WebRequestSession
$originalBasic = $null
$configLoaded = $false

try {
    $login = Invoke-FlowpanJson "Post" "/api/auth/login" @{
        username = $Username
        password = $Password
        remember = $false
    } $session $null
    if ($login.code -ne 200) {
        throw "登录失败: $($login.msg)"
    }

    $config = Invoke-FlowpanJson "Get" "/api/config/core" $null $session $null
    if ($config.code -ne 200) {
        throw "读取配置失败: $($config.msg)"
    }
    $originalBasic = Copy-Properties $config.data.basic
    $configLoaded = $true

    $patchedBasic = Copy-Properties $config.data.basic
    $patchedBasic["EXTERNAL_API_ENABLED"] = $true
    $patchedBasic["EXTERNAL_API_TOKEN"] = $Token
    $patchedBasic["EXTERNAL_API_SCOPES"] = "read"

    $save = Invoke-FlowpanJson "Post" "/api/config/core" @{ basic = $patchedBasic } $session $null
    if ($save.code -ne 200) {
        throw "启用外部 API 失败: $($save.msg)"
    }

    $headers = @{ Authorization = "Bearer $Token" }
    $results = @()

    foreach ($driver in $Drivers) {
        $usage = Invoke-FlowpanJson "Post" "/api/v1/storage/115/$driver/usage" @{} $null $headers
        if ($usage.code -ne 200) {
            throw "$driver usage 测试失败: $($usage.msg)"
        }

        $list = Invoke-FlowpanJson "Post" "/api/v1/storage/115/$driver/dir/list-page" @{
            cid      = 0
            offset   = 0
            limit    = 5
            show_dir = $true
        } $null $headers
        if ($list.code -ne 200) {
            throw "$driver dir/list-page 测试失败: $($list.msg)"
        }

        $itemCount = 0
        if ($null -ne $list.data.result.items) {
            $itemCount = @($list.data.result.items).Count
        }

        $results += [pscustomobject]@{
            requestedDriver = $driver
            usageDriver     = $usage.data.driver
            listDriver      = $list.data.driver
            listTotal       = $list.data.result.total
            listItems       = $itemCount
        }
    }

    [pscustomobject]@{
        ok      = $true
        results = $results
    } | ConvertTo-Json -Depth 10
}
finally {
    if ($configLoaded -and $null -ne $originalBasic) {
        try {
            $restore = Invoke-FlowpanJson "Post" "/api/config/core" @{ basic = $originalBasic } $session $null
            if ($restore.code -ne 200) {
                Write-Warning ("恢复外部 API 配置失败: " + $restore.msg)
            }
        }
        catch {
            Write-Warning ("恢复外部 API 配置异常: " + $_.Exception.Message)
        }
    }
}
