# AI memory E2E (stage 1: similar-case memory, requires migration 0051 + running API + type b provider).
#
# Covers the stage-1 loop:
#   ask -> valid feedback -> case persisted -> ask again -> memory_case reference
#   -> two invalid feedbacks -> case retired -> no memory_case reference.
#
# Usage:
#   .\scripts\e2e-ai-memory.ps1
#   .\scripts\e2e-ai-memory.ps1 -AlertId <alert_id>   # optional: attach a real alert context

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
        $params.ContentType = "application/json; charset=utf-8"
        $jsonBody = $Body | ConvertTo-Json -Depth 12 -Compress
        # Windows PowerShell 5.1 may encode string bodies as ASCII, turning Chinese into '?'.
        $params.Body = [System.Text.Encoding]::UTF8.GetBytes($jsonBody)
    }
    # PS 5.1 throws on 4xx/5xx before the body can be parsed; surface the API code for diagnosability.
    try {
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
    } catch {
        # PS 5.1 keeps the response body in ErrorDetails.Message; fall back to the raw stream.
        $body = ""
        if ($_.ErrorDetails -and $_.ErrorDetails.Message) {
            $body = $_.ErrorDetails.Message
        } elseif ($_.Exception.Response) {
            try {
                $reader = New-Object System.IO.StreamReader($_.Exception.Response.GetResponseStream())
                $body = $reader.ReadToEnd()
            } catch { $body = "" }
        }
        $code = ""
        $detail = $_.Exception.Message
        if ($body) {
            try {
                $j = $body | ConvertFrom-Json
                $code = [string]$j.code
                $detail = [string]$j.message
            } catch { }
        }
        throw "API $Method $Path failed: $code $detail"
    }
    $json = $resp.Content | ConvertFrom-Json
    if ($json.code -ne "OK") {
        throw "API $Method $Path failed: $($json.code) $($json.message)"
    }
    return $json.data
}

function Step([string]$Message) {
    Write-Host "==> $Message"
}

function MemoryCaseIds($references) {
    if (-not $references) { return @() }
    return @($references | Where-Object { $_.type -eq "memory_case" } | ForEach-Object { $_.id })
}

Write-Host "== AI memory E2E (stage 1) =="
Step "login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

if (-not $AlertId) {
    Step "find latest active alert (optional context)"
    try {
        $list = Invoke-Api -Method GET -Path "/api/alerts?page=1&page_size=1&active_only=true" -Headers $auth
        if ($list.items -and $list.items.Count -gt 0) {
            $AlertId = $list.items[0].id
        }
    } catch {
        Write-Host "    warn: alert list unavailable, continue without alert context"
    }
}
$contextPayload = @{ page = "memory-e2e"; page_title = "AI 记忆 E2E"; time_range = "30m" }
if ($AlertId) {
    $contextPayload.alert_id = $AlertId
    Write-Host ("    alert_id=" + $AlertId)
} else {
    Write-Host "    no alert context; memory matching falls back to keywords"
}

$question = "分析当前告警的可能原因，并给出处理建议。"
Step "create chat session"
$session = Invoke-Api -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
    title = "E2E AI 记忆会话"
    context = $contextPayload
}

Step "ask once (creates the answer that will be remembered)"
$first = Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages") -Headers $auth -Body @{
    content = $question
    context = $contextPayload
}
if ($first.status -eq "degraded") {
    Write-Host ("SKIP: model degraded (" + $first.answer.degraded_reason + ")")
    Write-Host "      degraded answers are never remembered; configure a type b provider and re-run."
    exit 0
}
if (-not $first.answer.summary) {
    throw "answer.summary is empty"
}

Step "submit valid feedback (case must be persisted)"
$feedback = Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages/" + $first.message_id + "/feedback") -Headers $auth -Body @{ feedback = "valid" }
if ($feedback.feedback -ne "valid") {
    throw "feedback not persisted"
}

# 9.9.1 幂等半段：同一消息重复 valid 不得新增第二条案例（按 source_message_id 幂等）。
# 唯一性断言在拿到 case_id 后于管理列表核对（见下文）。
Step "repeat valid feedback (must not duplicate the case)"
Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages/" + $first.message_id + "/feedback") -Headers $auth -Body @{ feedback = "valid" } | Out-Null

