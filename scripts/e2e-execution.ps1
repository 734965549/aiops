# Execution task E2E (requires PostgreSQL migration 0011 + running API + alert from e2e-alert).
# Usage:
#   .\scripts\e2e-alert.ps1
#   .\scripts\e2e-execution.ps1 -AlertId <alert_id from e2e>

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$AlertId = ""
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
        $params.Body = ($Body | ConvertTo-Json -Depth 10 -Compress)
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

if (-not $AlertId) {
    Write-Host "==> find latest processing alert"
    $list = Invoke-Api -Method GET -Path "/api/alerts?page=1&page_size=5&status=processing" -Headers $auth
    if (-not $list.items -or $list.items.Count -eq 0) {
        throw "no processing alert found; run scripts/e2e-alert.ps1 first or pass -AlertId"
    }
    $AlertId = $list.items[0].id
}
Write-Host ("    alert_id=" + $AlertId)

Write-Host "==> create execution task from alert"
$created = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    source_type = "alert"
    source_id = $AlertId
    operation_type = "restart"
    rollback_plan = @{ description = "E2E rollback note" }
}
Write-Host ("    task_id=" + $created.task_id + " status=" + $created.status)
if ($created.status -ne "pending_confirm") {
    throw "expected pending_confirm for restart, got $($created.status)"
}

Write-Host "==> confirm task"
$confirmed = Invoke-Api -Method POST -Path ("/api/executions/tasks/" + $created.task_id + "/confirm") -Headers $auth -Body @{
    confirm = $true
    confirm_text = "CONFIRM"
}
if ($confirmed.status -ne "pending_execute") {
    throw "expected pending_execute after confirm, got $($confirmed.status)"
}

Write-Host "==> execute task"
$detail = Invoke-Api -Method POST -Path ("/api/executions/tasks/" + $created.task_id + "/execute") -Headers $auth -Body @{}
if ($detail.task.status -ne "success") {
    throw "expected success, got $($detail.task.status)"
}
Write-Host ("    result=" + $detail.task.result_summary)

Write-Host "==> verify alert timeline"
$alertDetail = Invoke-Api -Method GET -Path ("/api/alerts/" + $AlertId) -Headers $auth
$types = @($alertDetail.events | ForEach-Object { $_.event_type })
foreach ($t in @("execution_created", "execution_started", "execution_finished")) {
    if ($types -notcontains $t) {
        throw "alert timeline missing event: $t"
    }
}

Write-Host "==> reject path: create second task and reject with confirm=false"
$rejectTask = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    source_type = "alert"
    source_id = $AlertId
    operation_type = "restart"
    rollback_plan = @{ description = "E2E reject path" }
}
if ($rejectTask.status -ne "pending_confirm") {
    throw "expected pending_confirm for reject-path task, got $($rejectTask.status)"
}
$rejected = Invoke-Api -Method POST -Path ("/api/executions/tasks/" + $rejectTask.task_id + "/confirm") -Headers $auth -Body @{
    confirm = $false
}
if ($rejected.status -ne "cancelled") {
    throw "expected cancelled after confirm=false, got $($rejected.status)"
}
Write-Host ("    rejected task_id=" + $rejectTask.task_id + " status=" + $rejected.status)

Write-Host "==> verify confirm on cancelled task is rejected"
$confirmFailed = $false
try {
    Invoke-Api -Method POST -Path ("/api/executions/tasks/" + $rejectTask.task_id + "/confirm") -Headers $auth -Body @{
        confirm = $true
        confirm_text = "CONFIRM"
    } | Out-Null
}
catch {
    $confirmFailed = $true
}
if (-not $confirmFailed) {
    throw "expected confirm on cancelled task to fail"
}

Write-Host "==> E2E execution passed"
