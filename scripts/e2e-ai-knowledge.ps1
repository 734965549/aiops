# AI knowledge E2E (requires migration 0052 + 0054, running API in dev env).
#
# Covers:
#   draft knowledge -> not injected; activate -> injected with reference + hit_count
#   -> valid feedback increments useful_count -> disable stops injection
#   -> feedback aggregation from 3 memory cases -> draft item
#   -> delete items and retire the generated memory cases.
#
# A scripted local mock model is registered as provider `000-e2e-mock` for the
# duration of the test; app.env must be dev (or AI outbound_allow_loopback=true).
#
# Usage:
#   .\scripts\e2e-ai-knowledge.ps1
#   .\scripts\e2e-ai-knowledge.ps1 -MockPort 18082

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [int]$MockPort = 18081,
    [string]$MockBaseUrl = ""
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/e2e-ai-mock-provider.ps1"

function Step([string]$Message) {
    Write-Host "==> $Message"
}

function KnowledgeRefIds($references) {
    if (-not $references) { return @() }
    return @($references | Where-Object { $_.type -eq "knowledge_item" } | ForEach-Object { $_.id })
}

function Find-KnowledgeItem($items, [string]$ItemId) {
    return @($items | Where-Object { $_.item_id -eq $ItemId })[0]
}

Write-Host "== AI knowledge E2E =="
Step "login as $Username"
$login = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

$mock = $null
$createdItemIds = New-Object System.Collections.ArrayList
$createdCaseIds = New-Object System.Collections.ArrayList

