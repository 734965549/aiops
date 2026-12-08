# Dashboard E2E verification (requires PostgreSQL + running API + migrations).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-dashboard.ps1
#
# 覆盖：聚合摘要形状与 degraded 数组语义（W4a）——degraded 必须是数组且元素
# 属于已知区块集合；计数恒为非负整数。降级注入依赖后端故障场景，脚本只验证
# 契约形状，不伪造降级。

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123"
)

$ErrorActionPreference = "Stop"

function Invoke-Api {
    param(
        [string]$Method,
        [string]$Path,
        [hashtable]$Headers = @{},
        $Body = $null
    )
    $uri = "$($ApiBase.TrimEnd('/'))$Path"
    $params = @{
        Uri = $uri
        Method = $Method
        Headers = $Headers
        UseBasicParsing = $true
    }
    if ($null -ne $Body) {
        $params.ContentType = "application/json"
        $params.Body = ($Body | ConvertTo-Json -Depth 12 -Compress)
    }
    # 批次 X9：CSRF 双提交经 WebSession 携带——PS 5.1 的 Invoke-WebRequest 底层 HttpWebRequest
    # 静默丢弃受限 Cookie 头，X8 的 Headers[Cookie] 方案在 5.1 无效（活体验收实测，pwsh7 可用）。
    # 令牌无服务端状态：自助铸造一致对，cookie 以 System.Net.Cookie 进会话容器（按请求 URI 宿主关联）。
    if (@('POST','PUT','PATCH','DELETE') -contains $Method) {
        if ($null -eq $script:E2EWebSession) {
            $script:E2EWebSession = New-Object Microsoft.PowerShell.Commands.WebRequestSession
            $script:E2ECsrfToken = [guid]::NewGuid().ToString('N')
            $cookieAuthority = ([uri]$params.Uri).GetLeftPart([System.UriPartial]::Authority)
            $csrfCookieJar = New-Object System.Net.CookieCollection
            [void]$csrfCookieJar.Add((New-Object System.Net.Cookie('aiops_csrf', $script:E2ECsrfToken)))
            $script:E2EWebSession.Cookies.Add([uri]$cookieAuthority, $csrfCookieJar)
        }
        $params.Headers['X-CSRF-Token'] = $script:E2ECsrfToken
        $params.WebSession = $script:E2EWebSession
    }
    $resp = Invoke-WebRequest @params
    $json = $resp.Content | ConvertFrom-Json
    if ($json.code -ne "OK") {
        throw "API $Method $Path failed: $($json.code) $($json.message)"
    }
    return $json.data
}

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

Write-Host "==> GET /api/dashboard/summary shape"
$summary = Invoke-Api -Method GET -Path "/api/dashboard/summary" -Headers $auth

foreach ($field in @("alerts", "executions", "assets", "runbooks")) {
    if ($null -eq $summary.$field) { throw "summary missing block: $field" }
}
foreach ($field in @("active_total", "p0", "p1")) {
    if ($null -eq $summary.alerts.$field) { throw "summary.alerts missing $field" }
    if ($summary.alerts.$field -lt 0) { throw "alerts.$field must be non-negative" }
}
if ($null -eq $summary.executions.pending_confirm) { throw "executions missing pending_confirm" }
if ($null -eq $summary.assets.resources -or $null -eq $summary.assets.applications) {
    throw "assets missing resources/applications"
}

Write-Host "==> degraded array semantics (W4a)"
# degraded 必须存在且为数组；元素只允许已知区块名。
if ($null -eq $summary.degraded) { throw "summary missing degraded array" }
$known = @("alerts", "executions", "assets", "runbooks")
foreach ($block in @($summary.degraded)) {
    if ($block -notin $known) { throw "unknown degraded block: $block" }
}
Write-Host ("    degraded=" + (@($summary.degraded) -join ",") + " (empty means fully available)")

Write-Host "==> processing_alerts shape"
foreach ($alert in @($summary.processing_alerts)) {
    if (-not $alert.id -or -not $alert.name) { throw "processing_alerts item missing id/name" }
}

Write-Host ""
Write-Host "PASS: Dashboard E2E verification completed"
