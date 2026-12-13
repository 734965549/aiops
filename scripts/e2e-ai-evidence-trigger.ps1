# AI alert-triggered evidence collection E2E (batch G8, acceptance 9.23 note).
# Verifies the firing -> enqueue -> worker -> evidence chain in a closed environment:
#   fake huawei_cloud account (auth_type=none) serves metrics via the fake provider;
#   the postgres activity leg degrades honestly (no real RDS) and must NOT be
#   disguised as ok. Assertions:
#     1. firing webhook enqueues ai_evidence_collect_job collector=postgres_activity.v2
#        with frozen query_params (account/region/instance/window) + wrapped metric query;
#     2. worker finishes the job done; postgres leg reports a non-ok reason (honest);
#     3. the wrapped metric evidence IS persisted ok (fake provider) and linked to the
#        alert via obs_evidence_link relation=context;
#     4. evidence detail API replays the snapshot;
#     5. a second firing inside the cooldown window produces a frequency_limited skipped row.
# Requires: running API + postgres container reachable via docker exec.
param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$PgContainer = "aiops-postgres",
    [string]$PgUser = "aiops",
    [string]$PgDatabase = "aiops",
    [string]$SourceId = "e2e-evidence-trigger-src",
    [string]$WebhookSecret = "e2e-evidence-trigger-secret",
    [int]$WaitSeconds = 90
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/e2e-ai-mock-provider.ps1"

function Step([string]$Message) { Write-Host "==> $Message" }

function Invoke-PgScalar([string]$Sql) {
    $previousOutputEncoding = $OutputEncoding
    $OutputEncoding = [System.Text.UTF8Encoding]::new($false)
    try {
        $output = $Sql | & docker exec -i $PgContainer psql --username $PgUser --dbname $PgDatabase --no-align --tuples-only --no-psqlrc --quiet --file -
    }
    finally {
        $OutputEncoding = $previousOutputEncoding
    }
    if ($LASTEXITCODE -ne 0) { throw ("psql failed: " + ($output -join "`n")) }
    return ($output -join "`n").Trim()
}

Write-Host "== AI alert-triggered evidence collection E2E =="
Step "login as $Username"
$login = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

