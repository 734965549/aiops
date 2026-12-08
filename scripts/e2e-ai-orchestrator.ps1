# ai-orchestrator E2E (batch W1e): self-contained, no platform API required.
# Verifies: healthz, api-key auth rejection, happy-path analysis without degraded marker,
# postgres_activity/similar_cases consumption reaching the model prompt,
# and degraded=true fallback when the model endpoint is down.
param(
    [int]$MockPort = 18091,
    [int]$OrchPort = 18092
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/e2e-ai-mock-provider.ps1"

function Step([string]$Message) { Write-Host "==> $Message" }

function Invoke-OrchInvoke {
    param(
        [string]$Key,
        [hashtable]$Payload,
        [int]$Port = 18092
    )
    $body = @{
        tool_code = "alarm.analyze"
        payload   = $Payload
    } | ConvertTo-Json -Depth 12 -Compress
    $bytes = [System.Text.Encoding]::UTF8.GetBytes($body)
    $params = @{
        Uri             = "http://127.0.0.1:${Port}/api/tool/invoke"
        Method          = "POST"
        ContentType     = "application/json; charset=utf-8"
        Body            = $bytes
        UseBasicParsing = $true
    }
    if ($Key) { $params.Headers = @{ "X-API-Key" = $Key } }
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
        return @{ Status = [int]$resp.StatusCode; Json = ($resp.Content | ConvertFrom-Json) }
    } catch {
        $status = 0
        if ($_.Exception.Response) { $status = [int]$_.Exception.Response.StatusCode }
        return @{ Status = $status; Json = $null; Error = $_.Exception.Message }
    }
}

Write-Host "== ai-orchestrator E2E =="
$repoRoot = Split-Path -Parent $PSScriptRoot

