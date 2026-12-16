# Execution Agent permission negative checks.
# 覆盖：错误注册令牌 PERMISSION_DENIED；批次 K5 viewer（仅 app:executions:read）403 矩阵——
# Medium 创建/更新/禁用、Agent 管理面列表/enable/disable/tokens/revoke、执行创建；
# 以及用户 JWT 在 agent 面心跳的 401 拒绝（agent token 独立鉴权链）。
param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [string]$RunId = $(if ($env:E2E_RUN_ID) { $env:E2E_RUN_ID } else { [Guid]::NewGuid().ToString("N").Substring(0, 8) })
)

$ErrorActionPreference = "Stop"

function Invoke-ApiRaw {
    param([string]$Method, [string]$Path, [hashtable]$Headers = @{}, $Body = $null)
    $uri = "$($ApiBase.TrimEnd('/'))$Path"
    $params = @{ Uri = $uri; Method = $Method; Headers = $Headers; UseBasicParsing = $true }
    if ($null -ne $Body) {
        $params.ContentType = "application/json"
        $params.Body = ($Body | ConvertTo-Json -Depth 8 -Compress)
    }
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
        return ($resp.Content | ConvertFrom-Json)
    } catch {
        if ($_.Exception.Response) {
            $raw = $_.ErrorDetails.Message
            if ([string]::IsNullOrWhiteSpace($raw)) {
                $reader = New-Object System.IO.StreamReader($_.Exception.Response.GetResponseStream())
                try {
                    $raw = $reader.ReadToEnd()
                } finally {
                    $reader.Dispose()
                }
            }
            return ($raw | ConvertFrom-Json)
        }
        throw
    }
}

$login = Invoke-ApiRaw -Method POST -Path "/api/identity/login" -Body @{ username = $Username; password = $Password }
if ($login.code -ne "OK") { throw "login failed" }
$auth = @{ Authorization = "Bearer $($login.data.access_token)" }

$deny = Invoke-ApiRaw -Method POST -Path "/api/executions/media" -Headers $auth -Body @{
    name = "admin control medium"; medium_type = "jumpbox"
}
# 正向对照：admin 具备 media:create——创建必须成功，
# 证明后续 viewer 403 是权限拒绝而非链路缺陷。
if ($deny.code -ne "OK") {
    throw "positive control failed: admin must create medium, got $($deny.code) $($deny.message)"
}
Write-Host "    positive control: admin can create medium"
$badRegister = Invoke-ApiRaw -Method POST -Path "/api/executions/agents/register" -Headers @{ "X-Register-Token" = "wrong-token" } -Body @{
    medium_id = "med-missing"; agent_id = "agent-bad"
}
if ($badRegister.code -ne "PERMISSION_DENIED") {
    throw "expected PERMISSION_DENIED for invalid register token, got $($badRegister.code)"
}


# 批次 K5：低权限 403 矩阵——viewer 仅有 app:executions:read，
# 对 Medium 创建/更新/禁用、Agent 管理面（enable/disable/tokens/revoke/列表）、
# 执行创建必须全部 403；agent 面心跳用用户 JWT 必须 401（agent token 鉴权链独立）。
Write-Host "==> batch K5: seed viewer user for 403 matrix"
$viewerName = "viewer_exec_e2e_$RunId"
$viewerCreated = Invoke-ApiRaw -Method POST -Path "/api/identity/admin/users" -Headers $auth -Body @{
    username = $viewerName
    password = "ViewerExecE2e!12345"
    display_name = "E2E Exec Viewer"
    email = "$viewerName@example.com"
}
if ($viewerCreated.code -ne "OK") { throw "create viewer user failed: $($viewerCreated.code)" }
$viewerUserId = $viewerCreated.data.id
$rolePage = Invoke-ApiRaw -Method GET -Path "/api/identity/roles?page=1&page_size=100&status=active" -Headers $auth
$viewerRole = $rolePage.data.items | Where-Object { $_.code -eq "viewer" } | Select-Object -First 1
if (-not $viewerRole) { throw "viewer role not found" }
$bind = Invoke-ApiRaw -Method PUT -Path ("/api/identity/admin/users/" + $viewerUserId + "/roles") -Headers $auth -Body @{ role_ids = @($viewerRole.id) }
if ($bind.code -ne "OK") { throw "bind viewer role failed: $($bind.code)" }
$viewerLogin = Invoke-ApiRaw -Method POST -Path "/api/identity/login" -Body @{
    username = $viewerName
    password = "ViewerExecE2e!12345"
}
if ($viewerLogin.code -ne "OK") { throw "viewer login failed" }
$viewerAuth = @{ Authorization = "Bearer $($viewerLogin.data.access_token)" }

