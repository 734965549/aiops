# AI topology weave E2E (adr-huawei-native-first-sync W3 + W5 rollback + W-fix-4 semantics).
#
# Full chain: fake huawei account sync -> mock provider weave scenario -> manual trigger
# -> batch finalizes success -> tiered edge counters -> ai_weave edges visible in topology
# -> batch audit fields complete -> rollback deletes run edges + idempotent repeat.
#
# W-fix-4 semantics note: mock's located_in vpc edge is derivation-covered by construction
# and correctly suppressed as already_present (not persisted) — persisted ai_weave edges
# are the hypothesis depends_on type-pairing edges. Verified-tier live exercise shifted to
# unit/integration matrices by design (any field-match-verifiable edge is a derivation copy).
#
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-topology-weave.ps1

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [int]$MockPort = 18081
)

$ErrorActionPreference = "Stop"

. (Join-Path $PSScriptRoot "e2e-ai-mock-provider.ps1")

function Invoke-Api {
    param(
        [string]$Method,
        [string]$Path,
        [hashtable]$Headers = @{},
        $Body = $null
    )
    return Invoke-AiApi -ApiBase $ApiBase -Method $Method -Path $Path -Headers $Headers -Body $Body
}

function WaitWeaveRun {
    param(
        [hashtable]$Headers,
        [string]$RunId,
        [int]$IntervalMs = 1000,
        [int]$TimeoutMs = 90000
    )
    $deadline = [System.Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $page = Invoke-Api -Method GET -Path "/api/assets/topology/weave-runs?page=1&page_size=20" -Headers $Headers
        $run = @($page.items | Where-Object { $_.run_id -eq $RunId }) | Select-Object -First 1
        if ($run -and $run.status -ne "running") {
            return $run
        }
        if ($deadline.ElapsedMilliseconds -gt $TimeoutMs) {
            throw "weave run $RunId still running after ${TimeoutMs}ms"
        }
        Start-Sleep -Milliseconds $IntervalMs
    }
}

function Remove-CloudSyncApplication {
    param(
        [hashtable]$Headers,
        [string]$ApplicationId
    )
    if (-not $ApplicationId) { return }
    $pageSize = 100
    $page = 1
    $fetched = 0
    $total = 0
    $resourceIds = @()
    do {
        $resources = Invoke-Api -Method GET -Path ("/api/assets/applications/" + $ApplicationId + "/resources?page=$page&page_size=$pageSize") -Headers $Headers
        $total = [int]$resources.total
        $items = @($resources.items)
        $resourceIds += @($items | Where-Object { $_.source -eq "cloud_sync" } | ForEach-Object { $_.id })
        $fetched += $items.Count
        $page++
    } while ($fetched -lt $total -and $items.Count -gt 0)
    foreach ($resourceId in @($resourceIds | Select-Object -Unique)) {
        Invoke-Api -Method DELETE -Path ("/api/assets/resources/" + $resourceId) -Headers $Headers | Out-Null
    }
    Invoke-Api -Method DELETE -Path ("/api/assets/applications/" + $ApplicationId) -Headers $Headers | Out-Null
}

$mock = $null
$providerRegistered = $false
$accountId = $null
$appId = $null

