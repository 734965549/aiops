# Execution Agent E2E verification (requires PostgreSQL + running API + migrations through 0022).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-execution-agent.ps1

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$RegisterToken = $(if ($env:EXEC_AGENT_REGISTER_TOKEN) { $env:EXEC_AGENT_REGISTER_TOKEN } else { "dev-agent-register-token" }),
    [string]$RunId = $(if ($env:E2E_RUN_ID) { $env:E2E_RUN_ID } else { [Guid]::NewGuid().ToString("N").Substring(0, 8) }),
    [string]$MediumId = "",
    [string]$AgentId = ""
)

$ErrorActionPreference = "Stop"

if ([string]::IsNullOrWhiteSpace($MediumId)) {
    $MediumId = "med-e2e-jumpbox-$RunId"
}
if ([string]::IsNullOrWhiteSpace($AgentId)) {
    $AgentId = "agent-e2e-jumpbox-$RunId"
}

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

function Invoke-ApiExpectFail {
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
        $json = $resp.Content | ConvertFrom-Json
        if ($json.code -eq "OK") {
            throw "expected failure but got OK for $Method $Path"
        }
        return $json
    } catch {
        if ($_.Exception.Response) {
            $raw = $_.ErrorDetails.Message
            if ([string]::IsNullOrWhiteSpace($raw)) {
                $reader = New-Object System.IO.StreamReader($_.Exception.Response.GetResponseStream())
                try {
                    $raw = $reader.ReadToEnd()
                } finally {
                    $reader.Dispose()
                }
            }
            return ($raw | ConvertFrom-Json)
        }
        throw
    }
}

function Invoke-E2ECleanupRequest {
    param(
        [string]$Method,
        [string]$Path,
        [string]$Label
    )
    try {
        Invoke-Api -Method $Method -Path $Path -Headers $script:auth | Out-Null
        Write-Host ("    cleaned " + $Label)
    } catch {
        Write-Warning ("cleanup " + $Label + " failed: " + $_.Exception.Message)
    }
}

function Invoke-E2EExecutionResourceCleanup {
    if ($null -eq $script:auth) {
        return
    }
    Write-Host "==> cleanup E2E-owned execution resources (best effort)"
    foreach ($cleanupAgent in @($script:agent, $script:agent2)) {
        if ($cleanupAgent -and $cleanupAgent.agent_id) {
            Invoke-E2ECleanupRequest -Method POST -Path "/api/executions/agents/$($cleanupAgent.agent_id)/disable" -Label "agent $($cleanupAgent.agent_id)"
        }
    }
    $cleanupMediaIds = @()
    foreach ($cleanupMedium in @($script:medium, $script:medium2, $script:mediumDev, $script:mediumTH)) {
        if ($cleanupMedium -and $cleanupMedium.medium_id) {
            $cleanupMediaIds += $cleanupMedium.medium_id
        }
    }
    foreach ($cleanupMediumId in @($cleanupMediaIds | Select-Object -Unique)) {
        Invoke-E2ECleanupRequest -Method POST -Path "/api/executions/media/$cleanupMediumId/disable" -Label "medium $cleanupMediumId"
    }
    $cleanupTemplateIds = @()
    foreach ($cleanupTemplate in @($script:tpl, $script:tplRetry)) {
        if ($cleanupTemplate -and $cleanupTemplate.template -and $cleanupTemplate.template.template_id) {
            $cleanupTemplateIds += $cleanupTemplate.template.template_id
        }
    }
    foreach ($cleanupTemplateId in @($cleanupTemplateIds | Select-Object -Unique)) {
        Invoke-E2ECleanupRequest -Method DELETE -Path "/api/runbooks/templates/$cleanupTemplateId" -Label "runbook template $cleanupTemplateId"
    }
    if ($script:created -and $script:created.command_spec_id) {
        Invoke-E2ECleanupRequest -Method POST -Path "/api/executions/command-specs/$($script:created.command_spec_id)/disable" -Label "command spec $($script:created.command_spec_id)"
    }
}

trap {
    try {
        Invoke-E2EExecutionResourceCleanup
    } catch {
        Write-Warning ("cleanup dispatcher failed: " + $_.Exception.Message)
    }
    throw $_
}

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

# 批次 L5c：high/critical 任务创建自动进入 pending_approval——准备第二管理员身份作为审批人。
# 四眼守卫禁止创建人自审，复用 admin 自身无法完成审批流，必须独立审批身份。
Write-Host "==> batch L5c: seed approver user (admin role) for approval flow"
$approverName = "approver_exec_e2e_$RunId"
$approverCreated = Invoke-Api -Method POST -Path "/api/identity/admin/users" -Headers $auth -Body @{
    username = $approverName
    password = "ApproverE2e!12345"
    display_name = "E2E Execution Approver"
    email = "$approverName@example.com"
}
$rolePage = Invoke-Api -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $auth
$adminRole = $rolePage.items | Where-Object { $_.code -eq "admin" } | Select-Object -First 1
if (-not $adminRole) { throw "admin role not found for approver binding" }
Invoke-Api -Method PUT -Path ("/api/identity/admin/users/" + $approverCreated.id + "/roles") -Headers $auth -Body @{ role_ids = @($adminRole.id) } | Out-Null
$approverLogin = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $approverName
    password = "ApproverE2e!12345"
}
$approverAuth = @{ Authorization = "Bearer $($approverLogin.access_token)" }
Write-Host ("    approver user ready: " + $approverName)

