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
    if ([string]$diagnosis.root_cause.code -eq "idle_in_transaction") {
        if ([string]$diagnosis.root_cause.status -ne "confirmed") {
            throw ("idle transaction category must be confirmed by direct session evidence, got " + $diagnosis.root_cause.status)
        }
        if (-not ([string]$diagnosis.root_cause.statement).Contains("仍未定")) {
            throw "confirmed category must not claim the application-level reason"
        }
        if (@($diagnosis.missing_evidence) -notcontains "application_logs") {
            throw "idle transaction diagnosis must request application logs for the unfinished transaction reason"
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
        foreach ($slow in @($dbLog.slow_logs)) {
            if ([string]::IsNullOrWhiteSpace([string]$slow.sql_hash)) {
                throw "slow log entries must carry sql_hash instead of raw SQL"
            }
            if ([string]$slow.client_address -match "^\d+\.\d+\.\d+\.\d+$") {
                throw "client address must be masked to network segment, not full IP"
            }
        }
        foreach ($errLog in @($dbLog.error_logs)) {
            $joined = ([string]$errLog.content_summary + " " + [string]$errLog.detail_summary).ToLower()
            if ($joined.Contains("statement:")) {
                throw "error log must never persist STATEMENT content"
            }
            if ($joined -match '(insert into|update|delete from)') {
                throw "error log must never persist raw SQL text"
            }
            if ([string]::IsNullOrWhiteSpace([string]$errLog.error_class)) {
                throw "error log entries must carry deterministic error_class"
            }
        }
        foreach ($lim in @($dbLog.limitations)) {
            Write-Host ("  db_log_limitation=" + $lim)
        }
        Write-Host ("  db_log_status=" + $dbLog.status + " slow=" + @($dbLog.slow_logs).Count + "/" + $dbLog.slow_log_total_count + " error=" + @($dbLog.error_logs).Count + "/" + $dbLog.error_log_total_count + " evidence_id=" + $dbLogEvidenceId)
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