$accountId = ""
try {
    Step "create fake huawei_cloud account (auth_type=none)"
    $account = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/integrations/accounts" -Headers $auth -Body @{
        name = "E2E Evidence Trigger Fake"
        provider = "huawei_cloud"
        auth_type = "none"
        regions = @("cn-north-4")
        owner_team = "sre"
    }
    $accountId = [string]$account.account_id
    if (-not $accountId) { throw "create account response missing account_id" }

    Step "upsert alert source $SourceId"
    try {
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/alerts/sources" -Headers $auth -Body @{
            id = $SourceId
            name = "E2E Evidence Trigger Source"
            type = "prometheus_alertmanager"
            enabled = $true
            secret = $WebhookSecret
            environment = "prod"
        } | Out-Null
    } catch {
        Write-Host "    source may already exist, continue"
    }

    $startsAt = [DateTime]::UtcNow.AddMinutes(-10).ToString("yyyy-MM-ddTHH:mm:ssZ")
    $payload = @{
        status = "firing"
        alerts = @(
            @{
                status = "firing"
                fingerprint = "e2e-evidence-trigger-fp-001"
                labels = @{
                    alertname = "PostgresLongTransactionE2E"
                    severity = "critical"
                    ces_namespace = "SYS.RDS"
                    metric_name = "oldest_transaction_duration"
                    account_id = $accountId
                    region = "cn-north-4"
                    instance_id = "rds-e2e-inst-001"
                    cloud_resource_id = "rds-e2e-inst-001"
                }
                annotations = @{
                    summary = "E2E long transaction firing"
                    ces_filter = "average"
                    ces_operator = ">"
                    threshold = "300"
                }
                startsAt = $startsAt
            }
        )
    }

    Step "send firing webhook (postgres long transaction scene)"
    $ingest = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/alerts/ingest/alertmanager/" + $SourceId) -Headers @{
        "X-AIOPS-Webhook-Token" = $WebhookSecret
    } -Body $payload
    Write-Host ("    created=" + $ingest.created + " updated=" + $ingest.updated)

    Step "resolve alert id"
    $alertRows = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/alerts?source_id=" + $SourceId + "&active_only=true&page_size=5") -Headers $auth
    $alertRow = @($alertRows.items | Where-Object { $_.name -match "PostgresLongTransactionE2E" })[0]
    if (-not $alertRow) { throw "firing alert not found in list" }
    $alertId = [string]$alertRow.id
    Write-Host ("    alert_id=" + $alertId)

    Step "wait for evidence collect job (collector=postgres_activity.v2)"
    $jobJson = ""
    $deadline = [DateTime]::UtcNow.AddSeconds($WaitSeconds)
    while ([DateTime]::UtcNow -lt $deadline) {
        $jobJson = Invoke-PgScalar "SELECT row_to_json(j)::text FROM (SELECT job_id, collector, timing, status, reason, query_params FROM public.ai_evidence_collect_job WHERE alert_id = '$alertId' AND collector = 'postgres_activity.v2' ORDER BY created_at DESC LIMIT 1) j;"
        if ($jobJson) {
            $jobObj = $jobJson | ConvertFrom-Json
            if (@("done", "failed", "skipped") -contains [string]$jobObj.status) { break }
        }
        Start-Sleep -Seconds 2
    }
    if (-not $jobJson) { throw "no postgres_activity.v2 job row appeared within $WaitSeconds seconds" }
    $job = $jobJson | ConvertFrom-Json

    if ([string]$job.status -ne "done") {
        throw ("unexpected job status: " + $job.status + " reason=" + $job.reason)
    }
    # 采集业务失败落进证据状态、作业仍记 done——postgres 腿在封闭环境必须如实非 ok。
    $reason = [string]$job.reason
    if ($reason -match "^ok") {
        throw "postgres leg must not report ok in a closed environment without real RDS"
    }
    Write-Host ("    job done, honest postgres-leg reason: " + $reason)

    Step "verify frozen query coordinates"
    # query_params 为包装结构 {postgres:{...}, metric:{...}}（9.23.1：同时冻结同一告警指标查询）。
    $qp = $job.query_params
    if (-not $qp.postgres) { throw "query_params missing postgres leg" }
    if ([string]$qp.postgres.account_id -ne $accountId) { throw "query_params.postgres.account_id mismatch" }
    if ([string]$qp.postgres.region -ne "cn-north-4") { throw "query_params.postgres.region mismatch" }
    if ([string]$qp.postgres.instance_id -ne "rds-e2e-inst-001") { throw "query_params.postgres.instance_id mismatch" }
    if (-not $qp.metric -or [string]$qp.metric.metric -ne "oldest_transaction_duration") {
        throw "wrapped metric query missing from frozen query_params"
    }
    Write-Host "    query_params frozen: postgres coordinates + wrapped metric query"

    Step "verify metric evidence persisted and linked to alert"
    $linkJson = Invoke-PgScalar "SELECT row_to_json(x)::text FROM (SELECT l.evidence_id, l.relation, r.status, r.query_type FROM public.obs_evidence_link l JOIN public.obs_evidence_ref r ON r.evidence_id = l.evidence_id WHERE l.subject_type = 'alert' AND l.subject_id = '$alertId' AND l.relation = 'context') x;"
    if (-not $linkJson) { throw "no context-linked evidence for the alert" }
    $links = @($linkJson -split "`n" | Where-Object { $_ } | ForEach-Object { $_ | ConvertFrom-Json })
    $metricLink = @($links | Where-Object { [string]$_.query_type -match "metric" -and [string]$_.status -eq "ok" })[0]
    if (-not $metricLink) {
        throw ("no ok metric evidence linked to alert; links=" + ($links | ConvertTo-Json -Compress))
    }
    $evidenceId = [string]$metricLink.evidence_id
    Write-Host ("    metric evidence linked: " + $evidenceId)

    Step "replay evidence detail API"
    $detail = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/observability/evidence/" + $evidenceId) -Headers $auth
    if (-not $detail -or -not $detail.payload) { throw "evidence detail API did not replay payload" }
    Write-Host "    evidence detail replay ok"

    Step "re-fire inside cooldown -> expect frequency-limited skipped row"
    # 同一 fingerprint 重复触发：occurrence_count 递增产生新 dedup 键，
    # 入队尝试命中冷却期（首作业已完成、15min 内）落 frequency_limited skipped 行。
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path ("/api/alerts/ingest/alertmanager/" + $SourceId) -Headers @{
        "X-AIOPS-Webhook-Token" = $WebhookSecret
    } -Body $payload | Out-Null
    Start-Sleep -Seconds 3
    $skippedCount = Invoke-PgScalar "SELECT count(*) FROM public.ai_evidence_collect_job WHERE alert_id = '$alertId' AND collector = 'postgres_activity.v2' AND status = 'skipped' AND reason LIKE 'frequency_limited%';"
    if ([int]$skippedCount -lt 1) {
        throw "expected a frequency_limited skipped row after re-firing inside cooldown"
    }
    Write-Host ("    frequency_limited skipped rows: " + $skippedCount)

    Write-Host ""
    Write-Host "PASS: AI alert-triggered evidence collection E2E"
    Write-Host ("  alert_id=" + $alertId)
    Write-Host ("  job_id=" + [string]$job.job_id + " status=done")
    Write-Host ("  metric_evidence=" + $evidenceId)
    Write-Host "  postgres leg: honestly non-ok in closed env (real RDS verification stays in dev)"
}
finally {
    if ($accountId) {
        try {
            Invoke-AiApi -ApiBase $ApiBase -Method DELETE -Path ("/api/integrations/accounts/" + $accountId) -Headers $auth | Out-Null
        } catch {
            Write-Host ("    warn: remove fake account failed: " + $_.Exception.Message)
        }
    }
}
