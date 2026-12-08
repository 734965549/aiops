# Inspection E2E verification (requires PostgreSQL + running API + migrations through 0020).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-inspection.ps1
#
# 前置数据：脚本自行创建 Asset 应用（真实 application_id），不再硬编码不存在的 payment-service。

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    # -WithMockAI：启动并注册本地 mock 模型，验证巡检 AI 分析路径（analysis_mode=ai）。
    # 默认关闭时运行走规则路径（无启用类型 b 模型）或环境既有模型，脚本不断言分析模式。
    [switch]$WithMockAI
)

$ErrorActionPreference = "Stop"

$RunId = [guid]::NewGuid().ToString("N").Substring(0, 8)
$AppName = "insp-e2e-$RunId"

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

$mockStarted = $false
if ($WithMockAI) {
    Write-Host "==> start and register mock AI provider for inspection analysis path"
    . (Join-Path $PSScriptRoot "e2e-ai-mock-provider.ps1")
    Start-AiMockProvider
    $mockStarted = $true
}

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

if ($WithMockAI) {
    Register-AiMockProvider -ApiBase $ApiBase -Headers $auth
}

Write-Host "==> create application $AppName (scope.application_ids requires registered asset)"
$app = Invoke-Api -Method POST -Path "/api/assets/applications" -Headers $auth -Body @{
    name = $AppName
    environment = "prod"
    namespace = "inspection-e2e"
    description = "E2E inspection scope application"
    observability_service_names = @($AppName)
}
$appId = $app.id
if (-not $appId) {
    throw "create application response missing id"
}
Write-Host ("    application_id=" + $appId)

Write-Host "==> create fake huawei_cloud account for inspection scope"
$account = Invoke-Api -Method POST -Path "/api/integrations/accounts" -Headers $auth -Body @{
    name = "E2E Inspection Fake $RunId"
    provider = "huawei_cloud"
    auth_type = "none"
    regions = @("cn-north-4")
    owner_team = "sre"
}
$accountId = $account.account_id
Write-Host ("    account_id=" + $accountId)

Write-Host "==> create inspection policy"
$policy = Invoke-Api -Method POST -Path "/api/inspections/policies" -Headers $auth -Body @{
    name = "E2E Core App Inspection $RunId"
    enabled = $true
    schedule = "*/15 * * * *"
    scope = @{
        environment = "prod"
        account_id = $accountId
        provider = "huawei_cloud"
        application_ids = @($appId)
        resource_types = @("service", "host")
    }
    checks = @(
        "metrics.cpu",
        "metrics.memory",
        "traces.error_rate",
        "logs.error_burst"
    )
    agent_profile = "sre_default"
}
$policyId = $policy.policy_id
if (-not $policyId) {
    throw "create policy response missing policy_id"
}
Write-Host ("    policy_id=" + $policyId)

Write-Host "==> trigger manual inspection run"
$run = Invoke-Api -Method POST -Path ("/api/inspections/policies/" + $policyId + "/runs") -Headers $auth
$runId = $run.run_id
if (-not $runId) {
    throw "trigger run response missing run_id"
}
Write-Host ("    run_id=" + $runId + " status=" + $run.status)

Write-Host "==> get run detail"
$runDetail = Invoke-Api -Method GET -Path ("/api/inspections/runs/" + $runId) -Headers $auth
if ($runDetail.status -notin @("success", "partial")) {
    throw "expected run status success or partial, got $($runDetail.status)"
}
if (-not $runDetail.timeline -or $runDetail.timeline.Count -lt 2) {
    throw "run timeline missing events"
}
Write-Host ("    run_status=" + $runDetail.status + " summary=" + $runDetail.summary + " analysis_mode=" + $runDetail.analysis_mode)

if ($WithMockAI) {
    if ($runDetail.analysis_mode -ne "ai") {
        throw "expected analysis_mode=ai with mock provider, got '$($runDetail.analysis_mode)'"
    }
    Write-Host "    analysis_mode=ai confirmed (mock model produced valid findings)"
}

Write-Host "==> list findings"
$findings = Invoke-Api -Method GET -Path ("/api/inspections/findings?run_id=" + $runId + "&page_size=20") -Headers $auth
if (-not $findings.items -or $findings.items.Count -lt 1) {
    throw "expected at least one finding"
}
$f0 = $findings.items[0]
if (-not $f0.finding_id -or -not $f0.risk_level -or -not $f0.evidence_refs -or $f0.evidence_refs.Count -lt 1) {
    throw "finding missing required fields (risk, evidence_refs)"
}
if (-not $f0.recommendations -or $f0.recommendations.Count -lt 1) {
    throw "finding missing recommendations"
}
Write-Host ("    findings=" + $findings.items.Count + " first_risk=" + $f0.risk_level + " evidence=" + $f0.evidence_refs[0])

if ($WithMockAI) {
    Write-Host "==> unregister and stop mock AI provider"
    Unregister-AiMockProvider -ApiBase $ApiBase -Headers $auth
    if ($mockStarted) { Stop-AiMockProvider }
}

Write-Host "==> cleanup policy, application, and account"
Invoke-Api -Method DELETE -Path ("/api/inspections/policies/" + $policyId) -Headers $auth | Out-Null
Invoke-Api -Method DELETE -Path ("/api/assets/applications/" + $appId) -Headers $auth | Out-Null
Invoke-Api -Method DELETE -Path ("/api/integrations/accounts/" + $accountId) -Headers $auth | Out-Null

Write-Host ""
Write-Host "PASS: Inspection E2E verification completed"
