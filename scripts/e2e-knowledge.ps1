# Knowledge E2E verification (requires PostgreSQL + running API + migrations through 0080).
# Usage:
#   docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
#   go run ./cmd/migrate
#   .\scripts\e2e-knowledge.ps1

param(
    [string]$ApiBase = $(if ($env:API_BASE) { $env:API_BASE } else { "http://127.0.0.1:8080" }),
    [string]$Username = "admin",
    [string]$Password = "admin123"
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

Write-Host "==> login as $Username"
$login = Invoke-Api -Method POST -Path "/api/identity/login" -Body @{
    username = $Username
    password = $Password
}
$auth = @{ Authorization = "Bearer $($login.access_token)" }

Write-Host "==> create knowledge document (draft)"
$doc = Invoke-Api -Method POST -Path "/api/knowledge/documents" -Headers $auth -Body @{
    title = "E2E 数据库连接池耗尽处置"
    summary = "RDS 连接数打满时的标准处置步骤"
    content_md = "# 处置步骤`n1. 确认连接数`n2. 回收空闲连接"
    tags = @("rds", "incident", "e2e")
    entities = @(@{ type = "service"; id = "svc-payment" })
}
$docId = $doc.document_id
if (-not $docId) { throw "create response missing document_id" }
if ($doc.status -ne "draft" -or $doc.current_version -ne 1) {
    throw "expected draft v1, got $($doc.status) v$($doc.current_version)"
}
Write-Host ("    document_id=" + $docId + " status=" + $doc.status)

Write-Host "==> update document increments version"
$updated = Invoke-Api -Method PUT -Path ("/api/knowledge/documents/" + $docId) -Headers $auth -Body @{
    title = "E2E 数据库连接池耗尽处置"
    summary = "RDS 连接数打满时的标准处置步骤（修订）"
    content_md = "# 处置步骤`n1. 确认连接数`n2. 回收空闲连接`n3. 扩容"
    tags = @("rds", "incident", "e2e")
    entities = @(@{ type = "service"; id = "svc-payment" })
    change_summary = "补充扩容步骤"
}
if ($updated.current_version -ne 2) {
    throw "expected version 2, got $($updated.current_version)"
}
Write-Host ("    version=" + $updated.current_version)

Write-Host "==> version history has 2 snapshots, v1 immutable"
$versions = Invoke-Api -Method GET -Path ("/api/knowledge/documents/" + $docId + "/versions") -Headers $auth
if ($versions.Count -ne 2) { throw "expected 2 versions, got $($versions.Count)" }
if ($versions[0].version -ne 2 -or $versions[1].version -ne 1) { throw "version order wrong" }
if ($versions[1].content_md -notlike "*回收空闲连接*" -or $versions[1].content_md -like "*扩容*") {
    throw "v1 snapshot must be immutable"
}
Write-Host "    versions=2, v1 immutable confirmed"

Write-Host "==> publish requires transition endpoint"
$published = Invoke-Api -Method POST -Path ("/api/knowledge/documents/" + $docId + "/transition") -Headers $auth -Body @{
    target = "published"
}
if ($published.status -ne "published") { throw "expected published, got $($published.status)" }
Write-Host "    published"

Write-Host "==> search by keyword hits published doc"
$result = Invoke-Api -Method GET -Path "/api/knowledge/documents?keyword=%E8%BF%9E%E6%8E%A5%E6%B1%A0&status=published&page=1&page_size=10" -Headers $auth
$hit = $result.items | Where-Object { $_.document_id -eq $docId }
if (-not $hit) { throw "keyword search missed the published document" }
Write-Host "    keyword search hit"

Write-Host "==> invalid transition rejected"
$rejected = $false
try {
    Invoke-Api -Method POST -Path ("/api/knowledge/documents/" + $docId + "/transition") -Headers $auth -Body @{
        target = "published"
    } | Out-Null
} catch {
    # Invoke-Api 在 code!=OK 时抛错；published->published 非法迁移应在此被拒绝
    $rejected = $true
}
if (-not $rejected) {
    throw "expected invalid transition (published->published) to be rejected"
}
Write-Host "    invalid transition rejected (as expected)"

Write-Host "==> W8a: category create + list coverage"
$catName = "e2e-cat-" + [guid]::NewGuid().ToString('N').Substring(0, 8)
Invoke-Api -Method POST -Path "/api/knowledge/categories" -Headers $auth -Body @{
    name = $catName
    description = "e2e category coverage"
    sort_order = 99
} | Out-Null
$categories = Invoke-Api -Method GET -Path "/api/knowledge/categories" -Headers $auth
# 接口与前端契约一致：data 为 { items: [...] } 结构（ops/knowledge-contract.md），不是裸数组
$catHit = $categories.items | Where-Object { $_.name -eq $catName }
if (-not $catHit) { throw "category list missed the created category" }
if ($catHit.enabled -ne $true) { throw "new category must be enabled by default" }
Write-Host ("    category created and listed: " + $catName)

Write-Host "==> W8a: feedback counts accumulate (group counters, no per-user dedupe)"
$before = Invoke-Api -Method GET -Path ("/api/knowledge/documents/" + $docId) -Headers $auth
$usefulBefore = [int]($before.useful_count)
Invoke-Api -Method POST -Path ("/api/knowledge/documents/" + $docId + "/feedback") -Headers $auth -Body @{ useful = $true } | Out-Null
Invoke-Api -Method POST -Path ("/api/knowledge/documents/" + $docId + "/feedback") -Headers $auth -Body @{ useful = $false } | Out-Null
$afterFb = Invoke-Api -Method GET -Path ("/api/knowledge/documents/" + $docId) -Headers $auth
if ([int]($afterFb.useful_count) -ne $usefulBefore + 1) {
    throw "useful_count expected $($usefulBefore + 1), got $($afterFb.useful_count)"
}
if ([int]($afterFb.not_useful_count) -lt 1) {
    throw "not_useful_count must accumulate, got $($afterFb.not_useful_count)"
}
Write-Host ("    useful=" + $afterFb.useful_count + " not_useful=" + $afterFb.not_useful_count)

Write-Host "==> entities update roundtrip (frontend editing relies on exact persistence)"
$entitiesUpdated = Invoke-Api -Method PUT -Path ("/api/knowledge/documents/" + $docId) -Headers $auth -Body @{
    title = "E2E 数据库连接池耗尽处置"
    content_md = "# 处置步骤`n1. 确认连接数"
    tags = @("rds")
    entities = @(
        @{ type = "alert"; id = "alert-e2e-1" },
        @{ type = "incident"; id = "inc-e2e-1" }
    )
    change_summary = "update entity associations"
}
$fetched = Invoke-Api -Method GET -Path ("/api/knowledge/documents/" + $docId) -Headers $auth
if ($fetched.entities.Count -ne 2) { throw "entities roundtrip count wrong: $($fetched.entities.Count)" }
$types = ($fetched.entities | ForEach-Object { $_.type }) -join ","
if ($types -notlike "*alert*" -or $types -notlike "*incident*") {
    throw "entities roundtrip types wrong: $types"
}
Write-Host "    entities roundtrip ok (alert + incident)"

Write-Host "==> invalid entity type rejected"
$invalidRejected = $false
try {
    Invoke-Api -Method PUT -Path ("/api/knowledge/documents/" + $docId) -Headers $auth -Body @{
        title = "E2E 数据库连接池耗尽处置"
        content_md = "# x"
        entities = @(@{ type = "bogus_type"; id = "x1" })
    } | Out-Null
} catch {
    $invalidRejected = $true
}
if (-not $invalidRejected) { throw "expected invalid entity type to be rejected" }
Write-Host "    invalid entity type rejected (as expected)"

Write-Host "==> archive then restore to draft"
$archived = Invoke-Api -Method POST -Path ("/api/knowledge/documents/" + $docId + "/transition") -Headers $auth -Body @{ target = "archived" }
if ($archived.status -ne "archived") { throw "expected archived" }
$restored = Invoke-Api -Method POST -Path ("/api/knowledge/documents/" + $docId + "/transition") -Headers $auth -Body @{ target = "draft" }
if ($restored.status -ne "draft") { throw "expected draft after restore" }
Write-Host "    archive/restore flow ok"

Write-Host ""
Write-Host "PASS: Knowledge E2E verification completed"