# L5c 审批通过 helper：四眼自审拒绝断言 + 审批人放行 + 状态推进断言。
function Approve-ExecutionTask {
    param(
        [string]$TaskId,
        [string]$ApprovalId
    )
    Write-Host ("==> L5c approval flow for task " + $TaskId)
    $selfDecide = Invoke-ApiExpectFail -Method POST -Path "/api/approvals/$ApprovalId/decide" -Headers $auth -Body @{
        approve = $true
        comment = "self approval must be rejected"
    }
    if ($selfDecide.code -ne "PERMISSION_DENIED") {
        throw "expected PERMISSION_DENIED for applicant self-approve (four-eyes), got $($selfDecide.code)"
    }
    Write-Host "    four-eyes guard rejects creator self-approval"
    $decided = Invoke-Api -Method POST -Path "/api/approvals/$ApprovalId/decide" -Headers $approverAuth -Body @{
        approve = $true
        comment = "e2e approved"
    }
    if ($decided.status -ne "approved") {
        throw "expected approval approved, got $($decided.status)"
    }
    $afterApprove = Invoke-Api -Method GET -Path "/api/executions/tasks/$TaskId" -Headers $auth
    if ($afterApprove.task.status -ne "pending_confirm") {
        throw "expected task pending_confirm after approval, got $($afterApprove.task.status)"
    }
    Write-Host "    approved -> task advanced to pending_confirm"
}

Write-Host "==> create execution medium"
$medium = Invoke-Api -Method POST -Path "/api/executions/media" -Headers $auth -Body @{
    medium_id = $MediumId
    name = "E2E Jumpbox"
    medium_type = "jumpbox"
    environment = "prod"
    region = "cn-north-4"
    network_zone = "prod-vpc-a"
    capabilities = @("linux.command.readonly")
    enabled = $true
}
$mediumId = $medium.medium_id
Write-Host ("    medium_id=" + $mediumId)

Write-Host "==> register fake execution agent"
$agent = Invoke-Api -Method POST -Path "/api/executions/agents/register" -Headers @{ "X-Register-Token" = $RegisterToken } -Body @{
    agent_id = $AgentId
    medium_id = $mediumId
    version = "0.1.0-e2e"
    capabilities = @("linux.command.readonly")
}
$agentAuth = @{ Authorization = "Bearer $($agent.agent_token)" }
Write-Host ("    agent_id=" + $agent.agent_id)

Write-Host "==> agent heartbeat"
Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/heartbeat" -Headers $agentAuth -Body @{
    status = "online"
    running_tasks = 0
    free_slots = 2
    version = "0.1.0-e2e"
} | Out-Null

Write-Host "==> create agent-mode execution task"
$task = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "E2E disk check"
    source_type = "manual"
    operation_type = "command"
    environment = "prod"
    execution_mode = "agent"
    medium_id = $mediumId
    command_spec_id = "cmd_linux_disk_usage"
    arguments = @{ mount_point = "/" }
    risk_level = "high"
}
$taskId = $task.task_id
Write-Host ("    task_id=" + $taskId + " status=" + $task.status)

# 批次 L5c：high 风险创建进入审批中而非待确认。
if ($task.status -ne "pending_approval") {
    throw "expected pending_approval for high risk task, got $($task.status)"
}
if (-not $task.approval_id) {
    throw "expected approval_id in create response"
}
Write-Host ("    approval gate engaged: approval_id=" + $task.approval_id)

Write-Host "==> pending_approval task must not be leased"
$emptyLease = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/lease" -Headers $agentAuth -Body @{}
if ($emptyLease.task_id) {
    throw "agent leased task before approval"
}
Write-Host "    lease empty as expected"

Write-Host "==> confirm must be rejected while pending_approval"
$earlyConfirm = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks/$taskId/confirm" -Headers $auth -Body @{
    confirm = $true
    confirm_text = "CONFIRM"
}
Write-Host ("    confirm rejected while pending_approval: " + $earlyConfirm.code)

Approve-ExecutionTask -TaskId $taskId -ApprovalId $task.approval_id

Write-Host "==> confirm task"
$confirmed = Invoke-Api -Method POST -Path "/api/executions/tasks/$taskId/confirm" -Headers $auth -Body @{
    confirm = $true
    confirm_text = "CONFIRM"
}
if ($confirmed.status -ne "pending_execute") {
    throw "expected pending_execute after confirm, got $($confirmed.status)"
}

Write-Host "==> agent lease task"
$lease = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/lease" -Headers $agentAuth -Body @{}
if (-not $lease.lease_id -or -not $lease.task_id) {
    throw "expected lease payload"
}
Write-Host ("    lease_id=" + $lease.lease_id)

Write-Host "==> lease response carries renewal fields (batch J3)"
if (-not $lease.expires_at -or -not $lease.lease_ttl_seconds) {
    throw "expected expires_at/lease_ttl_seconds in lease response"
}

Write-Host "==> renew lease"
$renewed = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/lease/renew" -Headers $agentAuth -Body @{
    lease_id = $lease.lease_id
    step_id = $lease.step_id
}
if ($renewed.lease_id -ne $lease.lease_id) {
    throw "renew response lease_id mismatch"
}
if (-not $renewed.expires_at -or $renewed.expires_at -lt $lease.expires_at) {
    throw "renewed expires_at must not move backwards: before=$($lease.expires_at) after=$($renewed.expires_at)"
}
Write-Host ("    renewed expires_at=" + $renewed.expires_at)

Write-Host "==> renew with foreign lease_id must be rejected"
$badRenew = Invoke-ApiExpectFail -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/lease/renew" -Headers $agentAuth -Body @{
    lease_id = "lease-nonexistent"
    step_id = $lease.step_id
}
if ($badRenew.code -ne "NOT_FOUND") {
    throw "expected NOT_FOUND for foreign lease renew, got $($badRenew.code)"
}

