# Identity access-control E2E.
# Requires API + PostgreSQL + migrations through 0015.
#
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-identity-access.ps1

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$TestUsername = ("viewer_e2e_" + [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()),
    [string]$TestPassword = "ViewerE2e!12345"
)

$ErrorActionPreference = "Stop"

function New-JsonRequestParams {
    param(
        [string]$Method,
        [string]$Path,
        [hashtable]$Headers = @{},
        $Body = $null
    )
    $params = @{
        Uri = "$($ApiBase.TrimEnd('/'))$Path"
        Method = $Method
        Headers = $Headers
        UseBasicParsing = $true
    }
    if ($null -ne $Body) {
        $params.ContentType = "application/json"
        $params.Body = ($Body | ConvertTo-Json -Depth 12 -Compress)
    }
    return $params
}

function ConvertFrom-ApiResponse {
    param($Response)
    $json = $Response.Content | ConvertFrom-Json
    if ($json.code -ne "OK") {
        throw "API returned $($json.code): $($json.message)"
    }
    return $json.data
}

function Invoke-Api {
    param(
        [string]$Method,
        [string]$Path,
        [hashtable]$Headers = @{},
        $Body = $null
    )
    $params = New-JsonRequestParams -Method $Method -Path $Path -Headers $Headers -Body $Body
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
    return ConvertFrom-ApiResponse -Response $resp
}

function Invoke-ApiExpectStatus {
    param(
        [string]$Method,
        [string]$Path,
        [int]$ExpectedStatus,
        [hashtable]$Headers = @{},
        $Body = $null
    )
    $params = New-JsonRequestParams -Method $Method -Path $Path -Headers $Headers -Body $Body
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
        $status = [int]$resp.StatusCode
        $content = $resp.Content
    } catch {
        $response = $_.Exception.Response
        if ($null -eq $response) {
            throw
        }
        $status = [int]$response.StatusCode
        $content = $_.ErrorDetails.Message
        if ([string]::IsNullOrWhiteSpace($content)) {
            $reader = [System.IO.StreamReader]::new($response.GetResponseStream())
            try {
                $content = $reader.ReadToEnd()
            } finally {
                $reader.Dispose()
            }
        }
    }
    if ($status -ne $ExpectedStatus) {
        throw "API $Method $Path expected HTTP $ExpectedStatus, got $status body=$content"
    }
    if ([string]::IsNullOrWhiteSpace($content)) {
        return $null
    }
    try {
        return $content | ConvertFrom-Json
    } catch {
        return $null
    }
}

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$adminAuth = @{ Authorization = "Bearer $($login.access_token)" }

Write-Host "==> create local viewer test user $TestUsername"
$created = Invoke-Api -Method POST -Path "/api/identity/admin/users" -Headers $adminAuth -Body @{
    username = $TestUsername
    password = $TestPassword
    display_name = "E2E Viewer"
    email = "$TestUsername@example.com"
}
$testUserId = $created.id
if (-not $testUserId) {
    throw "created user response missing id"
}
Write-Host ("    user_id=" + $testUserId)

Write-Host "==> fetch viewer role"
$rolePage = Invoke-Api -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $adminAuth
$viewer = $rolePage.items | Where-Object { $_.code -eq "viewer" } | Select-Object -First 1
if (-not $viewer) {
    throw "viewer role not found; ensure migration 0015 has been applied"
}
Write-Host ("    viewer_role_id=" + $viewer.id)

Write-Host "==> bind viewer role manually"
$bindings = Invoke-Api -Method PUT -Path ("/api/identity/admin/users/" + $testUserId + "/roles") -Headers $adminAuth -Body @{
    role_ids = @($viewer.id)
}
$viewerBinding = $bindings.items | Where-Object { $_.id -eq $viewer.id -and $_.source -eq "manual" } | Select-Object -First 1
if (-not $viewerBinding) {
    throw "expected manual viewer binding after replace"
}

