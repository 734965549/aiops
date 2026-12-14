# AI tooling management E2E (9.7.16 special: provider CRUD lifecycle + direct invoke + role tool binding).
#
# Covers:
#   provider create/update(key retained)/delete lifecycle with api_key masking
#   -> direct POST /api/ai/tools/invoke: read_only positive + unbound/deny negatives + missing provider
#   -> role ai-tool-permission binding on viewer role: PUT/GET/me reflection + restore.
#
# A scripted local mock model is registered as provider `000-e2e-mock` for the
# invoke section; app.env must be dev (or AI outbound_allow_loopback=true).
#
# Usage:
#   .\scripts\e2e-ai-tooling.ps1
#   .\scripts\e2e-ai-tooling.ps1 -MockPort 18083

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

Write-Host "== AI tooling management E2E (9.7.16) =="
Step "login as $Username"
$login = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

$mock = $null
$mockRegistered = $false
$suffix = (Get-Date).ToString("yyyyMMddHHmmss")
$crudProviderId = "e2e-tooling-crud-$suffix"
$viewerBindingBackup = $null
$viewerRoleId = $null

try {
    # ---- Section 1: provider CRUD lifecycle ----
    Step "provider CRUD: create type a provider with api_key"
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/providers" -Headers $auth -Body @{
        id = $crudProviderId
        name = "E2E CRUD Provider"
        type = "a"
        base_url = "https://example.invalid/v1"
        api_key = "e2e-crud-key-v1"
        timeout_ms = 5000
        enabled = $false
        description = "Temporary provider for CRUD lifecycle assertions"
    } | Out-Null
    $listed = @(Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/ai/providers" -Headers $auth)
    $row = $listed | Where-Object { $_.id -eq $crudProviderId } | Select-Object -First 1
    if (-not $row) {
        throw "created provider missing in list"
    }
    if ($row.has_api_key -ne $true) {
        throw "expected has_api_key=true after create with key"
    }
    $rowJson = $row | ConvertTo-Json -Compress
    if ($rowJson -match "e2e-crud-key-v1") {
        throw "provider list leaks plaintext api_key"
    }
    Write-Host "    created; list masks key (has_api_key=true, no plaintext)"

    Step "provider CRUD: update without api_key retains the secret"
    Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/providers" -Headers $auth -Body @{
        id = $crudProviderId
        name = "E2E CRUD Provider Renamed"
        type = "a"
        base_url = "https://example.invalid/v1"
        timeout_ms = 8000
        enabled = $false
        description = "Renamed without resubmitting api_key"
    } | Out-Null
    $listed = @(Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/ai/providers" -Headers $auth)
    $row = $listed | Where-Object { $_.id -eq $crudProviderId } | Select-Object -First 1
    if (-not $row -or [string]$row.name -ne "E2E CRUD Provider Renamed") {
        throw "provider update did not apply"
    }
    if ($row.has_api_key -ne $true) {
        throw "api_key must be retained when update omits it"
    }
    Write-Host "    rename applied; key retained"

    Step "provider CRUD: delete removes the provider"
    Invoke-AiApi -ApiBase $ApiBase -Method DELETE -Path ("/api/ai/providers/" + $crudProviderId) -Headers $auth | Out-Null
    $listed = @(Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/ai/providers" -Headers $auth)
    if ($listed | Where-Object { $_.id -eq $crudProviderId }) {
        throw "deleted provider still listed"
    }
    Write-Host "    deleted"

    # ---- Section 2: direct invoke ----
    if ([string]::IsNullOrWhiteSpace($MockBaseUrl)) {
        Step "start scripted mock model on port $MockPort"
        $mock = Start-AiMockProvider -Port $MockPort
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -Port $MockPort | Out-Null
    } else {
        Step "use external mock model at $MockBaseUrl"
        Register-AiMockProvider -ApiBase $ApiBase -Headers $auth -BaseUrl $MockBaseUrl | Out-Null
    }
    $mockRegistered = $true

    Step "direct invoke: read_only tool allowed=true (positive path)"
    $positive = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/tools/invoke" -Headers $auth -Body @{
        provider_id = "000-e2e-mock"
        tool_code = "alarm.analyze"
        resource = "alarm"
        action = "analyze"
        confirmed = $true
        payload = @{ alert_id = "e2e-tooling-probe"; severity = "warning" }
    }
    if ($positive.allowed -ne $true) {
        throw ("expected allowed=true for read_only alarm.analyze, got: " + ($positive | ConvertTo-Json -Compress))
    }
    if ([string]$positive.mode -ne "read_only") {
        throw ("expected mode=read_only, got " + $positive.mode)
    }
    if ([string]$positive.provider -ne "000-e2e-mock") {
        throw ("expected provider echo 000-e2e-mock, got " + $positive.provider)
    }
    Write-Host "    allowed=true mode=read_only provider echoed"

    Step "direct invoke: unbound tool_code denied"
    $unbound = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/tools/invoke" -Headers $auth -Body @{
        provider_id = "000-e2e-mock"
        tool_code = "nonexistent.tool"
        confirmed = $true
        payload = @{}
    }
    if ($unbound.allowed -ne $false) {
        throw ("expected allowed=false for unbound tool, got: " + ($unbound | ConvertTo-Json -Compress))
    }
    if ([string]::IsNullOrWhiteSpace([string]$unbound.reason)) {
        throw "denied response must carry reason"
    }
    Write-Host ("    denied with reason: " + $unbound.reason)

    Step "direct invoke: deny-mode tool always refused"
    $denied = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/tools/invoke" -Headers $auth -Body @{
        provider_id = "000-e2e-mock"
        tool_code = "execution.tasks.dispatch"
        confirmed = $true
        payload = @{}
    }
    if ($denied.allowed -ne $false) {
        throw ("deny-mode tool must never be allowed, got: " + ($denied | ConvertTo-Json -Compress))
    }
    Write-Host "    deny-mode refused even with confirmed=true"

    Step "direct invoke: missing provider returns business error"
    $missingFailed = $false
    try {
        Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/ai/tools/invoke" -Headers $auth -Body @{
            provider_id = "e2e-no-such-provider"
            tool_code = "alarm.analyze"
            confirmed = $true
            payload = @{}
        } | Out-Null
    } catch {
        $missingFailed = $true
        if ($_.Exception.Message -notmatch "NOT_FOUND") {
            throw ("expected NOT_FOUND for missing provider, got: " + $_.Exception.Message)
        }
    }
    if (-not $missingFailed) {
        throw "invoke with missing provider must fail"
    }
    Write-Host "    missing provider -> NOT_FOUND"

    Step "direct invoke: audit rows distinguish success and denial"
    $invokeAudits = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/audits?resource_type=ai&resource_id=alarm.analyze&page=1&page_size=50" -Headers $auth
    $toolRows = @($invokeAudits.items | Where-Object { $_.action -eq "tool_invoke" -and $_.payload.provider_id -eq "000-e2e-mock" })
    if ($toolRows.Count -lt 1) {
        throw "audit missing tool_invoke row for positive invoke"
    }
    if (-not @($toolRows | Where-Object { $_.payload.result -eq "success" })) {
        throw "positive invoke audit must carry result=success"
    }
    $denyAudits = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/audits?resource_type=ai&resource_id=nonexistent.tool&page=1&page_size=50" -Headers $auth
    $denyRows = @($denyAudits.items | Where-Object { $_.action -eq "tool_invoke" -and $_.payload.result -eq "denied" })
    if ($denyRows.Count -lt 1) {
        throw "denied invoke must be audited with result=denied"
    }
    Write-Host "    success/denied audit rows distinct"

    # ---- Section 3: role ai-tool-permission binding ----
    Step "role tool binding: fetch dictionary and viewer role"
    $dict = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/identity/ai-tool-permissions" -Headers $auth
    $analyzeTool = @($dict.items | Where-Object { $_.tool_code -eq "alarm.analyze" })[0]
    if (-not $analyzeTool) {
        throw "alarm.analyze missing in tool permission dictionary"
    }
    $rolePage = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $auth
    $viewerRole = $rolePage.items | Where-Object { $_.code -eq "viewer" } | Select-Object -First 1
    if (-not $viewerRole) {
        throw "viewer role not found"
    }
    $viewerRoleId = [string]$viewerRole.id
    $currentBindings = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/identity/admin/roles/" + $viewerRoleId + "/ai-tool-permissions") -Headers $auth
    $viewerBindingBackup = @($currentBindings.items | ForEach-Object { [string]$_.id })
    Write-Host ("    viewer baseline bindings: " + $viewerBindingBackup.Count)

    Step "role tool binding: bind alarm.analyze to viewer role"
    $bindTarget = @($viewerBindingBackup) + @([string]$analyzeTool.id) | Select-Object -Unique
    $replaced = Invoke-AiApi -ApiBase $ApiBase -Method PUT -Path ("/api/identity/admin/roles/" + $viewerRoleId + "/ai-tool-permissions") -Headers $auth -Body @{
        tool_permission_ids = $bindTarget
    }
    if (-not @($replaced.items | Where-Object { $_.tool_code -eq "alarm.analyze" })) {
        throw "PUT response must reflect the new binding"
    }
    $verifyAdmin = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/identity/admin/roles/" + $viewerRoleId + "/ai-tool-permissions") -Headers $auth
    if (-not @($verifyAdmin.items | Where-Object { $_.tool_code -eq "alarm.analyze" })) {
        throw "admin GET must reflect the binding after PUT"
    }
    Write-Host "    binding visible in PUT response and admin GET"

    Step "role tool binding: viewer user me-endpoint reflects the grant"
    $toolViewerName = "viewer_tooling_e2e_" + $suffix
    $toolViewer = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/admin/users" -Headers $auth -Body @{
        username = $toolViewerName
        password = "ViewerE2e!12345"
        display_name = "E2E Tooling Viewer"
        email = "$toolViewerName@example.com"
    }
    Invoke-AiApi -ApiBase $ApiBase -Method PUT -Path ("/api/identity/admin/users/" + $toolViewer.id + "/roles") -Headers $auth -Body @{ role_ids = @($viewerRoleId) } | Out-Null
    $toolViewerLogin = Invoke-AiApi -ApiBase $ApiBase -Method POST -Path "/api/identity/login" -Body @{
        username = $toolViewerName
        password = "ViewerE2e!12345"
    }
    $toolViewerAuth = @{ Authorization = "Bearer $($toolViewerLogin.access_token)" }
    $meTools = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path "/api/identity/me/ai-tool-permissions" -Headers $toolViewerAuth
    if (-not @($meTools.items | Where-Object { $_.tool_code -eq "alarm.analyze" })) {
        throw "viewer me/ai-tool-permissions must include the granted tool"
    }
    Write-Host "    viewer me-endpoint reflects alarm.analyze"

    Step "role tool binding: restore original bindings"
    Invoke-AiApi -ApiBase $ApiBase -Method PUT -Path ("/api/identity/admin/roles/" + $viewerRoleId + "/ai-tool-permissions") -Headers $auth -Body @{
        tool_permission_ids = $viewerBindingBackup
    } | Out-Null
    $restored = Invoke-AiApi -ApiBase $ApiBase -Method GET -Path ("/api/identity/admin/roles/" + $viewerRoleId + "/ai-tool-permissions") -Headers $auth
    if (@($restored.items).Count -ne $viewerBindingBackup.Count) {
        throw ("binding restore mismatch: expected " + $viewerBindingBackup.Count + " got " + @($restored.items).Count)
    }
    if (@($restored.items | Where-Object { $_.tool_code -eq "alarm.analyze" })) {
        throw "alarm.analyze binding must be gone after restore"
    }
    $viewerBindingBackup = $null
    Write-Host "    original bindings restored"

    Write-Host ""
    Write-Host "PASS: AI tooling management E2E (provider CRUD + direct invoke + role tool binding)"
} finally {
    # 安全网：绑定恢复在脚本中断时也必须执行，viewer 角色不得残留测试授权。
    if ($null -ne $viewerBindingBackup -and $viewerRoleId) {
        try {
            Invoke-AiApi -ApiBase $ApiBase -Method PUT -Path ("/api/identity/admin/roles/" + $viewerRoleId + "/ai-tool-permissions") -Headers $auth -Body @{
                tool_permission_ids = $viewerBindingBackup
            } | Out-Null
            Write-Host "    finally: viewer bindings restored"
        } catch {
            Write-Host ("    warn: finally restore viewer bindings failed: " + $_.Exception.Message)
        }
    }
    if ($mockRegistered) {
        Unregister-AiMockProvider -ApiBase $ApiBase -Headers $auth
    }
    if ($mock) {
        Stop-AiMockProvider -Mock $mock
    }
    # 注：identity 无用户删除端点，时间戳命名的 viewer 测试用户沿用 e2e-identity-access 惯例留存。
}
