# Notification E2E verification (requires PostgreSQL + running API + migrations).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-notification.ps1
#
# 覆盖：通道 CRUD 与 endpoint 脱敏、模板 CRUD、同步直发（本地 mock webhook 接收器
# 真实捕获出站 POST）、失败手动重发（attempts 累计）、巡检建议通知模板渲染
# （{run_id}/{policy_name}/{rec_count} 占位符替换）。

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123",
    [int]$MockPort = 18099
)

$ErrorActionPreference = "Stop"

$RunId = [guid]::NewGuid().ToString("N").Substring(0, 8)
$CaptureFile = Join-Path $env:TEMP "aiops-notify-e2e-$RunId.jsonl"
$ReceiverScript = Join-Path $env:TEMP "aiops-notify-receiver-$RunId.py"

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

# 允许调用方忽略 API 错误（用于预期失败的语义验证）。
function Invoke-ApiAllowFail {
    param(
        [string]$Method,
        [string]$Path,
        [hashtable]$Headers = @{},
        $Body = $null
    )
    try {
        return @{ ok = $true; data = (Invoke-Api -Method $Method -Path $Path -Headers $Headers -Body $Body) }
    } catch {
        return @{ ok = $false; error = $_.Exception.Message }
    }
}

# --- 本地 mock webhook 接收器：逐行记录出站 POST body 到 capture 文件 ---
$receiverPy = @"
import json, threading
from http.server import BaseHTTPRequestHandler, HTTPServer

CAPTURE = r"$CaptureFile"

class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length).decode("utf-8", "replace")
        with open(CAPTURE, "a", encoding="utf-8") as fh:
            fh.write(json.dumps({"path": self.path, "body": body}) + "\n")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b"{}")
    def log_message(self, *args):
        pass

HTTPServer(("127.0.0.1", $MockPort), Handler).serve_forever()
"@
Set-Content -Path $ReceiverScript -Value $receiverPy -Encoding UTF8
if (Test-Path $CaptureFile) { Remove-Item $CaptureFile -Force }

