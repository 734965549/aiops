package main

import (
	"encoding/json"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/audit/domain"
)

// legacy_variants.go 写时 payload 表示的取证重建器（2026-12-17 二轮修复）。
//
// 背景：2026-12-07 至 canonical 归一化修复部署前写入的链化行，entry_hash 按
// 「写时内存表示」的 raw canonical 计算，而 JSONB 回读表示不同——
//   - tool_invoke：metricAuditQuery 返回 typed nil map（map[string]any(nil)），
//     写时 canonical 走 case map 输出 {}，而 json.Marshal 落库为 null，回读为 nil；
//   - sync_finished：payload.summary 是 *SyncBatchSummaryDTO 结构体指针，
//     写时 canonical 走 json.Marshal 保持 struct 字段声明序，
//     回读为 map 后 canonical 按键字节序排序。
//
// 这两类行的断链不是篡改也不是精度缺陷，必须按写时表示重建才能取证命中。
// 类型感知重建只能放在装配层（cmd）：asset 依赖 audit 写审计，audit 不能反向依赖 asset。

// legacyPayloadRebuilders 已知的写时表示重建器全集。各重建器按 action 自过滤、
// 相互独立（tool_invoke 与 sync_finished 不相交），单行至多命中一个变体。
func legacyPayloadRebuilders() []auditapp.PayloadRebuilder {
	return []auditapp.PayloadRebuilder{
		rebuildToolInvokeTypedNilQuery,
		rebuildSyncFinishedStructSummary,
	}
}

// rebuildToolInvokeTypedNilQuery 复原 tool_invoke 的 typed nil query：
// 回读 query 为 null 且写时实际为 typed nil map 的行，写时 canonical 为 {}。
func rebuildToolInvokeTypedNilQuery(row domain.OperationAudit) map[string]any {
	if row.Action != "tool_invoke" {
		return nil
	}
	v, ok := row.Payload["query"]
	if !ok || v != nil {
		return nil
	}
	cp := shallowCopyPayload(row.Payload)
	cp["query"] = map[string]any{}
	return cp
}

// rebuildSyncFinishedStructSummary 复原 sync_finished 的 struct summary：
// 把回读 map 重新编码后反序列化回 *SyncBatchSummaryDTO，raw canonical 经 json.Marshal
// 输出字段声明序——与写时字节完全一致。struct 后续新增/删除字段导致内容不可复原时，
// 该行保持 unverifiable（诚实降级，不误判为可信）。
func rebuildSyncFinishedStructSummary(row domain.OperationAudit) map[string]any {
	if row.Action != "sync_finished" {
		return nil
	}
	summaryMap, ok := row.Payload["summary"].(map[string]any)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(summaryMap)
	if err != nil {
		return nil
	}
	dto := &assetapp.SyncBatchSummaryDTO{}
	if err := json.Unmarshal(raw, dto); err != nil {
		return nil
	}
	cp := shallowCopyPayload(row.Payload)
	cp["summary"] = dto
	return cp
}

func shallowCopyPayload(payload map[string]any) map[string]any {
	cp := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		cp[k] = v
	}
	return cp
}