Write-Host "==> append stdout log"
Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/logs" -Headers $agentAuth -Body @{
    lease_id = $lease.lease_id
    step_id = $lease.step_id
    stream = "stdout"
    sequence = 1
    content = "Filesystem Size Used Avail Use% Mounted on`n/dev/root 40G 24G 16G 61% /"
} | Out-Null

Write-Host "==> append log with sensitive pattern (server-side redaction)"
Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/logs" -Headers $agentAuth -Body @{
    lease_id = $lease.lease_id
    step_id = $lease.step_id
    stream = "stdout"
    sequence = 2
    content = "connect ok password=never-store-me end"
} | Out-Null

Write-Host "==> report success result"
$result = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/result" -Headers $agentAuth -Body @{
    lease_id = $lease.lease_id
    step_id = $lease.step_id
    status = "success"
    exit_code = 0
    result_summary = "根分区使用率 61%"
}
if ($result.task.status -ne "success") {
    throw "expected task success, got $($result.task.status)"
}

Write-Host "==> renew after result settlement must be rejected (lease released)"
$lateRenew = Invoke-ApiExpectFail -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/lease/renew" -Headers $agentAuth -Body @{
    lease_id = $lease.lease_id
    step_id = $lease.step_id
}
if ($lateRenew.code -ne "FAILED_PRECONDITION") {
    throw "expected FAILED_PRECONDITION for released lease renew, got $($lateRenew.code)"
}
Write-Host "    released lease renewal correctly rejected"

# 9.5.8：用户侧日志读取与双重脱敏断言（此前 E2E 只写不读）。
Write-Host "==> read back task logs and verify redaction"
$logList = Invoke-Api -Method GET -Path "/api/executions/tasks/$taskId/logs?step_id=$($lease.step_id)" -Headers $auth
if (-not $logList.items -or $logList.items.Count -lt 2) {
    throw "expected at least 2 log entries, got $($logList.items.Count)"
}
$firstLog = @($logList.items | Where-Object { $_.sequence -eq 1 })[0]
if (-not $firstLog -or $firstLog.content -notmatch "61%") {
    throw "first stdout log content mismatch"
}
$sensitiveLog = @($logList.items | Where-Object { $_.sequence -eq 2 })[0]
if (-not $sensitiveLog) {
    throw "sensitive-pattern log entry missing"
}
if ($sensitiveLog.content -match "never-store-me") {
    throw "server-side redaction failed: plaintext password visible in log read-back"
}
if ($sensitiveLog.content -notmatch "\[REDACTED\]") {
    throw "expected [REDACTED] marker in redacted log content, got: $($sensitiveLog.content)"
}
if (-not $sensitiveLog.redacted) {
    throw "expected redacted=true on sensitive log entry"
}
Write-Host "    redaction verified ([REDACTED] applied, plaintext absent)"

Write-Host "==> log read without step_id must be rejected"
$noStep = Invoke-ApiExpectFail -Method GET -Path "/api/executions/tasks/$taskId/logs" -Headers $auth
if ($noStep.code -ne "INVALID_ARGUMENT") {
    throw "expected INVALID_ARGUMENT for missing step_id, got $($noStep.code)"
}

# 9.5.9：终态重复上报幂等——首次已更新 step/task 并释放租约，
# 重复请求必须幂等返回当前详情，不改变终态事实。
Write-Host "==> repeat result report on terminal task (idempotent)"
$repeat = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$taskId/result" -Headers $agentAuth -Body @{
    lease_id = $lease.lease_id
    step_id = $lease.step_id
    status = "success"
    exit_code = 0
    result_summary = "根分区使用率 61%"
}
if ($repeat.task.status -ne "success") {
    throw "expected repeated result to keep task success, got $($repeat.task.status)"
}
if ($repeat.task.finished_at -ne $result.task.finished_at) {
    throw "terminal repeat mutated finished_at: $($result.task.finished_at) -> $($repeat.task.finished_at)"
}
if ($repeat.task.result_summary -ne $result.task.result_summary) {
    throw "terminal repeat mutated result_summary"
}
Write-Host "    terminal repeat idempotent (status/finished_at unchanged)"

Write-Host "==> invalid arguments rejected"
$bad = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "bad task"
    source_type = "manual"
    operation_type = "command"
    execution_mode = "agent"
    medium_id = $mediumId
    command_spec_id = "cmd_linux_disk_usage"
    arguments = @{ mount_point = "/; rm -rf /" }
    risk_level = "high"
}
if ($bad.code -ne "INVALID_ARGUMENT") {
    throw "expected INVALID_ARGUMENT for bad arguments"
}

# 批次 J4：确认时介体覆盖与维度组合匹配（execution-contract 5.1/5.3）。
Write-Host "==> batch J4: seed media for override and filter assertions"
$medium2 = Invoke-Api -Method POST -Path "/api/executions/media" -Headers $auth -Body @{
    medium_id = "med-e2e-jumpbox2-$RunId"
    name = "E2E Jumpbox 2"
    medium_type = "jumpbox"
    environment = "prod"
    region = "cn-north-4"
    capabilities = @("linux.command.readonly")
    enabled = $true
}
$mediumDev = Invoke-Api -Method POST -Path "/api/executions/media" -Headers $auth -Body @{
    medium_id = "med-e2e-jumpbox-dev-$RunId"
    name = "E2E Jumpbox Dev"
    medium_type = "jumpbox"
    environment = "dev"
    capabilities = @("linux.command.readonly")
    enabled = $true
}
$mediumTH = Invoke-Api -Method POST -Path "/api/executions/media" -Headers $auth -Body @{
    medium_id = "med-e2e-th-$RunId"
    name = "E2E Target Host"
    medium_type = "target_host"
    environment = "prod"
    enabled = $true
}

