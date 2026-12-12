# 变更与发布管理端到端验证（批次 W4g；批次 Y1 修复：登录端点 /api/identity/login + CSRF WebSession 适配）
# 覆盖：创建/编辑/审批流（拒绝打回+通过推进）/发布步骤编排/暂停点/生命周期/回滚/权限/错误码语义
param(
  [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
  [string]$Username = "admin",
  [string]$Password = "admin123"
)
$ErrorActionPreference = "Stop"
$failCount = 0

function Assert-True($cond, $name) {
  if ($cond) { Write-Host "[PASS] $name" -ForegroundColor Green }
  else { Write-Host "[FAIL] $name" -ForegroundColor Red; $script:failCount++ }
}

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
  # CSRF 双提交经 WebSession 携带（批次 X9 模式）——PS 5.1 的 Invoke-WebRequest 底层
  # HttpWebRequest 静默丢弃受限 Cookie 头；令牌无服务端状态，自助铸造一致对即可。
  # 登录后会话容器含认证 cookie，后续变更方法必须持续携带一致对。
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

# Invoke-ApiExpectError：负向断言 helper（PS 5.1 兼容——不使用 SkipHttpErrorCheck）。
# 非 2xx 时 Invoke-WebRequest 抛 WebException，从 Response 提取状态码；
# HTTP 200 但业务 code 非 OK 按 -1 处理（不匹配任何预期状态即失败）。
function Invoke-ApiExpectError {
  param(
    [string]$Method,
    [string]$Path,
    [hashtable]$Headers = @{},
    $Body = $null,
    [int]$ExpectedStatus = 400
  )
  $statusCode = 0
  try {
    Invoke-Api -Method $Method -Path $Path -Headers $Headers -Body $Body | Out-Null
  } catch {
    if ($null -ne $_.Exception.Response) {
      $statusCode = [int]$_.Exception.Response.StatusCode
    } else {
      $statusCode = -1
    }
  }
  if ($statusCode -eq 0) { throw "expected HTTP $ExpectedStatus for $Method $Path but request succeeded" }
  if ($statusCode -ne $ExpectedStatus) { throw "expected HTTP $ExpectedStatus for $Method $Path, got $statusCode" }
}

# 登录
Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
  username = $Username
  password = $Password
}
$token = $login.access_token
Assert-True ($null -ne $token) "登录获取 token"
$headers = @{ Authorization = "Bearer $token" }

# 0. 不存在变更详情返回 404（批次 Y1 错误翻译层回归）
try {
  Invoke-ApiExpectError -Method GET -Path "/api/changes/chg-not-exists-y1" -Headers $headers -ExpectedStatus 404
  Assert-True $true "不存在变更返回 404 NOT_FOUND"
} catch {
  Assert-True $false "不存在变更返回 404 NOT_FOUND（实际：$($_.Exception.Message)）"
}

# 1. 创建变更
$created = Invoke-Api -Method POST -Path "/api/changes" -Headers $headers -Body @{
  title = "E2E 变更验证"; description = "端到端验证"; change_type = "normal"; risk_level = "high"
  application_id = "app-e2e"; version = "v2.0.0"
  release_plan = "滚动发布三批"; rollback_plan = "回滚至 v1.9"; verify_checklist = "- 接口可用性`n- 错误率"
}
$changeId = $created.change_id
Assert-True ($null -ne $changeId) "创建变更"
Assert-True ($created.status -eq "draft") "初始状态 draft"

# 2. 审批中冻结前——先定义步骤
$stepsResp = Invoke-Api -Method PUT -Path "/api/changes/$changeId/steps" -Headers $headers -Body @{
  steps = @(
    @{ name = "第一批 10%"; batch_label = "batch-1" },
    @{ name = "第二批 50%"; batch_label = "batch-2"; pause_before = $true },
    @{ name = "全量 100%"; batch_label = "batch-3"; pause_before = $true }
  )
}
Assert-True ($stepsResp.steps.Count -eq 3) "定义三个发布步骤"

# 3. 无方案变更提交审批拒绝（412）
$noPlan = Invoke-Api -Method POST -Path "/api/changes" -Headers $headers -Body @{ title = "无方案"; risk_level = "low" }
try {
  Invoke-ApiExpectError -Method POST -Path "/api/changes/$($noPlan.change_id)/submit-approval" -Headers $headers -Body @{} -ExpectedStatus 412
  Assert-True $true "无发布/回滚方案提交审批被拒绝（412）"
} catch {
  Assert-True $false "无发布/回滚方案提交审批被拒绝（412）（实际：$($_.Exception.Message)）"
}

# 4. 提交审批
$submitted = Invoke-Api -Method POST -Path "/api/changes/$changeId/submit-approval" -Headers $headers -Body @{}
Assert-True ($submitted.status -eq "pending_approval" -and $submitted.approval_id -ne "") "提交审批进入 pending_approval"
$approvalId = $submitted.approval_id

# 5. 审批中冻结：编辑拒绝（412）
try {
  Invoke-ApiExpectError -Method PUT -Path "/api/changes/$changeId" -Headers $headers -Body @{ title = "篡改" } -ExpectedStatus 412
  Assert-True $true "审批中编辑被拒绝（412）"
} catch {
  Assert-True $false "审批中编辑被拒绝（412）（实际：$($_.Exception.Message)）"
}