$mock = $null
$orchProc = $null
$orchExe = Join-Path $env:TEMP ("aiops-ai-orch-e2e-" + [guid]::NewGuid().ToString("N") + ".exe")
try {
    Step "build ai-orchestrator binary"
    Push-Location $repoRoot
    try {
        & go build -o $orchExe ./cmd/ai-orchestrator
        if ($LASTEXITCODE -ne 0) { throw "go build ./cmd/ai-orchestrator failed" }
    } finally { Pop-Location }

    Step "start mock model on port $MockPort"
    $mock = Start-AiMockProvider -Port $MockPort

    Step "start ai-orchestrator on port $OrchPort"
    $env:AIOPS_AI_ORCH_ADDR = "127.0.0.1:$OrchPort"
    $env:AIOPS_AI_ORCH_API_KEY = "e2e-orch-key"
    $env:AIOPS_AI_ORCH_MODEL_BASE_URL = "http://127.0.0.1:$MockPort"
    $env:AIOPS_AI_ORCH_MODEL_API_KEY = "model-key"
    $env:AIOPS_AI_ORCH_MODEL_NAME = "e2e-model"
    $env:AIOPS_AI_ORCH_TIMEOUT_S = "5"
    $stdout = "$orchExe.stdout.log"
    $stderr = "$orchExe.stderr.log"
    $orchProc = Start-Process -FilePath $orchExe -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput $stdout -RedirectStandardError $stderr
    $ready = $false
    for ($i = 0; $i -lt 150; $i++) {
        if (Test-AiPortOpen -Port $OrchPort) { $ready = $true; break }
        if ($orchProc.HasExited) {
            $errText = ""
            if (Test-Path $stderr) { $errText = Get-Content $stderr -Raw }
            throw ("orchestrator exited early: " + $errText)
        }
        Start-Sleep -Milliseconds 100
    }
    if (-not $ready) { throw "orchestrator did not start listening on port $OrchPort" }

    Step "healthz responds ok"
    $health = Invoke-RestMethod -Method Get -Uri "http://127.0.0.1:$OrchPort/healthz"
    if ($health.status -ne "ok") { throw "unexpected healthz: $($health | ConvertTo-Json -Compress)" }

    Step "missing/invalid api key rejected"
    $noKey = Invoke-OrchInvoke -Key "" -Payload @{ alert = @{ name = "x" } } -Port $OrchPort
    if ($noKey.Status -ne 401) { throw "expected 401 without key, got $($noKey.Status)" }
    $badKey = Invoke-OrchInvoke -Key "wrong-key" -Payload @{ alert = @{ name = "x" } } -Port $OrchPort
    if ($badKey.Status -ne 401) { throw "expected 401 with wrong key, got $($badKey.Status)" }

    Step "happy path: postgres_activity/similar_cases consumed, no degraded marker"
    $payload = @{
        alert             = @{ name = "LongTxE2E"; severity = "critical" }
        evidence          = @{ status = "ok"; metrics = @(@{ evidence_id = "ev-e2e-1" }) }
        postgres_activity = @{ sessions = @(@{ pid = 42; state = "active"; wait_event = "Lock" }) }
        postgres_lock     = @{ locks = @(@{ granted = $false }) }
        similar_cases     = @(@{ case_id = "case-e2e-1"; summary = "historical long tx" })
    }
    $ok = Invoke-OrchInvoke -Key "e2e-orch-key" -Payload $payload -Port $OrchPort
    if ($ok.Status -ne 200) { throw "expected 200, got $($ok.Status): $($ok.Error)" }
    if (-not $ok.Json.summary) { throw "summary missing in response" }
    if ($ok.Json.PSObject.Properties["degraded"] -and $ok.Json.degraded -eq $true) {
        throw "happy path must not be degraded"
    }
    if ($ok.Json.risk_level -notin @("low", "medium", "high", "info")) {
        throw "unexpected risk_level: $($ok.Json.risk_level)"
    }

    Step "verify evidence reached the model prompt (mock capture)"
    $capture = Invoke-RestMethod -Method Get -Uri "http://127.0.0.1:$MockPort/__debug/last-request"
    $capturedJson = $capture | ConvertTo-Json -Depth 12 -Compress
    foreach ($needle in @("postgres_activity", "similar_cases", "LongTxE2E", "case-e2e-1")) {
        if ($capturedJson -notmatch [regex]::Escape($needle)) {
            throw "model prompt missing '$needle'; orchestrator did not consume the evidence"
        }
    }

    Step "model down -> degraded=true fallback (fail-open shape, explicit marker)"
    Stop-AiMockProvider $mock
    $mock = $null
    Start-Sleep -Milliseconds 300
    $down = Invoke-OrchInvoke -Key "e2e-orch-key" -Payload @{ alert = @{ name = "x" }; evidence = @{ metrics = @(@{ evidence_id = "ev-1" }) } } -Port $OrchPort
    if ($down.Status -ne 200) { throw "degraded fallback must still return 200, got $($down.Status)" }
    if ($down.Json.degraded -ne $true) {
        throw "degraded fallback must explicitly mark degraded=true, got: $($down.Json | ConvertTo-Json -Compress)"
    }
    if ($down.Json.risk_level -ne "info") { throw "degraded risk_level must be info" }

    Step "unsupported tool_code rejected"
    $body = @{ tool_code = "other.tool"; payload = @{} } | ConvertTo-Json -Compress
    try {
        Invoke-WebRequest -Uri "http://127.0.0.1:$OrchPort/api/tool/invoke" -Method POST `
            -ContentType "application/json" -Body $body -Headers @{ "X-API-Key" = "e2e-orch-key" } -UseBasicParsing | Out-Null
        throw "expected 400 for unsupported tool_code"
    } catch {
        $status = 0
        if ($_.Exception.Response) { $status = [int]$_.Exception.Response.StatusCode }
        if ($status -ne 400) { throw "expected 400 for unsupported tool_code, got $status" }
    }

    Write-Host ""
    Write-Host "ai-orchestrator E2E PASSED"
} finally {
    if ($orchProc -and -not $orchProc.HasExited) {
        Stop-Process -Id $orchProc.Id -Force -ErrorAction SilentlyContinue
    }
    if ($mock) { Stop-AiMockProvider $mock }
    foreach ($path in @($orchExe, "$orchExe.stdout.log", "$orchExe.stderr.log")) {
        if ($path -and (Test-Path $path)) { Remove-Item $path -Force -ErrorAction SilentlyContinue }
    }
    Remove-Item Env:AIOPS_AI_ORCH_ADDR -ErrorAction SilentlyContinue
    Remove-Item Env:AIOPS_AI_ORCH_API_KEY -ErrorAction SilentlyContinue
    Remove-Item Env:AIOPS_AI_ORCH_MODEL_BASE_URL -ErrorAction SilentlyContinue
    Remove-Item Env:AIOPS_AI_ORCH_MODEL_API_KEY -ErrorAction SilentlyContinue
    Remove-Item Env:AIOPS_AI_ORCH_MODEL_NAME -ErrorAction SilentlyContinue
    Remove-Item Env:AIOPS_AI_ORCH_TIMEOUT_S -ErrorAction SilentlyContinue
}