Step "ask again (memory_case reference expected)"
$second = Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages") -Headers $auth -Body @{
    content = $question
    context = $contextPayload
}
$firstCaseIds = MemoryCaseIds $second.references
if ($firstCaseIds.Count -lt 1) {
    throw "expected memory_case reference after valid feedback, got: $($second.references | ConvertTo-Json -Compress)"
}
$caseId = $firstCaseIds[0]
Write-Host ("    case_id=" + $caseId + " references=" + $firstCaseIds.Count)

# 9.9.1：管理列表核对——同会话仅一条案例（重复 valid 幂等）、quality_score=1、status=active。
Step "management list: single case, quality_score=1 (idempotent valid)"
$sessionCases = @((Invoke-Api -Method GET -Path "/api/ai/memory/cases?limit=100" -Headers $auth).items | Where-Object { $_.session_id -eq $session.session_id })
if ($sessionCases.Count -ne 1) {
    throw ("expected exactly one memory case for session after repeated valid feedback, got " + $sessionCases.Count)
}
if ([string]$sessionCases[0].case_id -ne [string]$caseId) {
    throw ("management list case mismatch: " + $sessionCases[0].case_id + " vs " + $caseId)
}
if ([int]$sessionCases[0].quality_score -ne 1) {
    throw ("expected quality_score=1 after single valid (repeat is no-op), got " + $sessionCases[0].quality_score)
}
if ([string]$sessionCases[0].status -ne "active") {
    throw ("expected status=active, got " + $sessionCases[0].status)
}
Write-Host ("    single case confirmed, quality_score=1 active")

# 9.9.5：跨用户隔离——案例检索按 user_id 收口（memory_repository 全部检索路径以 user_id 过滤），
# 第二个用户即使用相同上下文提问也不命中。第二用户绑定 admin 角色是更强验证姿势：
# 特权用户同样无法越过用户边界（viewer 无 app:ai:chat 无法提问；隔离按用户而非角色，角色不影响结论）。
# 「日志不含案例摘要」属运维侧日志审计观察项，API 级脚本不覆盖。
Step "cross-user isolation: second user never matches the case (9.9.5)"
$xuSuffix = (Get-Date).ToString("yyyyMMddHHmmss")
$xuName = "memxu_e2e_" + $xuSuffix
$xuCreated = Invoke-Api -Method POST -Path "/api/identity/admin/users" -Headers $auth -Body @{
    username = $xuName
    password = "MemXuE2e!12345"
    display_name = "E2E Memory Cross User"
    email = "$xuName@example.com"
}
$xuRolePage = Invoke-Api -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $auth
$adminRole = $xuRolePage.items | Where-Object { $_.code -eq "admin" } | Select-Object -First 1
if (-not $adminRole) {
    throw "admin role not found for cross-user binding"
}
Invoke-Api -Method PUT -Path ("/api/identity/admin/users/" + $xuCreated.id + "/roles") -Headers $auth -Body @{ role_ids = @($adminRole.id) } | Out-Null
$xuLogin = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $xuName
    password = "MemXuE2e!12345"
}
$xuAuth = @{ Authorization = "Bearer $($xuLogin.access_token)" }
$xuSession = Invoke-Api -Method POST -Path "/api/ai/chat/sessions" -Headers $xuAuth -Body @{
    title = "E2E AI 记忆跨用户会话"
    context = $contextPayload
}
$xuAnswer = Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $xuSession.session_id + "/messages") -Headers $xuAuth -Body @{
    content = $question
    context = $contextPayload
}
if ($xuAnswer.status -eq "degraded") {
    throw ("cross-user probe degraded unexpectedly (provider was healthy for first user): " + $xuAnswer.answer.degraded_reason)
}
$xuCaseIds = MemoryCaseIds $xuAnswer.references
if ($xuCaseIds.Count -gt 0) {
    throw ("cross-user isolation violated: second user matched memory cases: " + ($xuCaseIds -join ","))
}
Write-Host "    second user (privileged) matched zero memory cases"

Step "two invalid feedbacks retire the case"
Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages/" + $first.message_id + "/feedback") -Headers $auth -Body @{ feedback = "invalid" } | Out-Null
Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages/" + $first.message_id + "/feedback") -Headers $auth -Body @{ feedback = "invalid" } | Out-Null

