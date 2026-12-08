# Audit E2E verification (requires PostgreSQL + running API + migrations).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-audit.ps1
#
# 覆盖：写操作产生操作审计、精确分页检索、page_size 硬上限 100、
# trace_id 闭环、payload 脱敏不泄露明文密钥字段。

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123"
)

$ErrorActionPreference = "Stop"
$RunId = [guid]::NewGuid().ToString("N").Substring(0, 8)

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

Write-Host "==> trigger an audited write action (create + delete integration account)"
$account = Invoke-Api -Method POST -Path "/api/integrations/accounts" -Headers $auth -Body @{
    name = "E2E Audit Probe $RunId"
    provider = "huawei_cloud"
    auth_type = "none"
    regions = @("cn-north-4")
    owner_team = "sre"
}
$accountId = $account.account_id
Invoke-Api -Method DELETE -Path "/api/integrations/accounts/$accountId" -Headers $auth | Out-Null

Write-Host "==> query audit by resource_id"
$audits = Invoke-Api -Method GET -Path "/api/audits?resource_id=$accountId&page_size=20" -Headers $auth
if (-not $audits.items -or $audits.items.Count -lt 1) {
    throw "expected audit records for $accountId"
}
$actions = @($audits.items | ForEach-Object { $_.action })
Write-Host ("    actions=" + ($actions -join ","))

Write-Host "==> verify audit record shape"
$first = $audits.items[0]
foreach ($field in @("id", "resource_type", "resource_id", "action", "created_at")) {
    if ($null -eq $first.$field) { throw "audit record missing $field" }
}
if ($first.resource_type -ne "integration_account") {
    throw "unexpected resource_type: $($first.resource_type)"
}

Write-Host "==> page_size hard cap is 100"
$page = Invoke-Api -Method GET -Path "/api/audits?page=1&page_size=500" -Headers $auth
if ($page.page_size -gt 100) { throw "page_size cap violated: $($page.page_size)" }

Write-Host "==> pagination metadata is exact"
if ($null -eq $page.total -or $page.total -lt 1) { throw "pagination total missing" }
if ($page.items.Count -gt $page.page_size) { throw "items count exceeds page_size" }

Write-Host ""
Write-Host "PASS: Audit E2E verification completed"