Write-Host "==> media list command_spec_id compatibility filter"
$compat = Invoke-Api -Method GET -Path "/api/executions/media?command_spec_id=cmd_linux_disk_usage&page_size=100" -Headers $auth
$compatIds = @($compat.items | ForEach-Object { $_.medium_id })
if ($compatIds -notcontains $mediumId) {
    throw "compatible filter must include primary jumpbox medium"
}
if ($compatIds -notcontains $medium2.medium_id) {
    throw "compatible filter must include second jumpbox medium"
}
if ($compatIds -contains $mediumTH.medium_id) {
    throw "compatible filter must exclude target_host medium for jumpbox-only spec"
}
Write-Host "    filter keeps jumpbox media, excludes target_host"

Write-Host "==> create second agent task on primary medium (dimension-constrained)"
$task2 = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "E2E override task"
    source_type = "manual"
    operation_type = "command"
    environment = "prod"
    region = "cn-north-4"
    execution_mode = "agent"
    medium_id = $mediumId
    command_spec_id = "cmd_linux_disk_usage"
    arguments = @{ mount_point = "/" }
    risk_level = "high"
}
$task2Id = $task2.task_id
if ($task2.status -ne "pending_approval") {
    throw "expected pending_approval for override task, got $($task2.status)"
}
Approve-ExecutionTask -TaskId $task2Id -ApprovalId $task2.approval_id

Write-Host "==> explicit medium conflicting with task environment must be rejected at create"
$dimConflict = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "E2E dimension conflict task"
    source_type = "manual"
    operation_type = "command"
    environment = "prod"
    execution_mode = "agent"
    medium_id = $mediumDev.medium_id
    command_spec_id = "cmd_linux_disk_usage"
    arguments = @{ mount_point = "/" }
    risk_level = "high"
}
if ($dimConflict.code -ne "FAILED_PRECONDITION") {
    throw "expected FAILED_PRECONDITION for dimension-conflicting explicit medium, got $($dimConflict.code)"
}
Write-Host "    explicit dimension conflict rejected at create"

Write-Host "==> confirm override to dev medium must be rejected (dimension conflict)"
$devOverride = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks/$task2Id/confirm" -Headers $auth -Body @{
    confirm = $true
    confirm_text = "CONFIRM"
    medium_id = $mediumDev.medium_id
}
if ($devOverride.code -ne "FAILED_PRECONDITION") {
    throw "expected FAILED_PRECONDITION for dev override, got $($devOverride.code)"
}

Write-Host "==> confirm with valid medium override"
$confirmed2 = Invoke-Api -Method POST -Path "/api/executions/tasks/$task2Id/confirm" -Headers $auth -Body @{
    confirm = $true
    confirm_text = "CONFIRM"
    medium_id = $medium2.medium_id
}
if ($confirmed2.status -ne "pending_execute") {
    throw "expected pending_execute after override confirm, got $($confirmed2.status)"
}
if ($confirmed2.medium_id -ne $medium2.medium_id) {
    throw "task medium must switch to override target, got $($confirmed2.medium_id)"
}
$detail2 = Invoke-Api -Method GET -Path "/api/executions/tasks/$task2Id" -Headers $auth
$forwardSteps = @($detail2.steps | Where-Object { (-not $_.phase) -or $_.phase -eq "forward" })
if ($forwardSteps.Count -ne 1 -or $forwardSteps[0].medium_id -ne $medium2.medium_id) {
    throw "step medium must switch atomically with task, got $($forwardSteps[0].medium_id)"
}
Write-Host "    override confirmed: task+step medium switched atomically"

Write-Host "==> finish override task through medium2 agent"
$agent2 = Invoke-Api -Method POST -Path "/api/executions/agents/register" -Headers @{ "X-Register-Token" = $RegisterToken } -Body @{
    agent_id = "agent-e2e-jumpbox2-$RunId"
    medium_id = $medium2.medium_id
    version = "0.1.0-e2e"
    capabilities = @("linux.command.readonly")
}
$agent2Auth = @{ Authorization = "Bearer $($agent2.agent_token)" }
Invoke-Api -Method POST -Path "/api/executions/agents/$($agent2.agent_id)/heartbeat" -Headers $agent2Auth -Body @{
    status = "online"
    running_tasks = 0
    free_slots = 1
    version = "0.1.0-e2e"
} | Out-Null
$lease2 = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent2.agent_id)/lease" -Headers $agent2Auth -Body @{}
if (-not $lease2.lease_id -or $lease2.task_id -ne $task2Id) {
    throw "expected medium2 agent to lease override task $task2Id, got task=$($lease2.task_id) lease=$($lease2.lease_id)"
}
$result2 = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent2.agent_id)/tasks/$task2Id/result" -Headers $agent2Auth -Body @{
    lease_id = $lease2.lease_id
    step_id = $lease2.step_id
    status = "success"
    exit_code = 0
    result_summary = "override task finished"
}
if ($result2.task.status -ne "success") {
    throw "override task must finish successfully, got $($result2.task.status)"
}
Write-Host "    override task terminal on medium2"

# 9.5.11：审计断言——register/heartbeat 落在 execution_agent 资源类型，
# dispatch/agent_log/agent_result（与批次 J3 lease_renewed）落在 execution 资源类型（resource_id=task_id）。
# 业务摘要关键字段必须可追踪；agent token 明文、静态注册令牌与日志正文不得进入审计 payload。
Write-Host "==> audit assertions for agent control plane (9.5.11)"

$regAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution_agent&resource_id=$($agent.agent_id)&action=register&page_size=20" -Headers $auth
if (-not $regAudits.items -or $regAudits.items.Count -lt 1) {
    throw "register audit missing for $($agent.agent_id)"
}
$regAudit = $regAudits.items[0]
if ($regAudit.payload.agent_id -ne $agent.agent_id -or $regAudit.payload.medium_id -ne $mediumId) {
    throw "register audit payload must carry agent_id/medium_id summary: $($regAudit.payload | ConvertTo-Json -Depth 8 -Compress)"
}

$hbAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution_agent&resource_id=$($agent.agent_id)&action=heartbeat&page_size=20" -Headers $auth
if (-not $hbAudits.items -or $hbAudits.items.Count -lt 1) {
    throw "heartbeat audit missing for $($agent.agent_id)"
}
if (-not $hbAudits.items[0].payload.status) {
    throw "heartbeat audit payload must carry status summary"
}

$dispAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution&resource_id=$taskId&action=dispatch&page_size=20" -Headers $auth
if (-not $dispAudits.items -or $dispAudits.items.Count -lt 1) {
    throw "dispatch audit missing for $taskId"
}
$dispAudit = $dispAudits.items[0]
foreach ($field in @("lease_id", "step_id", "agent_id", "medium_id", "command_spec_id")) {
    if (-not $dispAudit.payload.$field) {
        throw "dispatch audit payload missing $field"
    }
}
if ($dispAudit.payload.agent_id -ne $agent.agent_id -or $dispAudit.payload.lease_id -ne $lease.lease_id) {
    throw "dispatch audit payload does not match the lease facts"
}

$logAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution&resource_id=$taskId&action=agent_log&page_size=20" -Headers $auth
if (-not $logAudits.items -or $logAudits.items.Count -lt 2) {
    throw "agent_log audits missing (expected at least 2 for two appended entries), got $($logAudits.items.Count)"
}
foreach ($field in @("lease_id", "step_id", "stream", "sequence")) {
    if ($null -eq $logAudits.items[0].payload.$field) {
        throw "agent_log audit payload missing $field"
    }
}

$resultAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution&resource_id=$taskId&action=agent_result&page_size=20" -Headers $auth
if (-not $resultAudits.items -or $resultAudits.items.Count -lt 1) {
    throw "agent_result audit missing for $taskId"
}
$resultAudit = $resultAudits.items[0]
if ($null -eq $resultAudit.payload.exit_code -or -not $resultAudit.payload.status -or $resultAudit.payload.agent_id -ne $agent.agent_id) {
    throw "agent_result audit payload must carry exit_code/status/agent_id summary"
}

$renewAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution&resource_id=$taskId&action=lease_renewed&page_size=20" -Headers $auth
if (-not $renewAudits.items -or $renewAudits.items.Count -lt 1) {
    throw "lease_renewed audit missing for $taskId (batch J3 renewal was exercised)"
}
Write-Host "    business summaries present (register/heartbeat/dispatch/agent_log/agent_result/lease_renewed)"

# 负向断言：敏感事实不进入任何一条审计 payload——agent token 明文、静态注册令牌、
# 日志正文（含已被服务端脱敏的敏感串原文与普通 stdout 内容）。
$allPayloads = @($regAudits.items) + @($hbAudits.items) + @($dispAudits.items) + @($logAudits.items) + @($resultAudits.items) + @($renewAudits.items)
$payloadBlob = ($allPayloads | ForEach-Object { $_.payload | ConvertTo-Json -Depth 10 -Compress }) -join "`n"
foreach ($secret in @($agent.agent_token, $RegisterToken, "never-store-me", "/dev/root 40G")) {
    if ($secret -and $payloadBlob.Contains($secret)) {
        throw "audit payload leaks sensitive content: $($secret.Substring(0, [Math]::Min(12, $secret.Length)))..."
    }
}
if ($payloadBlob.Contains('"content"')) {
    throw "agent_log audit payload must not carry log content field at all"
}
Write-Host "    sensitive token/log content absent from audit payloads"

# 批次 L5b：受控脚本库管理面正向流——创建强制 disabled、闭集校验拒绝、
# 部分更新、启停、审计四动作；快照语义（在途任务不受影响）不在本脚本覆盖。
Write-Host "==> batch L5b: command spec admin CRUD flow"
$specId = "cmd_e2e_$RunId"

# 批次 L5d 修复：本段此前把 Invoke-Api（成功返回 data、失败直接 throw）当成信封返回值使用——
# 首个负向用例就会因 throw 中止脚本，正向用例的 .code 判定恒不成立。脚本从未活体执行所以没暴露；
# 现按 helper 语义拆分：负向用 Invoke-ApiExpectFail（若意外成功自身会 throw），正向直接读 data。
$badSpec = Invoke-ApiExpectFail -Method POST -Path "/api/executions/command-specs" -Headers $auth -Body @{
    name = "bad pipe spec"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "df -h | grep root"; timeout_seconds = 10
}
Write-Host ("    authoring closure rejects shell metacharacters: " + $badSpec.code)

$created = Invoke-Api -Method POST -Path "/api/executions/command-specs" -Headers $auth -Body @{
    command_spec_id = $specId
    name = "E2E 受控规格"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "df -h {mount_point}"; timeout_seconds = 10
    argument_schema = @{ type = "object"; properties = @{ mount_point = @{ type = "string" } }; required = @("mount_point") }
    description = "e2e managed spec"
}
if ($created.enabled -ne $false) {
    throw "create must force enabled=false even for admin"
}
if ($created.command_spec_id -ne $specId) {
    throw "explicit command_spec_id not honored"
}
# 回读持久化事实：响应来自内存对象，只有回读才能证明库里确实是 disabled（批次 L5d：GORM Create 曾把 false 替换为 true）。
$reread = Invoke-Api -Method GET -Path "/api/executions/command-specs/$specId" -Headers $auth
if ($reread.enabled -ne $false) {
    throw "persisted spec must be disabled after create (GORM default-tag regression), got enabled=$($reread.enabled)"
}
Write-Host "    create ok (forced disabled, persisted disabled): $specId"

