# 事件管理端到端验证（批次 W3e；批次 Y1 修复：登录端点 /api/identity/login + CSRF WebSession 适配）
# 覆盖：创建/编辑/流转/根因/处置/复盘/知识沉淀/关联/权限/升格/错误码语义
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

# 0. 不存在事件详情返回 404（批次 Y1 错误翻译层回归）
try {
  Invoke-ApiExpectError -Method GET -Path "/api/incidents/inc-not-exists-y1" -Headers $headers -ExpectedStatus 404
  Assert-True $true "不存在事件返回 404 NOT_FOUND"
} catch {
  Assert-True $false "不存在事件返回 404 NOT_FOUND（实际：$($_.Exception.Message)）"
}

# 1. 创建事件
$created = Invoke-Api -Method POST -Path "/api/incidents" -Headers $headers -Body @{
  title = "E2E 事件验证"; summary = "端到端验证"; severity = "p1"; impact_scope = "支付网关"
}
$incidentId = $created.incident_id
Assert-True ($null -ne $incidentId) "创建事件"
Assert-True ($created.status -eq "open") "初始状态 open"

# 2. 列表查询
$list = Invoke-Api -Method GET -Path "/api/incidents?keyword=E2E" -Headers $headers
Assert-True ($list.total -ge 1) "列表查询命中"

# 3. 编辑
$edited = Invoke-Api -Method PUT -Path "/api/incidents/$incidentId" -Headers $headers -Body @{
  title = "E2E 事件验证（已编辑）"; severity = "p1"
}
Assert-True ($edited.title -like "*已编辑*") "编辑事件"

# 4. 非法流转拒绝 open->resolved（412）
try {
  Invoke-ApiExpectError -Method POST -Path "/api/incidents/$incidentId/transition" -Headers $headers -Body @{ status = "resolved" } -ExpectedStatus 412
  Assert-True $true "open->resolved 非法流转被拒绝（412）"
} catch {
  Assert-True $false "open->resolved 非法流转被拒绝（412）（实际：$($_.Exception.Message)）"
}

# 5. 合法流转 open->mitigating
$trans = Invoke-Api -Method POST -Path "/api/incidents/$incidentId/transition" -Headers $headers -Body @{ status = "mitigating" }
Assert-True ($trans.status -eq "mitigating") "open->mitigating 流转"

# 6. 记录根因与处置
$rc = Invoke-Api -Method POST -Path "/api/incidents/$incidentId/root-cause" -Headers $headers -Body @{ content = "连接池配置过小" }
Assert-True ($rc.root_cause -ne "") "记录根因"
$rs = Invoke-Api -Method POST -Path "/api/incidents/$incidentId/resolution" -Headers $headers -Body @{ content = "扩容连接池并复验" }
Assert-True ($rs.resolution_summary -ne "") "记录处置"

# 7. 解决
$solved = Invoke-Api -Method POST -Path "/api/incidents/$incidentId/transition" -Headers $headers -Body @{ status = "resolved" }
Assert-True ($solved.status -eq "resolved" -and $null -ne $solved.resolved_at) "mitigating->resolved 并打解决时间戳"

# 7.5 关联管理（终态前验证手工关联幂等）
Invoke-Api -Method POST -Path "/api/incidents/$incidentId/links" -Headers $headers -Body @{ object_type = "ticket"; object_id = "t-e2e-1" } | Out-Null
Invoke-Api -Method POST -Path "/api/incidents/$incidentId/links" -Headers $headers -Body @{ object_type = "ticket"; object_id = "t-e2e-1" } | Out-Null
Assert-True $true "重复关联幂等不报错"
Invoke-Api -Method DELETE -Path "/api/incidents/$incidentId/links/ticket/t-e2e-1" -Headers $headers | Out-Null
Assert-True $true "解除关联成功"

# 8. 发布复盘（空结论应拒绝 400）
try {
  Invoke-ApiExpectError -Method POST -Path "/api/incidents/$incidentId/postmortem" -Headers $headers -Body @{ conclusion = "  " } -ExpectedStatus 400
  Assert-True $true "空复盘结论被拒绝（400）"
} catch {
  Assert-True $false "空复盘结论被拒绝（400）（实际：$($_.Exception.Message)）"
}

$pm = Invoke-Api -Method POST -Path "/api/incidents/$incidentId/postmortem" -Headers $headers -Body @{
  conclusion = "根因明确，改进措施已落地"; action_items = "- 连接池评审"
}
Assert-True ($pm.status -eq "postmortem") "发布复盘进入 postmortem"

# 9. 终态冻结（编辑/关联均 412）
try {
  Invoke-ApiExpectError -Method PUT -Path "/api/incidents/$incidentId" -Headers $headers -Body @{ title = "x" } -ExpectedStatus 412
  Assert-True $true "postmortem 终态编辑被拒绝（412）"
} catch {
  Assert-True $false "postmortem 终态编辑被拒绝（412）（实际：$($_.Exception.Message)）"
}
try {
  Invoke-ApiExpectError -Method POST -Path "/api/incidents/$incidentId/links" -Headers $headers -Body @{ object_type = "ticket"; object_id = "t-x" } -ExpectedStatus 412
  Assert-True $true "postmortem 终态关联被拒绝（412）"
} catch {
  Assert-True $false "postmortem 终态关联被拒绝（412）（实际：$($_.Exception.Message)）"
}

# 10. 知识沉淀
$kd = Invoke-Api -Method POST -Path "/api/incidents/$incidentId/knowledge-draft" -Headers $headers
Assert-True ($null -ne $kd.document_id) "知识库草稿创建"
$detail = Invoke-Api -Method GET -Path "/api/incidents/$incidentId" -Headers $headers
$kbLinked = $false
foreach ($l in $detail.links) { if ($l.object_type -eq "knowledge") { $kbLinked = $true } }
Assert-True $kbLinked "knowledge 关联自动建立"

# 12. 升格端点参数校验（空 alert_id 400）
try {
  Invoke-ApiExpectError -Method POST -Path "/api/incidents/escalate" -Headers $headers -Body @{ alert_id = "" } -ExpectedStatus 400
  Assert-True $true "空 alert_id 升格被拒绝（400）"
} catch {
  Assert-True $false "空 alert_id 升格被拒绝（400）（实际：$($_.Exception.Message)）"
}

# 13. 时间线合并结构
$detail2 = Invoke-Api -Method GET -Path "/api/incidents/$incidentId" -Headers $headers
Assert-True ($detail2.timeline.Count -ge 3) "时间线条目存在（created/transition/postmortem 等）"

# 14. 无权限访问拒绝（错误 token 401）
$unauth = $false
try {
  Invoke-Api -Method GET -Path "/api/incidents" -Headers @{ Authorization = "Bearer invalid" } | Out-Null
} catch { $unauth = $true }
Assert-True $unauth "无效 token 访问被拒绝"

if ($failCount -gt 0) {
  Write-Host "e2e-incident 失败 $failCount 项" -ForegroundColor Red
  exit 1
}
Write-Host "e2e-incident 全部通过" -ForegroundColor Green