# 6. 手动流转拒绝（不能绕过审批，412）
try {
  Invoke-ApiExpectError -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "approved" } -ExpectedStatus 412
  Assert-True $true "审批中手动流转被拒绝（412）"
} catch {
  Assert-True $false "审批中手动流转被拒绝（412）（实际：$($_.Exception.Message)）"
}

# 7. 审批拒绝打回 draft
Invoke-Api -Method POST -Path "/api/approvals/$approvalId/decide" -Headers $headers -Body @{ approve = $false; comment = "方案需完善" } | Out-Null
$afterReject = Invoke-Api -Method GET -Path "/api/changes/$changeId" -Headers $headers
Assert-True ($afterReject.status -eq "draft") "审批拒绝打回 draft"

# 8. 重新提交并通过
$resub = Invoke-Api -Method POST -Path "/api/changes/$changeId/submit-approval" -Headers $headers -Body @{}
Invoke-Api -Method POST -Path "/api/approvals/$($resub.approval_id)/decide" -Headers $headers -Body @{ approve = $true; comment = "同意" } | Out-Null
$afterApprove = Invoke-Api -Method GET -Path "/api/changes/$changeId" -Headers $headers
Assert-True ($afterApprove.status -eq "approved") "审批通过推进 approved"

# 9. 发布生命周期：排期 -> 发布中
Invoke-Api -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "scheduled" } | Out-Null
Invoke-Api -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "releasing" } | Out-Null
$releasing = Invoke-Api -Method GET -Path "/api/changes/$changeId" -Headers $headers
Assert-True ($releasing.steps[0].status -eq "active") "首步自动激活"
Assert-True ($releasing.steps[1].status -eq "pending") "暂停点步保持 pending"

# 10. verifying 前置拦截（412）
try {
  Invoke-ApiExpectError -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "verifying" } -ExpectedStatus 412
  Assert-True $true "步骤未完成时 verifying 被拦截（412）"
} catch {
  Assert-True $false "步骤未完成时 verifying 被拦截（412）（实际：$($_.Exception.Message)）"
}

# 11. 步骤推进：完成步1 -> 恢复步2 -> 完成步2 -> 恢复步3 -> 完成步3
Invoke-Api -Method POST -Path "/api/changes/$changeId/steps/1/complete" -Headers $headers | Out-Null
$mid = Invoke-Api -Method GET -Path "/api/changes/$changeId" -Headers $headers
Assert-True ($mid.steps[1].status -eq "pending") "完成步1后暂停步仍 pending（不自动激活）"
Invoke-Api -Method POST -Path "/api/changes/$changeId/steps/2/resume" -Headers $headers | Out-Null
Invoke-Api -Method POST -Path "/api/changes/$changeId/steps/2/complete" -Headers $headers | Out-Null
Invoke-Api -Method POST -Path "/api/changes/$changeId/steps/3/resume" -Headers $headers | Out-Null
Invoke-Api -Method POST -Path "/api/changes/$changeId/steps/3/complete" -Headers $headers | Out-Null
$allDone = Invoke-Api -Method GET -Path "/api/changes/$changeId" -Headers $headers
Assert-True ($allDone.steps[2].status -eq "done") "全部步骤完成"

# 12. verifying -> done
Invoke-Api -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "verifying" } | Out-Null
$doneResp = Invoke-Api -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "done" }
Assert-True ($doneResp.status -eq "done" -and $null -ne $doneResp.finished_at) "verifying->done 完成并打时间戳"

# 13. 变更报告
$report = Invoke-Api -Method POST -Path "/api/changes/$changeId/report" -Headers $headers -Body @{ content = "发布顺利，三批无异常" }
Assert-True ($report.change_report -ne "") "变更报告写入"

# 14. 终态不可流转（412）
try {
  Invoke-ApiExpectError -Method POST -Path "/api/changes/$changeId/transition" -Headers $headers -Body @{ status = "releasing" } -ExpectedStatus 412
  Assert-True $true "终态流转被拒绝（412）"
} catch {
  Assert-True $false "终态流转被拒绝（412）（实际：$($_.Exception.Message)）"
}

# 15. 时间线完整
$detail = Invoke-Api -Method GET -Path "/api/changes/$changeId" -Headers $headers
Assert-True ($detail.timeline.Count -ge 6) "时间线事件齐备"

# 16. 审批中心 todo 查询结构
$todo = Invoke-Api -Method GET -Path "/api/approvals?todo=true" -Headers $headers
Assert-True ($null -ne $todo) "审批中心 todo 查询"

# 17. 无效 token 401
$unauth = $false
try {
  Invoke-Api -Method GET -Path "/api/changes" -Headers @{ Authorization = "Bearer invalid" } | Out-Null
} catch { $unauth = $true }
Assert-True $unauth "无效 token 401"

Write-Host ""
if ($failCount -eq 0) { Write-Host "e2e-change 全部通过" -ForegroundColor Green; exit 0 }
else { Write-Host "e2e-change 失败 $failCount 项" -ForegroundColor Red; exit 1 }