try {
    if ([string]::IsNullOrWhiteSpace($MockBaseUrl)) {
        Step "start scripted mock model on port $MockPort"
        $mock = Start-AiMockProvider -Port $MockPort
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -Port $MockPort | Out-Null
    } else {
        Step "use external mock model at $MockBaseUrl"
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -BaseUrl $MockBaseUrl | Out-Null
    }

    $suffix = (Get-Date).ToString("yyyyMMddHHmmss")
    $appId = "e2e-knowledge-app-$suffix"
    $title = "E2E 知识条目 $suffix"
    $context = @{ page = "knowledge-e2e"; page_title = "知识管理 E2E"; application_id = $appId; time_range = "30m" }

    Step "create draft knowledge item"
    $item = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/items" -Headers $auth -Body @{
        scope = "application"
        scope_ref = $appId
        title = $title
        content = "E2E 知识：处理磁盘告警时先检查 inode 与日志轮转，再评估扩容。"
    }
    if ($item.status -ne "draft" -or -not $item.item_id) {
        throw ("expected draft item, got: " + ($item | ConvertTo-Json -Compress))
    }
    $itemId = [string]$item.item_id
    $null = $createdItemIds.Add($itemId)
    Write-Host ("    item_id=" + $itemId)

    Step "draft must not be injected"
    $session = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
        title = "E2E 知识管理会话 $suffix"
        context = $context
    }
    $sessionId = [string]$session.session_id
    $draftAsk = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "请给出该应用当前告警的处置建议。"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $draftAsk -Context "draft ask"
    $draftRefs = KnowledgeRefIds $draftAsk.references
    if ($draftRefs -contains $itemId) {
        throw ("draft knowledge was injected: " + $itemId)
    }
    $draftAudit = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $sessionId + "&page=1&page_size=50") -Headers $auth
    $draftRows = @($draftAudit.items | Where-Object { $_.action -eq "chat_message" -and $_.payload.knowledge_status -ne $null })
    if ($draftRows.Count -lt 1) { throw "draft ask audit missing knowledge_status" }
    Write-Host "    draft not injected"

    Step "activate item and expect injection + hit_count"
    $active = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/knowledge/items/" + $itemId + "/review") -Headers $auth -Body @{ action = "activate" }
    if ($active.status -ne "active") { throw ("activate returned status " + $active.status) }

    $activeAsk = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "再次给出该应用当前告警的处置建议。"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $activeAsk -Context "active ask"
    $activeRefs = KnowledgeRefIds $activeAsk.references
    if (-not ($activeRefs -contains $itemId)) {
        throw ("expected knowledge_item reference " + $itemId + ", got: " + ($activeRefs -join ","))
    }
    $activeAudit = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/audits?resource_type=ai&resource_id=" + $sessionId + "&page=1&page_size=50") -Headers $auth
    $activeRows = @($activeAudit.items | Where-Object { $_.action -eq "chat_message" -and [int]$_.payload.knowledge_used -ge 1 })
    if ($activeRows.Count -lt 1) { throw "active ask audit missing knowledge_used>=1" }

    $listed = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?status=active&scope=application&limit=100") -Headers $auth
    $activeItem = Find-KnowledgeItem $listed.items $itemId
    if (-not $activeItem -or [int]$activeItem.hit_count -lt 1) {
        throw ("expected hit_count>=1 for " + $itemId)
    }
    Write-Host ("    injected, hit_count=" + $activeItem.hit_count)

    Step "valid feedback increments useful_count"
    $feedback = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages/" + $activeAsk.message_id + "/feedback") -Headers $auth -Body @{ feedback = "valid" }
    if ($feedback.feedback -ne "valid") { throw "feedback not persisted" }
    $listed = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?status=active&scope=application&limit=100") -Headers $auth
    $usefulItem = Find-KnowledgeItem $listed.items $itemId
    if (-not $usefulItem -or [int]$usefulItem.useful_count -lt 1) {
        throw ("expected useful_count>=1 for " + $itemId)
    }
    Write-Host ("    useful_count=" + $usefulItem.useful_count)

    Step "batch X7: editing an active item reverts it to draft"
    $edited = Invoke-AiApi -ApiBase $ApiBase -Method PUT -Path ("/api/ai/knowledge/items/" + $itemId) -Headers $auth -Body @{
        title = "E2E 知识条目（已编辑） $suffix"
        content = "编辑后的内容：处置建议更新版本。"
        scope = "application"
        scope_ref = $appId
    }
    if ($edited.status -ne "draft") {
        throw ("editing an active item must revert to draft, got: " + $edited.status)
    }
    $editAsk = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "编辑后再给一次建议。"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $editAsk -Context "post-edit ask"
    if ((KnowledgeRefIds $editAsk.references) -contains $itemId) {
        throw "edited (draft) knowledge was still injected"
    }
    # 重新激活恢复后续流程（disable 段需要 active 条目）
    $reactivated = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/knowledge/items/" + $itemId + "/review") -Headers $auth -Body @{ action = "activate" }
    if ($reactivated.status -ne "active") { throw ("reactivate returned status " + $reactivated.status) }
    Write-Host "    edit reverted to draft and injection stopped; reactivated"

    Step "disable item and confirm injection stops"
    $disabled = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/knowledge/items/" + $itemId + "/review") -Headers $auth -Body @{ action = "disable" }
    if ($disabled.status -ne "disabled") { throw ("disable returned status " + $disabled.status) }
    $afterDisable = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "停用后再给一次建议。"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $afterDisable -Context "disabled ask"
    if ((KnowledgeRefIds $afterDisable.references) -contains $itemId) {
        throw "disabled knowledge was still injected"
    }

    # 9.10.12：案例不足时聚合返回 insufficient_cases 且不创建条目。
    Step "aggregate with insufficient cases creates nothing"
    $emptyAppId = "e2e-knowledge-empty-" + $suffix
    $insufficient = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/aggregate" -Headers $auth -Body @{
        application_id = $emptyAppId
        min_cases = 3
    }
    if ([string]$insufficient.action -ne "insufficient_cases") {
        throw ("expected action=insufficient_cases for empty application, got " + $insufficient.action)
    }
    if ($insufficient.item) {
        throw "insufficient aggregation must not create an item"
    }
    $emptyItems = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?scope=application&limit=100") -Headers $auth
    if (@($emptyItems.items | Where-Object { $_.scope_ref -eq $emptyAppId }).Count -gt 0) {
        throw "insufficient aggregation leaked an item for empty application"
    }
    Write-Host ("    insufficient_cases confirmed, source_cases=" + $insufficient.source_cases)

    Step "aggregate feedback (3 memory cases) into a draft"
    $aggSession = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
        title = "E2E 知识聚合会话 $suffix"
        context = $context
    }
    for ($i = 1; $i -le 3; $i++) {
        $caseAnswer = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $aggSession.session_id + "/messages") -Headers $auth -Body @{
            content = ("E2E 聚合案例 " + $i + "：分析该应用告警并给出处置建议。")
            context = $context
        }
        Assert-AiAnswerNotDegraded -Result $caseAnswer -Context ("aggregate case " + $i)
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $aggSession.session_id + "/messages/" + $caseAnswer.message_id + "/feedback") -Headers $auth -Body @{ feedback = "valid" } | Out-Null
    }

    $cases = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/memory/cases?application_id=" + $appId + "&status=active&limit=20") -Headers $auth
    if (@($cases.items).Count -lt 3) {
        throw ("expected >=3 memory cases for aggregation, got " + @($cases.items).Count)
    }
    foreach ($case in @($cases.items)) { $null = $createdCaseIds.Add([string]$case.case_id) }

    $agg = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/aggregate" -Headers $auth -Body @{
        application_id = $appId
        min_cases = 3
    }
    if (@("created", "updated") -notcontains [string]$agg.action) {
        throw ("unexpected aggregate action: " + $agg.action)
    }
    if (-not $agg.item -or $agg.item.origin -ne "feedback_aggregate" -or $agg.item.status -ne "draft") {
        throw ("unexpected aggregate item: " + ($agg.item | ConvertTo-Json -Compress))
    }
    $aggItemId = [string]$agg.item.item_id
    $null = $createdItemIds.Add($aggItemId)
    Write-Host ("    aggregate action=" + $agg.action + " item_id=" + $aggItemId + " source_cases=" + $agg.source_cases)

    Step "batch X7: repeated aggregation is idempotent (no duplicate items)"
    $agg2 = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/aggregate" -Headers $auth -Body @{
        application_id = $appId
        min_cases = 3
    }
    if ([string]$agg2.action -eq "created") {
        throw ("second aggregation must not create a new item, got action=created item_id=" + $agg2.item.item_id)
    }
    if ([string]$agg2.item.item_id -ne $aggItemId) {
        Write-Host ("    note: second aggregate targeted a different item (" + $agg2.item.item_id + ")——acceptable only if aggregation keys differ; verifying no item-count inflation")
    }
    $afterAgg2 = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?scope=application&limit=100") -Headers $auth
    $aggItems = @($afterAgg2.items | Where-Object { $_.origin -eq "feedback_aggregate" -and $_.application_id -eq $appId })
    if ($aggItems.Count -gt 1) {
        throw ("idempotency violated: " + $aggItems.Count + " feedback_aggregate items for the same application")
    }
    Write-Host ("    second aggregate action=" + $agg2.action + " aggregate_items=" + $aggItems.Count)

    Step "delete knowledge items"
    foreach ($id in @($itemId, $aggItemId)) {
        Invoke-AiApi -ApiBase $ApiBase -Method DELETE -Path ("/api/ai/knowledge/items/" + $id) -Headers $auth | Out-Null
        [void]$createdItemIds.Remove($id)
    }
    $remaining = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?scope=application&limit=100") -Headers $auth
    foreach ($id in @($itemId, $aggItemId)) {
        if (Find-KnowledgeItem $remaining.items $id) {
            throw ("deleted knowledge item still listed: " + $id)
        }
    }

    Step "batch N6: viewer role cannot manage knowledge (403)"
    # 临时 viewer 用户无 app:ai:knowledge:manage，创建/审核必须被拒。
    $viewerName = "viewer_knowledge_e2e_" + $suffix
    $viewerCreated = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/admin/users" -Headers $auth -Body @{
        username = $viewerName
        password = "ViewerE2e!12345"
        display_name = "E2E Knowledge Viewer"
        email = "$viewerName@example.com"
    }
    $viewerUserId = $viewerCreated.id
    $rolePage = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $auth
    $viewerRole = $rolePage.items | Where-Object { $_.code -eq "viewer" } | Select-Object -First 1
    if (-not $viewerRole) { throw "viewer role not found" }
    Invoke-AiApi -ApiBase $ApiBase -Method PUT -Path ("/api/identity/admin/users/" + $viewerUserId + "/roles") -Headers $auth -Body @{ role_ids = @($viewerRole.id) } | Out-Null
    $viewerLogin = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
        username = $viewerName
        password = "ViewerE2e!12345"
    }
    $viewerAuth = @{ Authorization = "Bearer $($viewerLogin.access_token)" }
    $viewerCreateFailed = $false
    try {
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/items" -Headers $viewerAuth -Body @{
            scope = "global"; title = "viewer should not create"; content = "x"
        } | Out-Null
    } catch {
        $viewerCreateFailed = $true
    }
    if (-not $viewerCreateFailed) { throw "viewer must not create knowledge items" }
    Write-Host "    viewer create rejected"

    # 9.10 权限矩阵补充：审核（activate/disable）与聚合同样要求 app:ai:knowledge:manage。
    # 临时条目由 admin 创建——viewer 的 403 拒绝发生在权限中间件，须确保条目真实存在以排除 404 干扰。
    $reviewProbe = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/items" -Headers $auth -Body @{
        scope = "application"
        scope_ref = $appId
        title = "E2E viewer 审核探针 $suffix"
        content = "仅用于 viewer 审核 403 断言。"
    }
    $reviewProbeId = [string]$reviewProbe.item_id
    $null = $createdItemIds.Add($reviewProbeId)
    $viewerReviewFailed = $false
    try {
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/knowledge/items/" + $reviewProbeId + "/review") -Headers $viewerAuth -Body @{ action = "activate" } | Out-Null
    } catch {
        $viewerReviewFailed = $true
    }
    if (-not $viewerReviewFailed) { throw "viewer must not review knowledge items" }
    Invoke-AiApi -ApiBase $ApiBase -Method DELETE -Path ("/api/ai/knowledge/items/" + $reviewProbeId) -Headers $auth | Out-Null
    [void]$createdItemIds.Remove($reviewProbeId)
    $viewerAggFailed = $false
    try {
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/aggregate" -Headers $viewerAuth -Body @{
            application_id = $appId; min_cases = 3
        } | Out-Null
    } catch {
        $viewerAggFailed = $true
    }
    if (-not $viewerAggFailed) { throw "viewer must not aggregate knowledge" }
    Write-Host "    viewer review/aggregate rejected"

    Step "batch N6: low-quality item auto-disables after hit threshold"
    # 自动停用语义：hit_count>=5 且 useful_count=0 的条目，在 invalid 反馈评估时自动 disabled。
    $autoItem = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/knowledge/items" -Headers $auth -Body @{
        scope = "application"
        scope_ref = $appId
        title = "E2E 低效条目 $suffix"
        content = "E2E 低效知识：该条目命中 5 次但从未有效，应被自动停用。"
    }
    $autoItemId = [string]$autoItem.item_id
    $null = $createdItemIds.Add($autoItemId)
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/knowledge/items/" + $autoItemId + "/review") -Headers $auth -Body @{ action = "activate" } | Out-Null
    $lastMsg = $null
    for ($i = 1; $i -le 5; $i++) {
        $hitAsk = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
            content = ("低效条目命中第 " + $i + " 次：给出该应用告警处置建议。")
            context = $context
        }
        Assert-AiAnswerNotDegraded -Result $hitAsk -Context ("auto-disable hit " + $i)
        if ((KnowledgeRefIds $hitAsk.references) -notcontains $autoItemId) {
            throw ("auto-disable item not injected on hit " + $i)
        }
        $lastMsg = $hitAsk
    }
    $listedAuto = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?scope=application&limit=100") -Headers $auth
    $autoRow = Find-KnowledgeItem $listedAuto.items $autoItemId
    if ([int]$autoRow.hit_count -lt 5) {
        throw ("expected hit_count>=5 before invalid feedback, got " + $autoRow.hit_count)
    }
    # invalid 反馈触发低效评估 → 自动停用。
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages/" + $lastMsg.message_id + "/feedback") -Headers $auth -Body @{ feedback = "invalid" } | Out-Null
    $listedAfter = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/ai/knowledge/items?scope=application&limit=100") -Headers $auth
    $autoAfter = Find-KnowledgeItem $listedAfter.items $autoItemId
    if ([string]$autoAfter.status -ne "disabled") {
        throw ("expected auto-disabled status, got " + $autoAfter.status + " hit_count=" + $autoAfter.hit_count + " useful_count=" + $autoAfter.useful_count)
    }
    Write-Host ("    auto-disabled after hit_count=" + $autoAfter.hit_count)
    Invoke-AiApi -ApiBase $ApiBase -Method DELETE -Path ("/api/ai/knowledge/items/" + $autoItemId) -Headers $auth | Out-Null
    [void]$createdItemIds.Remove($autoItemId)
    # 注：identity 无用户删除端点，时间戳命名的 viewer 测试用户沿用 e2e-identity-access 惯例留存。

    Step "batch X7: knowledge document summary injected into model system prompt (N4)"
    $injDoc = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/knowledge/documents" -Headers $auth -Body @{
        title = "X7INJ 连接池耗尽处置 $suffix"
        summary = "X7INJ-MARKER 标准处置步骤摘要"
        content_md = "# X7INJ 处置正文"
        tags = @("x7inj")
    }
    $injDocId = $injDoc.document_id
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/knowledge/documents/" + $injDocId + "/transition") -Headers $auth -Body @{ target = "published" } | Out-Null
    $injAsk = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "X7INJ-MARKER 相关告警该如何处置？"
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $injAsk -Context "injection ask"
    $mockBase = "http://127.0.0.1:$MockPort"
    if (-not [string]::IsNullOrWhiteSpace($MockBaseUrl)) {
        # MockBaseUrl 是 provider 聊天补全基址（含 /v1 后缀，如 http://ai-e2e-mock:18081/v1）；
        # __debug 端点注册在 mock 服务根路径而非 /v1 下，须先剥离版本前缀再拼接。
        $mockBase = $MockBaseUrl.TrimEnd('/') -replace '/v1$', ''
    }
    $lastReq = Invoke-RestMethod -Uri ($mockBase.TrimEnd('/') + "/__debug/last-request") -Method GET
    $systemMsgs = @($lastReq.messages | Where-Object { $_.role -eq "system" })
    $systemText = ($systemMsgs | ForEach-Object { [string]$_.content }) -join "`n"
    if ($systemText -notmatch "X7INJ-MARKER") {
        throw "published knowledge document summary not found in model system prompt (N4 injection)"
    }
    Write-Host "    knowledge document summary present in model system prompt"
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/knowledge/documents/" + $injDocId + "/transition") -Headers $auth -Body @{ target = "archived" } | Out-Null

    Step "batch X7: image attachment reaches model as multimodal content parts"
    $pngDataUrl = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
    $imgAsk = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "看图说话。"
        images = @($pngDataUrl)
        context = $context
    }
    Assert-AiAnswerNotDegraded -Result $imgAsk -Context "image ask"
    $imgReq = Invoke-RestMethod -Uri ($mockBase.TrimEnd('/') + "/__debug/last-request") -Method GET
    $imgUserMsgs = @($imgReq.messages | Where-Object { $_.role -eq "user" -and $_.content -is [System.Array] })
    if ($imgUserMsgs.Count -lt 1) {
        throw "no user message with multimodal content array reached the model"
    }
    $imgParts = $imgUserMsgs[-1].content
    $hasText = @($imgParts | Where-Object { $_.type -eq "text" }).Count -ge 1
    $hasImage = @($imgParts | Where-Object { $_.type -eq "image_url" }).Count -ge 1
    if (-not ($hasText -and $hasImage)) {
        throw ("multimodal parts incomplete: " + ($imgParts | ConvertTo-Json -Compress -Depth 5))
    }
    Write-Host "    image reached model as content parts (text + image_url)"

    Step "retire generated memory cases"
    foreach ($caseId in @($createdCaseIds)) {
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/memory/cases/" + $caseId + "/status") -Headers $auth -Body @{ status = "retired" } | Out-Null
        [void]$createdCaseIds.Remove($caseId)
    }
    Write-Host "    memory cases retired"

    Write-Host ""
    Write-Host "PASS: AI knowledge E2E"
    Write-Host ("  app_id=" + $appId)
    Write-Host ("  session_id=" + $sessionId)
}
finally {
    foreach ($id in @($createdItemIds)) {
        try { Invoke-AiApi -ApiBase $ApiBase -Method DELETE -Path ("/api/ai/knowledge/items/" + $id) -Headers $auth | Out-Null } catch { }
    }
    foreach ($caseId in @($createdCaseIds)) {
        try { Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/memory/cases/" + $caseId + "/status") -Headers $auth -Body @{ status = "retired" } | Out-Null } catch { }
    }
    Unregister-AiMockProvider -ApiBase $ApiBase -Headers $auth
    Stop-AiMockProvider $mock
}