$receiverProc = Start-Process -PassThru -WindowStyle Hidden python -ArgumentList "`"$ReceiverScript`""
Start-Sleep -Milliseconds 900

function Get-CapturedBodies {
    if (-not (Test-Path $CaptureFile)) { return @() }
    return @(Get-Content $CaptureFile -Encoding UTF8 | ForEach-Object {
        $line = $_ | ConvertFrom-Json
        ($line.body | ConvertFrom-Json)
    })
}

try {
    Write-Host "==> login as $Username"
    $login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
        username = $Username
        password = $Password
    }
    $auth = @{ Authorization = "Bearer $($login.access_token)" }

    Write-Host "==> create webhook channel pointing at local mock receiver"
    $channel = Invoke-Api -Method POST -Path "/api/notifications/channels" -Headers $auth -Body @{
        name = "E2E Webhook $RunId"
        channel_type = "webhook"
        endpoint = "http://127.0.0.1:$MockPort/hook"
        description = "E2E notification channel"
    }
    $channelId = $channel.channel_id
    if (-not $channelId) { throw "create channel response missing channel_id" }
    Write-Host ("    channel_id=" + $channelId)

    Write-Host "==> verify endpoint masking in list (plaintext must never round-trip)"
    $channels = Invoke-Api -Method GET -Path "/api/notifications/channels?page_size=50" -Headers $auth
    $listed = @($channels.items | Where-Object { $_.channel_id -eq $channelId })[0]
    if (-not $listed) { throw "created channel missing in list" }
    if (-not $listed.endpoint_masked -or -not $listed.has_endpoint) {
        throw "list missing endpoint_masked/has_endpoint"
    }
    if ($listed.endpoint_masked -eq "http://127.0.0.1:$MockPort/hook" -or ($listed.endpoint_masked -match "hook")) {
        throw "endpoint_masked leaks plaintext endpoint: $($listed.endpoint_masked)"
    }

    Write-Host "==> create webhook template with placeholders"
    $template = Invoke-Api -Method POST -Path "/api/notifications/templates" -Headers $auth -Body @{
        name = "E2E Template $RunId"
        channel_type = "webhook"
        title_template = "巡检通知：{policy_name}"
        body_template = "run {run_id} 共 {rec_count} 条建议"
    }
    $templateId = $template.template_id
    if (-not $templateId) { throw "create template response missing template_id" }

    Write-Host "==> template disable/enable cycle is idempotent-manageable"
    Invoke-Api -Method POST -Path "/api/notifications/templates/$templateId/disable" -Headers $auth | Out-Null
    Invoke-Api -Method POST -Path "/api/notifications/templates/$templateId/enable" -Headers $auth | Out-Null

    Write-Host "==> test send channel (sync send success path)"
    $sent = Invoke-Api -Method POST -Path "/api/notifications/channels/$channelId/test" -Headers $auth
    if ($sent.status -ne "success") { throw "test send expected success, got $($sent.status): $($sent.last_error)" }
    Start-Sleep -Milliseconds 400
    $bodies = Get-CapturedBodies
    $testHit = @($bodies | Where-Object { $_.title -match "通知通道测试" })
    if ($testHit.Count -lt 1) { throw "mock receiver did not capture test send POST" }
    if (-not $testHit[0].content -or -not $testHit[0].timestamp) {
        throw "webhook payload missing content/timestamp fields"
    }
    Write-Host "    mock receiver captured test send (title/content/timestamp present)"

    Write-Host "==> failure path: channel to closed port fails, then manual resend succeeds after endpoint fix"
    $badChannel = Invoke-Api -Method POST -Path "/api/notifications/channels" -Headers $auth -Body @{
        name = "E2E Broken $RunId"
        channel_type = "webhook"
        endpoint = "http://127.0.0.1:1/never"
    }
    $badId = $badChannel.channel_id
    $failed = Invoke-Api -Method POST -Path "/api/notifications/channels/$badId/test" -Headers $auth
    if ($failed.status -ne "failed") { throw "broken endpoint send expected failed, got $($failed.status)" }
    if (-not $failed.last_error) { throw "failed message missing last_error" }
    if ($failed.last_error -match "127.0.0.1:1") {
        throw "last_error leaks endpoint URL (contract: network errors strip URL)"
    }
    $messageId = $failed.message_id

    $resendBeforeFix = Invoke-Api -Method POST -Path "/api/notifications/messages/$messageId/resend" -Headers $auth
    if ($resendBeforeFix.status -ne "failed") { throw "resend before fix expected failed, got $($resendBeforeFix.status)" }

    # PATCH endpoint 指向可用接收器后重发应成功，attempts 累计。
    Invoke-Api -Method PATCH -Path "/api/notifications/channels/$badId" -Headers $auth -Body @{
        endpoint = "http://127.0.0.1:$MockPort/hook"
    } | Out-Null
    $resent = Invoke-Api -Method POST -Path "/api/notifications/messages/$messageId/resend" -Headers $auth
    if ($resent.status -ne "success") { throw "resend after fix expected success, got $($resent.status): $($resent.last_error)" }
    if ($resent.attempts -lt 3) { throw "expected attempts cumulative >= 3, got $($resent.attempts)" }
    Write-Host ("    resend succeeded, attempts=" + $resent.attempts)

    Write-Host "==> inspection recommendation notification exercises template rendering"
    $app = Invoke-Api -Method POST -Path "/api/assets/applications" -Headers $auth -Body @{
        name = "notify-e2e-$RunId"
        environment = "prod"
        namespace = "notification-e2e"
        description = "E2E notification scope application"
        observability_service_names = @("notify-e2e-$RunId")
    }
    $appId = $app.id
    $account = Invoke-Api -Method POST -Path "/api/integrations/accounts" -Headers $auth -Body @{
        name = "E2E Notify Fake $RunId"
        provider = "huawei_cloud"
        auth_type = "none"
        regions = @("cn-north-4")
        owner_team = "sre"
    }
    $accountId = $account.account_id
    $policy = Invoke-Api -Method POST -Path "/api/inspections/policies" -Headers $auth -Body @{
        name = "E2E Notify Policy $RunId"
        enabled = $true
        scope = @{
            environment = "prod"
            account_id = $accountId
            provider = "huawei_cloud"
            application_ids = @($appId)
        }
        checks = @("metrics.cpu", "traces.error_rate")
        notify_enabled = $true
        notify_channel_id = $channelId
        notify_template_id = $templateId
    }
    $policyId = $policy.policy_id

    $run = Invoke-Api -Method POST -Path "/api/inspections/policies/$policyId/runs" -Headers $auth
    if ($run.status -notin @("success", "partial")) { throw "inspection run expected success/partial, got $($run.status)" }

    Write-Host "==> verify rendered notification message for the run"
    $messages = Invoke-Api -Method GET -Path "/api/notifications/messages?source_type=inspection_recommendation&page_size=20" -Headers $auth
    $runMsg = @($messages.items | Where-Object { $_.source_id -eq $run.run_id })[0]
    if (-not $runMsg) { throw "no inspection_recommendation message for run $($run.run_id)" }
    if ($runMsg.status -ne "success") { throw "inspection notification expected success, got $($runMsg.status): $($runMsg.last_error)" }
    if ($runMsg.title -ne "巡检通知：E2E Notify Policy $RunId") {
        throw "template title not rendered as expected: $($runMsg.title)"
    }
    if ($runMsg.content -match "\{run_id\}" -or $runMsg.content -match "\{rec_count\}") {
        throw "template placeholders not substituted: $($runMsg.content)"
    }
    if ($runMsg.content -notmatch [regex]::Escape($run.run_id)) {
        throw "rendered content missing run_id substitution: $($runMsg.content)"
    }
    Write-Host ("    rendered title=" + $runMsg.title)

    Write-Host "==> verify mock receiver captured the inspection notification POST"
    Start-Sleep -Milliseconds 300
    $bodies = Get-CapturedBodies
    $inspHit = @($bodies | Where-Object { $_.content -match $run.run_id })
    if ($inspHit.Count -lt 1) { throw "mock receiver did not capture inspection notification" }

    Write-Host "==> cleanup policy, application, account"
    Invoke-Api -Method DELETE -Path "/api/inspections/policies/$policyId" -Headers $auth | Out-Null
    Invoke-Api -Method DELETE -Path "/api/assets/applications/$appId" -Headers $auth | Out-Null
    Invoke-Api -Method DELETE -Path "/api/integrations/accounts/$accountId" -Headers $auth | Out-Null

    Write-Host ""
    Write-Host "PASS: Notification E2E verification completed"
} finally {
    if ($receiverProc -and -not $receiverProc.HasExited) {
        Stop-Process -Id $receiverProc.Id -Force -ErrorAction SilentlyContinue
    }
    Remove-Item $ReceiverScript -Force -ErrorAction SilentlyContinue
    Remove-Item $CaptureFile -Force -ErrorAction SilentlyContinue
}
