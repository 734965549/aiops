# One-click dockerized evidence-collection E2E entry (batch G8, acceptance 9.23 note).
#
# Brings up an isolated compose stack (project aiops-e2e: postgres + redis + api + scripted
# mock provider container), waits for readiness, then runs in order:
#   1. scripts/e2e-ai-evidence.ps1          - metric evidence snapshot hash chain (9.2 系)
#   2. scripts/e2e-ai-evidence-trigger.ps1  - alert-triggered collection chain (9.23 系)
# and tears the stack down (down -v) unless -KeepStack is given.
#
# Honest boundary: the postgres activity leg cannot succeed without a real RDS instance;
# the trigger script asserts it degrades honestly (non-ok), full RDS verification stays in dev.
#
# Usage:
#   powershell -File scripts/e2e-evidence-docker.ps1            # full run + teardown
#   powershell -File scripts/e2e-evidence-docker.ps1 -KeepStack # keep stack for debugging
param(
    [switch]$KeepStack,
    [switch]$SkipBuild,
    [int]$ReadyTimeoutSeconds = 300
)

$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
$composeFiles = @(
    "-f", "deployments/docker-compose.yml",
    "-f", "deployments/docker-compose.dev.yml",
    "-f", "deployments/docker-compose.e2e-evidence.yml"
)
$project = "aiops-e2e"
$apiBase = "http://127.0.0.1:8081"
$mockBase = "http://127.0.0.1:18081"
$providerBase = "http://ai-e2e-mock:18081/v1"

function Step([string]$Message) { Write-Host "==> $Message" }

function Invoke-Compose {
    param([string[]]$ComposeArgs)
    Push-Location $repoRoot
    try {
        & docker compose -p $project @composeFiles @ComposeArgs
        if ($LASTEXITCODE -ne 0) { throw "docker compose $($ComposeArgs -join ' ') failed (exit $LASTEXITCODE)" }
    }
    finally {
        Pop-Location
    }
}

function Test-ApiReady {
    try {
        $resp = Invoke-RestMethod -Method Get -Uri "$apiBase/readyz" -TimeoutSec 5
        return ($resp.data.status -eq "ready")
    } catch {
        return $false
    }
}

Write-Host "== dockerized evidence E2E (project $project) =="

Step "check docker daemon"
& docker info | Out-Null
if ($LASTEXITCODE -ne 0) { throw "docker daemon is not reachable; start Docker Desktop first" }

$failed = $null
try {
    Step "compose up (isolated project $project)"
    $upArgs = @("up", "-d")
    if (-not $SkipBuild) { $upArgs += "--build" }
    Invoke-Compose -ComposeArgs $upArgs

    Step "wait for api readyz (timeout ${ReadyTimeoutSeconds}s)"
    $deadline = [DateTime]::UtcNow.AddSeconds($ReadyTimeoutSeconds)
    $ready = $false
    while ([DateTime]::UtcNow -lt $deadline) {
        if (Test-ApiReady) { $ready = $true; break }
        Start-Sleep -Seconds 3
    }
    if (-not $ready) {
        Invoke-Compose -ComposeArgs @("logs", "--tail", "80", "api")
        throw "api did not become ready within $ReadyTimeoutSeconds seconds"
    }
    Write-Host "    api ready at $apiBase"

    Step "wait for mock provider debug endpoint"
    $mockReady = $false
    $mockDeadline = [DateTime]::UtcNow.AddSeconds(60)
    while ([DateTime]::UtcNow -lt $mockDeadline) {
        try {
            Invoke-RestMethod -Method Get -Uri "$mockBase/healthz" -TimeoutSec 3 | Out-Null
            $mockReady = $true
            break
        } catch {
            Start-Sleep -Seconds 2
        }
    }
    if (-not $mockReady) { throw "mock provider not reachable at $mockBase" }

    Step "run metric evidence snapshot chain (e2e-ai-evidence.ps1)"
    & "$PSScriptRoot/e2e-ai-evidence.ps1" `
        -ApiBase $apiBase `
        -PgContainer "aiops-e2e-postgres" `
        -MockBaseUrl $mockBase `
        -ProviderBaseUrl $providerBase
    if ($LASTEXITCODE -ne 0) { throw "e2e-ai-evidence.ps1 failed" }

    Step "run alert-triggered collection chain (e2e-ai-evidence-trigger.ps1)"
    & "$PSScriptRoot/e2e-ai-evidence-trigger.ps1" `
        -ApiBase $apiBase `
        -PgContainer "aiops-e2e-postgres"
    if ($LASTEXITCODE -ne 0) { throw "e2e-ai-evidence-trigger.ps1 failed" }

    Write-Host ""
    Write-Host "PASS: dockerized evidence E2E (both chains green)"
}
catch {
    $failed = $_
    Write-Host ""
    Write-Host ("FAIL: " + $_.Exception.Message)
}
finally {
    if ($KeepStack) {
        Write-Host "    stack kept running (-KeepStack): api=$apiBase mock=$mockBase pg=localhost:5434"
        Write-Host "    teardown manually: docker compose -p $project -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml -f deployments/docker-compose.e2e-evidence.yml down -v"
    } else {
        Step "compose down -v (isolated project cleanup)"
        try {
            Invoke-Compose -ComposeArgs @("down", "-v")
        } catch {
            Write-Host ("    warn: compose down failed: " + $_.Exception.Message)
        }
    }
}

if ($failed) {
    exit 1
}
exit 0
