# Data scope list filtering E2E (batch 2): alert list + dashboard narrowing by owner_team.
#
# Seeds (idempotent, direct DB - no write API exists for scopes/roles):
#   team data scope e2e-team-scope (team_ids=[e2e-scope-team])
#   role e2e-team-viewer (viewer permissions + ONLY the team scope)
#   two integration accounts (owner_team e2e-scope-team / e2e-other-team)
#   two alerts carrying labels.account_id of each account
# Then verifies via API: scoped user sees only in-scope alert in list,
# alert counts in dashboard narrow accordingly, admin (all-data) sees both.
#
# Usage:
#   .\scripts\e2e-datascope-alerts.ps1
# Requires: running API + postgres container (docker compose dev).

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$PgContainer = "aiops-postgres",
    [string]$PgUser = "aiops",
    [string]$PgDatabase = "aiops"
)

$ErrorActionPreference = "Stop"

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
        $params.ContentType = "application/json; charset=utf-8"
        $jsonBody = $Body | ConvertTo-Json -Depth 12 -Compress
        $params.Body = [System.Text.Encoding]::UTF8.GetBytes($jsonBody)
    }
    try {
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
    } catch {
        $body = ""
        if ($_.ErrorDetails -and $_.ErrorDetails.Message) {
            $body = $_.ErrorDetails.Message
        }
        $code = ""
        $detail = $_.Exception.Message
        if ($body) {
            try {
                $j = $body | ConvertFrom-Json
                $code = [string]$j.code
                $detail = [string]$j.message
            } catch { }
        }
        throw "API $Method $Path failed: $code $detail"
    }
    $json = $resp.Content | ConvertFrom-Json
    if ($json.code -ne "OK") {
        throw "API $Method $Path failed: $($json.code) $($json.message)"
    }
    return $json.data
}

function Invoke-Sql([string]$Sql) {
    $output = $Sql | & docker exec -i $PgContainer psql --username $PgUser --dbname $PgDatabase --no-align --tuples-only --no-psqlrc --quiet --file - 2>&1
    if ($LASTEXITCODE -ne 0) { throw ("psql failed: " + ($output -join "`n")) }
    return $output
}

function Step([string]$Message) {
    Write-Host "==> $Message"
}

Write-Host "== Data Scope Alert Filtering E2E =="

Step "login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$adminAuth = @{ Authorization = "Bearer $($login.access_token)" }

Step "seed team scope, viewer-like role, accounts and alerts (idempotent SQL)"
$seedSql = @"
INSERT INTO iam_data_scope (data_scope_id, code, name, scope_type, scope_config, description, created_at, updated_at)
VALUES ('e2e00000-0000-4000-8000-0000000000a1', 'e2e-team-scope', 'E2E Team Scope', 'team', '{"team_ids":["e2e-scope-team"]}'::jsonb, 'batch2 e2e seed', NOW(), NOW())
ON CONFLICT (code) DO NOTHING;

INSERT INTO iam_role (role_id, code, name, description, status, is_system, created_at, updated_at)
SELECT 'e2e00000-0000-4000-8000-0000000000b1', 'e2e-team-viewer', 'E2E Team Viewer', 'batch2 e2e seed', 'active', false, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM iam_role WHERE code = 'e2e-team-viewer');

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT 'e2e00000-0000-4000-8000-0000000000b1', rp.permission_id, NOW(), NOW()
FROM iam_role_permission rp
JOIN iam_role r ON r.role_id = rp.role_id
WHERE r.code = 'viewer'
ON CONFLICT (role_id, permission_id) DO NOTHING;

INSERT INTO iam_role_data_scope (role_id, data_scope_id, created_at, updated_at)
VALUES ('e2e00000-0000-4000-8000-0000000000b1', 'e2e00000-0000-4000-8000-0000000000a1', NOW(), NOW())
ON CONFLICT (role_id, data_scope_id) DO NOTHING;

INSERT INTO integration_account (account_id, name, provider, auth_type, regions, owner_team, enabled, created_at, updated_at)
VALUES ('e2e-scope-account-a', 'E2E Scope Account A', 'huawei', 'aksk', '[]'::jsonb, 'e2e-scope-team', false, NOW(), NOW())
ON CONFLICT (account_id) DO UPDATE SET owner_team = 'e2e-scope-team';

INSERT INTO integration_account (account_id, name, provider, auth_type, regions, owner_team, enabled, created_at, updated_at)
VALUES ('e2e-scope-account-b', 'E2E Scope Account B', 'huawei', 'aksk', '[]'::jsonb, 'e2e-other-team', false, NOW(), NOW())
ON CONFLICT (account_id) DO UPDATE SET owner_team = 'e2e-other-team';