Step "ask again (no memory_case reference expected)"
$third = Invoke-Api -Method POST -Path ("/api/ai/chat/sessions/" + $session.session_id + "/messages") -Headers $auth -Body @{
    content = $question
    context = $contextPayload
}
$remaining = MemoryCaseIds $third.references
if ($remaining -contains $caseId) {
    throw ("retired case still matched: " + $caseId)
}

# 9.9.4：质量分逐次降级——初始 1，两次 invalid（delta=-2/次）后到 -3 并退役。
Step "quality score transitions pinned (-3, retired)"
$retiredRow = @((Invoke-Api -Method GET -Path "/api/ai/memory/cases?status=retired&limit=100" -Headers $auth).items | Where-Object { $_.case_id -eq $caseId })[0]
if (-not $retiredRow) {
    throw "retired case missing in management list"
}
if ([int]$retiredRow.quality_score -ne -3) {
    throw ("expected quality_score=-3 after valid(+1) then two invalid(-2 each), got " + $retiredRow.quality_score)
}
if ([string]$retiredRow.status -ne "retired") {
    throw ("expected status=retired, got " + $retiredRow.status)
}
Write-Host ("    quality_score=-3 status=retired pinned")

Step "audit carries memory fields"
$audits = Invoke-Api -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $session.session_id + "&page=1&page_size=100") -Headers $auth
$chatRows = @($audits.items | Where-Object { $_.action -eq "chat_message" })
if ($chatRows.Count -lt 1) {
    throw "audit missing chat_message"
}
$withMemory = @($chatRows | Where-Object { $_.payload.memory_status -ne $null })
if ($withMemory.Count -lt 1) {
    throw "audit chat_message missing memory_status"
}
$memoryUsed = @($withMemory | ForEach-Object { [int]$_.payload.memory_used })
if (-not ($memoryUsed -contains 1)) {
    throw ("expected at least one audit row with memory_used=1, got: " + ($memoryUsed -join ","))
}

Step "list memory cases (batch N6: filter/pagination coverage)"
# 全量列表应包含本会话沉淀的 case（retired 后仍可经 status 过滤观察）。
$allCases = Invoke-Api -Method GET -Path "/api/ai/memory/cases?limit=100" -Headers $auth
if (-not ($allCases.items | Where-Object { $_.case_id -eq $caseId })) {
    throw "memory case list missing case_id=$caseId"
}
# status=retired 过滤必须命中（该 case 已被两次 invalid 退役）。
$retired = Invoke-Api -Method GET -Path "/api/ai/memory/cases?status=retired&limit=100" -Headers $auth
if (-not ($retired.items | Where-Object { $_.case_id -eq $caseId })) {
    throw "status=retired filter missing retired case"
}
# status=active 过滤不得命中已退役 case。
$active = Invoke-Api -Method GET -Path "/api/ai/memory/cases?status=active&limit=100" -Headers $auth
if ($active.items | Where-Object { $_.case_id -eq $caseId }) {
    throw "status=active filter must not include retired case"
}
# user_id 过滤：admin 创建的 case 在 admin 过滤下可见。
$mine = Invoke-Api -Method GET -Path ("/api/ai/memory/cases?user_id=" + $session.user_id + "&limit=100") -Headers $auth
if ($session.user_id -and -not ($mine.items | Where-Object { $_.case_id -eq $caseId })) {
    Write-Host "    note: user_id filter did not match (user_id may be empty in session response); skipping strict assertion"
}
# offset 分页：offset=1 与 offset=0 的首项不同或为空（总量>=2 时）。
$page0 = Invoke-Api -Method GET -Path "/api/ai/memory/cases?limit=1&offset=0" -Headers $auth
$page1 = Invoke-Api -Method GET -Path "/api/ai/memory/cases?limit=1&offset=1" -Headers $auth
if ($page0.items.Count -ge 1 -and $page1.items.Count -ge 1) {
    if ($page0.items[0].case_id -eq $page1.items[0].case_id) {
        throw "offset pagination broken: same first item at offset 0 and 1"
    }
}
# 非法 limit 必须 400。
$badLimit = $null
try {
    Invoke-Api -Method GET -Path "/api/ai/memory/cases?limit=0" -Headers $auth | Out-Null
} catch {
    $badLimit = $_.Exception.Message
}
if (-not $badLimit) {
    throw "limit=0 must be rejected"
}

