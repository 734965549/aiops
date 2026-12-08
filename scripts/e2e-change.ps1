# 变更与发布管理端到端验证（批次 W4g）
# 覆盖：创建/编辑/审批流（拒绝打回+通过推进）/发布步骤编排/暂停点/生命周期/回滚/权限
param(
  [string]$BaseUrl = "http://127.0.0.1:8080",
  [string]$Username = "admin",
  [string]$Password = "admin123"
)
$ErrorActionPreference = "Stop"
$failCount = 0

function Assert-True($cond, $name) {
  if ($cond) { Write-Host "[PASS] $name" -ForegroundColor Green }
  else { Write-Host "[FAIL] $name" -ForegroundColor Red; $script:failCount++ }
}

$loginBody = @{ username = $Username; password = $Password } | ConvertTo-Json
$loginResp = Invoke-RestMethod -Uri "$BaseUrl/api/auth/login" -Method Post -Body $loginBody -ContentType "application/json"
$token = $loginResp.data.access_token
Assert-True ($null -ne $token) "登录获取 token"
$headers = @{ Authorization = "Bearer $token" }

# 1. 创建变更
$createBody = @{
  title = "E2E 变更验证"; description = "端到端验证"; change_type = "normal"; risk_level = "high"
  application_id = "app-e2e"; version = "v2.0.0"
  release_plan = "滚动发布三批"; rollback_plan = "回滚至 v1.9"; verify_checklist = "- 接口可用性`n- 错误率"
} | ConvertTo-Json
$created = Invoke-RestMethod -Uri "$BaseUrl/api/changes" -Method Post -Body $createBody -ContentType "application/json" -Headers $headers
$changeId = $created.data.change_id
Assert-True ($created.code -eq "OK" -and $null -ne $changeId) "创建变更"
Assert-True ($created.data.status -eq "draft") "初始状态 draft"

# 2. 审批中冻结前——先定义步骤
$stepsBody = @{
  steps = @(
    @{ name = "第一批 10%"; batch_label = "batch-1" },
    @{ name = "第二批 50%"; batch_label = "batch-2"; pause_before = $true },
    @{ name = "全量 100%"; batch_label = "batch-3"; pause_before = $true }
  )
} | ConvertTo-Json -Depth 4
$stepsResp = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/steps" -Method Put -Body $stepsBody -ContentType "application/json" -Headers $headers
Assert-True ($stepsResp.data.steps.Count -eq 3) "定义三个发布步骤"

# 3. 无方案变更提交审批拒绝
$noPlan = Invoke-RestMethod -Uri "$BaseUrl/api/changes" -Method Post -Body (@{ title = "无方案"; risk_level = "low" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
$noPlanRejected = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/changes/$($noPlan.data.change_id)/submit-approval" -Method Post -Body "{}" -ContentType "application/json" -Headers $headers | Out-Null
} catch { $noPlanRejected = $true }
Assert-True $noPlanRejected "无发布/回滚方案提交审批被拒绝"

# 4. 提交审批
$submitted = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/submit-approval" -Method Post -Body "{}" -ContentType "application/json" -Headers $headers
Assert-True ($submitted.data.status -eq "pending_approval" -and $submitted.data.approval_id -ne "") "提交审批进入 pending_approval"
$approvalId = $submitted.data.approval_id

# 5. 审批中冻结：编辑拒绝
$frozen = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Method Put -Body (@{ title = "篡改" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $frozen = $true }
Assert-True $frozen "审批中编辑被拒绝"

# 6. 手动流转拒绝（不能绕过审批）
$manualRejected = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "approved" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $manualRejected = $true }
Assert-True $manualRejected "审批中手动流转被拒绝"

# 7. 审批拒绝打回 draft
Invoke-RestMethod -Uri "$BaseUrl/api/approvals/$approvalId/decide" -Method Post -Body (@{ approve = $false; comment = "方案需完善" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
$afterReject = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Headers $headers
Assert-True ($afterReject.data.status -eq "draft") "审批拒绝打回 draft"

# 8. 重新提交并通过
$resub = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/submit-approval" -Method Post -Body "{}" -ContentType "application/json" -Headers $headers
Invoke-RestMethod -Uri "$BaseUrl/api/approvals/$($resub.data.approval_id)/decide" -Method Post -Body (@{ approve = $true; comment = "同意" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
$afterApprove = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Headers $headers
Assert-True ($afterApprove.data.status -eq "approved") "审批通过推进 approved"

# 9. 发布生命周期：排期 -> 发布中
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "scheduled" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "releasing" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
$releasing = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Headers $headers
Assert-True ($releasing.data.steps[0].status -eq "active") "首步自动激活"
Assert-True ($releasing.data.steps[1].status -eq "pending") "暂停点步保持 pending"

# 10. verifying 前置拦截
$verifyBlocked = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "verifying" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $verifyBlocked = $true }
Assert-True $verifyBlocked "步骤未完成时 verifying 被拦截"

# 11. 步骤推进：完成步1 -> 恢复步2 -> 完成步2 -> 恢复步3 -> 完成步3
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/steps/1/complete" -Method Post -Headers $headers | Out-Null
$mid = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Headers $headers
Assert-True ($mid.data.steps[1].status -eq "pending") "完成步1后暂停步仍 pending（不自动激活）"
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/steps/2/resume" -Method Post -Headers $headers | Out-Null
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/steps/2/complete" -Method Post -Headers $headers | Out-Null
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/steps/3/resume" -Method Post -Headers $headers | Out-Null
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/steps/3/complete" -Method Post -Headers $headers | Out-Null
$allDone = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Headers $headers
Assert-True ($allDone.data.steps[2].status -eq "done") "全部步骤完成"

# 12. verifying -> done
Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "verifying" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
$doneResp = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "done" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($doneResp.data.status -eq "done" -and $null -ne $doneResp.data.finished_at) "verifying->done 完成并打时间戳"

# 13. 变更报告
$report = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/report" -Method Post -Body (@{ content = "发布顺利，三批无异常" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($report.data.change_report -ne "") "变更报告写入"

# 14. 终态不可流转
$terminalRejected = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId/transition" -Method Post -Body (@{ status = "releasing" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $terminalRejected = $true }
Assert-True $terminalRejected "终态流转被拒绝"

# 15. 时间线完整
$detail = Invoke-RestMethod -Uri "$BaseUrl/api/changes/$changeId" -Headers $headers
Assert-True ($detail.data.timeline.Count -ge 6) "时间线事件齐备"

# 16. 审批中心 todo 查询结构
$todo = Invoke-RestMethod -Uri "$BaseUrl/api/approvals?todo=true" -Headers $headers
Assert-True ($todo.code -eq "OK") "审批中心 todo 查询"

# 17. 无效 token 401
$unauth = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/changes" -Headers @{ Authorization = "Bearer invalid" } | Out-Null
} catch { $unauth = $true }
Assert-True $unauth "无效 token 401"

Write-Host ""
if ($failCount -eq 0) { Write-Host "e2e-change 全部通过" -ForegroundColor Green; exit 0 }
else { Write-Host "e2e-change 失败 $failCount 项" -ForegroundColor Red; exit 1 }