INSERT INTO alert_alert (alert_id, source, dedup_key, lifecycle_seq, name, severity, status, labels, annotations, occurrence_count, first_seen_at, last_seen_at, created_at, updated_at)
VALUES ('e2e00000-0000-4000-8000-0000000000c1', 'e2e-datascope', 'e2e-datascope-in-team', 1, 'E2E in-team alert', 'p2', 'active', '{"account_id":"e2e-scope-account-a"}'::jsonb, '{}'::jsonb, 1, NOW(), NOW(), NOW(), NOW())
ON CONFLICT (alert_id) DO NOTHING;

INSERT INTO alert_alert (alert_id, source, dedup_key, lifecycle_seq, name, severity, status, labels, annotations, occurrence_count, first_seen_at, last_seen_at, created_at, updated_at)
VALUES ('e2e00000-0000-4000-8000-0000000000c2', 'e2e-datascope', 'e2e-datascope-out-team', 1, 'E2E out-team alert', 'p2', 'active', '{"account_id":"e2e-scope-account-b"}'::jsonb, '{}'::jsonb, 1, NOW(), NOW(), NOW(), NOW())
ON CONFLICT (alert_id) DO NOTHING;
"@
Invoke-Sql $seedSql | Out-Null
Write-Host "    seed applied"

Step "create scoped test user and bind e2e-team-viewer role"
$ts = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
$scopeUser = "e2e_scope_user_$ts"
$created = Invoke-Api -Method POST -Path "/api/identity/admin/users" -Headers $adminAuth -Body @{
    username = $scopeUser
    password = "e2e-scope-pass-1"
    display_name = "E2E Scope User"
    email = "$scopeUser@example.com"
}
$scopeUserId = $created.id
$roles = Invoke-Api -Method GET -Path "/api/identity/roles?page=1&page_size=200&status=active" -Headers $adminAuth
$teamRole = $roles.items | Where-Object { $_.code -eq "e2e-team-viewer" } | Select-Object -First 1
if (-not $teamRole) { throw "e2e-team-viewer role not found after seeding" }
Invoke-Api -Method PUT -Path ("/api/identity/admin/users/" + $scopeUserId + "/roles") -Headers $adminAuth -Body @{
    role_ids = @($teamRole.id)
} | Out-Null
Write-Host ("    user_id=" + $scopeUserId + " role_id=" + $teamRole.id)

Step "login as scoped user"
$scopeLogin = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $scopeUser
    password = "e2e-scope-pass-1"
}
$scopeAuth = @{ Authorization = "Bearer $($scopeLogin.access_token)" }

Step "scoped user alert list narrows to in-team account alerts"
$scopedList = Invoke-Api -Method GET -Path "/api/alerts?page=1&page_size=200" -Headers $scopeAuth
$inTeam = @($scopedList.items | Where-Object { $_.id -eq "e2e00000-0000-4000-8000-0000000000c1" })
$outTeam = @($scopedList.items | Where-Object { $_.id -eq "e2e00000-0000-4000-8000-0000000000c2" })
if ($inTeam.Count -ne 1) {
    throw "scoped user must see the in-team alert exactly once, got " + $inTeam.Count
}
if ($outTeam.Count -ne 0) {
    throw "scoped user must NOT see the out-of-team alert"
}
Write-Host ("    scoped list total=" + $scopedList.total + " (in-team visible, out-team hidden)")

Step "admin (all-data scope) sees both alerts"
$adminList = Invoke-Api -Method GET -Path "/api/alerts?page=1&page_size=200&keyword=E2E" -Headers $adminAuth
$adminIn = @($adminList.items | Where-Object { $_.id -eq "e2e00000-0000-4000-8000-0000000000c1" })
$adminOut = @($adminList.items | Where-Object { $_.id -eq "e2e00000-0000-4000-8000-0000000000c2" })
if ($adminIn.Count -ne 1 -or $adminOut.Count -ne 1) {
    throw "admin must see both seeded alerts"
}
Write-Host "    admin sees both alerts"

Step "dashboard alert counts narrow for scoped user"
$scopeSummary = Invoke-Api -Method GET -Path "/api/dashboard/summary" -Headers $scopeAuth
$adminSummary = Invoke-Api -Method GET -Path "/api/dashboard/summary" -Headers $adminAuth
if ([int64]$scopeSummary.alerts.active_total -ge [int64]$adminSummary.alerts.active_total) {
    throw ("scoped active_total=" + $scopeSummary.alerts.active_total + " must be smaller than admin=" + $adminSummary.alerts.active_total)
}
if ([int64]$scopeSummary.alerts.active_total -lt 1) {
    throw "scoped user must still see the in-team alert in dashboard counts"
}
Write-Host ("    dashboard scoped=" + $scopeSummary.alerts.active_total + " admin=" + $adminSummary.alerts.active_total)

Write-Host ""
Write-Host "PASS: data scope alert filtering E2E"
