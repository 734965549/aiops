package application

import (
	"context"
	"encoding/json"
	"time"

	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

// 告警快照证据化（批次 W1f，契约 P0-3 登记缺口收口）：
// 此前告警事实是实时读取——模型见过什么无法回放，事实链没有 evidence_id 可锚。
// 现在与指标/PG 证据同口径：读取 -> 定稿（含 evidence_id 注入）-> 落库 -> 交给模型。
// 落库失败 best-effort 降级为无证据事实（pre-W1f 行为），不阻断分析主链路——
// 告警本体是主数据而非衍生证据，与指标"快照失败即撤证据"的fail-closed语义有别，
// 差异已在契约 §10.21 登记。

// AlertSnapshotEvidenceSchemaV1 告警快照证据 schema（契约事件目录登记）。
const AlertSnapshotEvidenceSchemaV1 = "ai.alert_snapshot.v1"

// AlertSnapshotEvidenceStore 告警快照证据持久化端口（observability 适配实现）。
type AlertSnapshotEvidenceStore interface {
	SaveAlertSnapshot(ctx context.Context, evidence *AlertSnapshotEvidenceResult) error
}

// AlertSnapshotEvidenceResult 告警快照证据 payload。
// Alert 字段与注入 provider payload 的 alert 快照逐字节一致（含 evidence_id 注入），
// 回放者打开证据抽屉看到的就是模型当时看到的。
type AlertSnapshotEvidenceResult struct {
	SchemaVersion string         `json:"schema_version"`
	EvidenceID    string         `json:"evidence_id"`
	TraceID       string         `json:"trace_id,omitempty"`
	CollectedAt   int64          `json:"collected_at"`
	Status        string         `json:"status"`
	AlertID       string         `json:"alert_id"`
	ApplicationID string         `json:"application_id,omitempty"`
	ResourceID    string         `json:"resource_id,omitempty"`
	Truncated     bool           `json:"truncated,omitempty"`
	Alert         map[string]any `json:"alert"`
}

// evidenceAlertSnapshot 读取后的告警快照证据化：构造定稿 -> 字节裁剪 -> 落库。
// 返回 nil 表示未证据化（存储未装配或落库失败），调用方按无证据事实降级。
func evidenceAlertSnapshot(ctx context.Context, store AlertSnapshotEvidenceStore, alert *AlertContext, maxBytes int) *AlertSnapshotEvidenceResult {
	if store == nil || alert == nil {
		return nil
	}
	snapshot := alertSnapshot(alert)
	evidenceID := "ev-" + uuid.NewString()
	// evidence_id 先进快照再落库：模型输入与证据 payload 保持一致可cite。
	snapshot["evidence_id"] = evidenceID
	ev := &AlertSnapshotEvidenceResult{
		SchemaVersion: AlertSnapshotEvidenceSchemaV1,
		EvidenceID:    evidenceID,
		TraceID:       httpx.TraceIDFromCtx(ctx),
		CollectedAt:   time.Now().Unix(),
		Status:        EvidenceStatusOK,
		AlertID:       alert.ID,
		ApplicationID: alert.ApplicationID,
		ResourceID:    alert.ResourceID,
		Alert:         snapshot,
	}
	ev = capAlertSnapshotBytes(ev, maxBytes)
	if err := store.SaveAlertSnapshot(ctx, ev); err != nil {
		logger.From(ctx).Warn("ai alert snapshot evidence persist failed",
			logger.String("evidence_id", ev.EvidenceID),
			logger.String("alert_id", alert.ID),
			logger.Error(err))
		return nil
	}
	return ev
}

// capAlertSnapshotBytes 超限裁剪：先丢 annotations 再丢 labels，
// 保留快照身份与核心状态字段；裁剪标记 truncated=true。
func capAlertSnapshotBytes(ev *AlertSnapshotEvidenceResult, maxBytes int) *AlertSnapshotEvidenceResult {
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	if raw, err := json.Marshal(ev); err == nil && len(raw) <= maxBytes {
		return ev
	}
	trimmed := *ev
	alertCopy := make(map[string]any, len(ev.Alert))
	for k, v := range ev.Alert {
		alertCopy[k] = v
	}
	trimmed.Alert = alertCopy
	trimmed.Truncated = true
	delete(trimmed.Alert, "annotations")
	if raw, err := json.Marshal(&trimmed); err == nil && len(raw) <= maxBytes {
		return &trimmed
	}
	delete(trimmed.Alert, "labels")
	delete(trimmed.Alert, "description")
	return &trimmed
}

// envelopesFromAlertSnapshot 告警快照证据信封：校验/回放/抽屉统一入口（adr 决策 2）。
func envelopesFromAlertSnapshot(ev *AlertSnapshotEvidenceResult) []EvidenceEnvelope {
	if ev == nil || ev.EvidenceID == "" {
		return nil
	}
	// Subject 用资源业务 ID 而非告警 ID：asset_resource 上下文关联按信封 subject 收口
	//（告警主体关联由调用方 subjects 参数承担，见 linkEvidenceBestEffort）。
	return []EvidenceEnvelope{{
		EvidenceID: ev.EvidenceID, Type: "alert_snapshot",
		Subject: ev.ResourceID, CollectedAt: ev.CollectedAt, Status: ev.Status, Payload: ev,
	}}
}

// alertSnapshotForModel 构建进模型输入的告警快照：证据化成功时携带 evidence_id
//（与落库 payload 一致），未证据化时与原实时读取逐字节一致。
func alertSnapshotForModel(data *chatContextData) map[string]any {
	if data == nil {
		return map[string]any{}
	}
	if data.AlertSnapshot != nil && data.AlertSnapshot.Alert != nil {
		// 落库快照本身已含 evidence_id 注入，直接复用保证模型所见与证据抽屉一致。
		return data.AlertSnapshot.Alert
	}
	return alertSnapshot(data.Alert)
}
