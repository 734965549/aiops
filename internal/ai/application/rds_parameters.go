package application

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// RDS 实例参数证据（证据完备性 P1-6，design §7.2 rds.parameters.query）。
const (
	chatToolRDSParametersQuery = "rds.parameters.query"

	RDSParametersEvidenceSchemaV1 = evidence.RDSParametersEvidenceSchemaV1
)

type (
	RDSParameterValue         = evidence.RDSParameterValue
	RDSParametersEvidenceResult = evidence.RDSParametersEvidenceResult
)

// RDSParametersWhitelisted 暴露白名单判定供执行器与测试使用。
func RDSParametersWhitelisted(name string) bool {
	return evidence.RDSParametersWhitelisted(name)
}

// RDSParametersQuery 是一次实例参数只读查询（provider 无关）。
type RDSParametersQuery struct {
	AccountID  string
	Region     string
	ProjectID  string
	InstanceID string
	// Names 是白名单内的参数名；空表示取白名单全集。
	Names []string
	// Timezone 是证据本地时间标注时区；空值回退 UTC。
	Timezone string
}

// RDSParametersPort 是实例参数只读查询端口；业务失败以 Result.Status 表达。
type RDSParametersPort interface {
	Query(ctx context.Context, userID string, q RDSParametersQuery) (*RDSParametersEvidenceResult, error)
}

// SetRDSParameters 注入 RDS 参数查询能力；nil 表示关闭该工具。
func (s *ChatService) SetRDSParameters(port RDSParametersPort) {
	if s == nil {
		return
	}
	s.rdsParameters = port
}

// cloneRDSParametersEvidence 复制证据结果，避免 finalize 污染采集器原始返回。
func cloneRDSParametersEvidence(in *RDSParametersEvidenceResult) *RDSParametersEvidenceResult {
	if in == nil {
		return nil
	}
	out := *in
	out.RequestedNames = append([]string(nil), in.RequestedNames...)
	out.MissingNames = append([]string(nil), in.MissingNames...)
	out.Parameters = append([]RDSParameterValue(nil), in.Parameters...)
	out.Limitations = append([]string(nil), in.Limitations...)
	out.CollectionErrors = append([]string(nil), in.CollectionErrors...)
	return &out
}

// finalizeRDSParametersEvidence 定稿参数证据：补齐元数据、签发 evidence_id
// 并 fail-closed 落库（与 trace/应用日志同一独立快照语义——未落库不进模型）。
func finalizeRDSParametersEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, in *RDSParametersEvidenceResult, maxBytes int) *RDSParametersEvidenceResult {
	if in == nil {
		return nil
	}
	out := cloneRDSParametersEvidence(in)
	preparePostgresDimensionMetadata(ctx, &out.TraceID, &out.ResourceID, &out.InstanceID, &out.WindowStart, &out.WindowEnd, &out.CollectedAt, query)
	if out.SchemaVersion == "" {
		out.SchemaVersion = RDSParametersEvidenceSchemaV1
	}
	if out.Status != EvidenceStatusOK {
		out.Parameters, out.RetainedCount, out.EvidenceID = nil, 0, ""
		return out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	out.OriginalCount = len(out.Parameters)
	out.RetainedCount = out.OriginalCount
	if maxBytes > 0 {
		if raw, err := json.Marshal(out); err == nil && len(raw) > maxBytes {
			// 参数快照体量小（白名单 ≤10 项），超限说明描述字段异常膨胀——
			// 截断描述而非丢弃参数，保持核对语义。
			for i := range out.Parameters {
				out.Parameters[i].Description = truncateRunes(out.Parameters[i].Description, 200)
			}
		}
	}
	if store == nil {
		return failRDSParametersEvidence(out, "rds_parameters_snapshot_store_disabled")
	}
	if err := store.SaveRDSParameters(ctx, query, out); err != nil {
		logger.From(ctx).Warn("rds parameters evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failRDSParametersEvidence(out, "rds_parameters_snapshot_persist_failed")
	}
	return out
}

func failRDSParametersEvidence(in *RDSParametersEvidenceResult, reason string) *RDSParametersEvidenceResult {
	in.Status, in.Reason = EvidenceStatusError, reason
	in.Parameters, in.RetainedCount, in.EvidenceID = nil, 0, ""
	return in
}

// errRDSParametersNil 是采集器返回空结果的防御错误。
var errRDSParametersNil = errors.New("empty rds parameters result")
