# AI Agent Loop E2E (requires migration 0049 + running API in dev env + one active alert).
#
# Covers ops/ai-contract.md §10.16 with a scripted mock model:
#   MOCK_TOOL_LOOP     -> model requests alarm.analyze + metrics.query, loop executes read-only tools
#   MOCK_TOOL_DENY     -> model requests execution.tasks.propose without required params; the wired proposal tool rejects invalid_argument before task creation
#   MOCK_TOOL_DISCOVERY -> model requests accounts.list + resources.list (context discovery tools)
#   MOCK_TOOL_INFINITE -> model keeps requesting tools; after 4 executed rounds the forced final call carries no tools and still returns tool_calls -> agent_loop_exhausted
#
# Audit chat_message.loop_rounds and tool_invoke entries are asserted.
#
# Usage:
#   .\scripts\e2e-ai-agent-loop.ps1
#   .\scripts\e2e-ai-agent-loop.ps1 -AlertId <alert_id> -MockPort 18082

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$AlertId = "",
    [int]$MockPort = 18081,
    [string]$MockBaseUrl = ""
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/e2e-ai-mock-provider.ps1"

function Step([string]$Message) {
    Write-Host "==> $Message"
}

function Find-ToolCall($toolCalls, [string]$Code) {
    return @($toolCalls | Where-Object { $_.tool_code -eq $Code })[0]
}

function Find-ChatAudit($audits, [string]$MessageId) {
    return @($audits.items | Where-Object {
        $_.action -eq "chat_message" -and [string]$_.payload.message_id -eq $MessageId
    })[0]
}

Write-Host "== AI Agent Loop E2E =="
Step "login as $Username"
$login = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

if (-not $AlertId) {
    Step "find latest active alert (required for loop tool execution)"
    try {
        $list = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/alerts?page=1&page_size=1&active_only=true" -Headers $auth
        if ($list.items -and $list.items.Count -gt 0) {
            $AlertId = [string]$list.items[0].id
        }
    } catch {
        Write-Host ("    warn: alert list unavailable: " + $_.Exception.Message)
    }
}
if (-not $AlertId) {
    Write-Host "SKIP: no active alert found; Agent Loop needs alert context to execute alarm.analyze."
    Write-Host "      Create/ingest an alert or pass -AlertId <alert_id> and re-run."
    exit 0
}

$mock = $null
$context = @{ page = "agent-loop-e2e"; page_title = "Agent Loop E2E"; alert_id = $AlertId; time_range = "30m" }

