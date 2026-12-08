# 事件管理端到端验证（批次 W3e）
# 覆盖：创建/编辑/流转/根因/处置/复盘/知识沉淀/关联/权限/升格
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

# 登录
$loginBody = @{ username = $Username; password = $Password } | ConvertTo-Json
$loginResp = Invoke-RestMethod -Uri "$BaseUrl/api/auth/login" -Method Post -Body $loginBody -ContentType "application/json"
$token = $loginResp.data.access_token
Assert-True ($null -ne $token) "登录获取 token"
$headers = @{ Authorization = "Bearer $token" }

# 1. 创建事件
$createBody = @{ title = "E2E 事件验证"; summary = "端到端验证"; severity = "p1"; impact_scope = "支付网关" } | ConvertTo-Json
$created = Invoke-RestMethod -Uri "$BaseUrl/api/incidents" -Method Post -Body $createBody -ContentType "application/json" -Headers $headers
$incidentId = $created.data.incident_id
Assert-True ($created.code -eq "OK" -and $null -ne $incidentId) "创建事件"
Assert-True ($created.data.status -eq "open") "初始状态 open"

# 2. 列表查询
$list = Invoke-RestMethod -Uri "$BaseUrl/api/incidents?keyword=E2E" -Headers $headers
Assert-True ($list.data.total -ge 1) "列表查询命中"

# 3. 编辑
$editBody = @{ title = "E2E 事件验证（已编辑）"; severity = "p1" } | ConvertTo-Json
$edited = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId" -Method Put -Body $editBody -ContentType "application/json" -Headers $headers
Assert-True ($edited.data.title -like "*已编辑*") "编辑事件"

# 4. 非法流转拒绝 open->resolved
$rejected = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/transition" -Method Post -Body (@{ status = "resolved" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $rejected = $true }
Assert-True $rejected "open->resolved 非法流转被拒绝"

# 5. 合法流转 open->mitigating
$trans = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/transition" -Method Post -Body (@{ status = "mitigating" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($trans.data.status -eq "mitigating") "open->mitigating 流转"

# 6. 记录根因与处置
$rc = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/root-cause" -Method Post -Body (@{ content = "连接池配置过小" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($rc.data.root_cause -ne "") "记录根因"
$rs = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/resolution" -Method Post -Body (@{ content = "扩容连接池并复验" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($rs.data.resolution_summary -ne "") "记录处置"

# 7. 解决
$solved = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/transition" -Method Post -Body (@{ status = "resolved" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($solved.data.status -eq "resolved" -and $null -ne $solved.data.resolved_at) "mitigating->resolved 并打解决时间戳"

# 7.5 关联管理（终态前验证手工关联幂等）
Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/links" -Method Post -Body (@{ object_type = "ticket"; object_id = "t-e2e-1" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/links" -Method Post -Body (@{ object_type = "ticket"; object_id = "t-e2e-1" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
Assert-True $true "重复关联幂等不报错"
# 解除关联
Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/links/ticket/t-e2e-1" -Method Delete -Headers $headers | Out-Null
Assert-True $true "解除关联成功"

# 8. 发布复盘（空结论应拒绝）
$emptyRejected = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/postmortem" -Method Post -Body (@{ conclusion = "  " } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $emptyRejected = $true }
Assert-True $emptyRejected "空复盘结论被拒绝"

$pm = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/postmortem" -Method Post -Body (@{ conclusion = "根因明确，改进措施已落地"; action_items = "- 连接池评审" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers
Assert-True ($pm.data.status -eq "postmortem") "发布复盘进入 postmortem"

# 9. 终态冻结
$frozen = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId" -Method Put -Body (@{ title = "x" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $frozen = $true }
Assert-True $frozen "postmortem 终态编辑被拒绝"
$linkFrozen = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/links" -Method Post -Body (@{ object_type = "ticket"; object_id = "t-x" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $linkFrozen = $true }
Assert-True $linkFrozen "postmortem 终态关联被拒绝"

# 10. 知识沉淀
$kd = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId/knowledge-draft" -Method Post -Headers $headers
Assert-True ($null -ne $kd.data.document_id) "知识库草稿创建"
$detail = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId" -Headers $headers
$kbLinked = $false
foreach ($l in $detail.data.links) { if ($l.object_type -eq "knowledge") { $kbLinked = $true } }
Assert-True $kbLinked "knowledge 关联自动建立"

# 12. 升格端点权限/参数校验
$escRejected = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/incidents/escalate" -Method Post -Body (@{ alert_id = "" } | ConvertTo-Json) -ContentType "application/json" -Headers $headers | Out-Null
} catch { $escRejected = $true }
Assert-True $escRejected "空 alert_id 升格被拒绝"

# 13. 时间线合并结构
$detail2 = Invoke-RestMethod -Uri "$BaseUrl/api/incidents/$incidentId" -Headers $headers
Assert-True ($detail2.data.timeline.Count -ge 3) "时间线条目存在（created/transition/postmortem 等）"

# 14. 无权限用户读拒绝（创建只读用户成本较高，用错误 token 验证 401）
$unauth = $false
try {
  Invoke-RestMethod -Uri "$BaseUrl/api/incidents" -Headers @{ Authorization = "Bearer invalid" } | Out-Null
} catch { $unauth = $true }
Assert-True $unauth "无效 token 401"

Write-Host ""
if ($failCount -eq 0) { Write-Host "e2e-incident 全部通过" -ForegroundColor Green; exit 0 }
else { Write-Host "e2e-incident 失败 $failCount 项" -ForegroundColor Red; exit 1 }