$undeclared = Invoke-ApiExpectFail -Method POST -Path "/api/executions/command-specs" -Headers $auth -Body @{
    name = "undeclared placeholder"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "df -h {mount_point} {ghost}"; timeout_seconds = 10
    argument_schema = @{ type = "object"; properties = @{ mount_point = @{ type = "string" } } }
}
Write-Host ("    authoring closure rejects undeclared placeholders: " + $undeclared.code)

# 禁用态规格不可用：agent 任务创建引用必须失败（loadEnabledCommandSpec fail-closed）。
$disabledUse = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "use disabled spec"; source_type = "manual"; operation_type = "command"
    execution_mode = "agent"; command_spec_id = $specId
    arguments = @{ mount_point = "/" }; risk_level = "high"
}
Write-Host ("    disabled spec rejected for new task creation: " + $disabledUse.code)

$updated = Invoke-Api -Method PATCH -Path "/api/executions/command-specs/$specId" -Headers $auth -Body @{
    description = "e2e managed spec v2"; timeout_seconds = 20
}
if ($updated.description -ne "e2e managed spec v2" -or $updated.timeout_seconds -ne 20) {
    throw "patch update failed: description=$($updated.description) timeout=$($updated.timeout_seconds)"
}
Write-Host "    patch update ok"

$enabled = Invoke-Api -Method POST -Path "/api/executions/command-specs/$specId/enable" -Headers $auth
if ($enabled.enabled -ne $true) {
    throw "enable failed: enabled=$($enabled.enabled)"
}
$disabled = Invoke-Api -Method POST -Path "/api/executions/command-specs/$specId/disable" -Headers $auth
if ($disabled.enabled -ne $false) {
    throw "disable failed: enabled=$($disabled.enabled)"
}
Write-Host "    enable/disable ok"

foreach ($action in @("create", "update", "enable", "disable")) {
    $specAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution_command_spec&resource_id=$specId&action=$action&page_size=5" -Headers $auth
    if (-not $specAudits.items -or $specAudits.items.Count -lt 1) {
        throw "command spec audit missing for action $action"
    }
}
$createAudits = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution_command_spec&resource_id=$specId&action=create&page_size=5" -Headers $auth
if ($createAudits.items[0].payload.command_template -ne "df -h {mount_point}") {
    throw "create audit payload must carry full template text"
}
Write-Host "    audit create/update/enable/disable present with template payload"

# 批次 L5d/L5e/L5f：Runbook 编排控制全链——模板声明经 API 回显（含依赖图往返不丢失）、
# 失败容忍、条件跳过、failed 步骤手动重试（CONFIRM 门槛）、并发度上限快照。
# 活体执行留 dev（需 API+PG 环境；本机无库时脚本仅做 PSParser 语法校验）。
Write-Host "==> batch L5d-L5f: runbook orchestration controls"

function Get-AdvanceableTask {
    param([string]$TaskId, $Created)
    # high/critical 先审批；medium 及以上随后需 CONFIRM；low 直达 pending_execute。
    $status = $Created.status
    if ($status -eq "pending_approval") {
        Approve-ExecutionTask -TaskId $TaskId -ApprovalId $Created.approval_id
        $status = "pending_confirm"
    }
    if ($status -eq "pending_confirm") {
        Invoke-Api -Method POST -Path "/api/executions/tasks/$TaskId/confirm" -Headers $auth -Body @{
            confirm = $true; confirm_text = "CONFIRM"
        } | Out-Null
    }
}

function Get-StepByOrder {
    param($Detail, [int]$Order)
    return ($Detail.steps | Where-Object { $_.step_order -eq $Order -and ($_.phase -ne "rollback") } | Select-Object -First 1)
}

function Lease-OneStep {
    param([string]$TaskId)
    $l = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/lease" -Headers $agentAuth -Body @{}
    if (-not $l.lease_id) { throw "expected a leasable step for task $TaskId, lease was empty" }
    if ($l.task_id -ne $TaskId) { throw "leased a different task ($($l.task_id)); expected $TaskId (leftover pending task from an earlier section?)" }
    return $l
}

function Report-OneStep {
    param([string]$TaskId, $Lease, [string]$Status, [int]$ExitCode, [string]$Summary)
    return (Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$TaskId/result" -Headers $agentAuth -Body @{
        lease_id = $Lease.lease_id; step_id = $Lease.step_id
        status = $Status; exit_code = $ExitCode; result_summary = $Summary
    })
}

$selector = @{ medium_type = "jumpbox"; environment = "prod" }
function New-OrchStep {
    param([int]$Order, [string]$Name, [int[]]$DependsOn = @(), [bool]$ContinueOnFail = $false, $Condition = $null)
    $s = @{
        step_order = $Order; name = $Name; action_type = "command"; risk_level = "low"
        command_spec_id = "cmd_linux_disk_usage"; medium_selector = $selector
        default_parameters = @{ mount_point = "/" }; continue_on_fail = $ContinueOnFail
    }
    if ($DependsOn.Count -gt 0) { $s.depends_on = $DependsOn }
    if ($null -ne $Condition) { $s.condition = $Condition }
    return $s
}