try {
    if ([string]::IsNullOrWhiteSpace($MockBaseUrl)) {
        Step "start scripted mock model on port $MockPort"
        $mock = Start-AiMockProvider -Port $MockPort
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -Port $MockPort | Out-Null
    } else {
        Step "use external mock model at $MockBaseUrl"
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -BaseUrl $MockBaseUrl | Out-Null
    }

    $session = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
        title = "E2E Agent Loop 会话"
        context = $context
    }
    $sessionId = [string]$session.session_id

    Step "loop requests read-only tools (alarm.analyze + metrics.query)"
    $loop = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "请先核对告警快照与指标证据，再给出处置建议。MOCK_TOOL_LOOP"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $loop -Context "agent loop"
    $alarmCall = Find-ToolCall $loop.tool_calls "alarm.analyze"
    if (-not $alarmCall -or -not $alarmCall.allowed -or $alarmCall.status -ne "ok") {
        throw ("expected allowed alarm.analyze observation, got: " + ($loop.tool_calls | ConvertTo-Json -Compress))
    }
    $metricCall = Find-ToolCall $loop.tool_calls "metrics.query"
    if (-not $metricCall) {
        throw "expected metrics.query observation from agent loop"
    }
    $loopAudits = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $sessionId + "&page=1&page_size=100") -Headers $auth
    $loopAudit = Find-ChatAudit $loopAudits $loop.message_id
    if (-not $loopAudit) { throw "missing loop chat_message audit" }
    if ([int]$loopAudit.payload.loop_rounds -lt 1) {
        throw ("expected loop_rounds>=1, got " + $loopAudit.payload.loop_rounds)
    }
    $toolInvokes = @($loopAudits.items | Where-Object {
        $_.action -eq "tool_invoke" -and $_.payload.tool_code -eq "alarm.analyze"
    })
    if ($toolInvokes.Count -lt 2) {
        # 首轮 gatherContext 与 loop 内追加取数各一条（loop 内的 message_id 为空）。
        throw ("expected >=2 alarm.analyze tool_invoke audits (initial + loop), got " + $toolInvokes.Count)
    }
    Write-Host ("    loop_rounds=" + $loopAudit.payload.loop_rounds + " alarm_analyze_invokes=" + $toolInvokes.Count)

    Step "execution proposal invalid params are rejected inside the loop"
    $deny = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "尝试在循环里申请执行类工具。MOCK_TOOL_DENY"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $deny -Context "agent loop deny"
    $denyCall = @($deny.tool_calls | Where-Object { $_.tool_code -eq "execution.tasks.propose" -and [string]$_.status -eq "invalid_argument" })[0]
    if (-not $denyCall -or -not $denyCall.allowed -or [string]$denyCall.mode -ne "require_confirm") {
        throw ("expected execution.tasks.propose invalid_argument observation with require_confirm mode, got: " + ($deny.tool_calls | ConvertTo-Json -Compress))
    }
    if ([string]$denyCall.reason -notlike "*runbook_template_id*") {
        throw ("expected missing template reason, got: " + [string]$denyCall.reason)
    }
    $denyAudits = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $sessionId + "&page=1&page_size=100") -Headers $auth
    $denyAudit = Find-ChatAudit $denyAudits $deny.message_id
    if (-not $denyAudit) { throw "missing proposal chat_message audit" }
    if (@($denyAudit.payload.tool_codes) -notcontains "execution.tasks.propose") {
        throw ("audit tool_codes missing execution.tasks.propose: " + ($denyAudit.payload.tool_codes -join ","))
    }
    if (@($denyAudit.payload.tool_denied) -contains "execution.tasks.propose") {
        throw "L5h proposal tool must not be reported as loop-denied; invalid params are a business rejection"
    }
    $proposeAudits = @($denyAudits.items | Where-Object {
        $_.action -eq "tool_invoke" -and $_.payload.tool_code -eq "execution.tasks.propose" -and [string]$_.payload.status -eq "invalid_argument"
    })
    if ($proposeAudits.Count -lt 1) {
        throw "missing tool_invoke audit for invalid execution.tasks.propose params"
    }
    if (-not $proposeAudits[0].payload.allowed -or [string]$proposeAudits[0].payload.mode -ne "require_confirm" -or [string]$proposeAudits[0].payload.result -ne "partial") {
        throw ("unexpected invalid proposal tool_invoke audit: " + ($proposeAudits[0].payload | ConvertTo-Json -Compress))
    }
    if ([int]$denyAudit.payload.loop_rounds -ne 1) {
        throw ("expected one invalid-proposal round, got loop_rounds=" + $denyAudit.payload.loop_rounds)
    }
    Write-Host "    execution.tasks.propose wired; invalid params rejected before creation (loop_rounds=1)"

    # 9.11.2 执行边界补充断言：批次 L5h 后 propose 是合法提议工具；
    # 参数非法必须在进入 Execution 创建链之前失败，不得创建任何执行任务。
    Step "invalid proposal did not create an execution task"
    $execTasks = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/executions/tasks?page=1&page_size=100" -Headers $auth
    $leaked = @($execTasks.items | Where-Object { [string]$_.source_type -eq "ai_conversation" -and [string]$_.source_id -eq $sessionId })
    if ($leaked.Count -gt 0) {
        throw ("invalid loop proposal leaked execution tasks: " + ($leaked | ConvertTo-Json -Compress -Depth 3))
    }
    Write-Host "    no ai_conversation execution task for this session"

    Step "plain answer without tool requests has loop_rounds=0"
    $plain = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "直接给出当前告警的处置建议，无需追加观测。"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $plain -Context "plain answer"
    $plainAudits = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $sessionId + "&page=1&page_size=100") -Headers $auth
    $plainAudit = Find-ChatAudit $plainAudits $plain.message_id
    if (-not $plainAudit) { throw "missing plain chat_message audit" }
    if ([int]$plainAudit.payload.loop_rounds -ne 0) {
        throw ("expected loop_rounds=0 for plain answer, got " + $plainAudit.payload.loop_rounds)
    }
    Write-Host "    loop_rounds=0 pinned for single-shot answer"

    Step "context discovery tools (accounts.list + resources.list)"
    $discoveryAccountID = ""
    try {
        $accounts = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/integrations/accounts?page=1&page_size=1&enabled=true" -Headers $auth
        if ($accounts.items -and @($accounts.items).Count -gt 0) {
            $discoveryAccountID = [string]$accounts.items[0].account_id
        }
    } catch {
        Write-Host ("    warn: account list unavailable: " + $_.Exception.Message)
    }
    $discoveryMarker = "MOCK_TOOL_DISCOVERY"
    if ($discoveryAccountID) {
        $discoveryMarker = $discoveryMarker + ' {"account_id":"' + $discoveryAccountID + '"}'
    }
    $discovery = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "请先确认可用账号并列出 RDS 实例。" + $discoveryMarker
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $discovery -Context "context discovery"
    $accountsCall = Find-ToolCall $discovery.tool_calls "accounts.list"
    if (-not $accountsCall -or -not $accountsCall.allowed -or $accountsCall.status -ne "ok") {
        throw ("expected accounts.list observation, got: " + ($discovery.tool_calls | ConvertTo-Json -Compress))
    }
    $resourcesCall = Find-ToolCall $discovery.tool_calls "resources.list"
    if (-not $resourcesCall) {
        throw "expected resources.list observation from agent loop"
    }
    if ($discoveryAccountID) {
        # 有账号时资源发现应实际执行（列表为空也算 ok）；数据范围拒绝也视为链路正确。
        if (-not $resourcesCall.allowed -or ($resourcesCall.status -ne "ok" -and $resourcesCall.reason -ne "no access to integration account for evidence")) {
            throw ("unexpected resources.list observation: " + ($resourcesCall | ConvertTo-Json -Compress))
        }
    } elseif ([string]$resourcesCall.status -ne "skipped") {
        throw ("resources.list without account must be skipped, got " + $resourcesCall.status)
    }
    Write-Host ("    accounts.list=" + $accountsCall.status + " resources.list=" + $resourcesCall.status)

    Step "4 rounds then forced final still requests tools -> agent_loop_exhausted"
    $exhaustSession = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
        title = "E2E Agent Loop 预算会话"
        context = $context
    }
    $exhaust = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $exhaustSession.session_id + "/messages") -Headers $auth -Body @{
        content = "持续申请追加观测。MOCK_TOOL_INFINITE"
        context = $context
    }
    if ([string]$exhaust.status -ne "degraded") {
        throw ("expected degraded after loop budget exhaustion, got " + $exhaust.status)
    }
    if ([string]$exhaust.answer.degraded_reason -ne "agent_loop_exhausted") {
        throw ("expected agent_loop_exhausted, got " + $exhaust.answer.degraded_reason)
    }
    $exhaustAudits = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $exhaustSession.session_id + "&page=1&page_size=100") -Headers $auth
    $exhaustAudit = Find-ChatAudit $exhaustAudits $exhaust.message_id
    if (-not $exhaustAudit) { throw "missing exhaustion chat_message audit" }
    if ([int]$exhaustAudit.payload.loop_rounds -ne 4) {
        throw ("expected exactly 4 loop rounds, got " + $exhaustAudit.payload.loop_rounds)
    }
    if ([string]$exhaustAudit.payload.degraded_reason -ne "agent_loop_exhausted") {
        throw ("audit degraded_reason=" + $exhaustAudit.payload.degraded_reason)
    }
    if ($exhaustAudit.payload.forced_final -ne $true) {
        throw ("expected forced_final=true in chat_message audit, got " + $exhaustAudit.payload.forced_final)
    }
    Write-Host ("    degraded_reason=agent_loop_exhausted loop_rounds=" + $exhaustAudit.payload.loop_rounds + " forced_final=" + $exhaustAudit.payload.forced_final)

    # 批次 1 图片链路断言（E7）：图片经多模态 content parts 送达模型。
    # 新会话避免历史消息里的场景标记影响 mock 分支；无标记走默认回答分支，
    # 因此最后一次模型请求就是本回合请求，可经 /__debug/last-request 断言形状。
    Step "image attachment reaches the model as multimodal content parts"
    $pngDataUrl = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
    $imageSession = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
        title = "E2E Agent Loop 图片会话"
        context = $context
    }
    $imgResult = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $imageSession.session_id + "/messages") -Headers $auth -Body @{
        content = "请结合这张截图分析告警现场。"
        context = $context
        images = @($pngDataUrl)
    }
    Assert-AiAnswerNotDegraded -Result $imgResult -Context "image message"
    $imgDetail = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/chat/sessions/" + $imageSession.session_id) -Headers $auth
    $imgUserMessage = @($imgDetail.messages | Where-Object { $_.role -eq "user" })[0]
    if (-not $imgUserMessage.images -or $imgUserMessage.images.Count -ne 1) {
        throw "persisted user message must carry exactly one image"
    }
    Write-Host ("    user message persisted with images=" + $imgUserMessage.images.Count)
    if ($null -ne $mock) {
        # 仅本地启动的 mock 可在 loopback 断言调试端点；外部 mock（容器网络）跳过形状断言。
        $debugResp = Invoke-WebRequest -Uri ("http://127.0.0.1:" + $MockPort + "/__debug/last-request") -UseBasicParsing
        $lastRequest = $debugResp.Content | ConvertFrom-Json
        $imagePart = $null
        foreach ($msg in $lastRequest.messages) {
            if ($msg.content -is [array]) {
                foreach ($part in $msg.content) {
                    if ([string]$part.type -eq "image_url") { $imagePart = $part; break }
                }
            }
            if ($imagePart) { break }
        }
        if (-not $imagePart) {
            throw "model request missing image_url content part"
        }
        $imageUrl = [string]$imagePart.image_url.url
        if (-not $imageUrl.StartsWith("data:image/png;base64,")) {
            throw ("unexpected image_url payload: " + $imageUrl.Substring(0, [Math]::Min(40, $imageUrl.Length)))
        }
        Write-Host "    mock received image_url content part (data url)"
    } else {
        Write-Host "    note: external mock; skipped /__debug/last-request shape assertion"
    }

    Write-Host ""
    Write-Host "PASS: AI Agent Loop E2E"
    Write-Host ("  session_id=" + $sessionId)
    Write-Host ("  alert_id=" + $AlertId)
}
finally {
    Unregister-AiMockProvider -ApiBase $ApiBase -Headers $auth
    Stop-AiMockProvider $mock
}
