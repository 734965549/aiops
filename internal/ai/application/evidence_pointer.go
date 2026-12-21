package application

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ChatEvidenceAnchor 是结构化推断/事实引用的证据锚点。Pointer 为 JSON Pointer 子集，
// 只允许对象字段与数组数字下标，不支持通配符、表达式或追加语义。
type ChatEvidenceAnchor struct {
	EvidenceID string `json:"evidence_id"`
	Pointer    string `json:"pointer,omitempty"`
}

// ChatInference 是基于证据形成的分析推断。confidence 是校准标签，不是概率。
type ChatInference struct {
	Statement  string               `json:"statement"`
	Confidence string               `json:"confidence"`
	Evidence   []ChatEvidenceAnchor `json:"evidence"`
}

const (
	InferenceConfidenceLow    = "low"
	InferenceConfidenceMedium = "medium"
	InferenceConfidenceHigh   = "high"
)

func validInferenceConfidence(value string) bool {
	switch value {
	case InferenceConfidenceLow, InferenceConfidenceMedium, InferenceConfidenceHigh:
		return true
	default:
		return false
	}
}

// resolveEvidencePointer 按 JSON Pointer 子集解析 payload。根路径无效：结构化结论
// 必须至少指向一条记录或字段，不能用整个快照冒充具体依据。
func resolveEvidencePointer(payload any, pointer string) bool {
	if payload == nil || !strings.HasPrefix(pointer, "/") {
		return false
	}
	current := payload
	for _, token := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return false
			}
			current = next
		case []any:
			if token == "" || token == "-" || strings.HasPrefix(token, "+") {
				return false
			}
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(node) {
				return false
			}
			current = node[index]
		default:
			return false
		}
	}
	return true
}

func jsonEvidencePayload(value any) any {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	return payload
}

func addEvidencePayload(index map[string]any, evidenceID string, value any) {
	evidenceID = strings.TrimSpace(evidenceID)
	if evidenceID == "" {
		return
	}
	if _, exists := index[evidenceID]; exists {
		return
	}
	if payload := jsonEvidencePayload(value); payload != nil {
		index[evidenceID] = payload
	}
}

func addMetricEvidencePayloads(index map[string]any, evidence *MetricEvidenceResult) {
	if evidence == nil || evidence.Status != EvidenceStatusOK {
		return
	}
	addEvidencePayload(index, evidence.EvidenceID, evidence)
	byID := map[string][]MetricEvidence{}
	for _, metric := range evidence.Metrics {
		if id := strings.TrimSpace(metric.EvidenceID); id != "" {
			byID[id] = append(byID[id], metric)
		}
	}
	for id, metrics := range byID {
		copy := *evidence
		copy.EvidenceID = id
		copy.Metrics = metrics
		addEvidencePayload(index, id, &copy)
	}
}

// buildEvidencePayloadIndex 建立本轮运行内 evidence_id -> 定稿 payload 的索引。
// 校验只使用送入模型前的内存结构；资源饱和度等聚合视图不产生新的 evidence_id，
// 逐指标 observation 只在直接索引缺失时兜底，避免把聚合下标误认为快照位置。
func buildEvidencePayloadIndex(data *chatContextData) map[string]any {
	index := map[string]any{}
	if data == nil {
		return index
	}
	addMetricEvidencePayloads(index, alertMetricEvidence(data))
	addMetricEvidencePayloads(index, resourceSaturationEvidence(data))
	if postgres := postgresEvidencePayload(data); postgres != nil && postgres.Status == EvidenceStatusOK {
		addEvidencePayload(index, postgres.EvidenceID, postgres)
		if lock := postgres.LockEvidence; lock != nil && lock.Status == EvidenceStatusOK {
			addEvidencePayload(index, lock.EvidenceID, lock)
		}
		if topSQL := postgres.TopSQLEvidence; topSQL != nil && topSQL.Status == EvidenceStatusOK {
			addEvidencePayload(index, topSQL.EvidenceID, topSQL)
		}
		if waitEvents := postgres.WaitEventEvidence; waitEvents != nil && waitEvents.Status == EvidenceStatusOK {
			addEvidencePayload(index, waitEvents.EvidenceID, waitEvents)
		}
		if dbLog := postgres.DBLogEvidence; dbLog != nil && dbLog.Status == EvidenceStatusOK {
			addEvidencePayload(index, dbLog.EvidenceID, dbLog)
		}
		if appLog := postgres.ApplicationLogEvidence; appLog != nil && appLog.Status == EvidenceStatusOK {
			addEvidencePayload(index, appLog.EvidenceID, appLog)
		}
		// trace/workload_resolution/k8s_workload_events 与上列子证据同一校验语义：
		// 平台事实携带 /spans/{i}、/resolutions/{i}、/workloads/{i} 指针，
		// 索引缺失会让 resolveEvidencePointer 恒 false——事实被校验静默丢弃。
		if resolution := postgres.WorkloadResolutionEvidence; resolution != nil && resolution.Status == EvidenceStatusOK {
			addEvidencePayload(index, resolution.EvidenceID, resolution)
		}
		if trace := postgres.TraceEvidence; trace != nil && trace.Status == EvidenceStatusOK {
			addEvidencePayload(index, trace.EvidenceID, trace)
		}
		if k8sEvents := postgres.K8sWorkloadEventsEvidence; k8sEvents != nil && k8sEvents.Status == EvidenceStatusOK {
			addEvidencePayload(index, k8sEvents.EvidenceID, k8sEvents)
		}
	}
	// 信封是校验权威载体；在场景专用索引之后做不覆盖补齐，既保留逐指标独立快照语义，
	// 又避免 alert_snapshot/recent_changes 等新增证据类型因漏登记而把所有 pointer 判为无效。
	for _, env := range evidenceItems(data) {
		if env.Status != EvidenceStatusOK || env.Payload == nil {
			continue
		}
		addEvidencePayload(index, env.EvidenceID, env.Payload)
	}
	for _, obs := range data.Observations {
		if obs.Status != EvidenceStatusOK || obs.Data == nil {
			continue
		}
		id := strings.TrimSpace(obs.EvidenceID)
		if id == "" {
			if raw, ok := obs.Data["evidence_id"].(string); ok {
				id = strings.TrimSpace(raw)
			}
		}
		if id != "" {
			addEvidencePayload(index, id, obs.Data)
		}
	}
	return index
}

func evidenceAnchorValid(anchor ChatEvidenceAnchor, supported map[string]struct{}, payloads map[string]any) bool {
	if strings.TrimSpace(anchor.EvidenceID) == "" {
		return false
	}
	if _, ok := supported[anchor.EvidenceID]; !ok {
		return false
	}
	if strings.TrimSpace(anchor.Pointer) == "" {
		return true
	}
	payload, ok := payloads[anchor.EvidenceID]
	return ok && resolveEvidencePointer(payload, anchor.Pointer)
}