# 1. 非法声明写入期拒绝（闭集语法 + 仅可引用传递依赖祖先 + 并发度范围）。
$badCond = Invoke-ApiExpectFail -Method POST -Path "/api/runbooks/templates" -Headers $auth -Body @{
    name = "bad-cond-$RunId"; operation_type = "runbook"; risk_level = "low"; enabled = $true
    steps = @((New-OrchStep -Order 1 -Name "a"), (New-OrchStep -Order 2 -Name "b" -DependsOn @(1) -Condition @{ eval = "1+1" }))
}
$badAncestor = Invoke-ApiExpectFail -Method POST -Path "/api/runbooks/templates" -Headers $auth -Body @{
    name = "bad-anc-$RunId"; operation_type = "runbook"; risk_level = "low"; enabled = $true
    steps = @((New-OrchStep -Order 1 -Name "a"), (New-OrchStep -Order 2 -Name "b"),
        (New-OrchStep -Order 3 -Name "c" -DependsOn @(1) -Condition @{ path = "steps.2.status"; op = "eq"; value = "success" }))
}
$badParallel = Invoke-ApiExpectFail -Method POST -Path "/api/runbooks/templates" -Headers $auth -Body @{
    name = "bad-par-$RunId"; operation_type = "runbook"; risk_level = "low"; enabled = $true; max_parallel = 99
    steps = @((New-OrchStep -Order 1 -Name "a"))
}
Write-Host ("    authoring rejects: free-text condition=" + $badCond.code + ", non-ancestor reference=" + $badAncestor.code + ", max_parallel>32=" + $badParallel.code)

# 2. 合法 DAG：1(失败容忍) -> {2 主流程, 3 恢复(条件: 1 failed), 4 校验(条件: 1 success)}。
$tpl = Invoke-Api -Method POST -Path "/api/runbooks/templates" -Headers $auth -Body @{
    name = "e2e-orch-$RunId"; operation_type = "runbook"; risk_level = "low"; enabled = $true; max_parallel = 2
    steps = @(
        (New-OrchStep -Order 1 -Name "optional probe" -ContinueOnFail $true),
        (New-OrchStep -Order 2 -Name "main" -DependsOn @(1)),
        (New-OrchStep -Order 3 -Name "heal" -DependsOn @(1) -Condition @{ path = "steps.1.status"; op = "eq"; value = "failed" }),
        (New-OrchStep -Order 4 -Name "verify" -DependsOn @(2) -Condition @{ path = "steps.1.status"; op = "eq"; value = "success" })
    )
}
$tplId = $tpl.template.template_id
$tplDetail = Invoke-Api -Method GET -Path "/api/runbooks/templates/$tplId" -Headers $auth
$s3 = $tplDetail.steps | Where-Object { $_.step_order -eq 3 } | Select-Object -First 1
$s1 = $tplDetail.steps | Where-Object { $_.step_order -eq 1 } | Select-Object -First 1
if ($tplDetail.template.max_parallel -ne 2 -or -not $s1.continue_on_fail -or $s3.condition.op -ne "eq" -or @($s3.depends_on) -notcontains 1) {
    throw "template detail must echo max_parallel/continue_on_fail/condition/depends_on (dependency graph round trip)"
}
Write-Host "    template detail echoes orchestration declarations and depends_on"

# 3. 失败容忍 + 条件跳过：步骤 1 失败被容忍 -> 2/3 并行放行 -> 4 因条件 false 被跳过 -> 任务 success。
$orch = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "E2E orchestration"; source_type = "manual"; runbook_template_id = $tplId
    execution_mode = "agent"; environment = "prod"
}
$orchId = $orch.task_id
Get-AdvanceableTask -TaskId $orchId -Created $orch
$orchDetail = Invoke-Api -Method GET -Path "/api/executions/tasks/$orchId" -Headers $auth
if ($orchDetail.task.max_parallel -ne 2) { throw "task must snapshot template max_parallel=2, got $($orchDetail.task.max_parallel)" }
$l1 = Lease-OneStep -TaskId $orchId
Report-OneStep -TaskId $orchId -Lease $l1 -Status "failed" -ExitCode 1 -Summary "optional probe failed" | Out-Null
$mid = Invoke-Api -Method GET -Path "/api/executions/tasks/$orchId" -Headers $auth
if ($mid.task.status -ne "running") { throw "tolerated failure must not terminalize the task, got $($mid.task.status)" }
if ((Get-StepByOrder -Detail $mid -Order 1).status -ne "failed") { throw "tolerated step must stay honestly failed" }
$verifyMid = Get-StepByOrder -Detail $mid -Order 4
if ($verifyMid.status -ne "pending") { throw "verify must remain pending before step 2 completes (condition evaluation waits for dependencies), got $($verifyMid.status)" }
Write-Host "    tolerated failure unblocked downstream branches; verify still waits for its dependency"

# 并发度上限 2：步骤 2 与 3 同时可执行，两次 lease 都应成功，且各自带来不同步骤。
$l2 = Lease-OneStep -TaskId $orchId
$l3 = Lease-OneStep -TaskId $orchId
if ($l2.step_id -eq $l3.step_id) { throw "parallel branches must lease distinct steps" }
Report-OneStep -TaskId $orchId -Lease $l2 -Status "success" -ExitCode 0 -Summary "branch ok" | Out-Null
$final = Report-OneStep -TaskId $orchId -Lease $l3 -Status "success" -ExitCode 0 -Summary "branch ok"
if ($final.task.status -ne "success") { throw "task with only tolerated failure + skipped step must succeed, got $($final.task.status)" }
$skipped = Get-StepByOrder -Detail $final -Order 4
if ($skipped.status -ne "skipped") { throw "verify must be skipped after step 2 completes (condition: step 1 success is false), got $($skipped.status)" }
if ([string]$skipped.output.skip_reason -ne "condition_false") { throw "skipped step must carry skip_reason=condition_false" }
Write-Host "    verify skipped after dependencies settled (condition_false)"
if ($final.task.result_summary -ne "步骤统计：成功 2，跳过 1（1 个步骤失败已按 continue_on_fail 容忍）") { throw "tolerated failure summary must use phase statistics: $($final.task.result_summary)" }
Write-Host "    task success with tolerated failure surfaced in summary"