# 正向对照：viewer 有 app:executions:read——任务列表必须可读，
# 证明后续 403 是权限拒绝而非认证失败。
$readControl = Invoke-ApiRaw -Method GET -Path "/api/executions/tasks?page=1&page_size=1" -Headers $viewerAuth
if ($readControl.code -ne "OK") {
    throw "positive control failed: viewer must read execution tasks, got $($readControl.code)"
}
Write-Host "    positive control: viewer can read execution tasks"

function Assert-PermissionDenied {
    param([string]$Label, $Result)
    if ($Result.code -ne "PERMISSION_DENIED") {
        throw ("expected PERMISSION_DENIED for " + $Label + ", got " + $Result.code + " " + $Result.message)
    }
    Write-Host ("    403 ok: " + $Label)
}

# Medium 管理面（app:executions:media:create / update）
Assert-PermissionDenied -Label "media create" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/media" -Headers $viewerAuth -Body @{
    name = "viewer should not create"; medium_type = "jumpbox"
})
Assert-PermissionDenied -Label "media update" -Result (Invoke-ApiRaw -Method PATCH -Path "/api/executions/media/med-nonexistent" -Headers $viewerAuth -Body @{
    description = "viewer should not update"
})
Assert-PermissionDenied -Label "media disable" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/media/med-nonexistent/disable" -Headers $viewerAuth)

# Agent 管理面（app:executions:agents:manage）
Assert-PermissionDenied -Label "agents list" -Result (Invoke-ApiRaw -Method GET -Path "/api/executions/agents?page=1&page_size=1" -Headers $viewerAuth)
Assert-PermissionDenied -Label "agent disable" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/agents/agent-nonexistent/disable" -Headers $viewerAuth)
Assert-PermissionDenied -Label "agent enable" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/agents/agent-nonexistent/enable" -Headers $viewerAuth)
Assert-PermissionDenied -Label "agent tokens list" -Result (Invoke-ApiRaw -Method GET -Path "/api/executions/agents/agent-nonexistent/tokens" -Headers $viewerAuth)
Assert-PermissionDenied -Label "agent token revoke" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/agents/agent-nonexistent/tokens/agtok-nonexistent/revoke" -Headers $viewerAuth -Body @{
    reason = "viewer should not revoke"
})

# 执行创建（app:executions:create）
Assert-PermissionDenied -Label "execution create" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/tasks" -Headers $viewerAuth -Body @{
    name = "viewer should not create"
    source_type = "manual"
    operation_type = "command"
    execution_mode = "agent"
    medium_id = "med-nonexistent"
    command_spec_id = "cmd_linux_disk_usage"
    arguments = @{ mount_point = "/" }
    risk_level = "high"
})

# 失败步骤手动重试（批次 L5d；权限沿用 app:executions:confirm——重试=再次真实执行，viewer 必须 403，
# 且鉴权先于存在性判定：对不存在的任务同样 403 而非 404，不泄露任务存在性）。
Assert-PermissionDenied -Label "step retry" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/tasks/task-nonexistent/steps/step-nonexistent/retry" -Headers $viewerAuth -Body @{
    confirm_text = "CONFIRM"
})

# Command Spec 管理面（批次 L5b；app:executions:command_specs:create/update/delete——
# 脚本库管理是平台安全边界本身，仅绑 admin 角色）。
Assert-PermissionDenied -Label "command spec create" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/command-specs" -Headers $viewerAuth -Body @{
    name = "viewer should not create"; medium_types = @("jumpbox"); risk_level = "low"
    command_template = "uptime"; timeout_seconds = 10
})
Assert-PermissionDenied -Label "command spec update" -Result (Invoke-ApiRaw -Method PATCH -Path "/api/executions/command-specs/cmd_linux_disk_usage" -Headers $viewerAuth -Body @{
    description = "viewer should not update"
})
Assert-PermissionDenied -Label "command spec enable" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/command-specs/cmd_linux_disk_usage/enable" -Headers $viewerAuth)
Assert-PermissionDenied -Label "command spec disable" -Result (Invoke-ApiRaw -Method POST -Path "/api/executions/command-specs/cmd_linux_disk_usage/disable" -Headers $viewerAuth)

# agent 面心跳：用户 JWT 不是 agent token——哈希定位失败，必须 401 UNAUTHENTICATED。
$hbDeny = Invoke-ApiRaw -Method POST -Path "/api/executions/agents/agent-nonexistent/heartbeat" -Headers $viewerAuth -Body @{
    status = "online"; running_tasks = 0; free_slots = 1
}
if ($hbDeny.code -ne "UNAUTHENTICATED") {
    throw "expected UNAUTHENTICATED for user JWT on agent heartbeat, got $($hbDeny.code)"
}
Write-Host "    401 ok: user JWT rejected on agent-plane heartbeat"

Write-Host "==> E2E execution agent permission checks passed"
