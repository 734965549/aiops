# RDS for PostgreSQL history evidence E2E (requires migration 0061 and a long-transaction alert).
# Uses the alert's existing integration account; no database credential is printed or persisted by this script.
# Required Huawei IAM actions:
#   rds:instance:getHistorySession / rds:instance:getWaitEvent / rds:instance:getTopSql
#   rds:log:getSlowLogs / rds:log:getErrorLogs (postgres_db_log evidence, optional but validated when present)
param(
    [Parameter(Mandatory = $true)][string]$AlertId,
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [int]$MockPort = 18084,
    [string]$MockBaseUrl = ""
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/e2e-ai-mock-provider.ps1"

function Step([string]$Message) { Write-Host "==> $Message" }

Write-Host "== RDS PostgreSQL history evidence E2E =="
Step "login as $Username"
$login = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }
$mock = $null
try {
    if ([string]::IsNullOrWhiteSpace($MockBaseUrl)) {
        Step "start scripted mock model on port $MockPort"
        $mock = Start-AiMockProvider -Port $MockPort
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -Port $MockPort | Out-Null
    } else {
        Step "use external mock model at $MockBaseUrl"
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -BaseUrl $MockBaseUrl | Out-Null
    }

    $context = @{ page = "postgres-history-e2e"; page_title = "PostgreSQL 历史会话验收"; alert_id = $AlertId; time_range = "1h" }
    $session = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/chat/sessions" -Headers $auth -Body @{
        title = "E2E PostgreSQL 历史会话"
        context = $context
    }
    $sessionId = [string]$session.session_id

    Step "collect history through the alert's existing cloud account"
    $sent = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/ai/chat/sessions/" + $sessionId + "/messages") -Headers $auth -Body @{
        content = "请根据 RDS 历史会话证据分析长事务原因，不要猜测。"
        context = $context
    }
    $call = $sent.tool_calls | Where-Object { $_.tool_code -eq 'postgres.activity.query' } | Select-Object -First 1
    if (-not $call) {
        throw 'postgres.activity.query was not executed; verify alert labels and RDS instance id'
    }
    if ([string]$call.status -ne "ok") {
        throw ("history collection failed: status=" + $call.status + " reason=" + $call.reason + "; check rds:instance:getHistorySession / getWaitEvent / getTopSql and instance history-session support")
    }
    $diagnosis = $sent.answer.diagnosis
    if (-not $diagnosis -or -not $diagnosis.root_cause) {
        throw "structured diagnosis is missing"
    }
    $appLogCoverage = @($diagnosis.evidence_coverage.items | Where-Object { $_.evidence -eq "application_logs" } | Select-Object -First 1)
    if (-not $appLogCoverage) {
        throw "coverage must include application_logs item"
    }
    # v2 profile 权威语义：application_logs 属 application_cause_required 组
    # （证据完备性 design §6.5——该组满足应用原因才可能由假设进入推断，
    # 但不阻断根因分类）；脚本此前断言 optional 是 v1 口径的过时漂移。
    if ([string]$appLogCoverage.level -ne "application_cause_required") {
        throw ("application_logs must be application_cause_required in v2 profile, got " + $appLogCoverage.level)
    }
    $appLogEvidenceId = [string]$appLogCoverage.evidence_id
    if ([string]$diagnosis.root_cause.code -eq "idle_in_transaction") {
        if ([string]$diagnosis.root_cause.status -ne "confirmed") {
            throw ("idle transaction category must be confirmed by direct session evidence, got " + $diagnosis.root_cause.status)
        }
        if (-not ([string]$diagnosis.root_cause.statement).Contains("仍未定")) {
            throw "confirmed category must not claim the application-level reason"
        }
        if ([string]::IsNullOrWhiteSpace($appLogEvidenceId) -and (@($diagnosis.missing_evidence) -notcontains "application_logs")) {
            throw "idle transaction diagnosis must request application logs when no application log evidence was collected"
        }
        if (-not [string]::IsNullOrWhiteSpace($appLogEvidenceId) -and (@($diagnosis.missing_evidence) -contains "application_logs")) {
            throw "application_logs must leave missing_evidence once application log evidence is ok"
        }
    }
    if ([string]$diagnosis.root_cause.code -eq "lock_wait") {
        if ([string]$diagnosis.root_cause.status -ne "suspected") {
            throw ("lock_wait must remain suspected, got " + $diagnosis.root_cause.status)
        }
        $rootEvidenceIds = @($diagnosis.root_cause.evidence_ids)
        if ($rootEvidenceIds.Count -lt 2) {
            throw "lock_wait must cite both postgres_activity and independent postgres_lock evidence"
        }
        $lockFact = @($diagnosis.facts | Where-Object { [string]$_.pointer -like '/edges/*' } | Select-Object -First 1)
        if (-not $lockFact) {
            throw "lock_wait must include a /edges/{i} fact backed by postgres_lock evidence"
        }
        if (([string]$diagnosis.root_cause.statement).Contains("终止会话") -or ([string]$diagnosis.root_cause.statement).Contains("kill")) {
            throw "lock_wait must not assert whether sessions should be killed"
        }
    }
    if ((@($diagnosis.missing_evidence) -contains "postgres_lock") -and [string]$diagnosis.root_cause.code -eq "lock_wait") {
        throw "lock_wait must not be suspected when postgres_lock evidence is missing"
    }

    Step "validate postgres_db_log evidence (slow/error logs)"
    # domain.ToolCall 不持久化 observation data，db log 证据通过 coverage 索引的
    # evidence_id 经证据详情 API 回放校验（与前端证据抽屉同一路径）。
    $dbLogCoverage = @($diagnosis.evidence_coverage.items | Where-Object { $_.evidence -eq "postgres_db_logs" } | Select-Object -First 1)
    if (-not $dbLogCoverage) {
        throw "coverage must include postgres_db_logs item"
    }
    if ([string]$dbLogCoverage.level -ne "optional") {
        throw "postgres_db_logs must stay optional and never block classification"
    }
    $dbLogEvidenceId = [string]$dbLogCoverage.evidence_id
    if ([string]::IsNullOrWhiteSpace($dbLogEvidenceId)) {
        Write-Host ("  db_log coverage status=" + $dbLogCoverage.status + " reason=" + $dbLogCoverage.reason + " (no snapshot this window); skipping payload assertions")
    } else {
        $detail = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/observability/evidence/" + $dbLogEvidenceId) -Headers $auth
        $dbLog = $detail.payload
        if (-not $dbLog) {
            throw "db log evidence payload must be replayable via evidence detail API"
        }
        if ([string]$dbLog.schema_version -ne "ai.postgres_db_log.v1") {
            throw ("unexpected db log schema: " + $dbLog.schema_version)
        }
        if ([string]$dbLog.status -ne "ok") {
            throw ("db log snapshot status must be ok when evidence id present, got " + $dbLog.status)
        }
        $dbSlowLogs = @()
        if ($null -ne $dbLog.slow_logs) { $dbSlowLogs = @($dbLog.slow_logs) }
        $dbErrorLogs = @()
        if ($null -ne $dbLog.error_logs) { $dbErrorLogs = @($dbLog.error_logs) }
        foreach ($slow in $dbSlowLogs) {
            if ([string]::IsNullOrWhiteSpace([string]$slow.sql_hash)) {
                throw "slow log entries must carry sql_hash instead of raw SQL"
            }
            if ([string]$slow.client_address -match "^\d+\.\d+\.\d+\.\d+$") {
                throw "client address must be masked to network segment, not full IP"
            }
        }
        foreach ($errLog in $dbErrorLogs) {
            $joined = ([string]$errLog.content_summary + " " + [string]$errLog.detail_summary).ToLower()
            if ($joined.Contains("statement:")) {
                throw "error log must never persist STATEMENT content"
            }
            if ($joined -match '\b(insert into|update|delete from)\b') {
                throw "error log must never persist raw SQL text"
            }
            if ([string]::IsNullOrWhiteSpace([string]$errLog.error_class)) {
                throw "error log entries must carry deterministic error_class"
            }
        }
        foreach ($lim in @($dbLog.limitations)) {
            Write-Host ("  db_log_limitation=" + $lim)
        }
        Write-Host ("  db_log_status=" + $dbLog.status + " slow=" + $dbSlowLogs.Count + "/" + $dbLog.slow_log_total_count + " error=" + $dbErrorLogs.Count + "/" + $dbLog.error_log_total_count + " evidence_id=" + $dbLogEvidenceId)
    }


    Step "validate application_log evidence (ai.application_log.v1)"
    if ([string]::IsNullOrWhiteSpace($appLogEvidenceId)) {
        Write-Host ("  application_log coverage status=" + $appLogCoverage.status + " reason=" + $appLogCoverage.reason + " (no snapshot this window); skipping payload assertions")
    } else {
        $appDetail = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/observability/evidence/" + $appLogEvidenceId) -Headers $auth
        $appLog = $appDetail.payload
        if (-not $appLog) {
            throw "application log evidence payload must be replayable via evidence detail API"
        }
        if ([string]$appLog.schema_version -ne "ai.application_log.v1") {
            throw ("unexpected application log schema: " + $appLog.schema_version)
        }
        if ([string]$appLog.status -ne "ok") {
            throw ("application log snapshot status must be ok when evidence id present, got " + $appLog.status)
        }
        # payload 对空数组使用 omitempty；PowerShell 中 @($null).Count 是 1，
        # 必须先显式归一化，不能把“entries 字段缺失”误判为一条日志。
        $appLogEntries = @()
        if ($null -ne $appLog.entries) { $appLogEntries = @($appLog.entries) }
        foreach ($entry in $appLogEntries) {
            $body = [string]$entry.body_summary
            if ($body.Length -gt 300) {
                throw "application log body_summary must not exceed 300 characters"
            }
            if ($body -match '\b(?:\d{1,3}\.){3}\d{1,3}(?!/24\b)') {
                throw "application log IPv4 addresses must be masked to /24"
            }
        }
        if ($appLogEntries.Count -gt 0) {
            $appFact = @($diagnosis.facts | Where-Object { [string]$_.evidence_id -eq $appLogEvidenceId -and [string]$_.pointer -like '/entries/*' } | Select-Object -First 1)
            if (-not $appFact) {
                throw "non-empty application log evidence must produce /entries/{i} diagnosis facts"
            }
        }
        foreach ($lim in @($appLog.limitations)) {
            Write-Host ("  application_log_limitation=" + $lim)
        }
        Write-Host ("  application_log_status=" + $appLog.status + " entries=" + $appLogEntries.Count + " account=" + $appLog.account_id + " services=" + (@($appLog.query.matched_services) -join ",") + " evidence_id=" + $appLogEvidenceId)
        if ($appLogEntries.Count -eq 0) {
            Write-Host ("  application_log_zero_entries service_candidates=" + (@($appLog.query.service_candidates) -join ",") + "; exact service.name match returned no rows")
        }
    }

    Write-Host ""
    Write-Host "PASS: RDS PostgreSQL history evidence E2E"
    Write-Host ("  tool_summary=" + $call.summary)
    Write-Host ("  root_status=" + $diagnosis.root_cause.status + " root_code=" + $diagnosis.root_cause.code)
    Write-Host ("  evidence_ids=" + ($diagnosis.root_cause.evidence_ids -join ","))
    Write-Host ("  missing_evidence=" + ($diagnosis.missing_evidence -join ","))
    foreach ($fact in @($diagnosis.facts | Select-Object -First 6)) {
        Write-Host ("  fact=" + $fact.statement + " [" + $fact.evidence_id + $fact.pointer + "]")
    }
}
finally {
    Unregister-AiMockProvider -ApiBase $ApiBase -Headers $auth
    Stop-AiMockProvider $mock
}