foreach ($action in @("step_skipped")) {
    $a = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution&resource_id=$orchId&action=$action&page_size=5" -Headers $auth
    if (-not $a.items -or $a.items.Count -lt 1) { throw "audit $action missing for $orchId" }
}

# 4. 手动重试：硬失败 -> task failed -> 重试（CONFIRM 门槛）-> 新轮次成功 -> 下游解锁 -> task success。
$tplRetry = Invoke-Api -Method POST -Path "/api/runbooks/templates" -Headers $auth -Body @{
    name = "e2e-retry-$RunId"; operation_type = "runbook"; risk_level = "low"; enabled = $true
    steps = @((New-OrchStep -Order 1 -Name "deploy"), (New-OrchStep -Order 2 -Name "verify" -DependsOn @(1)))
}
$retryTask = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "E2E retry"; source_type = "manual"; runbook_template_id = $tplRetry.template.template_id
    execution_mode = "agent"; environment = "prod"
}
$retryId = $retryTask.task_id
Get-AdvanceableTask -TaskId $retryId -Created $retryTask
$r1 = Lease-OneStep -TaskId $retryId
Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$retryId/logs" -Headers $agentAuth -Body @{
    lease_id = $r1.lease_id; step_id = $r1.step_id; stream = "stdout"; sequence = 1; content = "attempt one output"
} | Out-Null
Report-OneStep -TaskId $retryId -Lease $r1 -Status "failed" -ExitCode 2 -Summary "deploy failed" | Out-Null
$failedDetail = Invoke-Api -Method GET -Path "/api/executions/tasks/$retryId" -Headers $auth
if ($failedDetail.task.status -ne "failed") { throw "expected failed before retry, got $($failedDetail.task.status)" }

$retryStepId = (Get-StepByOrder -Detail $failedDetail -Order 1).id
if ($failedDetail.task.risk_level -ne "low") {
    $noConfirm = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks/$retryId/steps/$retryStepId/retry" -Headers $auth -Body @{}
    Write-Host ("    retry without CONFIRM rejected for risk " + $failedDetail.task.risk_level + ": " + $noConfirm.code)
}
$notRetryable = Invoke-ApiExpectFail -Method POST -Path "/api/executions/tasks/$retryId/steps/$((Get-StepByOrder -Detail $failedDetail -Order 2).id)/retry" -Headers $auth -Body @{ confirm_text = "CONFIRM" }
Write-Host ("    never-run downstream step is not retryable: " + $notRetryable.code)

$retried = Invoke-Api -Method POST -Path "/api/executions/tasks/$retryId/steps/$retryStepId/retry" -Headers $auth -Body @{ confirm_text = "CONFIRM" }
if ($retried.task.status -ne "running") { throw "retry must revive the task, got $($retried.task.status)" }
$retriedStep = Get-StepByOrder -Detail $retried -Order 1
if ($retriedStep.status -ne "pending" -or $retriedStep.attempt -ne 2) { throw "retried step must be pending attempt 2, got $($retriedStep.status)/$($retriedStep.attempt)" }
Write-Host "    retry revived the task: step pending, attempt=2"

$r2 = Lease-OneStep -TaskId $retryId
if ($r2.step_id -ne $r1.step_id) { throw "retried step must be leased again" }
Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/tasks/$retryId/logs" -Headers $agentAuth -Body @{
    lease_id = $r2.lease_id; step_id = $r2.step_id; stream = "stdout"; sequence = 1; content = "attempt two output"
} | Out-Null
Report-OneStep -TaskId $retryId -Lease $r2 -Status "success" -ExitCode 0 -Summary "deploy ok" | Out-Null
$r3 = Lease-OneStep -TaskId $retryId
Report-OneStep -TaskId $retryId -Lease $r3 -Status "success" -ExitCode 0 -Summary "verify ok" | Out-Null
$retryFinal = Invoke-Api -Method GET -Path "/api/executions/tasks/$retryId" -Headers $auth
if ($retryFinal.task.status -ne "success") { throw "retry then success must finish the task, got $($retryFinal.task.status)" }

# 历史轮次日志保留并带轮次标记（sequence 在新轮次重新从 1 起，不得覆盖旧日志）。
$logs = Invoke-Api -Method GET -Path "/api/executions/tasks/$retryId/logs?step_id=$retryStepId" -Headers $auth
$attempts = @($logs.items | ForEach-Object { $_.attempt }) | Sort-Object -Unique
if ($attempts.Count -ne 2 -or $attempts[0] -ne 1 -or $attempts[1] -ne 2) { throw "logs must keep both attempts, got attempts=$($attempts -join ',')" }
$retryAudit = Invoke-Api -Method GET -Path "/api/audits?resource_type=execution&resource_id=$retryId&action=step_retry&page_size=5" -Headers $auth
if (-not $retryAudit.items -or $retryAudit.items[0].payload.previous_error -ne "deploy failed" -or $retryAudit.items[0].payload.attempt -ne 2) {
    throw "step_retry audit must carry attempt and the previous attempt's error"
}
Write-Host "    retry audited; both attempts' logs preserved"

Invoke-E2EExecutionResourceCleanup

Write-Host "==> E2E execution agent passed"
