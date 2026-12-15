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

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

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

Write-Host "==> pending_confirm task must not be leased"
$emptyLease = Invoke-Api -Method POST -Path "/api/executions/agents/$($agent.agent_id)/lease" -Headers $agentAuth -Body @{}
if ($emptyLease.task_id) {
    throw "agent leased task before confirm"
}
Write-Host "    lease empty as expected"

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
if ($task2.status -ne "pending_confirm") {
    throw "expected pending_confirm for override task, got $($task2.status)"
}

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

$badSpec = Invoke-Api -Method POST -Path "/api/executions/command-specs" -Headers $auth -Body @{
    name = "bad pipe spec"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "df -h | grep root"; timeout_seconds = 10
}
if ($badSpec.code -eq "OK") {
    throw "shell metachar in static template text must be rejected at authoring time"
}
Write-Host "    authoring closure rejects shell metacharacters"

$created = Invoke-Api -Method POST -Path "/api/executions/command-specs" -Headers $auth -Body @{
    command_spec_id = $specId
    name = "E2E 受控规格"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "df -h {mount_point}"; timeout_seconds = 10
    argument_schema = @{ type = "object"; properties = @{ mount_point = @{ type = "string" } }; required = @("mount_point") }
    description = "e2e managed spec"
}
if ($created.code -ne "OK") {
    throw "create command spec failed: $($created.code) $($created.message)"
}
if ($created.data.enabled -ne $false) {
    throw "create must force enabled=false even for admin"
}
if ($created.data.command_spec_id -ne $specId) {
    throw "explicit command_spec_id not honored"
}
Write-Host "    create ok (forced disabled): $specId"

$undeclared = Invoke-Api -Method POST -Path "/api/executions/command-specs" -Headers $auth -Body @{
    name = "undeclared placeholder"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "df -h {mount_point} {ghost}"; timeout_seconds = 10
    argument_schema = @{ type = "object"; properties = @{ mount_point = @{ type = "string" } } }
}
if ($undeclared.code -eq "OK") {
    throw "undeclared placeholder reference must be rejected at authoring time"
}
Write-Host "    authoring closure rejects undeclared placeholders"

# 禁用态规格不可用：agent 任务创建引用必须失败（loadEnabledCommandSpec fail-closed）。
$disabledUse = Invoke-Api -Method POST -Path "/api/executions/tasks" -Headers $auth -Body @{
    name = "use disabled spec"; source_type = "manual"; operation_type = "command"
    execution_mode = "agent"; command_spec_id = $specId
    arguments = @{ mount_point = "/" }; risk_level = "high"
}
if ($disabledUse.code -eq "OK") {
    throw "disabled spec must not be usable for new tasks"
}
Write-Host "    disabled spec rejected for new task creation"

$updated = Invoke-Api -Method PATCH -Path "/api/executions/command-specs/$specId" -Headers $auth -Body @{
    description = "e2e managed spec v2"; timeout_seconds = 20
}
if ($updated.code -ne "OK" -or $updated.data.description -ne "e2e managed spec v2" -or $updated.data.timeout_seconds -ne 20) {
    throw "patch update failed: $($updated.code) $($updated.message)"
}
Write-Host "    patch update ok"

$enabled = Invoke-Api -Method POST -Path "/api/executions/command-specs/$specId/enable" -Headers $auth
if ($enabled.code -ne "OK" -or $enabled.data.enabled -ne $true) {
    throw "enable failed: $($enabled.code) $($enabled.message)"
}
$disabled = Invoke-Api -Method POST -Path "/api/executions/command-specs/$specId/disable" -Headers $auth
if ($disabled.code -ne "OK" -or $disabled.data.enabled -ne $false) {
    throw "disable failed: $($disabled.code) $($disabled.message)"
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

Write-Host "==> E2E execution agent passed"