try {
    Write-Host "==> login as $Username"
    $login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
        username = $Username
        password = $Password
    }
    $auth = @{ Authorization = "Bearer $($login.access_token)" }

    Write-Host "==> start ai mock provider on 127.0.0.1:$MockPort"
    $mock = Start-AiMockProvider -Port $MockPort
    Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -Port $MockPort | Out-Null
    $providerRegistered = $true

    Write-Host "==> create fake huawei_cloud account and sync inventory"
    $account = Invoke-Api -Method POST -Path "/api/integrations/accounts" -Headers $auth -Body @{
        name = "E2E Weave Fake"
        provider = "huawei_cloud"
        auth_type = "none"
        regions = @("cn-north-4")
        owner_team = "sre"
    }
    $accountId = $account.account_id
    if (-not $accountId) {
        throw "create account response missing account_id"
    }
    $batch = Invoke-Api -Method POST -Path "/api/assets/sync" -Headers $auth -Body @{
        account_id = $accountId
    }
    $deadline = [System.Diagnostics.Stopwatch]::StartNew()
    while ($batch.status -eq "running") {
        if ($deadline.ElapsedMilliseconds -gt 60000) {
            throw "sync batch still running after 60s"
        }
        Start-Sleep -Milliseconds 1000
        $batch = Invoke-Api -Method GET -Path "/api/assets/sync/batches/$($batch.batch_id)" -Headers $auth
    }
    if ($batch.status -ne "success") {
        throw "sync batch failed: $($batch.status)"
    }
    $appId = $batch.application_id
    Write-Host ("    synced application_id=" + $appId)

    Write-Host "==> trigger topology weave run"
    $run = Invoke-Api -Method POST -Path "/api/assets/topology/weave-runs" -Headers $auth -Body @{}
    if (-not $run.run_id) {
        throw "weave trigger response missing run_id"
    }
    if ($run.status -ne "running") {
        throw "expected weave status running immediately after trigger, got $($run.status)"
    }
    if ($run.trigger_type -ne "manual") {
        throw "expected trigger_type manual, got $($run.trigger_type)"
    }
    Write-Host ("    run_id=" + $run.run_id)

    Write-Host "==> wait for weave run completion"
    $run = WaitWeaveRun -Headers $auth -RunId $run.run_id
    if ($run.status -ne "success") {
        throw "expected weave run success, got $($run.status) message=$($run.message)"
    }
    if (-not $run.provider_id -or -not $run.model) {
        throw "run missing model identity fields"
    }
    if ([int]$run.tokens_used -le 0) {
        throw "run missing token accounting"
    }
    if ([int]$run.resource_count -lt 1 -or [int]$run.batch_count -lt 1) {
        throw "run missing input scale counters"
    }
    if (-not $run.finished_at) {
        throw "run missing finished_at"
    }
    $totalEdges = [int]$run.edges_verified + [int]$run.edges_inferred + [int]$run.edges_hypothesis
    Write-Host ("    edges verified/inferred/hypothesis = " + $run.edges_verified + "/" + $run.edges_inferred + "/" + $run.edges_hypothesis + " already_present=" + $run.edges_already_present + " tokens=" + $run.tokens_used)
    # W-fix-4: derivation-covered re-proposals surface as already_present (>0 when mock emits vpc edge)

    Write-Host "==> verify ai_weave edges visible in application topology"
    $topology = Invoke-Api -Method GET -Path ("/api/assets/topology?application_id=" + $appId) -Headers $auth
    $weaveEdges = @($topology.edges | Where-Object { $_.origin -eq "ai_weave" })
    if ($totalEdges -gt 0 -and $weaveEdges.Count -lt 1) {
        throw "expected ai_weave edges in topology when run reported $totalEdges edges"
    }
    if ($totalEdges -gt 0) {
        $sample = $weaveEdges[0]
        if (-not $sample.trust_level) {
            throw "weave edge missing trust_level in topology projection"
        }
        Write-Host ("    ai_weave edges in topology: " + $weaveEdges.Count + " sample trust=" + $sample.trust_level)
    } else {
        Write-Host "    no edges proposed (empty weave output tolerated for this inventory shape)"
    }

    Write-Host "==> verify weave run list endpoint shape"
    $runs = Invoke-Api -Method GET -Path "/api/assets/topology/weave-runs?page=1&page_size=5" -Headers $auth
    if (-not $runs.items -or $runs.items.Count -lt 1) {
        throw "weave run list empty after completed run"
    }
    $listed = @($runs.items | Where-Object { $_.run_id -eq $run.run_id }) | Select-Object -First 1
    if (-not $listed) {
        throw "completed run not present in list endpoint"
    }
    foreach ($field in @("batches_completed", "batches_failed", "batches_capped", "edges_dropped_invalid", "edges_conflict_yield", "edges_already_present", "triggered_by")) {
        if ($null -eq $listed.$field) {
            throw "run list row missing audit field $field"
        }
    }

    Write-Host "==> rollback weave run (W5) and verify edge removal"
    $rollback = Invoke-Api -Method POST -Path ("/api/assets/topology/weave-runs/" + $run.run_id + "/rollback") -Headers $auth -Body (@{} | ConvertTo-Json)
    if ($null -eq $rollback.edges_deleted) {
        throw "rollback response missing edges_deleted"
    }
    if ($rollback.already_rolled_back) {
        throw "first rollback must not be marked already_rolled_back"
    }
    if (-not $rollback.run.rolled_back_at -or -not $rollback.run.rolled_back_by) {
        throw "rollback response run projection missing rolled_back stamp"
    }
    Write-Host ("    rollback edges_deleted=" + $rollback.edges_deleted)

    Write-Host "==> verify rollback idempotency"
    $repeat = Invoke-Api -Method POST -Path ("/api/assets/topology/weave-runs/" + $run.run_id + "/rollback") -Headers $auth -Body (@{} | ConvertTo-Json)
    if (-not $repeat.already_rolled_back) {
        throw "repeat rollback must be idempotent already_rolled_back=true"
    }
    if ([int]$repeat.edges_deleted -ne 0) {
        throw "repeat rollback must delete 0 edges"
    }

    if ($totalEdges -gt 0) {
        Write-Host "==> verify weave edges removed from topology after rollback"
        $topologyAfter = Invoke-Api -Method GET -Path ("/api/assets/topology?application_id=" + $appId) -Headers $auth
        $remaining = @($topologyAfter.edges | Where-Object { $_.origin -eq "ai_weave" })
        if ($remaining.Count -gt 0) {
            throw "expected 0 ai_weave edges after rollback, got " + $remaining.Count
        }
        Write-Host "    ai_weave edges after rollback: 0"
    }

    Write-Host ""
    Write-Host "PASS: AI topology weave E2E verification completed"
}
finally {
    if ($appId) {
        try { Remove-CloudSyncApplication -Headers $auth -ApplicationId $appId } catch { Write-Warning "cleanup application failed: $_" }
    }
    if ($accountId) {
        try { Invoke-Api -Method DELETE -Path "/api/integrations/accounts/$accountId" -Headers $auth | Out-Null } catch { Write-Warning "cleanup account failed: $_" }
    }
    if ($providerRegistered) {
        try { Unregister-AiMockProvider -ApiBase $ApiBase -Headers $auth } catch { Write-Warning "cleanup provider failed: $_" }
    }
    if ($mock) {
        try { Stop-AiMockProvider -Mock $mock } catch { Write-Warning "cleanup mock failed: $_" }
    }
}