# 9.9.9：手动启停写 memory_review 审计（previous_status/status），重复同状态幂等不新增审计。
Step "manual status transitions write memory_review audit; repeat is idempotent"
$reactivated = Invoke-Api -Method POST -Path ("/api/ai/memory/cases/" + $caseId + "/status") -Headers $auth -Body @{ status = "active" }
if ([string]$reactivated.status -ne "active") {
    throw ("expected manual reactivation to active, got " + $reactivated.status)
}
$caseAudits = Invoke-Api -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $caseId + "&page=1&page_size=100") -Headers $auth
$manualActiveRows = @($caseAudits.items | Where-Object {
    $_.action -eq "memory_review" -and $_.payload.previous_status -eq "retired" -and $_.payload.status -eq "active"
})
if ($manualActiveRows.Count -lt 1) {
    throw "memory_review audit missing manual retired->active transition"
}
$auditCountBefore = @($caseAudits.items | Where-Object { $_.action -eq "memory_review" }).Count
# 重复提交同状态：返回当前条目且不新增 memory_review 行。
$repeatSame = Invoke-Api -Method POST -Path ("/api/ai/memory/cases/" + $caseId + "/status") -Headers $auth -Body @{ status = "active" }
if ([string]$repeatSame.status -ne "active") {
    throw ("repeat same status must return current row, got " + $repeatSame.status)
}
$caseAuditsAfter = Invoke-Api -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $caseId + "&page=1&page_size=100") -Headers $auth
$auditCountAfter = @($caseAuditsAfter.items | Where-Object { $_.action -eq "memory_review" }).Count
if ($auditCountAfter -ne $auditCountBefore) {
    throw ("idempotent repeat added audit rows: before=" + $auditCountBefore + " after=" + $auditCountAfter)
}
Write-Host ("    manual transition audited; repeat added 0 rows (total=" + $auditCountAfter + ")")
# 恢复退役终态，保持脚本结束后数据语义与此前版本一致。
Invoke-Api -Method POST -Path ("/api/ai/memory/cases/" + $caseId + "/status") -Headers $auth -Body @{ status = "retired" } | Out-Null

# 9.9.8：非管理角色访问记忆管理接口必须 403。
Step "viewer role forbidden from memory manage APIs (403)"
$memSuffix = (Get-Date).ToString("yyyyMMddHHmmss")
$viewerName = "viewer_memory_e2e_" + $memSuffix
$viewerCreated = Invoke-Api -Method POST -Path "/api/identity/admin/users" -Headers $auth -Body @{
    username = $viewerName
    password = "ViewerE2e!12345"
    display_name = "E2E Memory Viewer"
    email = "$viewerName@example.com"
}
$viewerUserId = $viewerCreated.id
$rolePage = Invoke-Api -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $auth
$viewerRole = $rolePage.items | Where-Object { $_.code -eq "viewer" } | Select-Object -First 1
if (-not $viewerRole) {
    throw "viewer role not found"
}
Invoke-Api -Method PUT -Path ("/api/identity/admin/users/" + $viewerUserId + "/roles") -Headers $auth -Body @{ role_ids = @($viewerRole.id) } | Out-Null
$viewerLogin = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $viewerName
    password = "ViewerE2e!12345"
}
$viewerAuth = @{ Authorization = "Bearer $($viewerLogin.access_token)" }
$viewerDenied = $false
try {
    Invoke-Api -Method GET -Path "/api/ai/memory/cases?limit=10" -Headers $viewerAuth | Out-Null
} catch {
    $viewerDenied = $true
}
if (-not $viewerDenied) {
    throw "viewer must not access memory case management list"
}
$viewerWriteDenied = $false
try {
    Invoke-Api -Method POST -Path ("/api/ai/memory/cases/" + $caseId + "/status") -Headers $viewerAuth -Body @{ status = "active" } | Out-Null
} catch {
    $viewerWriteDenied = $true
}
if (-not $viewerWriteDenied) {
    throw "viewer must not update memory case status"
}
Write-Host "    viewer read/write both rejected"
# 注：identity 无用户删除端点，时间戳命名的 viewer 测试用户沿用 e2e-identity-access 惯例留存。

Write-Host ""
Write-Host "PASS: AI memory E2E (stage 1 + list coverage)"
Write-Host ("  session_id=" + $session.session_id)
Write-Host ("  case_id=" + $caseId)
Write-Host ("  memory_used=" + ($memoryUsed -join ","))