Write-Host "==> login as viewer test user"
$viewerLogin = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $TestUsername
    password = $TestPassword
}
$viewerAuth = @{ Authorization = "Bearer $($viewerLogin.access_token)" }

Write-Host "==> verify viewer can access read-only dashboard"
$summary = Invoke-Api -Method GET -Path "/api/dashboard/summary" -Headers $viewerAuth
if ($null -eq $summary) {
    throw "dashboard summary response missing data"
}

Write-Host "==> verify viewer cannot write access-control bindings"
$deny = Invoke-ApiExpectStatus -Method PUT -Path ("/api/identity/admin/users/" + $testUserId + "/roles") -ExpectedStatus 403 -Headers $viewerAuth -Body @{
    role_ids = @()
}
if ($deny -and $deny.code -and $deny.code -ne "PERMISSION_DENIED") {
    throw "expected PERMISSION_DENIED for viewer write, got $($deny.code)"
}

Write-Host "==> verify operation audit record"
$audits = Invoke-Api -Method GET -Path ("/api/audits?resource_type=identity_user&resource_id=" + $testUserId + "&action=set_user_roles&page=1&page_size=10") -Headers $adminAuth
if (-not $audits.items -or $audits.items.Count -lt 1) {
    throw "expected set_user_roles audit record"
}

Write-Host "==> verify me/permissions for admin (dynamic menu data source, acceptance 1.2.10)"
$adminPerms = Invoke-Api -Method GET -Path "/api/identity/me/permissions" -Headers $adminAuth
if (-not $adminPerms.permissions -or $adminPerms.permissions.Count -lt 1) {
    throw "admin me/permissions must be non-empty"
}
$adminCodes = @($adminPerms.permissions)
if ($adminCodes -notcontains "app:identity.access_control:write") {
    throw "admin me/permissions must contain app:identity.access_control:write"
}
$sortedAdminList = [System.Collections.Generic.List[string]]::new([string[]]$adminCodes)
$sortedAdminList.Sort([System.StringComparer]::Ordinal)
$sortedAdmin = @($sortedAdminList)
if ((Compare-Object $adminCodes $sortedAdmin -SyncWindow 0)) {
    throw "me/permissions must be sorted ascending"
}
if ($adminCodes.Count -ne @($adminCodes | Select-Object -Unique).Count) {
    throw "me/permissions must be deduplicated"
}
Write-Host ("    admin permission count=" + $adminCodes.Count)

Write-Host "==> verify me/permissions for viewer (menu hides items without permission)"
$viewerPerms = Invoke-Api -Method GET -Path "/api/identity/me/permissions" -Headers $viewerAuth
if (-not $viewerPerms.permissions -or $viewerPerms.permissions.Count -lt 1) {
    throw "viewer me/permissions must be non-empty"
}
$viewerCodes = @($viewerPerms.permissions)
if ($viewerCodes -notcontains "app:dashboard:read") {
    throw "viewer me/permissions must contain app:dashboard:read"
}
if ($viewerCodes -contains "app:identity.access_control:write") {
    throw "viewer must NOT hold access_control write permission"
}
if ($viewerCodes -contains "app:audits:read") {
    throw "viewer must NOT hold audits read permission (menu hides audit entries)"
}
$sortedViewerList = [System.Collections.Generic.List[string]]::new([string[]]$viewerCodes)
$sortedViewerList.Sort([System.StringComparer]::Ordinal)
$sortedViewer = @($sortedViewerList)
if ((Compare-Object $viewerCodes $sortedViewer -SyncWindow 0)) {
    throw "viewer me/permissions must be sorted ascending"
}
if ($viewerCodes.Count -ne @($viewerCodes | Select-Object -Unique).Count) {
    throw "viewer me/permissions must be deduplicated"
}
if ($viewerCodes.Count -ge $adminCodes.Count) {
    throw "viewer permission set must be strictly smaller than admin"
}
Write-Host ("    viewer permission count=" + $viewerCodes.Count)

Write-Host "==> E2E identity access-control passed"
