# Ticket E2E verification (requires PostgreSQL + running API + migrations through 0081).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-ticket.ps1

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

function Invoke-ApiExpectError {
    param(
        [string]$Method,
        [string]$Path,
        [hashtable]$Headers = @{},
        $Body = $null,
        [int]$ExpectedStatus = 400
    )
    $uri = "$($ApiBase.TrimEnd('/'))$Path"
    $params = @{
        Uri = $uri
        Method = $Method
        Headers = $Headers
        UseBasicParsing = $true
        SkipHttpErrorCheck = $true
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
    if ([int]$resp.StatusCode -ne $ExpectedStatus) {
        throw "expected HTTP $ExpectedStatus for $Method $Path, got $([int]$resp.StatusCode)"
    }
    return $resp
}

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

Write-Host "==> create ticket with defaults"
$ticket = Invoke-Api -Method POST -Path "/api/tickets" -Headers $auth -Body @{
    title = "E2E 数据库连接池耗尽跟进"
    description = "支付库连接数打满，需要跟进扩容与连接回收"
    category = "alert"
    priority = "high"
}
$ticketId = $ticket.ticket_id
if (-not $ticketId) { throw "create response missing ticket_id" }
if ($ticket.status -ne "open" -or $ticket.category -ne "alert" -or $ticket.priority -ne "high") {
    throw "unexpected initial state: $($ticket.status)/$($ticket.category)/$($ticket.priority)"
}
Write-Host ("    ticket_id=" + $ticketId + " status=" + $ticket.status)

Write-Host "==> creator auto-becomes participant"
$detail = Invoke-Api -Method GET -Path ("/api/tickets/" + $ticketId) -Headers $auth
$creatorFound = $false
foreach ($p in $detail.participants) {
    if ($p.role -eq "participant") { $creatorFound = $true }
}
if (-not $creatorFound) { throw "creator must auto-become participant" }

Write-Host "==> open -> resolved directly is rejected (412)"
Invoke-ApiExpectError -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "resolved" } -ExpectedStatus 412 | Out-Null

Write-Host "==> open -> in_progress -> resolved lifecycle"
$t = Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "in_progress" }
if ($t.status -ne "in_progress") { throw "expected in_progress" }
$t = Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "resolved" }
if ($t.status -ne "resolved" -or -not $t.resolved_at) { throw "expected resolved with timestamp" }

Write-Host "==> reject reopen clears resolved_at"
$t = Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "in_progress" }
if ($t.status -ne "in_progress" -or $null -ne $t.resolved_at) { throw "reopen must clear resolved_at" }

Write-Host "==> assign creates assignee participant"
$t = Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/assign") -Headers $auth -Body @{
    assignee_id = "e2e-assignee-1"
    assignee_name = "值班同学"
}
if ($t.assignee_id -ne "e2e-assignee-1") { throw "assignee mismatch" }

Write-Host "==> comment and link lifecycle"
Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/comments") -Headers $auth -Body @{
    content = "已定位为连接池配置过小，扩容申请中"
} | Out-Null
Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/links") -Headers $auth -Body @{
    object_type = "alert"
    object_id = "e2e-alert-1"
} | Out-Null
# idempotent duplicate link must not error
Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/links") -Headers $auth -Body @{
    object_type = "alert"
    object_id = "e2e-alert-1"
} | Out-Null
# invalid object type rejected
Invoke-ApiExpectError -Method POST -Path ("/api/tickets/" + $ticketId + "/links") -Headers $auth -Body @{
    object_type = "pod"
    object_id = "x"
} -ExpectedStatus 400 | Out-Null

$detail = Invoke-Api -Method GET -Path ("/api/tickets/" + $ticketId) -Headers $auth
if ($detail.comments.Count -ne 1) { throw "expected 1 comment, got $($detail.comments.Count)" }
if ($detail.links.Count -ne 1) { throw "expected 1 link (dedup), got $($detail.links.Count)" }
if ($detail.links[0].object_type -ne "alert") { throw "link type mismatch" }
Write-Host ("    comments=" + $detail.comments.Count + " links=" + $detail.links.Count)

Write-Host "==> list filters and mine=true"
$list = Invoke-Api -Method GET -Path "/api/tickets?status=in_progress&category=alert&mine=true" -Headers $auth
$found = $false
foreach ($item in $list.items) {
    if ($item.ticket_id -eq $ticketId) { $found = $true }
}
if (-not $found) { throw "mine+status filter must include the ticket" }
$kw = Invoke-Api -Method GET -Path "/api/tickets?keyword=%E8%BF%9E%E6%8E%A5%E6%B1%A0" -Headers $auth
$kwFound = $false
foreach ($item in $kw.items) {
    if ($item.ticket_id -eq $ticketId) { $kwFound = $true }
}
if (-not $kwFound) { throw "keyword search must hit title" }

Write-Host "==> closed is terminal: update/transition rejected (412)"
Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "resolved" } | Out-Null
Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "closed" } | Out-Null
Invoke-ApiExpectError -Method PUT -Path ("/api/tickets/" + $ticketId) -Headers $auth -Body @{
    title = "should not apply"
} -ExpectedStatus 412 | Out-Null
Invoke-ApiExpectError -Method POST -Path ("/api/tickets/" + $ticketId + "/transition") -Headers $auth -Body @{ status = "open" } -ExpectedStatus 412 | Out-Null

Write-Host "==> closed ticket still accepts comment (postmortem record)"
Invoke-Api -Method POST -Path ("/api/tickets/" + $ticketId + "/comments") -Headers $auth -Body @{
    content = "复盘：连接池上限从 50 提到 200，增补监控告警"
} | Out-Null
$detail = Invoke-Api -Method GET -Path ("/api/tickets/" + $ticketId) -Headers $auth
if ($detail.comments.Count -ne 2) { throw "expected 2 comments after postmortem, got $($detail.comments.Count)" }

Write-Host "==> unauthenticated request rejected (401)"
Invoke-ApiExpectError -Method GET -Path "/api/tickets" -ExpectedStatus 401 | Out-Null

Write-Host ""
Write-Host "e2e-ticket PASS"
